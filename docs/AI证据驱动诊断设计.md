# AI 证据驱动诊断设计

> 状态：P0-1（0060）、P1-1（0061）、P0-2（证据详情接口 + 前端证据抽屉）与 P0-3 切片 1/2（0066 证据-主体关联表；通用 Fact Builder；服务端回答引用校验——ev-uuid 引用必须属本次运行且 ok，首次违规统一重试一次、失败再清洗降级并写 answer_validation 审计）已实施；P0-3 已完整实施（切片 1-4 + 回放反查/审计锚点/建议来源标注）；建议来源标注覆盖平台规则/显式证据/显式知识条目/general_practice；推断的独立结构化（inferences 数组）已落地平台确定性首版，模型顶层 inference 已接入统一校验重试并合并展示，人工 confirmed 流程属后续演进；P1-2 告警触发采集首版已实施（postgres_activity 作业化异步采集）；RDS 慢日志/错误日志证据（ai.postgres_db_log.v1）已实施并接入覆盖度/事实/模型输入；2026-12-11 证据完备性 P0-1（阻塞 PID 解析）与 P0-2（`ai.postgres_activity.v2` 生命周期、Top SQL/等待事件独立快照、可配置拉取上限、实例时区规范化）已实施
> 日期：2026-11-20  
> P0-1 实施日期：2026-11-20  
> 首个验证场景：华为云 CES `SYS.RDS / oldest_transaction_duration` 长事务告警  
> 目标读者：Alert、Observability、Asset、AI、Integration、Execution 与前端协作者

## 0. 实施现状复核与已知偏离（2026-12）

本节按源码核对登记设计与实现的偏离，处理方案见 [adr-ai-diagnosis-engine-v2.md](adr-ai-diagnosis-engine-v2.md)（提议中）与 [adr-cmdb-trust-provenance.md](adr-cmdb-trust-provenance.md)（提议中）；在此之前，后文“已实施”的描述以本节限定为准，新增诊断场景不应继续以分支方式嵌入通用链路。

**符合设计、可复用的部分**：P0 证据底座（`obs_evidence_ref` 快照与哈希、`obs_evidence_link` 关联、证据详情与抽屉、服务端引用校验与重试、覆盖度、回放元数据、输出留存）是场景无关的，按 §5 落地。

**已知偏离**：

1. **§2.1 四分类在对话路径上未落实。** Chat 自 `chat.system.v4` 起由模型输出自由 Markdown 正文，正文中的数值、时间、会话等事实由模型转述，推断与假设不再由模型分类输出；服务端只校验正文中的证据引用（§5.4），不能逐句区分事实/推断/假设。平台确定性事实与推断仍保留在 `diagnosis` 附件中。analyze-alert（`analysis.system.v5`）仍为结构化输出。**2026-12 已决策保留自由文本**（`docs/adr-ai-diagnosis-engine-v2.md` 决策 4）：四分类以平台 `diagnosis` 附件为权威载体，正文由引用校验、可信度措辞校验与数值一致性校验约束，残余风险由回放评测度量。
2. **P1 场景化机制已部分补齐（2026-12-22 复核）。** 诊断场景已通过 engine scenario 注册/选择，`pglongtx`、`hostsat`、`rdsconn`、`elb`、`evs`、`dms`、`dcs`、`rdsinst`、`ecsproc`、`obs` 的 EvidencePlan、确定性事实、根因分类、建议模板、伴随指标规格与 `PromptAppendix` 均由场景包提供，analyze-alert 与 Chat 同源消费。剩余偏离：通用采集运行时仍保留 `Postgres` / `ResourceEvidence` 等专用字段，应用日志采集仍内嵌在 PostgreSQL 采集编排中，证据采集器尚未完全插件化。
3. **§3 约束 11（领域成因不固化在系统提示词）部分落实。** 场景专属成因与安全措辞已迁移到场景包 `PromptAppendix`，由 `chat.system.v4` / `analysis.system.v5` 按告警场景注入；但基础系统提示词仍保留 PostgreSQL 证据族说明和少量长事务优先措辞，因此系统提示词还不是完全领域中立。
4. **归属身份可信度（部分修复）。** 场景事实与建议已把 `application_name` 明确标注为客户端自报，工作负载解析与 trace 事实区分 k8s 基础设施属性锚定和仅 `service.name` 自报匹配；模板不再把自报值直接表述为已验证应用。剩余偏离：CMDB 依赖缺失时，应用日志/trace 候选服务名仍可能来自会话 `application_name`，这些候选只能作为线索，不能升级为已验证身份。
5. **证据复用（2026-12 已落地首版）。** 对话已按 casual/reuse/refresh 意图路由复用会话内已落库证据；PostgreSQL 现场族按 5 分钟 TTL 复用，独立 Top SQL/等待事件/锁/日志快照读回后重新挂到 activity 运行时视图，复用不重复落库或生成新 evidence_id。剩余边界：resource-only 会话的完整资源上下文不能由历史证据无损重建，复用条数受读取窗口限制。
6. **长事务证据“取到又丢”（2026-12-11 复核；P0-1/P0-2 部分已修复）。** 原实现会话拉取上限 300 条；32KB 预算下 Top SQL、等待事件被整块淘汰，会话按事务时长截尾，只剩末轮同几个 pid 的重复样本；场景包把 `blocked_process_id="[]"` 误判为锁等待，造成 `postgres_lock` 误报缺失。当前已落地阻塞 PID 统一解析、`ai.postgres_activity.v2` 生命周期、轮次均衡裁剪、Top SQL/等待事件独立快照和可配置拉取上限（默认 2000）；数据库日志仍只取 50 条且未按 pid 关联，时间字段派生事实也尚未接入。§5.2“同一份裁剪结果用于持久化和模型输入”仍成立。
7. **跨场景证据覆盖（2026-12 补齐后的现状）。** `pglongtx`/`rdsconn` 的 EvidencePlan 已包含连接来源工作负载解析、应用日志、trace、K8s 工作负载事件与近期变更，Chat 首轮和 analyze-alert 均按场景声明采集 PostgreSQL 证据族；`hostsat` 已扩展为 ECS 主机饱和切片，覆盖跨 namespace 伴随指标、14 天指标周期画像、config-gated 进程级指标和近期变更，并接入确定性事实、保守分类与平台建议；`elb`/`evs`/`dms`/`dcs`/`rdsinst`/`ecsproc`/`obs` 已落地各自告警切片（事件型零样本保守事实、资源指标高水位分类、伴随采集、分类/建议/缺失证据链）；EVS 历史告警通过 `labels.volume_id` 精确匹配 active CMDB 资产。2026-12 补齐：analyze-alert 与 Chat 首轮按 EvidencePlan 自动预采 `application_log`/`trace`/`topology`（应用锚点/CMDB 服务别名、非 RDS `ServiceScope` 调用链、Pod 级 `k8s.pod.name` 回退）；`rds_parameters`（全白名单参数）与 `application_metrics`（有工作负载解析时的核心指标）已纳入 analyze-alert 一次性自动预采；历史告警 `application_id`/`resource_id` 由 `AlertAssetBackfillService` + migration 0122 `asset_backfill_at` 持久化回填。剩余边界：SigNoz/OTel `k8sattributes` 属外部采集配置前置（代码已支持工作负载/Pod 属性过滤与 Pod 回退，203 未配置时只能按 service.name 候选检索并如实缺失）；`application_metrics`/日志/trace 依赖后端实际配置，无候选/无权限/后端无数据时保持缺失不伪造；Pod 级回退仅限已解析工作负载提供 Pod 名且后端具备 `k8s.pod.name` 属性的场景。

偏离 6、7 的处理方案见 [ai-diagnosis-evidence-completeness.md](ai-diagnosis-evidence-completeness.md)（会话生命周期、身份链、三个闭环与实施切片）及 [adr-cmdb-trust-provenance.md](adr-cmdb-trust-provenance.md) 决策 7。

## 1. 背景

平台的长期目标不是让 AI 根据告警文本自由推测，而是形成可回放、可核验、可审计的运维诊断链路：

```text
告警/用户问题
  -> 明确分析对象与时间窗口
  -> 采集真实证据
  -> 持久化证据快照
  -> 判断证据覆盖度
  -> 平台生成事实
  -> AI 生成有引用的推断与建议
  -> 服务端校验引用
  -> 页面展示证据链与缺失项
  -> 人工确认结论/处置
  -> 反馈沉淀为案例
```

首个场景来自生产 PostgreSQL 实例的“最长事务存活时长”告警。CES 指标可以证明当时存在长事务，但不能单独证明是哪个会话、哪条 SQL、哪个应用或哪种原因造成。

### 1.1 已具备的基础

- 华为云 CES 告警拉取、标准化、资源匹配和原始字段追溯已落地。
- 告警详情可将 `alert_id`、应用、资源和时间窗口带入 AI 助手，见 [alertAIContext.ts](../web/src/views/alerts/composables/alertAIContext.ts)。
- AI 助手已有告警读取、CES 指标证据、规则查询、批量规则体检（`alert.rules.health`）、账号/资源发现、受限 Agent Loop、权限校验和审计，见 [AI 契约](../ops/ai-contract.md)。
- Observability 已生成 `evidence_id`，并持久化证据引用，见 [evidence_repository.go](../internal/observability/infrastructure/persistence/evidence_repository.go)。
- Asset 已有云资源同步、应用归属和部分 CMDB 拓扑。
- Execution 已具备人工确认边界，AI 不需要也不应获得直接执行能力。

### 1.2 当前差距

1. Observability 第一阶段只保存证据摘要，不保存原始查询结果，见 [repository.go](../internal/observability/domain/repository.go)。仅凭证据 ID 不一定能复查模型当时看到的数据点和记录。
2. 当前回答以 `evidence[]` 和整篇 `references[]` 为主，尚未把每个事实、推断与具体证据逐项绑定。
3. 当前解析主要校验回答结构，不能阻止模型引用不存在的证据，也不能把无证据内容自动降级为假设。
4. PostgreSQL 现场已支持 RDS 历史会话采样，但尚不包含应用日志中的提交/回滚路径，不能仅凭会话确认应用代码级最终原因。
5. 真实日志、链路和变更工具仍未形成统一证据链；现有 fake Provider 不能作为生产诊断事实来源。
6. 现有 Prompt 已要求“不臆造”，但 Prompt 只是软约束，不能替代确定性的数据和服务端校验，见 [analysis_prompt.go](../internal/ai/application/analysis_prompt.go)。

## 2. 目标与非目标

### 2.1 总目标

所有展示给用户的诊断信息必须明确属于以下四类之一：

| 类型 | 定义 | 证据要求 |
| --- | --- | --- |
| 事实 Fact | 平台从真实数据直接计算或渲染的描述 | 必须引用证据及具体数据位置 |
| 推断 Inference | 基于一个或多个事实形成的分析判断 | 必须引用支持证据，并标明置信度 |
| 假设 Hypothesis | 尚未被当前证据证明的候选原因 | 必须标明未证实及验证所需证据 |
| 建议 Recommendation | 下一步排查或处置建议 | 必须标明依据、知识来源或“通用实践”，不得冒充已验证结论 |

系统必须允许“不知道”和“证据不足”。证据不足时输出缺失项和补采方式，不使用确定语气补全故事。

### 2.2 P0 目标

- 保存实际参与分析的脱敏证据快照，而不只是查询摘要。
- 建立统一证据模型、证据查看入口和告警/会话/消息关联。
- 事实由平台按结构化数据确定性生成，模型不负责生产事实。
- AI 推断逐条引用证据，服务端校验证据 ID、权限、状态和数据位置。
- 明确展示证据覆盖度、缺失证据、采集失败和降级原因。
- 留存模型、Prompt 版本、输入证据、输出和校验结果，支持完整回放。

### 2.3 P1 目标

只针对 PostgreSQL 长事务告警补齐：

- 告警发生时的只读现场快照。
- 长事务会话、等待事件、脱敏 SQL 标识和阻塞关系。
- 基于证据区分“空闲事务”“活跃长 SQL”“锁等待”和“无法判断”。
- 恢复后仍能查看当时现场，不依赖事后实例还保留相同状态。

### 2.4 非目标

P0/P1 不做：

- 一次性接完所有云厂商、日志、链路和 CMDB 类型。
- 让模型执行自由 SQL、自由命令或直接连接生产系统。
- 自动 `pg_cancel_backend`、`pg_terminate_backend`、kill 会话或修改参数。
- 用拓扑、相似案例或知识库内容冒充本次故障事实。
- 以“引用了真实证据”为由宣称自然语言已经通过完全的语义证明。
- 建设独立第二套执行、权限、审计或迁移体系。

## 3. 核心设计约束

1. **AI 不生产事实。** 告警值、时间、指标点、会话状态、锁关系等事实由平台从证据生成。
2. **模型可见即可复查。** 实际送入模型的每份证据都应有持久化快照、内容哈希和版本。
3. **先落证据，再调用模型。** 取数成功但未成功持久化时，不把它作为可核验事实交给最终回答。
4. **引用必须属于本次运行。** 模型不能引用任意历史或他人证据 ID。
5. **无证据不定根因。** 候选原因进入假设区，并给出缺失证据。
6. **采集失败也是证据链的一部分。** 记录状态、原因、时间和 `trace_id`，不能把失败改写成“无异常”。
7. **历史案例只提供排查方向。** 当前结论必须重新取得当前对象和时间窗口的证据。
8. **事实与建议分离。** 通用经验可以说“建议检查”，不能说“本次就是该原因”。
9. **权限沿用现有体系。** 新增证据查看和采集不能绕过 RBAC、数据范围、工具权限与审计。
10. **AI 只读。** 所有真实变更继续进入 Execution 状态机和人工确认。
11. **周期性证据数据化。** 规则体检与指标证据必须提供本地时段画像（`breach_by_hour` / `breach_days` / 本地峰值时刻）；领域成因与处置清单不得固化在系统提示词中，由模型基于证据形成假设并通过只读工具（如 RDS 备份策略/最近备份记录）验证；未取得证据的假设列入 `uncertainties`，阈值调整不能作为唯一建议。

## 4. 总体链路

```text
Alert / Chat
   |
   v
Diagnosis Context
(alert_id, resource, application, event window, trace_id)
   |
   v
Evidence Plan（按告警类型选择采集模板）
   |
   +--> 告警快照 / 规则快照
   +--> CES 指标与原始数据点
   +--> CMDB 资源及关系
   +--> PostgreSQL 现场（P1）
   +--> 日志 / 变更 / 链路（P2）
   |
   v
Evidence Store（脱敏、限额、快照、hash、关联）
   |
   v
Coverage Evaluator
(required / optional / missing / failed / stale)
   |
   +--> Fact Builder（平台确定性生成）
   |
   v
AI Inference（只允许使用已落库证据）
   |
   v
Answer Validator（结构、引用、权限、指针、确认边界）
   |
   v
Answer + Evidence Drawer + Missing Evidence + Audit
```

任何一个采集器不可用都不得阻断已有证据展示；但必须降低覆盖度，并限制最终结论强度。

## 5. P0：证据链底座

### 5.1 统一证据逻辑模型

优先扩展现有 `obs_evidence_ref`，不新建并行的 `ai_evidence` 证据账本。字段为逻辑设计，具体迁移在实施前评审：

| 字段 | 说明 |
| --- | --- |
| `evidence_id` | 对外业务 ID，沿用 `ev-*` |
| `trace_id` | 触发采集的请求/任务链路 |
| `account_id` | 集成账号或平台内部来源标识 |
| `evidence_type` | alert / rule / metrics / resource / postgres_activity / postgres_lock 等 |
| `provider` / `collector` | 真实来源与采集器版本 |
| `query_type` / `query_hash` | 沿用现有查询类型和规范化查询哈希 |
| `query_params` | 脱敏后的完整查询参数，不只保留哈希 |
| `resource_id` / `cloud_resource_id` | 可唯一确定的资源标识；无法唯一解析时保持为空并记录原因 |
| `window_start` / `window_end` | 证据描述的业务时间窗口 |
| `collected_at` | 实际采集时间，不能与分析请求时间混用 |
| `status` / `reason` | ok / skipped / denied / unsupported / error 等 |
| `summary` | 用于列表和检索的脱敏摘要 |
| `payload` | 实际参与分析的脱敏数据快照 |
| `payload_hash` | 规范化 payload 的 SHA-256，防止内容被静默替换 |
| `schema_version` | payload 结构版本 |
| `truncated` / `original_count` | 截断标记与原始数量，防止把样本当全集 |
| `created_at` / `updated_at` | 按项目数据库规范维护 |

证据关联通过独立关系表达，避免在证据表中不断增加可空业务列。**0066 已创建 `obs_evidence_link` 关系表。对话链路写入 alert/ai_session/ai_message 的 supporting（ok 证据）与 missing（非 ok 已落库证据）关联；analyze-alert 写入 alert/analysis_run 关联；告警触发采集写入 alert 的 context 关联；证据携带平台 resource_id 时写入 asset_resource 的 context 关联。全部幂等、best-effort 不阻断主链路（契约 `ops/cloud-observability-contract.md` §5.4.1）。**

```text
evidence_id -> subject_type + subject_id + relation
```

首版主体包括 `alert`、`ai_session`、`ai_message`、`analysis_run`、`asset_resource`。新表沿用项目 BIGSERIAL、业务 ID、时间戳和应用层完整性约束，不引入数据库外键。

### 5.2 快照内容要求

- **指标**：保存本次实际用于分析的序列、数据点、单位、维度、聚合方式、窗口和 period。若降采样，统计口径和降采样前后数量必须可见。
- **告警**：保存本次分析使用的标准化快照及原始载荷引用；告警后续状态变化不能改写历史分析快照。
- **规则**：保存本次使用的阈值、操作符、窗口和规则版本/采集时间。
- **资源/拓扑**：保存已验证的资源标识、应用归属和关系来源；未匹配、多候选和陈旧数据必须明确标记。
- **PostgreSQL**：保存固定 SQL 模板返回的脱敏行、采集时间、实例和数据库名，不保存连接密码。
- **日志/链路（P2）**：保存实际送入模型的入选记录及其上游时间戳、查询条件和截断信息，不默认保存整段原始日志流。

payload 必须限额。超限时先按固定规则裁剪并记录 `truncated=true`，再把同一份裁剪结果同时用于持久化和模型输入，禁止“模型看一套、落盘另一套”。

### 5.3 事实生成与回答结构

事实由平台 Fact Builder 根据证据类型和固定模板生成，例如：

```text
事实：2026-11-20 19:23:03（GMT+8），最长事务存活时长为 659877ms，
超过规则阈值 600000ms。
证据：ev-ces-xxx，pointer=/metrics/0/last
```

模型输出只负责推断、假设、建议、不确定性和它引用的证据。服务端组装最终回答：

```json
{
  "status": "insufficient_context",
  "facts": [
    {
      "statement": "最长事务存活时长超过 600000ms",
      "evidence_ids": ["ev-ces-xxx"],
      "evidence_pointers": ["/metrics/0/last"]
    }
  ],
  "inferences": [],
  "hypotheses": [
    {
      "code": "idle_in_transaction",
      "statement": "可能存在空闲事务，尚未证实",
      "missing_evidence": ["postgres_activity"]
    }
  ],
  "recommendations": [
    {
      "statement": "采集告警发生时的长事务会话和阻塞关系",
      "source_type": "runbook",
      "source_id": "postgres-long-transaction-v1"
    }
  ],
  "root_cause": {
    "status": "undetermined",
    "evidence_ids": []
  },
  "missing_evidence": ["postgres_activity", "postgres_lock"]
}
```

`root_cause.status` 至少区分 `undetermined / suspected / confirmed`。AI 不能自行把原因置为 `confirmed`；只有满足平台明确诊断规则或经人工确认后才能确认。平台规则确认必须保留直接证据，人工确认还必须保留确认人；空闲长事务规则的 confirmed 只确认分类，不代表应用代码级最终根因。

### 5.4 服务端回答校验

模型返回后必须依次执行：

1. JSON 和字段结构校验。
2. 忽略模型自行生成的事实话术，事实只接受 Fact Builder 输出。
3. 证据 ID 必须属于本次运行，当前用户必须仍有权查看。
4. `status=ok` 的证据才能支撑事实或推断；denied/error/skipped 只能进入缺失和降级说明。
5. `evidence_pointer` 必须指向 payload 中真实存在的字段或记录。
6. 推断必须有支持证据；没有证据的候选原因只能进入假设。
7. 建议必须标明证据、Runbook/知识条目或 `general_practice`，不能使用“已验证可修复”等无依据措辞。
8. 涉及变更时必须保持 `require_confirm=true`，动作只能进入 Execution。
9. 未知证据 ID、非法指针或越权引用不得原样展示；按统一策略重试一次或降级，并记录校验失败原因。

需要承认边界：**引用校验能证明证据存在且被引用，不能数学证明每句自然语言完全等同于证据语义。**因此必须使用“平台生成事实 + 结构化诊断码 + 指针 + 保守措辞 + 人工确认”共同降低风险，不能只增加一个引用正则就宣称彻底解决幻觉。

### 5.5 证据覆盖度

按诊断场景定义 Evidence Profile，而不是所有问题都采集全部数据。

`postgres.long_transaction.v1` 建议：

| 证据 | 级别 | 作用 |
| --- | --- | --- |
| 告警与规则快照 | 必需 | 证明对象、阈值和事件时间 |
| CES 原始指标点 | 必需 | 证明指标变化和恢复情况 |
| 唯一资源解析 | 必需 | 防止分析错实例 |
| PostgreSQL 长事务现场 | 根因分类必需 | 区分 idle / active / wait |
| PostgreSQL 锁与阻塞关系 | 锁结论必需 | 证明 blocked / blocking 关系；窗口无 Lock 等待时为 `not_applicable`，出现锁等待但缺边才是缺失 |
| CPU、内存、连接、IO | 可选 | 判断是否伴随资源瓶颈 |
| 应用日志、发布和配置变更 | 可选 | 关联应用侧触发原因 |

缺少“根因分类必需”证据时仍可以展示告警事实和排查建议，但 `root_cause` 必须为 `undetermined`，页面明确显示缺失项及补采入口。

**2026-12 场景化实现口径**：Evidence Profile 已落地为场景包 `EvidencePlan`，采集编排不再只围绕长事务硬编码。`pglongtx` 处理 `SYS.RDS + oldest_transaction_duration`；`rdsconn` 处理 `SYS.RDS + rds083_conn_usage`（含采集层别名），以 `metrics`/`postgres_activity` 为必需证据，并声明 PostgreSQL 锁、等待事件、Top SQL、数据库日志、应用日志、trace、工作负载解析、K8s 事件、近期变更、伴随资源指标、RDS 参数、应用连接池指标和周期画像等可选证据；`hostsat` 处理 ECS 主机 CPU/内存/磁盘使用率告警，声明伴随指标、14 天周期画像、config-gated 进程指标与近期变更；`elb`/`evs`/`dms`/`dcs`/`rdsinst`/`ecsproc`/`obs` 各自声明主指标、伴随、周期画像、日志/trace/拓扑/变更等可选证据。未声明或未取到的证据必须进入 `missing_evidence`，不得伪造；analyze-alert 与 Chat 首轮已按计划自动预采 `application_log`/`trace`/`topology`（无候选/无权限/失败保持缺失），`rds_parameters` 与 `application_metrics` 已纳入 analyze-alert 一次性自动预采（无工作负载解析时应用指标保持缺失）。

**指标取数粒度口径**：初始证据查询优先沿用告警规则评估粒度，并按 1440 点上限向上选择可查询粒度。CES 告警 `period=1` 是“指标原始周期”枚举而非 1 秒；平台不伪装精确还原各服务/虚拟化形态原始间隔，`AGT.ECS` 与其他云服务按 60s 主流粒度偏好、`SYS.ECS` 按 300s 主流粒度偏好，长窗口继续上调。越限时长只按最终聚合 period 口径推算。

**伴随资源证据已按场景拆分落地**：analyze-alert 与 Chat 首轮在授权和账号级数据范围通过后，按场景 `EvidencePlan` 与场景包导出的规格按需采集。`pglongtx` 采集 `rds001_cpu_util`、`rds002_mem_util`、`rds083_conn_usage`、`disk_io_usage`；`rdsconn` 采集 `rds001_cpu_util`、`rds002_mem_util`、`disk_io_usage`、`rds042_database_connections`、`active_connections`（告警主指标 `rds083_conn_usage` 不重复采集）；`hostsat` 按 ECS 切片规格跨 namespace 采集：实例 CPU、磁盘读写速率、网络入/出带宽、网络连接数走 `SYS.ECS` 且偏好 300s 粒度，内存使用率与 IO wait 走 `AGT.ECS` 且偏好 60s 粒度；告警主指标按采集层归一化后的指标身份剔除（避免 AGT 别名重复采集，同时保留 SYS 原生指标的跨层互证），所有实例级查询只保留 `instance_id` 维度；`instance_id` 不可定位时不发起 provider 查询；`elb` 采集 7 项 SYS.ELB 伴随指标（`m9_abnormal_servers`/`ma_normal_servers`/`l4_in_bps_usage`/`l4_out_bps_usage`/`l4_con_usage`/`l7_qps_usage`/`l7_con_usage`），只保留 `lbaas_instance_id` 维度、偏好 300s，告警主指标按名称剔除不重复采集；编排层保留逐指标 `skipped` 观测，coverage/缺口以 `missing` 与具体原因如实表达未采集。`hostsat` 的 14 天逐小时周期画像与 config-gated、按 hash 字典序稳定排序后的 top-5 进程 CPU/内存序列也分别按 `metric_periodicity`/`process_metrics` purpose 独立落快照，并合并进同一资源证据聚合视图；每个指标独立落 `ai.metric_evidence.v1` 快照并进入证据引用、关联、审计和输出留存；模型输入中的 `resource_saturation` 只是按同一字节预算裁剪的聚合视图，不是额外快照。零数据点序列不生成资源瓶颈事实，也不进入聚合视图。`pglongtx` coverage 将四维度全可用/部分可用/查询成功但全部无数据或维度缺失跳过/采集失败/未采集分别标为 `ok/partial/missing/failed/optional_missing`；`rdsconn` 当前通过 `missing_evidence` 暴露伴随指标缺口，尚无独立 coverage v2 剖面。可选缺口只透明展示，不阻断根因分类。首版不做告警触发后台批量预采，因为 CES 历史指标在恢复后仍可查询。

### 5.6 证据查看与交互

AI 回答页按“结论优先、依据折叠”组织：

1. 首屏：结论摘要、关键证据缺口提示、最多前 3 条推荐操作，以及必要的确认/执行入口。
2. 折叠区「查看分析依据」：诊断结论、已确认事实、分析推断与置信度、待验证假设、缺失/失败证据、完整分析依据、影响范围、工具/引用和生成追踪。
3. 复制全文仍输出完整诊断 Markdown，不因默认折叠丢失证据、风险、回滚或待确认事项。
4. low/info 且无需确认时不显示风险标签；medium/high、`require_confirm`、降级、中断或上下文不足状态仍直接显示。

每个事实和推断在折叠区显示可点击证据标识。证据抽屉至少展示来源、资源、采集时间、业务窗口、脱敏查询条件、payload、截断状态和哈希。无权限时不返回证据内容，也不能通过错误信息泄露敏感记录。

“补充采集”只允许调用服务端登记的只读采集器，不能将用户输入或模型文本直接转成 SQL/命令。

### 5.7 回放、审计与留存

每次分析至少留存：

- 分析对象、问题、事件窗口和 `trace_id`。
- 输入证据 ID、payload hash 和证据覆盖结果。
- Provider、实际模型、Prompt 版本和采集器版本。
- 模型原始结构化输出（脱敏）、服务端最终回答和引用校验结果。
- 降级、重试、取消、工具拒绝和人工反馈。

不要求在审计表复制完整 Prompt。可通过“版本化 Prompt 模板 + 已保存问题/上下文 + 证据快照”重建输入，审计继续避免记录凭据和敏感原文。

证据需要配置保留期、单条大小和总存储预算。到期清理必须保留审计所需的最小元数据。**P1-3 已落地首版**：证据 payload 默认保留 180 天（`ai.evidence_retention_days`），payload 总容量预算默认 5 GiB（`ai.evidence_storage_budget_bytes`）；留存 worker 按 `created_at` 判定到期，超预算按最旧优先清理。清理只清空 `obs_evidence_ref.payload` 并写入 `payload_purged_at/payload_purge_reason`，保留 evidence_id、payload_hash、脱敏查询、窗口、采集时间、状态、截断计数与关联关系，因此不会因 `payload IS NULL` 混淆“从未有 payload”和“已被治理清理”。模型原始结构化输出与服务端最终回答独立保存在 `ai_analysis_output`（migration 0068），默认保留 180 天，容量预算默认 1 GiB；到期/超预算清空 raw/final 内容但保留元数据、hash、校验摘要、证据锚点和覆盖度。

## 6. P1：PostgreSQL 长事务现场

### 6.1 接入前置条件

**P1-1 已优先采用华为云现成历史会话 API，而非数据库直连**：`ListHistorySessions`、`ListHistoryWaitEvents`、`ListHistoryTopSqls` 已能提供历史会话状态、事务时间、等待事件、阻塞进程和 Query ID，所需 IAM 动作分别为 `rds:instance:getHistorySession/getWaitEvent/getTopSql`；可选 `ListInstances`/`rds:instance:list` 用于读取实例 `time_zone` 并规范化无时区采样时间，缺失时按 UTC 降级并记录 limitation。该路径复用现有 Integration AK/SK，窗口最长 7 天，避免额外数据库账号和网络依赖。官方契约：[历史会话](https://support.huaweicloud.com/api-rds/rds_12_0014.html)、[等待事件](https://support.huaweicloud.com/api-rds/rds_12_0015.html)、[Top SQL](https://support.huaweicloud.com/api-rds/rds_12_0016.html)。

如果现场已消失、实例不支持历史会话或需要更完整的锁对象，才回退到数据库直连。直连需要额外准备：

华为云 AK/SK 只能访问云 API，不能代替数据库登录。需要额外准备：

- 平台或专用只读采集器到 RDS 私网地址和端口的网络连通。
- 目标实例、数据库名、SSL 要求和资源绑定的凭据引用。
- 独立只读数据库账号；按需授予查看其他会话统计信息的最小权限。
- 连接、语句和锁等待超时，固定结果行数和采集总预算。
- 实例/数据库允许采集清单，禁止模型任意指定连接地址。

凭据只通过现有 Integration 凭据引用获取，不进入 Prompt、证据 payload、日志或审计明文。

### 6.2 固定采集模板

只允许服务端版本化模板：

- 长事务：`pid`、数据库、用户名的必要脱敏摘要、`application_name`、`client_addr`、`state`、`backend_type`、`xact_start`、`query_start`、`wait_event_type`、`wait_event`、事务/语句存活时长。
- 锁与阻塞：blocked PID、blocking PID、锁模式和必要对象信息。
- 实例辅助信息：当前采集时间、数据库名、快照是否完整、权限是否足够。

SQL 文本可能包含业务参数。优先使用 `pg_stat_statements.queryid` 或数据库提供的规范化语句标识；无法可靠脱敏时不得把原文送入 Prompt，只保留受控摘要或哈希，并明确这会限制 SQL 级判断。

### 6.3 采集时机与幂等

- **告警触发采集**：告警达到规则条件并进入平台后异步执行，保留告警发生时的现场。
- **AI 查询补采**：用户发起分析时再采一次，作为“当前状态”，不能冒充“告警时状态”。
- **恢复补记**：恢复后只记录指标和状态，不伪造已消失的数据库现场。

采集幂等键至少包含告警业务 ID、告警生命周期序号/发生批次、采集器模板版本和采集时机。重复通知不能无上限重复连接数据库。

采集超时、权限不足、网络失败和实例已恢复都要落状态记录；告警接入主链路不能被慢采集阻塞。

### 6.4 可以下的结论边界

| 现场证据 | 平台可以陈述的事实 | 仍不能直接断言 |
| --- | --- | --- |
| `state=idle in transaction` 且事务年龄超阈值 | 当时存在空闲长事务及对应应用/客户端摘要 | 应用为什么未提交、具体代码缺陷 |
| `state=active`、非锁等待且语句年龄超阈值 | 当时存在活跃长 SQL | SQL 为什么慢、执行计划是否回归 |
| `wait_event_type=Lock` 且有阻塞链 | 会话正在等待锁，以及直接阻塞者 | 阻塞者的根因、是否应终止会话 |
| 只有 CES 指标 | 当时存在最长事务年龄超阈值 | idle、慢 SQL、锁等待中的任何一种 |
| 告警后现场已消失 | 当前未采到相同会话 | 当时不存在长事务或已经“自愈”的根因 |

## 7. 后续演进

### P2：根因关联

- 发布、配置和数据库变更统一为带时间、对象和来源的证据。
- 接入真实华为 AOM/LTS、应用日志和调用链。
- 通过已验证 CMDB 关系扩展分析范围，不按名称、IP 或同 VPC 猜关系。
- 对“时间相近”只描述相关性；没有因果证据不得写成“由发布导致”。

### P3：持续性能分析

- 定期保存 PostgreSQL 会话摘要和 `pg_stat_statements` 趋势。
- 建立指标基线、同比/环比、容量和慢 SQL 变化分析。
- 将人工确认的根因、有效处置和证据链沉淀为案例。
- 案例检索只决定优先排查顺序，不替代当前证据采集。

## 8. 验收标准

### 8.1 P0 验收

1. 每次指标分析可通过证据 ID 查看实际参与分析的脱敏数据点、窗口、维度和查询条件。
2. payload 与发送给模型的同版本内容 hash 一致；截断状态可见。
3. 每个事实均能跳转到具体证据和有效 pointer。
4. 模型引用不存在的证据 ID 时，服务端拒绝该输出或降级，并留下校验审计。
5. 模型把无证据候选原因写成推断时，服务端不接受为事实或已确认根因。
6. 同一证据快照重复分析时，平台生成的事实保持一致，不依赖模型随机表达。
7. 无 PostgreSQL 现场时，长事务告警只能输出“原因未定 + 缺失证据”，不能输出确定根因。
8. 无权限用户不能通过证据 ID、会话分享或前端直连读取证据。
9. Provider 不可用时只展示平台事实和保守降级，不生成新推断。
10. 证据内容、日志、审计和测试 fixture 均不包含密码、Token、AK/SK 或未脱敏敏感 SQL 参数。

### 8.2 P1 验收

1. 构造 idle、active、锁等待和已恢复四类场景，输出与现场证据一致。
2. 告警触发快照在告警恢复后仍可查看，并明确其采集时间。
3. 查询补采不会被展示成告警时快照。
4. 数据库慢响应不会阻塞告警接入；超时、拒绝和权限不足均有明确状态。
5. 重复告警和重复采集满足幂等与频率限制。
6. 系统不存在 AI 直接终止会话、执行自由 SQL 或绕过 Execution 的入口。

### 8.3 最小验证范围

实施时按改动范围执行：

- `go test ./internal/ai/... ./internal/observability/...`
- 涉及 Integration/Asset 时增加对应模块测试。
- 涉及迁移 runner 或 splitter 时执行 `go test ./pkg/database/...`。
- `cd web && npm run build`。
- 扩展 `scripts/e2e-ai-assistant.ps1` 或新增聚焦 E2E，覆盖证据快照、引用拒绝、权限和降级。
- 更新 `docs/acceptance-checklist.md`，保留现有主链路回归。

## 9. 实施切片与契约同步

每个切片独立可验证，不在一个提交里同时完成所有数据源：

1. **P0-1：证据快照模型与持久化（已完成，migration 0060）**：覆盖现有 CES 指标证据；模型输入前统一降采样/裁剪并保存 payload/hash，写失败 fail-closed；E2E 为 `scripts/e2e-ai-evidence.ps1`。本切片不包含关系表、证据查询 API、前端抽屉或保留期清理。
2. **P0-2：证据查询接口与证据抽屉（已实施）**：`GET /api/observability/evidence/{evidence_id}` 返回定稿 payload/哈希/截断状态/脱敏查询条件，服务层按证据所属账号做对象级数据范围校验（契约 `ops/cloud-observability-contract.md` §5.4.2）；前端 AI 回答卡片中 `ev-<uuid>` 可点击打开证据抽屉（`web/src/components/EvidenceDrawer.vue`）。§10 待确认项中"证据详情接口权限码"已定为复用 `app:observability:read` + 账号级数据范围校验，不新增权限码。
3. **P0-3：Fact Builder、回答结构、引用校验和回放元数据（长事务专用子集已落地）**：已实现平台确定性事实、`undetermined/suspected/confirmed` 分类、假设和缺失项；空闲长事务 confirmed 仅确认分类，应用原因仍未定；通用 Fact Builder 与证据详情已落地；回放反查接口/审计锚点/建议来源标注已落地（切片 5）；inferences 独立结构化首版已落地（postgres 平台确定性推断 + evidence anchor/pointer 结构校验）；人工确认通道已于 2026-12 落地（批次 W10c，migration 0091 `ai_root_cause_confirmation`：alert 维度快照、active/revoked 生命周期、确认人/时间）——按契约 §10.25.0 语义它与证据自动分类（undetermined/suspected/confirmed 状态机）是独立维度、互不回写；若未来需要“人工确认参与分类状态机”的语义则属后续演进，需单独评审。
4. **P1-1：PostgreSQL 只读适配器与手动补采（已完成，migration 0061；2026-12-11 升级为 v2）**：复用 RDS 历史会话三接口，支持可配置分页上限、超时、部分失败、用户/客户端/SQL 脱敏和证据落库；activity 以 `ai.postgres_activity.v2` 按 pid 聚合生命周期并保留首末采样，Top SQL（聚合后）与等待事件独立落库，会话及匹配 Top SQL 可输出操作类型和最长 300 字的脱敏摘要，原始 SQL 仍不落库；真实账号验收脚本为 `scripts/e2e-postgres-history.ps1`。
5. **P1-2：告警触发快照、锁与阻塞采集模板、覆盖度 profile（部分完成）**：长事务诊断输出已完成；告警触发后的平台主动采集已落地首版（0067 作业表 + 后台 worker + 幂等/频率限制 + stale 自愈，证据以 relation=context 关联告警）；2026-12-11 起采集器版本为 `postgres_activity.v2`，同一作业会冻结并采集告警指标快照用于推导会话轮次，Top SQL/等待事件/锁独立快照同样以 context 关联；§6.2 锁与阻塞模板已落地首版——从 RDS 历史会话 `blocked_process_id` 派生独立 `postgres_lock` 快照，锁结论只在存在已落库 blocked/blocking edge 时达到 suspected，锁模式/对象缺失作为 limitation 显式留存；覆盖度 profile 评估器（`postgres.long_transaction.v1`）与恢复后指标补记已落地首版——恢复补记只采集 CES 指标/状态并以 `timing=recovery` 关联告警，不伪造已消失的数据库现场；CPU/内存/连接/IO 伴随资源证据已在交互式诊断中按需自动采集并进入 coverage/事实/引用校验；回答页缺失/失败证据分区、生成元数据展示和 PostgreSQL 手动补采入口已落地首版；人工 recover 已与外部 resolved 共用恢复补记 hook（只入队 `metrics_recovery.v1`，不伪造数据库现场）；数据库慢日志/错误日志证据已落地首版（2026-11-30）：同窗同实例 RDS `ListSlowLogsNew`/`ListErrorLogsNew` 只读采集，独立 `postgres_db_log` 快照与 `ev-<uuid>`，慢日志保留云上原始统计口径 + `sql_hash`/脱敏摘要，错误日志按固定规则确定性分类（deadlock_detected 等）并只留脱敏首行/DETAIL 摘要、STATEMENT 一律不落库；作为可选证据进入 coverage profile（`postgres_db_logs`）、诊断事实（`/slow_logs/{i}`、`/error_logs/{i}` pointer）、analyze-alert payload（`postgres_db_log` 平级键）、Chat observation（`data.db_log_evidence`）与手动补采响应（`db_log_evidence_id`）；采集位于历史会话成功之后，会话失败时本轮不再尝试日志采集（已登记边界）。应用日志证据（锚点/级别/关键字检索，证据完备性 P0-5/P1-4a）与变更证据（W10a 变更源采集、P1-5 `changes.query` 定点补查）已于 2026-12 落地；数据库只读直连采集（持有锁/xid/pg_stat_statements 固定模板，证据完备性 P2-2）已于 2026-12-13 落地（批次 Z3，migration 0105 凭据登记 + 告警触发链独立作业 + 诊断回流，`ai.postgres_direct_enabled` 默认关闭，真实 RDS 校准留 dev）。
6. **P1-3：留存治理与模型输出独立留存（已完成首版，migration 0068）**：证据 payload 保留期/容量预算 worker、显式清理元数据、证据详情 `payload_purged_at/payload_purge_reason`、AI 分析原始结构化输出与最终回答独立表、输出内容 180 天/容量清理已落地。首版不提供原始输出查询 API；回放仍读取 assistant answer JSON，原始输出用于审计取证与后续回放增强。
7. **P2+：按诊断价值逐项增加变更、日志、链路和性能基线。**

涉及接口、权限码、迁移、工具清单、状态或健康检查时，必须同步：

- [AI 契约](../ops/ai-contract.md)
- [Alert 契约](../ops/alert-contract.md)
- [Observability 文档](../internal/observability/README.md)
- [Migration 契约](../ops/migration-contract.md)
- [前端 API 说明](../web/src/api/README.md)
- [验收清单](../docs/acceptance-checklist.md)

文档与实现冲突时先停下评审，明确是调整设计、修改实现还是拆分阶段，不在编码中静默改变证据语义。

## 10. 实施前需要确认的配置项

以下不阻塞 P0 设计评审，但对应切片开始前必须明确：

- 证据保留期和存储预算已确认并落地：payload 保留 180 天、总预算 5 GiB、超预算按最旧优先清理；单条 payload 上限仍为可配置 `ai.evidence_payload_max_bytes`，默认 32768 字节。模型原始结构化输出独立保留 180 天，输出内容总预算默认 1 GiB。
- 证据详情接口与前端展示所需的权限码。
- SQL 文本脱敏策略已确定为默认不保存原文，只保留 Query ID、规范化空白后的 SQL hash、操作类型及最长 300 字的脱敏摘要；摘要中的字符串/数字字面量、注释和 dollar-quoted 内容必须移除；用户只保留 hash，客户端只保留网段或地址摘要。
- PostgreSQL 采集已优先复用 RDS 历史会话 API，需要 `rds:instance:getHistorySession/getWaitEvent/getTopSql`；数据库直连的网络位置和只读账号仅作为后续补充方案。
- 告警自动采集的频率、并发、超时和重试上限。
- 除空闲长事务分类外，哪些诊断规则允许平台标记 `confirmed`，哪些必须人工确认。

这些配置用于收紧安全与容量边界，不允许通过配置重新打开自由 SQL、绕过数据权限或 AI 直接执行能力。


## Slice 2 实施中：应用日志证据链（application_logs）

**状态**：已全链实现并完成验收前修正（2026-12-01），待现场验收。证据类型
`ai.application_log.v1`、脱敏 mapper、`ApplicationLogCollector`（厂商中立 LogSearchPort）、
采集触发（postgres 采集器内嵌，CMDB 依赖+别名候选叠加会话 application_name）、finalizer fail-closed
落库与字节预算裁剪、覆盖度 `application_logs`（optional，替代原静态占位）、事实
`/entries/{i}`（ERROR/WARN 优先上限 3 条）、payload 键 `application_log`、observation/
补采响应/锚点关联回放全链接入，`ListLogAccounts` 账号枚举 + main.go 装配完成。

**已定设计决策**：
1. 服务发现（v2 依赖+别名混合，migration 0069）：先以 RDS 云资源坐标精确解析唯一
   CMDB 资源，再沿手工 `depends_on` 反向边定位依赖该 RDS 的上游业务应用；候选顺序为
   应用显式 `observability_service_names` → 应用名 → 资源名，最后叠加 postgres 会话
   `application_name`。候选只按后端 service.name 精确匹配，最多 8 个，不做臆造模糊匹配；
   `query.service_candidate_sources` 保留候选来源，CMDB 缺口以 limitation 如实表达。
2. 后端选择（验收前修正）：v1 不跨账号合并证据，避免证据详情只能按单一 account_id
   授权时发生跨账号回放放大。`ListLogAccounts` 枚举候选后逐账号执行当前用户数据范围
   校验并继承用户身份；选择第一个返回真实日志条目的后端，真实查询成功但零条目时继续
   探测后续后端，全部零条目则保留第一个成功空结果。无凭证材料账号在查询前直接跳过，`fake=true` scaffold 结果也一律排除，
   不得作为生产诊断事实。快照 account_id/provider 归属实际日志后端，`postgres_account_id`
   仅作为 RDS 上下文留在 query_params。
3. 窗口复用告警证据窗口；条目上限 100；ok 快照由 finalizer 统一 fail-closed 落库并按
   `evidence_payload_max_bytes` 裁剪；非 ok 结果不分配 evidence_id，避免悬空回放锚点。
4. 覆盖度项 `application_logs` 从固定缺失改为按采集结果评估（optional，缺失不阻断）；
   事实指针 `/entries/{i}`；payload 键 `application_log`。RDS 证据链预算保持默认 15000ms；应用日志使用独立
   `ai.application_log_evidence_timeout_ms` 默认 60000ms，覆盖 SigNoz 1h 窗口实测 14-20s 的日志查询。调用链证据（P1-4b）使用独立 `ai.trace_evidence_timeout_ms` 默认 60000ms，覆盖实例坐标解析、锚点窗口×候选的查询放大与 trace 扩展。
   精确候选零条目不等于“已覆盖”：coverage 以 optional_missing 展示候选列表，根因缺失仍保留；
   任一候选查询失败且零条目时证据为 error，部分失败但有条目时标记 `some_service_queries_failed`，
   collection_errors 携带脱敏后的后端失败原因，避免把查询失败误读成确定无日志。

**待验收**：① 部署后重跑长事务告警分析，确认有真实日志时 coverage `application_logs` 转 ok、
应用日志事实出现、`missing_evidence` 不再含 application_logs；② 若服务名不匹配零条目，
确认 CMDB 依赖与 observability_service_names 维护后候选按预期出现，且 coverage 如实显示精确候选未命中；
③ 在真实环境执行已补充应用日志断言的 `scripts/e2e-postgres-history.ps1`，核对证据详情回放、IPv4 脱敏、单后端账号归属和
`fake_scaffold_results_excluded/no_entries_for_exact_service_candidates/some_service_queries_failed` limitation。

## Slice 3：证据驱动的服务-数据库依赖候选发现

**状态**：设计已确认，第一版按 `docs/asset-dependency-candidate-discovery.md` 实施（migration 0070）。该切片把已经落库的 `postgres_activity` 证据反哺 CMDB 拓扑治理，但不改变“手工 `depends_on` 才是权威拓扑”的安全边界。

核心链路：

```text
postgres_activity 定稿并成功落库
  -> best-effort 候选观察器
  -> 精确解析目标 RDS 与源服务资源
  -> asset_dependency_candidate(proposed)
  -> 拓扑页人工确认/拒绝
  -> 确认后创建 manual depends_on
  -> 告警归属与应用日志解析继续只消费 manual 关系
```

第一版关键边界：

- 只使用新产生且 `status=ok` 的 `postgres_activity` 快照；不回填扫描历史 `obs_evidence_ref`。
- `application_name` 只与 CMDB 资源名、显式 `observability_service_names`、应用名做精确匹配；不做模糊匹配或 LLM 推断。
- 目标 RDS 必须由 `cloud_resource_id/account_id/region/cloud_resource_type=rds` 唯一解析；源资源无法唯一确定或存在同名歧义时不生成候选。
- 候选携带 evidence_id、观测次数、first/last seen 和确定性 confidence；medium 在至少 2 个不同证据快照中累计 3 次观测后提升 high。
- 候选无论 confidence 多高都不自动写入 `asset_resource_relation`；一键确认后才创建 `origin=manual` 关系，拒绝后不会仅因重复观测自动恢复 proposed。
- 候选生成失败不阻断证据采集、AI 分析或对话；脱敏客户端 IP 不用于身份反推，trace attributes 依赖发现属于后续切片。

该切片与 Slice 2 形成闭环但方向相反：Slice 2 消费已有手工依赖来解析应用日志候选；Slice 3 从 PostgreSQL 证据发现缺失依赖候选，经人工确认后补齐手工依赖。两者都不能绕过 CMDB 的精确匹配和人工权威事实原则。
