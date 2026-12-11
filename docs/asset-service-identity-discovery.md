# 服务身份自动发现与一键登记设计（Slice 4）

> 状态：已实现（`1d368a7 feat(asset): 服务身份自动发现与一键登记`）
> 前置：`docs/asset-dependency-candidate-discovery.md`（Slice 3，已实现）
> 关联契约：`ops/cloud-observability-contract.md` §5.5.8

> **2026-12 复核：以下段落已被后续实现取代（按源码核对）。**
>
> - §2.2“不接入 SigNoz 服务清单交叉提示”：0073 已实现 `discover-inventory` 服务清单扫描与 `verify` 重验证，见文末“可信度分层”。
> - §2.2 / §3.1“依赖边必须人工确认”：Slice 5 AI 自动判定通道会自动确认部分高置信边，见 `docs/asset-service-identity-ai-automation.md` 与契约 §5.5.8 已知偏差。
> - §6 第 4 步“新应用 `observability_service_names` 初始含 `identity_name`”：0073 起仅在命中独立证据时写入已验证层，否则写入 `unverified_service_names`。
> - §13 验收路径第 5 步：告警归属不检查资源 `verified` 状态，按未验证身份登记并确认依赖后，告警同样会归属到该应用；验收时需区分“已归属”与“归属可信”。
> - 身份锚点（2026-12-11 提议）：`identity_name` 源自客户端自报的 `application_name`（T1）；诊断归属改以工作负载为锚点（客户端 IP → Pod 时间版本 → 工作负载），名称只做比对，见 [adr-cmdb-trust-provenance.md](adr-cmdb-trust-provenance.md) 决策 7。

## 1. 背景与问题

Slice 3 实现了依赖**边**的自动发现，但隐含前提是业务服务**节点**已登记在 CMDB。在零业务应用的环境里（只有云同步资源），发现链无法启动：

```text
postgres_activity 观测到 application_name=jgcloud-usage
  -> CMDB 无匹配资源/别名/应用
  -> 静默跳过，用户无任何感知
```

这暴露两个问题：

1. **引导缺口**：服务节点本身需要手工填表录入，违背"证据驱动自动补充 CMDB"的目标；
2. **可观测缺口**：解析失败完全静默，用户无法知道"平台看到了什么、缺什么映射"。

## 2. 目标与范围

### 2.1 本切片实现

- 未解析 `application_name` 自动落库为**服务身份候选**（不再静默丢弃）；
- 候选记录证据引用、观测次数、访问过的目标数据库（已在 Slice 3 流程中解析出的 RDS 资源）；
- API + 拓扑页展示候选列表；
- **一键登记**：一次操作创建业务应用+源资源+观测别名，并**立即基于已存证据生成依赖候选**（无需等待新证据采集）；
- 支持把身份登记到**已有业务应用**（在该应用下建资源并追加别名）；
- **一键忽略**：垃圾身份（如 `PostgreSQL JDBC Driver`）忽略后不再出现在待处理列表；
- 全生命周期审计。

### 2.2 明确不做

- 不自动创建应用/资源（无论置信度高低，Slice 4 登记必须人工触发；Slice 5 的 AI 自动判定通道见 `docs/asset-service-identity-ai-automation.md`）；
- 不内置垃圾身份黑名单过滤（首版全部收录，由用户忽略）；
- 不接入 SigNoz 服务清单交叉提示真实 `service.name`（后续切片）；
- 不从 trace/K8s deployment 发现身份（后续切片）；
- 不回填历史证据（但**登记动作本身**会利用候选中已存的证据引用立即生成依赖候选，等价效果）；
- 不做大小写归一化、模糊匹配合并身份。

## 3. 核心设计决策

### 3.1 为什么不一键直接生成权威 depends_on

登记动作创建的是服务节点（应用/资源），这是用户显式确认的事实，可以直接落权威表。但"该服务依赖哪台 RDS"仍走 Slice 3 的候选+确认链路，因为：

- 身份候选可能观测到该服务访问多台数据库，其中可能包含误报或共享库；
- 依赖边是告警归属推断的依据，错误归属比缺失更有害；
- 保持"证据生成候选、人工确认成事实"的统一心智模型。

### 3.2 身份唯一性

`identity_name` 全库唯一（精确匹配，区分大小写）。同一身份在多台数据库被观测到时合并为一条候选，目标数据库信息并入 `evidence_refs`（每项携带 `target_resource_id/target_resource_name`）。

### 3.3 状态机

```text
proposed --register--> registered
proposed --ignore-->   ignored
ignored  --register--> registered   （允许反悔）
registered 终态（不允许重复登记；幂等返回已登记结果）
```

- ignored 身份继续被观测时只更新计数/时间，不自动恢复 proposed；
- registered 后新观测仍更新计数/时间（用于审计与后续分析），不再产生其他动作。

## 4. 数据模型（migration 0071）

表：`asset_service_identity_candidate`

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| id | BIGSERIAL | 内部主键 |
| identity_id | VARCHAR(36) UNIQUE | 业务 ID（UUID，无前缀，对齐候选表） |
| identity_name | VARCHAR(255) UNIQUE NOT NULL | 观测到的 application_name，精确值 |
| status | VARCHAR(32) NOT NULL | proposed/registered/ignored |
| evidence_refs | JSONB NOT NULL DEFAULT '[]' | 最多 10 条，见下 |
| first_seen_at | TIMESTAMPTZ NOT NULL | 由 Go 维护 |
| last_seen_at | TIMESTAMPTZ NOT NULL | 由 Go 维护 |
| observation_count | INT NOT NULL DEFAULT 0 | 去重 evidence_id 后累计 |
| registered_application_id | VARCHAR(36) | 登记产物 |
| registered_resource_id | VARCHAR(36) | 登记产物 |
| registered_by / registered_at | VARCHAR(64) / TIMESTAMPTZ | |
| ignored_by / ignored_at / ignore_reason | VARCHAR(64) / TIMESTAMPTZ / VARCHAR(256) | reason 可选 |
| created_at / updated_at | TIMESTAMPTZ NOT NULL | Go hook 维护 |

`evidence_refs` 单项：

```json
{
  "evidence_id": "ev-xxx",
  "evidence_type": "postgres_activity",
  "observed_at": 1760000000,
  "target_resource_id": "a864c453-...",
  "target_resource_name": "aurora_prd_postgresql_0001",
  "database_names": ["DO"],
  "session_count": 3
}
```

索引：`identity_id` 唯一、`identity_name` 唯一、`(status, last_seen_at)`。

与 Slice 3 一致：无外键、无 DB DEFAULT、不保存 SQL/用户名/客户端 IP/凭据。

## 5. 收录规则

在 `DependencyCandidateService.RecordPostgresEvidence` 现有流程中扩展：

1. 目标 RDS 解析失败时：**不收录**（没有目标坐标，证据无法支撑后续依赖生成，收录价值低）；
2. 目标 RDS 解析成功、某 `application_name` 源解析失败时：将该身份 upsert 为服务身份候选，证据引用携带 `target_resource_id/name`；
3. 源解析成功的身份不重复收录（已走依赖候选链）；
4. 解析成功但属于 `cloud-*` 容器应用、被基础设施类型排除的情况：**收录**（这类往往正是尚未登记的业务服务）；
5. 同一 `evidence_id` 重复观测不重复计数（与依赖候选一致）；
6. `application_name` 为空/纯空白不收录；现有 cloud-system 过滤（rdsadmin 等系统会话）维持原样，这些本来就不进入分组。

收录失败只记 warn，不影响证据保存与 AI 分析（与 Slice 3 observer 语义一致）。

## 6. 一键登记语义

`POST /api/assets/service-identity-candidates/:identity_id/register`

请求体：

```json
{
  "application_id": "",           // 可选：登记到已有业务应用
  "application_name": "",         // application_id 为空时必填：创建新应用
  "resource_name": "jgcloud-usage", // 可选，默认 = identity_name
  "resource_type": "service"        // 可选，默认 service
}
```

校验与行为：

1. 仅 `proposed`/`ignored` 可登记；`registered` 幂等返回已登记结果；
2. `application_id` 与 `application_name` 二选一；同时给或都不给返回 INVALID_ARGUMENT；
3. 指定已有应用时：必须存在且非 `cloud-*` 容器应用；
4. 事务内完成：
   - （可选）创建应用，`observability_service_names` 初始含 `identity_name`；
   - 创建源资源（`resource_type` 不得是 database/cache/middleware/storage/network，否则 400）；
   - 已有应用时把 `identity_name` 合并进其 `observability_service_names`（去重，整体替换写回，遵守 20 条上限）；
5. 事务提交后，遍历 `evidence_refs` 中的去重目标 `(target_resource_id, evidence_id)`，复用 Slice 3 `upsertPostgresCandidate` 逻辑生成 `proposed` 依赖候选：
   - 已存在同方向手工边时跳过；
   - 目标资源已删除/变 stale 时跳过；
   - 单目标失败不阻断其他目标，结果在响应中汇总；
6. 响应：identity（含 registered_*）+ 创建/复用的 application/resource + `candidates_created/candidates_skipped` 计数；
7. 并发登记：唯一约束兜底，后到者幂等返回已登记结果；
8. 审计：`resource_type=service_identity_candidate action=register`，payload 只含业务 ID 与名称，不含证据内容。

## 7. 忽略语义

`POST /api/assets/service-identity-candidates/:identity_id/reject`？——否，动词为 `ignore`：

```http
POST /api/assets/service-identity-candidates/:identity_id/ignore
{"reason": "通用驱动名，非业务服务"}   // reason 可选，≤256
```

- 仅 `proposed` 可忽略；重复忽略幂等；
- ignored 后仍可 register（反悔路径）；
- 审计 `action=ignore`。

## 8. API 契约（已写入 ops/cloud-observability-contract.md §5.5.8）

```text
GET  /api/assets/service-identity-candidates
     ?status=proposed&keyword=&page=1&page_size=20
     权限 app:assets:read；按 last_seen_at 倒序
POST /api/assets/service-identity-candidates/:identity_id/register   app:assets:write
POST /api/assets/service-identity-candidates/:identity_id/ignore     app:assets:write
```

列表项暴露：identity_id、identity_name、status、evidence_refs（含 target_resource_name）、observation_count、first/last_seen_at、registered_application/resource 的 ID+名称、ignore_reason。不暴露自增 id。

审计 action 取值：`propose`（收录）/ `register` / `ignore`。

## 9. 前端实现设计

拓扑页列表模式新增第四个 Tab：**服务身份**（与"依赖候选"并列）：

- 表格列：身份名称、访问的数据库（target_resource_name 去重展示）、观测次数、最近观测、状态、操作；
- 操作：登记（弹窗：选择已有应用或输入新应用名，资源名默认 identity_name 可改）/ 忽略（可填原因）；
- 点击证据可开 EvidenceDrawer 复查；
- 登记成功后提示"已生成 N 条依赖候选"，并引导切到依赖候选 Tab 确认；
- 默认只查 `status=proposed`。

同时该列表天然回答了"平台看到了什么但解析不了"，消除 Slice 3 的静默 skip 盲区。

## 10. 安全与边界

- 收录/登记/忽略全部不访问云 API、不直连数据库；
- 身份来源仅限已落库的 `postgres_activity` 证据（继承了采集时的授权链）；
- 登记是普通 CMDB 写操作，权限 `app:assets:write`，无特权通道；
- 通用垃圾名（`psql`、`PostgreSQL JDBC Driver` 等）不做硬编码过滤，由用户忽略——避免误杀真实服务名；
- 审计不含 SQL、数据库用户名、客户端 IP。

## 11. 测试计划与实现覆盖

- 收录：解析失败收录、目标缺失不收录、cloud-* 命中仍收录、重复 evidence 不重计、多目标合并 evidence_refs；
- 登记：新建应用路径、已有应用路径（别名合并去重）、registered 幂等、并发登记、无效 resource_type 400、两字段同给/都不给 400、cloud-* 目标应用 400；
- 登记后立即生成依赖候选：多目标去重、已有手工边跳过、stale 目标跳过、部分失败汇总；
- 忽略：幂等、忽略后可登记、忽略后观测不重开；
- 仓储：JSONB round-trip、唯一约束；
- HTTP：成功/401/403/404/参数错误；
- 前端：列表加载、登记弹窗两种模式、忽略、登记后跳转提示。

## 12. 实现落地与验证

实现已合入 `dev`（`1d368a7`），核心落点：

- 收录：`internal/asset/application/service_identity_observation.go` 接入 `RecordPostgresEvidence`；仅目标 RDS 解析成功时收录，重复 `evidence_id` 不重计；
- 领域与仓储：`internal/asset/domain/service_identity_candidate.go`、`internal/asset/infrastructure/persistence/service_identity_candidate_repository.go`；仓储用 `updated_at` 乐观更新避免观测读-改-写覆盖登记/忽略元数据；
- 登记事务：`internal/asset/infrastructure/persistence/service_identity_registration_executor.go` 在单事务中锁定候选、创建/更新应用别名、创建资源并标记 registered；并发后到者读取已登记产物并幂等返回；
- 事务后回放：`internal/asset/application/dependency_candidate_registration.go` 按 `(target_resource_id, evidence_id)` 去重复用 Slice 3 upsert；目标缺失/stale、已有手工边或单目标失败计入 skipped，不回滚登记；
- HTTP 装配：`internal/asset/interfaces/http/service_identity_candidate_handler.go` 与 `cmd/api/main.go`；
- 前端：拓扑页列表模式第四个 Tab“服务身份”，含登记/忽略弹窗和 EvidenceDrawer。

已执行验证：

```text
python scripts/check_architecture.py
go test ./cmd/... ./internal/... ./pkg/...
cd web && npm test && npm run build
git diff --check
```

结果：架构检查、Go 测试、前端 240 个 Vitest、生产构建与 diff 检查全部通过。真实 PostgreSQL 仓储/事务集成测试遵循仓库现有模式编写；当本地 `127.0.0.1:5432` 不可用时会自动 skip，在有测试数据库的环境执行。

## 13. 验收路径

1. migration 0071 后，用现有证据（或重新采集一次）触发收录；
2. 拓扑页"服务身份"Tab 看到 `jgcloud-usage`；
3. 一键登记为新应用 `usage-service`；
4. 依赖候选 Tab 立即出现 `jgcloud-usage -> aurora_prd_postgresql_0001`（无需重新采集）；
5. 确认依赖候选 → 重新分析告警 → 应用不再是"未关联"。


## 可信度分层与独立证据验证（migration 0073）

### 问题背景

第一版登记只凭客户端自报的 `application_name` 就能把名称写入 `observability_service_names`，进而被日志证据采集与 AI 引用，形成"自证"：登记的名字反过来被当作真实服务名去查询。本方案在不阻断登记的前提下引入可信度分层。

### 别名分层

- `observability_service_names`：已验证层。只有命中独立证据的身份登记后才能写入；日志证据采集与外部观测查询（SigNoz/LTS）只使用该层。
- `unverified_service_names`：未验证层。无独立证据时降级登记写入该层；不参与外部观测查询，但依赖候选解析等内部 CMDB 事实解析可使用（避免重复产生未解析候选）。
- 提升：`POST .../verify` 或观测清单扫描命中时，别名从事务内从未验证层移入已验证层，同时资源 `verified=true`、记录 `verification_source` 与 `verified_at`。

### 独立证据来源

| 来源 | 实现 | 说明 |
| --- | --- | --- |
| `signoz_service_name` | SigNoz 精确查询 24h 窗口 | 命中即视为强证据；测试数据可用 `fake=true` 标签排除 |
| `cmdb_cloud_resource` | CMDB 云资源名匹配 | 云同步资源 `name` 精确匹配身份名，作为平行证据源 |
| `signoz_service_inventory` | 服务清单扫描 | `POST .../discover-inventory` 聚合启用账号的 `service.name`，未知名生成候选、已登记未验证自动提升 |

验证结果快照写入候选 `last_verification`（`matched/source/service_name/all_sources/entry_count/warning/verified_at`），前端登记弹窗与候选列表据此展示验证状态，登记响应携带 `verified/verification_source/trust_warning`。

### 客户端网段证据

PG 会话的客户端地址在上游已脱敏（IPv4 掩到 /24、IPv6 掩到 /64、非 IP 哈希），观测链路将其带入候选 `evidence_refs[].client_subnets` 与候选汇总 `client_subnets`，用于人工判断身份归属（例如按办公网段/集群网段定位真实服务）。网段不是独立证据，不参与自动验证。

### AI 引用标注

资产快照携带 `source`/`verified` 元数据进入 AI 上下文，Prompt 要求模型在引用资产时说明其来源与验证状态（云同步/手工登记/身份登记、已验证/未验证），避免把未验证身份当作既定事实输出。
