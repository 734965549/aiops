# CMDB 服务-数据库依赖候选发现设计（Slice 3）

> 状态：设计已确认，第一版实现范围以本文 §2 为准。本文是依赖候选发现的权威设计；对外 API、迁移和验收以 `ops/cloud-observability-contract.md`、`ops/migration-contract.md`、`docs/acceptance-checklist.md` 为准。

> **2026-12 复核：本文部分边界已被后续切片突破，阅读时以下列现状为准（按源码核对）。**
>
> 1. **“不自动写入关系 / 即使 high 也必须人工确认”已不成立。** Slice 5（`docs/asset-service-identity-ai-automation.md`，migration 0072）的 AI 自动判定通道会对满足条件的高置信边直接调用确认流程。
> 2. **“不把推断结果伪装成人工事实”未被遵守。** 自动确认写入的关系与人工确认相同，均为 `origin=manual`；§12 第 6 条设想的 `origin=inferred` 未实现，关系表没有来源或判定批次标记。
> 3. **§5.4 解析输入已扩大。** 0073 起应用的 `unverified_service_names`（仅凭客户端自报名降级登记）也参与源资源解析；由此确认的边同样是 `origin=manual`，告警归属和 AI 应用日志解析不检查资源 `verified` 状态。
> 4. **§6 置信度规则的前提已变化。** “资源名精确匹配 → high”假设资源是人工登记的事实；自动判定通道会先按身份名自动创建资源，再用同名匹配得到 high，形成自证循环。
> 5. ~~§12 演进项 1–4 仍未实现~~ **2026-12 已陆续实现**：负样本统计（W9a，0089）、trace attributes 证据（X5）、采集侧 IP 精确关联（ADR 决策 4，完整 IP 仅在采集内存阶段使用）、decay worker（W9b）；持久化仍按 /24 脱敏。
> 6. **容器场景与诊断消费（2026-12-11 复核）**：IP 精确关联只命中 ECS 私网 IP，CCE 容器最多定位到节点；关联结果只喂候选，不进入诊断归属。处理方案见 ADR 决策 7 与 `docs/ai-diagnosis-evidence-completeness.md` §5、§8。
>
> 上述偏差的处理方案见 [adr-cmdb-trust-provenance.md](adr-cmdb-trust-provenance.md)（提议中）；在此之前，不得把 `asset_resource_relation` 中的 `depends_on` 一律表述为“人工确认的权威事实”。

## 1. 背景与目标

当前 CMDB 拓扑中的 `depends_on` 是权威人工事实，告警资产归属和 AI 应用日志解析都依赖它：

```text
业务服务资源 -> depends_on -> RDS/数据库资源
```

但云平台、RDS 会话和 CMDB 云同步本身都不知道“哪个业务服务在使用这台数据库”。完全人工维护拓扑成本高，也容易缺失。Slice 3 的目标是把依赖维护演进为证据驱动闭环：

```text
证据采集 -> 候选生成 -> 置信度评估 -> 人工确认/拒绝 -> 权威 CMDB 拓扑 -> 告警/AI 诊断继续使用
```

第一版只做到：

```text
自动识别候选 + 拓扑页一键确认/拒绝
```

第一版不做全自动落库，不让 LLM 猜拓扑，不用模糊名称匹配，不把推断结果伪装成人工事实。

## 2. 第一版范围

### 2.1 已纳入

- 使用已经成功定稿并写入 `obs_evidence_ref` 的 `postgres_activity` 证据作为输入。
- 使用 RDS 云坐标 `cloud_resource_id + account_id + region + cloud_resource_type=rds` 精确解析唯一、非 stale 的 CMDB 目标资源。
- 使用会话中的 `application_name` 与 CMDB 中显式登记的信息做**精确**身份解析：
  1. 资源名精确匹配；
  2. 应用 `observability_service_names` 别名精确匹配；
  3. 应用名精确匹配。
- 只有当源资源能唯一确定时才生成 `source_resource -> depends_on -> target_resource` 候选。
- 候选持久化到 `asset_dependency_candidate`，携带可回放证据引用、观测次数、首次/最近观测时间和置信度。
- 拓扑页展示 proposed 候选，支持一键确认或拒绝。
- 确认后创建真正的手工 `asset_resource_relation`，`origin=manual`。
- 候选生成失败不阻断证据采集、AI 分析或对话主链路。

### 2.2 明确不做

- 不让 LLM 根据名称、经验或提示词直接生成拓扑事实。
- 不做模糊匹配、相似度匹配、大小写归一化匹配或跨账号/Region 猜测。
- 不自动把候选写入 `asset_resource_relation`；即使 confidence=high 也必须人工确认。
- 不用已脱敏的客户端 IP 反推 Pod/ECS。`postgres_activity` 持久化前客户端地址已按网段脱敏，不能作为精确网络身份。
- 不使用 trace 的 `db.system/server.address`：当前 `domain.TraceSpan` 不保留 span attributes，需要单独扩展 SigNoz 查询和领域模型，属于后续切片。
- 不回填扫描历史 `obs_evidence_ref`。第一版只处理功能上线后新定稿的 `postgres_activity` 快照。
- 不实现自动过期/decay worker；`expired` 仅作为状态机预留值。

## 3. 证据与架构边界

依赖候选属于 Asset/CMDB 上下文；`postgres_activity` 证据属于 AI/Observability 证据链。两者通过应用层端口解耦：

```text
AI evidence finalizer
  -> SnapshotStore.SavePostgres 成功
  -> ai application PostgresEvidenceObserver 端口（best-effort）
  -> ai/infrastructure/asset 适配器
  -> asset application DependencyCandidateService
  -> asset_dependency_candidate
```

关键约束：

- 只有在 `postgres_activity` 快照 `status=ok` 且成功落库后才生成候选。这样每条候选都能通过 `evidence_id` 回放到同一份规范化证据。
- 候选生成在 `SavePostgres` 成功后 best-effort 执行；失败只记录 warn 日志，不把主证据改成失败，也不阻断用户请求或后台采集。
- 候选服务不读取原始云 API，不直连数据库，不接触凭据。
- 候选生成不是用户写操作；确认/拒绝是用户写操作，必须写操作审计。

## 4. 数据模型

新增表：`asset_dependency_candidate`（migration 0070）。

| 字段 | 语义 |
| --- | --- |
| `id` | 数据库内部主键，不对外暴露 |
| `candidate_id` | 对外业务 ID |
| `source_resource_id` | 依赖方 CMDB 资源业务 ID，通常是业务服务资源 |
| `target_resource_id` | 被依赖方 CMDB 资源业务 ID，第一版只支持 RDS 资源 |
| `relation_type` | 第一版固定 `depends_on` |
| `status` | `proposed` / `confirmed` / `rejected` / `expired`；第一版不写 `expired` |
| `confidence` | `high` / `medium` / `low`；第一版只产生 `high`/`medium`，`low` 预留给弱证据 |
| `evidence_refs` | JSONB 数组，最多保留最近 10 条证据引用 |
| `first_seen_at` | 首次观测时间 |
| `last_seen_at` | 最近观测时间 |
| `observation_count` | 独立证据快照级观测次数；同一证据快照中同一边出现多条会话只计 1 次 |
| `source_types` | JSONB 字符串数组，记录命中的解析证据类型 |
| `conflict_reason` | 冲突原因；第一版保留，正常为空 |
| `confirmed_relation_id` | 确认后创建或复用的手工关系业务 ID |
| `confirmed_by` / `confirmed_at` | 确认操作者与时间 |
| `rejected_by` / `rejected_at` / `reject_reason` | 拒绝操作者、时间与可选原因 |
| `created_at` / `updated_at` | Go 程序维护，不使用 DB DEFAULT 或触发器 |

唯一约束：

```text
(candidate_id)
(source_resource_id, target_resource_id, relation_type)
```

因此同一个服务资源到同一个 RDS 的 `depends_on` 候选是幂等的。重复观测只更新证据、计数、置信度和时间，不创建重复行。

`evidence_refs` 数组项结构：

```json
{
  "evidence_id": "ev-<uuid>",
  "evidence_type": "postgres_activity",
  "observed_at": 1760000000,
  "application_name": "usage-service-api",
  "database_names": ["appdb"],
  "session_count": 3
}
```

`application_name` 是 PostgreSQL 会话中的脱敏后事实字段，不是 AI 推断结果。`database_names` 去重排序。客户端 IP、数据库用户名和 SQL 不进入候选表。

## 5. 候选生成规则

### 5.1 输入快照

只处理满足以下条件的快照：

- `evidence_type=postgres_activity`；
- `status=ok`；
- `evidence_id` 已分配且 payload 已成功写入 `obs_evidence_ref`；
- 查询参数包含 `account_id`、`region`、`instance_id`。

后台告警触发采集、AI 告警分析和对话中的 PostgreSQL 证据都经过同一定稿与落库管道，因此都使用同一候选生成逻辑。

### 5.2 目标 RDS 解析

目标资源必须同时满足：

1. `cloud_resource_id = instance_id`；
2. `integration_account_id = account_id`；
3. `region` 精确一致；
4. `cloud_resource_type = rds`；
5. `sync_status != stale`；
6. 全库唯一命中。

无命中或多命中都不生成候选。不能把 `query.resource_id` 当作绕过精确云坐标校验的权威事实；它只是上游上下文提示。

### 5.3 会话身份过滤与分组

- 只使用 `sessions[*].app_name` 非空的会话。
- 不做模糊匹配，不改写大小写，不把 `PostgreSQL JDBC Driver` 等值展开成任何服务名。
- 按独立 `app_name` 分组；同一个 `app_name` 在同一证据快照中可对应多个 database，合并为一条候选观测。
- 如果同一证据中多个不同 `app_name` 解析到不同源资源，可以生成多条候选；共享数据库不会被强制归因到一个应用。

### 5.4 源资源解析优先级

对每个 `app_name` 按以下顺序精确解析，命中后不再使用更低优先级：

#### A. 资源名精确匹配

在非 `cloud-*` 应用下、非 stale 的资源中查找 `resource.name = app_name`。

- 唯一命中：直接作为源资源，`source_types` 含 `postgres_session_resource_name`，基础置信度 `high`。
- 0 命中：继续别名解析。
- 多命中：该 `app_name` 有歧义，不生成候选，不默认第一条。

#### B. 应用观测别名精确匹配

在非 `cloud-*` 应用中查找 `observability_service_names` 包含该 `app_name` 的应用。

- 必须唯一命中一个应用；多个应用配置同一个别名时该 `app_name` 有歧义，不生成候选。
- 在应用内确定源资源：
  1. 优先选择应用内名称精确等于 `app_name` 的唯一有效资源；
  2. 否则，如果应用内只有一个可作为依赖源的有效资源，选择该资源；
  3. 否则不生成候选。
- `source_types` 含 `postgres_session_service_alias`，基础置信度 `high`。

#### C. 应用名精确匹配

在非 `cloud-*` 应用中查找 `application.name = app_name`。

- 必须唯一命中一个应用；同名不同环境会产生歧义，不猜测。
- 源资源选择规则与别名相同。
- `source_types` 含 `postgres_session_application_name`，基础置信度 `medium`。

### 5.5 可作为依赖源的资源

为了避免把数据库、存储或网络配件误认为“服务调用方”，应用内自动选择资源时会排除明显的下游/基础设施类型：

- `cloud_resource_type` 为 `rds/dcs/dms/obs/evs/eip/subnet/vpc/bandwidth/peering/elb` 的资源；
- `resource_type` 为 `database/cache/middleware/storage/network` 的资源；
- stale 云同步资源；
- `cloud-*` 容器应用下的资源。

手工注册且类型为空、`service`、`pod`、`host`、`deployment`、`worker` 等可以视为候选源。若仍无法唯一确定资源，第一版选择不生成，而不是猜一个。

### 5.6 已存在权威关系

生成或更新候选前检查是否已存在同方向、同类型、同端点的手工关系：

```text
source_resource_id -> depends_on -> target_resource_id
```

已存在时不创建新的 proposed 候选。确认动作也要先检查该关系，重复确认/并发确认应复用既有关系并把候选标记为 confirmed，而不是返回唯一约束错误。

## 6. 置信度规则

第一版置信度必须可解释、可重算，不使用模型概率。

| 初始证据 | 基础置信度 | 原因 |
| --- | --- | --- |
| `app_name` 精确等于唯一 CMDB 资源名 | `high` | 身份直接落到资源 |
| `app_name` 精确命中唯一应用的显式 `observability_service_names` 且源资源唯一 | `high` | 别名是运维显式事实 |
| `app_name` 精确等于唯一应用名且源资源唯一 | `medium` | 应用名可信但仍需资源选择规则支撑 |

重复观测提升规则：

- `medium` 候选在 `observation_count >= 3` 且至少来自 2 个不同 `evidence_id` 时提升为 `high`。
- `high` 不继续变化。
- 第一版不自动降级，也不自动过期；拒绝反馈优先于后续观测，rejected 候选不会因重复证据自动回到 proposed。

候选置信度只表示“这条依赖候选值得确认的证据强度”，不表示业务归属概率，也不授权自动写拓扑。

## 7. 状态机

```text
proposed --confirm--> confirmed
proposed --reject--> rejected
rejected --confirm--> confirmed
confirmed --confirm--> confirmed（幂等）
```

规则：

- 新候选初始为 `proposed`。
- `confirm` 创建或复用手工 `depends_on`，写入 `confirmed_relation_id/confirmed_by/confirmed_at`。
- `reject` 写入 `rejected_by/rejected_at/reject_reason`；后续观测仍更新 `last_seen_at/observation_count/evidence_refs`，但不自动重新 proposed。
- 用户允许改变判断：rejected 仍可 confirm。第一版不提供“撤销拒绝恢复 proposed”的独立按钮。
- `expired` 只预留给后续 decay worker，第一版无写入方。

## 8. API 设计

全部挂在 Asset 路由下，复用资产权限：

| 接口 | Method | Path | Auth |
| --- | --- | --- | --- |
| 查询依赖候选 | `GET` | `/api/assets/dependency-candidates` | Bearer + `app:assets:read` |
| 确认候选 | `POST` | `/api/assets/dependency-candidates/:candidate_id/confirm` | Bearer + `app:assets:write` |
| 拒绝候选 | `POST` | `/api/assets/dependency-candidates/:candidate_id/reject` | Bearer + `app:assets:write` |

查询参数：

- `application_id` 必填：返回源资源或目标资源属于该应用的候选，支持跨应用依赖。
- `status` 可选：`proposed/confirmed/rejected/expired`，为空表示全部状态；前端默认显式查询 `proposed`。
- `target_resource_id` 可选精确过滤。
- `page/page_size` 使用平台统一分页，默认 1/20，最大 100。

列表按 `last_seen_at DESC, id DESC` 排序。单项包含两端资源业务 ID/名称/应用 ID/应用名、状态、置信度、证据引用、观测计数、来源类型、确认/拒绝元数据和时间戳。数据库自增 `id` 不返回。

确认响应：

```json
{
  "candidate": { "candidate_id": "cand-1", "status": "confirmed" },
  "relation": { "relation_id": "rel-1", "origin": "manual" }
}
```

拒绝请求体：

```json
{ "reason": "这是共享数据库，不应归属该服务" }
```

`reason` 可选，最长 256 字符。确认/拒绝均写 `resource_type=dependency_candidate` 的操作审计；payload 不记录 SQL、数据库用户名、客户端地址或凭据。

## 9. 权限、安全与隐私

- API 继续使用静态 RBAC `app:assets:read/write`，与现有 CMDB 拓扑一致。
- 候选生成是系统内部 best-effort 推导，不使用“系统超级权限”调用外部观测系统；输入只能是已授权采集并落库的证据快照。
- 候选不保存原始 SQL、数据库用户名、密码、连接串、完整客户端 IP 或云凭据。
- `evidence_refs` 只保存 evidence_id 与少量解释字段；原始证据仍受既有证据查询/审计边界约束。
- 自动候选永远不能覆盖手工事实；手工 `depends_on` 仍是告警归属与 AI 日志解析的唯一权威拓扑来源。

## 10. 前端设计

`/assets/topology` 的列表模式增加“依赖候选”Tab：

- 展示源资源、目标资源、置信度、观测次数、最近观测时间、证据引用摘要。
- 操作列提供“确认”和“拒绝”。
- 确认成功后刷新拓扑、手工关系和候选列表；新边应立即出现在手工关系中。
- 拒绝使用二次确认，允许输入原因的工作留到后续增强；第一版可先使用默认空原因。
- 在链路灯/全景模式顶部显示 proposed 候选数量提示，点击后切到列表模式，避免用户不知道有候选。

## 11. 可观测性与失败语义

候选生成失败只记录后端 warn 日志，字段包含 evidence_id、target resource、candidate 数量与错误，不包含敏感事实。

典型不产生候选的情况不视为错误：

- RDS 未同步进 CMDB 或云坐标不唯一；
- `app_name` 为空；
- `app_name` 无法精确映射到 CMDB；
- 多个应用/资源同名导致歧义；
- 应用内无法唯一选择源资源；
- 手工依赖关系已经存在。

第一版不把这些负样本持久化为候选。后续如需提升可解释性，可引入独立的 discovery run/report 模型，但不能把负样本混同为依赖边。

## 12. 后续演进

按风险从低到高演进：

1. 支持负样本/跳过原因统计，帮助运维补齐别名和资源登记。
2. 扩展 OTel trace attributes（`db.system/server.address/db.name`），作为更强证据源。
3. 在采集侧引入安全的身份解析能力，而不是依赖已脱敏 IP 反推。
4. 引入 decay/expiry worker，长期未观测的 proposed 候选自动 expired。
5. 引入候选质量反馈，利用确认/拒绝历史改进置信度，但仍不允许 LLM 直接写权威拓扑。
6. 只有在多源强证据、无冲突且长期稳定时，才评估 `origin=inferred` 的自动物化；即使如此也必须独立审计、可撤销，且不能覆盖 manual。


## 客户端网段证据（migration 0073 配套）

PG 会话观测携带的客户端地址（上游已脱敏：IPv4 掩到 /24、IPv6 掩到 /64、非 IP 值哈希）会随证据链传播：

- 依赖候选解析源资源时，网段作为辅助事实参与证据聚合，但不作为独立的解析依据；
- 服务身份候选的 `evidence_refs[].client_subnets` 与候选级 `client_subnets` 汇总展示在候选列表与登记弹窗，用于人工判断身份归属（例如按办公网段/集群网段定位真实服务）；
- 网段不属于独立验证证据，不参与登记验证门槛与自动确认逻辑。

## 13. AI 拓扑编织边模型评审（migration 0119，adr-huawei-native-first-sync W1，2026-12-19）

本节是 native-first ADR §3.4 要求的实施前评审结论：**核对现有边 schema 复用度，裁定 `trust_tier` 与既有 `trust_level`（T0–T4）的对齐方式**。

### 13.1 schema 复用度核对结论

| 编织需求（ADR §3.4） | 既有 schema | 结论 |
| --- | --- | --- |
| `origin` 扩展 | `origin` VARCHAR(32)，应用层约束取值 | 复用，新增取值 `ai_weave`（migration 无 DDL，纯应用层约束扩展） |
| 证据引用 | `evidence_refs` JSONB ≤10 条 | 直接复用 |
| 升级/降级时间 | `verified_at` | 直接复用（编织流程升/降级时刷新） |
| 操作者/批次 | `decided_by`（编织边为空）/ `automation_batch_id` | `decided_by` 复用；`automation_batch_id` **不复用**——其语义绑定服务身份自动判定批次表，编织批次（W3）是独立审计实体，混用会造成多态引用歧义，故新增 `ai_run_id` |
| `confidence`（0–1） | 无（候选表的 confidence 是 high/medium/low 证据强度枚举，不同物） | 新增可空列——NULL 表示非编织边无置信度语义，与合法的 0 值区分 |
| `trust_tier` | 无 | **不新增列**，按 §13.2 映射复用 `trust_level` |
| `reasoning_summary`（≤200 字符） | 无 | 新增列，持久层按字符（rune）截断兜底 |

### 13.2 `trust_tier` 对齐评审：映射复用而非平行列

ADR 的三档信任级与既有 T0–T4 的语义对照：

| 编织档 | 定义 | T 级对照分析 |
| --- | --- | --- |
| `verified` | 确定性/强证据支撑（云字段精确匹配、postgres 会话证据、trace 双端解析） | ≡ **T3**"基础设施观测：连接或关系在网络/平台层面真实存在"——证据类型逐条同构 |
| `inferred` | AI 推理 + 间接证据（命名规律/网段包含/指标相关性/共现/端口可达性），未达确定性 | 无逐字对应，但既有边定级实践已占位：`DependencyEdgeTrustLevel` 对无边级证据的候选即定 **T1**；T1 的消费语义（线索级、可进诊断上下文、不可自动归属）与 inferred 门禁完全一致 |
| `hypothesis` | 纯模型推断，无独立证据 | ≡ **T0**"模型推断：不构成证据"——逐字同构 |

裁定 **verified→T3 / inferred→T1 / hypothesis→T0**，理由：

1. **序关系同构**：`trustRank(T0) < trustRank(T1) < trustRank(T3)` 与 hypothesis < inferred < verified 完全同构；既有消费端按 trust_level 阈值治理（`MatcherService` 只采用 ≥T3 自动归属 = ADR"执行/自动化只消费 verified"），无需感知新体系即天然正确。若新增平行列，所有消费端要同时理解两套体系，漂移风险大于语义收益。
2. **T1 语义在边场景无需弯曲**：T 级表虽以身份证据类型举例（"单源自报"），但级别本质是证据强度序；对关系边，T1 的既定实践即"线索级——有信号但未达确定性证明"（依赖候选自动化已定级为此）。本评审将其文档化为边场景正式语义，是对 adr-cmdb-trust-provenance 决策 1 的**澄清性补充**而非篡改。
3. **粒度损失由 confidence 吸收**：T2/T1 之间的细分（如双渠道名称互证 vs 单一间接信号）不进档位，由编织边的 `confidence`（0–1）细粒度承载；边场景本无 ≥T2 且 <T3 的独立消费门禁。
4. **ADR 自身预设了共存于同一消费体系**：§3.2"manual/cloud_sync 边视同 verified 级且权威更高"——manual T4、cloud_sync T3 在 T 体系中本就在 verified 档位区间，映射后无需任何特判即成立。

应用规则：

- 编织流程写边时必须用 `TrustLevelForWeaveTier` 显式定级；origin=ai_weave 的空级别兜底为 T0（hypothesis），不得虚高。
- AI 不得删除/反转 manual 与 cloud_sync 边；语义冲突时编织边让步并进入 decay（W3 worker 职责）。
- 档位的逆映射（T 级→编织档）不定义——消费端一律直接消费 trust_level，编织档只是生产端与文档词汇。

### 13.3 与决策 5/演进第 5-6 条的关系

adr-cmdb-trust-provenance 决策 5 限定"AI 判定结果只记录为 T0 附注，不单独作为写入依据"。编织设计**不是**对该决策的推翻，而是其演进：验证器管道命中确定性证据后升 T3 的边，写入依据是**证据**而非模型判定（模型只提出假设，验证器是确定性检查器）；未命中证据的边保持 T0/T1，消费门禁与决策 3 完全一致。演进第 6 条设想的 `origin=inferred` 自动物化维持原语义（确定性推断通道），编织边使用独立 `origin=ai_weave` 区分——前者是规则产物，后者是模型提议+验证器裁决产物。
