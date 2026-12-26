# AI 诊断引擎 v2 架构决策记录 (ADR)

> **计划调整（2026-12-25，未实现）**：取数轮次用尽后将增加一次不带工具的收尾调用（[路线图](ai-diagnosis-landing-roadmap.md)步骤 6）；新增通用六步查法（步骤 22）。场景无关引擎、原生工具调用和自由文本回答的决策不变。

> 状态：**部分已决策**（2026-12）：决策 3、决策 4 已确认；其余决策与第二个场景待评审。本文记录 AI 诊断链路从“PostgreSQL 长事务专用实现”回到“场景无关引擎 + 场景包”的架构决策及动因。决策落地前，现状与已知偏差以 `ops/ai-contract.md` §10.11、`docs/AI运维平台技术架构设计.md` §4.7.5、`docs/AI证据驱动诊断设计.md` §0 为准；本文中标注“待确认”的决策需评审通过后才能进入实现。
>
> 关联文档：CMDB 事实可信度见 [adr-cmdb-trust-provenance.md](adr-cmdb-trust-provenance.md)；质量度量、回放评测与降级排障见 [ai-quality-evaluation.md](ai-quality-evaluation.md)。

## 0. 背景

原设计（技术架构设计 §4.7、证据驱动诊断设计 §2/§3）要求：意图识别决定是否取数、上下文聚合覆盖多类数据源、输出区分事实/推断/假设/建议、AI 编排对场景无感知并可插件化扩展。证据底座（`obs_evidence_ref` 快照与哈希、证据关联、引用校验、覆盖度、回放留存）已按设计落地，且场景无关。

偏离发生在编排层（2026-11 至 12 月，`internal/ai` 30 天内 76 个提交，回答协议 v2→v3→v4→v4.1）：

| 现象 | 位置 | 后果 |
| --- | --- | --- |
| 每条非闲聊消息重新全量预取 | `internal/ai/application/chat_context.go` `gatherContext` | 追问也付出全量取数与长 Prompt 成本，耗时与失败概率上升 |
| 场景分支嵌入引擎 | `chat_answer.go` `finalizeAnswer`、`analyze_service.go`；上下文专用字段 `Postgres` / `ResourceEvidence`；10 个 `postgres_*.go` | 新场景只能复制分支 |
| 工具分发写死在循环里 | `chat_loop.go` 中 10 个 `case`，常量散在 4 个文件 | 新增工具需改 Agent 循环 |
| 工具申请靠解析文本 JSON | `parseChatToolRequests` | 输出形态偏离即 `model_output_invalid` 降级 |
| 自由文本回答 | `chat.system.v4` | 模型转述事实，平台无法逐句区分事实/推断/假设 |
| 降级回答进入模型历史 | `chat_service.go` `loadHistory` | 重试越多，有效历史越少 |
| 无质量基线 | 无离线评测集 | 每次改动只能上线后人工对话验证，无法归因 |

## 决策 1：场景无关引擎 + 场景包注册

### 决策

诊断编排拆为三层：

```text
诊断引擎（通用）：选场景 -> 按证据计划取数 -> Agent 循环 -> 收尾 -> 校验 -> 审计
   ├── 工具注册表（决策 3）
   ├── 证据信封（决策 2）
   └── 场景注册表：pg_long_transaction（首个）、generic（兜底）、后续场景
```

场景包接口（Go 草案，实现时以评审为准）：

```go
type Scenario interface {
    Code() string
    Match(subject DiagnosisSubject) int                // 按指标代码、资源类型、告警标签打分，0 表示不适用
    EvidencePlan(subject DiagnosisSubject) []EvidenceRequirement // 必需/可选证据，沿用现有 coverage 分级
    DeriveFacts(evidence []Evidence) []Fact            // 确定性事实，模型不生产事实
    Classify(facts []Fact) *RootCause                  // 可选：确定性根因分类
    Recommendations(d *Diagnosis) []RecommendationItem // 平台建议模板 / 关联 Runbook
    PromptAppendix() string                            // 场景知识，优先复用 knowledge 模块
}
```

- 引擎代码中不得出现任何场景名；`DiagnosisScenarioPostgresLongTransaction` 分支整体迁入 `internal/ai/scenario/pglongtx/`（目录名待评审）。
- `generic` 兜底场景适用于任何指标类告警：指标曲线 + 资源饱和度 + 日志 + 近期变更（变更源未接入时记为缺失证据）。
- 能声明式表达的部分（匹配规则、证据计划、建议模板、Prompt 附加段）优先做成配置；事实推导与根因分类才写代码。
- 系统提示词只保留安全边界、输出协议、工具协议与通用证据约束，领域规则全部进入场景包（落实证据驱动诊断设计 §3 约束 11）。

### 动因

只有一个场景时抽象出来的接口通常是错的；但场景逻辑继续留在引擎里，第二个场景必然复制分支。以“接入第二个场景不改引擎”作为抽象是否成立的验收标准。

## 决策 2：统一证据信封，复用 `obs_evidence_ref`

### 决策

- 编排层上下文不再为场景增加专用字段，改为证据集合：`{evidence_id, type, subject, window, status, payload_ref, coverage_level, trust_level}`。
- 持久化继续使用 `obs_evidence_ref` 与 `obs_evidence_link`，不新建并行证据账本。PG 现有结果类型原样作为 payload，不改内部实现。
- 证据校验、回放、证据抽屉只认信封；前端按 `evidence_type` 注册渲染组件（PG 会话表格只是 `postgres_activity` 类型的渲染器）。
- `trust_level` 承接 CMDB 等来源的可信度分级（见 CMDB ADR），模型输入中必须携带。

## 决策 3：工具注册表 + 原生 function calling（已决策 2026-12）

### 决策

- 每个只读工具注册一份规格：工具编码、参数 JSON Schema、权限码、数据范围规则、产出证据类型、执行器。Agent 循环只做“查注册表 → 权限校验 → 调用执行器”。
- 线上类型 b provider 已确认支持原生 tools/function calling：工具定义从注册表生成并随请求下发，作为主协议。其他不支持的 provider 回退到现有文本协议，并在审计中记录实际使用的协议等级（`tool_protocol`）。
- 执行类工具永不进入注册表的模型可见清单（沿用现有安全边界）。
- 验收标准：新增一个只读工具不修改 `chat_loop.go`。
- 补充（2026-12-11，提议中）：诊断类工具规格增加“参数来源”约束——pid、时间锚点、工作负载等参数必须引用本次运行已落库证据的 evidence_id + pointer，关键字/指标/参数名只取白名单，由服务端校验后执行；场景包可在 Agent Loop 之前声明确定性取证链，AI 只处理分支与歧义。详见 `docs/ai-diagnosis-evidence-completeness.md` §7。

### 动因

文本 JSON 解析是当前 `model_output_invalid` 的主要来源之一；原生工具调用由 provider 保证结构，平台只需校验参数 Schema。

## 决策 4：保留自由文本回答，事实与分类由平台承担（已决策 2026-12）

### 决策

最终回答继续采用 v4.1 自由文本 Markdown（备选方案中的 B）。在决策 3 的原生工具调用下，协议简化为：

- 需要数据时，模型发起原生工具调用；
- 不再调用工具时，模型输出的普通文本内容就是最终回答，平台不再解析任何 JSON，也不再需要 `{"text":...}` 信封。

为弥补自由文本无法逐句区分事实/推断/假设的缺口，四分类改由平台结构承担，并增加以下约束：

| 措施 | 说明 | 阶段 |
| --- | --- | --- |
| 平台诊断附件 | 事实（`DeriveFacts`）、平台推断、待验证假设、缺失证据、证据覆盖度继续以结构化 `diagnosis` 附件随回答返回并折叠展示；这是四分类的权威载体 | 现有能力，迁入场景包 |
| 正文写作规则 | 系统提示词要求：引用数据必须内联 `(ev-...)`；推断与假设必须显式写“推断”“假设”；缺证据直接说缺什么 | 现有，保留 |
| 引用校验 | 正文中的证据引用必须属于本次运行且 `status=ok`，违规重试一次后清洗（现有 §5.4） | 现有，保留 |
| 可信度措辞校验 | 正文中出现可信度低于 T3 的实体名并与“负责”“导致”“归属”等确定性措辞同句时，追加不确定性说明并写审计（可信度定义见 CMDB ADR） | 新增 |
| 数值一致性校验 | 正文中带单位的数值（时长、百分比、计数）须能在本次证据 payload 或平台事实中找到；找不到的标记为“未核验数值”并写审计，不阻断回答 | 新增（P2） |
| 场景建议模板 | 只在首轮诊断补充、以 `platform_rule` 标注，措辞带可信度；降级回答不套模板（决策 6） | 修正 |

### 动因

- 自由文本可读性和追问体验明显更好，这也是 v3/v4 迭代的初衷。
- 原生工具调用落地后，`model_output_invalid` 的主要来源（文本里的破损 JSON）随之消失，自由文本不再带来解析风险。
- 代价是：模型正文仍可能转述事实，校验只能做到“引用合法 + 数值可核 + 措辞受控”，不能证明每句话的语义正确。这一残余风险由回放评测（质量文档 §4 的 `must_not_claim` 等检查）持续度量。

### 已放弃的备选

| 方案 | 放弃原因 |
| --- | --- |
| A. 结构化提交（inferences/hypotheses/recommendations 由模型分类输出） | 改动面大，牺牲对话体验；四分类已由平台附件承担 |
| C. 自由文本 + 事后抽取分类 | 多一次模型调用且抽取本身不可靠 |

## 决策 5：意图路由与会话级证据复用

### 决策

- 每轮先判定：`casual`（闲聊）/ `reuse`（基于本会话已有证据作答）/ `refresh`（需要新数据）。
- 首轮或分析对象（alert/resource/时间窗口）变化时才执行证据计划预取；其余轮次默认复用会话内已落库证据，模型如需更多数据通过工具调用增量补采。
- 证据按类型设置新鲜度：历史类（指标曲线、历史会话快照）可在会话内长期复用；“当前状态”类采集设 TTL（建议 5 分钟），过期后由模型显式申请刷新。
- 复用的证据继续以原 `evidence_id` 引用，不重复落库；审计记录 `evidence_reused` 计数。

### 动因

现有 Agent 循环已支持模型按需申请工具；把“默认全量预取”改为“默认复用 + 按需补采”，追问的取数与 Prompt 成本可降到增量级别。

### 实施状态（批次 W10d，2026-12）

生产 Chat 链路已按本决策接线：应用层在证据预取前完成 casual/reuse/refresh 路由，`alert_id`/`resource_id`/`application_id`/`time_range` 构成诊断对象变化；`page`/`provider_id` 不触发 refresh。reuse 轮次经会话证据内部读路复用 `obs_evidence_ref`，沿用对象级数据范围校验但不产生 `evidence_get` 审计；无可用证据时安全回退 refresh。当前状态类证据的 5 分钟 TTL 已通过 `CollectedAt` 贯穿信封落地。resource-only 会话的完整资源上下文仍不能由历史证据无损重建，模型需新口径时显式调用只读工具。

## 决策 6：降级与历史治理

### 决策

- `degraded` / `incomplete` 的 assistant 消息保留在会话界面与审计中，但**不进入**后续轮次的模型历史；连续重复的相同用户问题在历史中折叠为一条。
- 降级回答不套用任何场景建议模板，只展示真实失败原因、已获取证据与重试建议。
- 前后端降级原因码统一由一份枚举定义生成（当前前端兜底表 `output_invalid` 与后端 `model_output_invalid` 不一致）。
- 场景建议模板引用实体名称时必须带可信度标注（如“`application_name` 自报为 xxx 的连接”），不得把未验证身份写成“应用”。

## 决策 7：新旧引擎并行迁移，回放评测作为门禁

### 决策

新引擎在新包中实现，旧引擎保持可用；按会话或 provider 灰度开关切换；以回放评测集（见质量文档）结果作为每个阶段的退出条件。

| 阶段 | 内容 | 退出条件 |
| --- | --- | --- |
| 0 | 本 ADR 评审；回放评测集与运行指标在**旧引擎**上建立基线 | 基线数据可复现 |
| 1 | 工具注册表（行为不变的机械重构） | 回放结果与基线一致 |
| 2 | 证据信封替换场景专用字段；降级历史治理（决策 6） | 回放一致，现有 `e2e-ai-*` 通过 |
| 3 | 新引擎骨架：意图路由、证据复用、原生工具调用 + 自由文本最终回答（决策 3/4），仅 `generic` 场景 | 通用样例回放不低于基线 |
| 4 | PG 长事务迁为场景包，删除引擎内场景分支 | PG 样例回放不低于基线；引擎目录无 `postgres` 字样 |
| 5 | 接入第二个场景（建议选线上告警量最大且与 PG 差异大的一类，待确认） | 不修改引擎代码 |
| 6 | 新引擎默认开启，观察期后删除旧引擎 | 降级率显著低于基线（**已完成 2026-12-06/07**：用户决策提前实施不等观察期；批次 4.0 回放门禁固化 → 4.1 vision 迁移 → 4.2 内核删除，灰度开关 `ai.engine_v2_enabled` 退役，v2 为唯一内核。行为差异与审计连续性保障见 `docs/documentation-review.md` 批次登记与 `ops/ai-contract.md` §10.16/附录 C） |

每个阶段涉及接口、状态、迁移或工具清单变化时，同步 `ops/ai-contract.md` 与前端 API 文档。

## 可复用、不重写的部分

工具执行器、`obs_evidence_ref` / `obs_evidence_link` 证据存储与关联、引用校验与重试、覆盖度评估、回放元数据与 `ai_analysis_output`、权限与审计、记忆与知识注入、toolgateway 的重试与限流处理、SSE 与取消语义、消息幂等。

## 非目标

- 不重写 AI 之外的模块，不改变 Execution 状态机与人工确认边界；
- 不引入通用规则引擎、DSL 或可视化编排（至少三个场景之后再评估）；
- 不让模型获得执行类工具或直接写 CMDB 权威数据；
- 不建设第二套证据账本、权限或审计体系。

## 第二个场景的选择方法

“第二个场景”指在 PG 长事务之后，第二类按场景包实现深度诊断的告警。它的作用是检验引擎抽象是否成立：接入它时如果需要改引擎代码，说明接口设计有问题。

### 选择标准

| 标准 | 说明 |
| --- | --- |
| 告警量大 | 线上近 30 天告警数或发生次数靠前，做出来马上有价值 |
| 与 PG 差异大 | 证据类型不同（不依赖数据库会话），才能检验抽象 |
| 数据已接入 | 不依赖未落地的数据源（K8s、LTS 等） |
| 能产出确定性事实 | 有可由平台计算的事实（越限时长、伴随指标、同组资源对比等） |

### 候选评估

| 候选 | 告警量（一般经验） | 与 PG 差异 | 数据现状 | 结论 |
| --- | --- | --- | --- | --- |
| 主机资源饱和（ECS CPU / 内存 / 磁盘使用率） | 通常最多 | 大：只有指标与资源上下文，无会话类证据 | CES 指标真实接入；同资源组对比可做 | **默认推荐** |
| RDS 其他指标（CPU、连接数使用率、磁盘） | 中 | 小：可复用 PG 证据与慢日志 | 已接入 | 见效快，但检验抽象的价值低 |
| DCS Redis 内存 / 连接 | 中 | 中 | CES 指标已接入 | 备选 |
| ELB 5xx / 时延 | 视业务 | 大：可引入 SigNoz trace 证据 | 依赖 SigNoz 覆盖度 | 备选，检验 trace 证据 |
| K8s Pod 重启 | 视业务 | 大 | K8s 未接入 | 暂不可行 |

### 用线上数据决定

在线上库执行下列查询，按告警数与影响资源数排序；在“与 PG 差异大、数据已接入”的候选中选排名最高的一类：

```sql
SELECT COALESCE(labels->>'ces_namespace', '(webhook)')              AS namespace,
       COALESCE(labels->>'metric_name', labels->>'alertname', name) AS metric,
       count(*)                                                     AS alerts,
       sum(occurrence_count)                                        AS occurrences,
       count(DISTINCT COALESCE(labels->>'cloud_resource_id', resource_name)) AS resources
FROM alert_alert
WHERE first_seen_at > now() - interval '30 day'
GROUP BY 1, 2
ORDER BY alerts DESC
LIMIT 20;
```

若排名第一的是 `SYS.ECS` / `AGT.ECS` 的 CPU、内存或磁盘使用率，直接按默认推荐实施。

## 待决策清单

| # | 问题 | 状态 |
| --- | --- | --- |
| 1 | 输出协议 | **已决策**：保留自由文本（决策 4） |
| 2 | 线上 provider 是否支持原生 tools | **已确认**：支持（决策 3） |
| 3 | 第二个场景 | 待线上告警统计后确定；默认推荐主机资源饱和 |
| 4 | 场景包目录与命名 | 建议 `internal/ai/scenario/<code>/` |
| 5 | “当前状态”类证据 TTL | 建议 5 分钟 |
| 6 | 场景确定性取证链与工具参数溯源 | 提议中（2026-12-11），见 `docs/ai-diagnosis-evidence-completeness.md` §7 |
