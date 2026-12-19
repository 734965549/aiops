# Execution 执行任务工程契约

本文档定义 Execution 任务、步骤、风险、确认/拒绝、同步模拟执行和告警时间线的当前契约。Runbook 展开见 `runbook-contract.md`，Agent 控制面见 `execution-agent-contract.md`。

## 1. 当前实现状态

| 能力 | 状态 | 边界 |
| --- | --- | --- |
| 任务创建与查询 | 已落地 | 来源 alert/manual/ai_conversation/inspection；alert 创建必须 processing |
| 风险与确认 | 已落地 | low 直达 pending_execute，其余 pending_confirm；CONFIRM 大小写敏感；**`source_type=ai_conversation` 例外：即使 low 也落 pending_confirm**（批次 L5h，AI 来源永不跳过人工确认，见 §3.1） |
| 拒绝 | 已落地 | confirm=false 将 pending_confirm 转为 cancelled；前端详情操作区提供"拒绝"按钮（2026-12-07 起，二次确认模态框明示终态后果） |
| 同步模拟执行 | 已落地 | 顺序执行步骤，失败停止（声明 `continue_on_fail` 的步骤失败被容忍继续，批次 L5d）；不评估条件表达式；不调用真实 SSH/K8s/云 API |
| 失败策略与手动重试 | 已落地（批次 L5d） | 步骤级 `continue_on_fail` 失败容忍；failed 任务的未容忍失败步骤可手动重试（attempt 轮次、日志按轮次保留）；语义见 §3.5 |
| 条件表达式与 skipped | 已落地（批次 L5e） | 闭集声明式 JSON 条件（`pkg/stepcond`），false/求值出错→步骤 `skipped`；永不进入命令构造；语义见 §3.6 |
| 任务级并发度上限 | 已落地（批次 L5f） | Runbook 模板 `max_parallel` 快照进任务，仓储任务行锁内原子兜底；语义见 §3.7 |
| Runbook 多步任务 | 已落地 | 非 Agent 路径展开模板并保存 snapshot |
| 任务日志查询 | 已落地 | `GET /tasks/:task_id/logs?step_id=`，主要服务 Agent 日志 |
| Agent 控制面 | 已落地 | 见专项契约；不能通过同步 execute 执行 Agent 任务 |
| adapter 模式 | 已落地（批次 9/11/12） | cloud_run_command/kubernetes_pod/database_readonly 三介体平台直连 Adapter（不经 agent lease，worker 直连云厂商 API/WebSocket/数据库驱动）；未经真实环境联调，契约见 execution-agent-contract.md 文末各专节 |

非目标包括多级审批、通用运行中取消，以及前端直接执行任何真实动作。自动回滚编排已落地（批次 8，见 §3.1 与 §5.5）——"自动"指回滚计划自动编排执行，触发仍为纯手动+CONFIRM。

## 2. 统一响应与权限

成功响应为 `code/message/trace_id/data`，成功码为字符串 `OK`。列表使用 PageData，默认 page=1、page_size=20，最大 100。

| 路由 | 权限 |
| --- | --- |
| `GET /api/executions/tasks` | `app:executions:read` |
| `GET /api/executions/tasks/:task_id` | `app:executions:read` |
| `GET /api/executions/tasks/:task_id/logs?step_id=` | `app:executions:read` |
| `POST /api/executions/tasks` | `app:executions:create` |
| `POST /api/executions/tasks/:task_id/confirm` | `app:executions:confirm` |
| `POST /api/executions/tasks/:task_id/steps/:step_id/retry` | `app:executions:confirm`（批次 L5d，重试=重新授权同一计划的同一步骤再次真实执行） |
| `POST /api/executions/tasks/:task_id/rollback` | `app:executions:rollback` |
| `POST /api/executions/tasks/:task_id/rollback/confirm` | `app:executions:rollback` |
| `POST /api/executions/tasks/:task_id/rollback/cancel` | `app:executions:rollback` |
| `POST /api/executions/tasks/:task_id/execute` | `app:executions:execute` |

用户路由在静态 RBAC 之上，自批次 Z4b 起叠加任务数据范围过滤（见 §5.2）；批次 G2 起范围校验覆盖**读路径与写动作**（列表/详情/确认/拒绝/执行/回滚同一谓词，写动作 404 先于 403）。Medium、Command Spec 和 Agent 路由权限见专项契约，不能笼统写成所有 Agent 接口都要求用户 Bearer。

## 3. 领域枚举与状态机

### 3.1 任务状态

| 状态 | 说明 |
| --- | --- |
| `pending_approval` | high/critical 风险任务创建后等待审批（批次 L5c）；不可确认/执行/拒绝/调度，只能由审批终态驱动 |
| `pending_confirm` | 等待人工 CONFIRM 确认；审批通过的高风险任务也回到此状态（审批不替代确认） |
| `pending_execute` | 低风险直进或已确认；Agent 任务此时才可被 lease |
| `running` | 正在执行步骤 |
| `success` / `failed` | 终态 |
| `cancelled` | confirm=false 拒绝，或审批拒绝/撤回的终态（批次 L5c） |
| `rollback_pending` | 回滚已发起待确认（批次 8）；回滚步骤已物化但不可调度 |
| `rollback_running` | 回滚确认后执行中；Agent 可 lease 回滚相位步骤 |
| `rolled_back` / `rollback_failed` | 回滚终态；rollback_failed 需人工介入，不重试 |

```text
create(low)                    -> pending_execute（source_type=ai_conversation 例外 -> pending_confirm，批次 L5h）
create(medium)                 -> pending_confirm
create(high/critical)          -> pending_approval（批次 L5c，自动提交审批单；change 来源豁免，见 §3.2）
pending_approval + approved    -> pending_confirm（审批管授权放行，仍须 CONFIRM）
pending_approval + rejected/cancelled -> cancelled
pending_confirm + CONFIRM      -> pending_execute
pending_confirm + confirm=false -> cancelled
pending_execute + execute      -> running
running + all steps success    -> success
running + any step failure     -> failed（未声明 continue_on_fail 的失败；被容忍的失败不使任务失败，见 §3.5）
failed  + POST steps/:step_id/retry -> running（批次 L5d，步骤复位 pending 同事务；仅未容忍的 failed 正向步骤）

# 回滚链路（批次 8）
failed           + POST rollback          -> rollback_pending（事务物化逆序回滚步骤）
rollback_pending + POST rollback/confirm  -> rollback_running（CONFIRM 文本）
rollback_pending + POST rollback/cancel   -> failed（放弃；pending 回滚步骤事务删除，可重发）
rollback_running + 全部回滚步骤成功        -> rolled_back
rollback_running + 任一回滚步骤失败        -> rollback_failed
```

没有 pending_execute/running 的通用取消接口。回滚为一次性：rolled_back/rollback_failed 终态后不可再发起。
**AI 来源准入（批次 L5h，AI 开放 `execution.tasks.propose`）**：`source_type=ai_conversation`（用户点击 AI 回答里的执行动作，或模型经 Agent Loop 的提议工具创建，两条路径同源）的任务，初始状态在风险派生之上叠加来源约束——`low` 也只能落 `pending_confirm`（`initialStatusForSource`，三条创建链路共用的准入门 `prepareTaskAdmission` 内唯一实现），`high/critical` 仍先 `pending_approval`。语义：模型（或被模型诱导的动作）创建的任务永远是"待人工确认"，不得借低风险跳过 CONFIRM 直达 `pending_execute`。其它来源的初始状态语义不变。提议工具的字段白名单、配额与审计见 `ops/ai-contract.md` §10.12.3。
`failed → running` 的重试边刻意**不**放进通用流转表（否则 `CanExecute(failed)` 为真，failed 任务会被同步执行/租约发现误认为可执行），由 §3.5 专用谓词守卫。

### 3.1.1 回滚编排语义（批次 8）

- **可执行 rollback_plan**：步骤 `rollback_plan` 扩展形态 `{description, command_spec_id, parameters}`——
  含 `command_spec_id` 为可执行；纯 description 仍是建议性文本不参与自动执行（向后兼容）。
- **物化**：发起时对 forward+success 步骤按 step_order **逆序**生成回滚步骤
  （`phase=rollback`、名前缀 `回滚: `、快照 command_template/arguments/output_redaction、
  step_order 续现有最大值的实际物化数序），与状态流转同事务——CAS 失败不留孤儿步骤。
- **fail-closed 校验**：任一可执行步骤的 spec 缺失/禁用/介质不适配/参数校验或预渲染失败即
  整体拒绝发起；修复后可发起。零可执行步骤（全 advisory）拒绝发起。
- **参数语义**：`parameters` 为字面 JSON，按 spec argument_schema 校验；v1 不引用正向步骤输出/参数。
- **相位调度**：rollback_running 仅 lease rollback 相位 pending 步骤；fail-fast 遗留的 forward
  pending 步骤天然不可调度（遗留的是 pending 而非 skipped：`skipped` 自批次 L5e 起专指条件跳过，失败阻断仍保持 pending，如实呈现"未派发"）。
  回滚只物化 forward 且 `success` 的步骤——skipped/被容忍的 failed 步骤不产生回滚步骤。回滚步骤继承其正向步骤的介体（语义必然——撤销动作必须发生在原执行介体上；批次 13 起按步骤 medium_id 物化，与跨介体 DAG 兼容）。
- **放弃语义**：rollback_pending 可放弃回 failed——pending 回滚步骤事务删除（从未执行无证据损失，
  审计行保留全轨迹），放弃后可重新发起。
- **权限**：`app:executions:rollback`（migration 0093 种子，admin）独立于 confirm——回滚是真实生产操作。
- **审计**：`rollback_initiate/rollback_confirm/rollback_cancel`（resource_type=execution）。
- 边界：非 agent 模式不支持（模拟步骤无真实效果可撤销）；rollback_failed 为人工介入终态。

### 3.1.2 高风险审批门禁（批次 L5c）

**语义分层**：审批管授权放行（组织 sign-off），确认管操作意志（操作者最终 CONFIRM）——
两层不合并。审批通过只把任务推进到 pending_confirm，仍须走既有 CONFIRM 流。

- **触发**：创建时最终风险为 `high`/`critical` 的任务**自动提交审批单**（object_type=execution，
  object_id=task_id，申请人=创建者，开放审批不指定审批人；审批单风险=任务风险——critical 两级链、
  high 单级，链长由审批引擎按风险快照）。medium 及以下不触发（语义不变）。
- **豁免**：`source_type=change` 的任务**不重复审批**——变更单本身已经过变更侧审批流，
  双审批不增加制衡只增加时延（决策登记 docs/execution-center-review.md §3）。
- **顺序与故障形态**：先提交审批单（object_id 为预生成 task_id）再落库任务——审批提交失败则
  创建整体失败（什么都不留）；审批成功而任务落库失败产生**孤儿审批单**（可审计、可在审批中心
  人工撤回，listener 对不存在任务 no-op）。跨模块无共享事务，与 change 接线同一故障形态。
- **回推（DecisionListener）**：approved → pending_confirm（`dispatch_status` 不提前置位）；
  rejected/cancelled → cancelled 终态。listener 校验审批单 ID 匹配且当前状态仍为 pending_approval
  才回推（防陈旧事件误推）；listener 失败不阻塞审批主流程（引擎语义），补偿查询 v1 未实现——
  极端情形下审批已通过而任务滞留 pending_approval，可由申请人撤回重提或运维手工核查（如实登记）。
- **四眼守卫（引擎侧，execution 对象专属）**：object_type=execution 的审批单，**申请人本人
  不得审批任何步骤**——Decide 返回 PERMISSION_DENIED。change 对象行为不变（登记为既有边界，
  全域推广待 L5g 复评）。运维后果如实登记：单管理员部署中 admin 自建 high/critical 任务
  无法自批——须第二审批身份（持 app:approvals:approve 的另一账号）；逃生舱=申请人撤回审批
  （任务随之 cancelled）可重建。
- **pending_approval 全封闭**：不可 CONFIRM、不可 execute、不可 confirm=false 拒绝、不可 lease
  （dispatch_status 不置 pending）、不可发起回滚——只能由审批终态或审批撤回驱动。
- **审计**：`approval_submitted`（创建时，payload 含 approval_id/risk）；listener 回推写
  `approval_approved`/`approval_rejected`（payload 含 approval_id/decision/审批意见）。
- 回滚发起维持 CONFIRM-only 不叠加审批（事故恢复时延敏感，v1 决策登记可后续重估）。

### 3.2 来源类型

| 来源 | 当前用途 |
| --- | --- |
| `alert` | 告警处置，必须 processing，模拟路径回写时间线 |
| `manual` | API/Agent 手工任务 |
| `ai_conversation` | AI 助手生成待确认执行计划 |
| `inspection` | Inspection Recommendation 转执行 |
| `change` | 变更发布步骤生成的执行任务（批次 W4c；批次 L5c 起为审批豁免判别键——见 §3.1.2） |

### 3.3 操作类型与风险

支持 restart、scale、script、runbook、command、custom。`diagnose` 不是当前任务 operation_type；Command Spec 的 action_type=diagnose 会生成 operation_type=command 的 Agent 任务。

风险为 low/medium/high/critical：

- restart/scale/custom 默认 medium。
- script/runbook 非 prod 默认 low，prod 默认 medium。
- Runbook 叠加模板、步骤和 prod command/script/custom 风险。
- Agent 叠加 Medium 类型、max_risk_level、Spec 和环境风险。
- 用户 override 只能提高，降低返回 INVALID_ARGUMENT。
- **最终风险 high/critical 触发审批门禁**（§3.1.2，批次 L5c）——审批按 override 后的最终风险定链长。

### 3.4 执行模式

- `simulated`：默认，使用同步模拟执行。
- `agent`：确认后由 Agent lease/log/result，不能调用同步 execute。
- `adapter`：平台直连模式已落地（批次 9/11/12）——创建时由介体类型派生（cloud_run_command→adapter，其余→agent），调度不经 agent lease 而由平台 worker 直联执行；未经真实环境联调，验收边界见 execution-agent-contract.md 各专节。

### 3.5 失败策略与手动重试（批次 L5d，决策域 C2）

**依赖满足语义**：被依赖步骤为 `success`、`skipped`（§3.6）或 `failed` 且声明 `continue_on_fail`，下游才解锁。
未容忍的 `failed`（硬失败）与从未运行的依赖使下游永远不可执行——失败沿依赖链传播，语义与批次 13 一致。

**失败容忍（`continue_on_fail`）**：Runbook 模板步骤级声明，展开时物化进 `exec_step.continue_on_fail`。

- 被容忍的失败步骤**如实保持 `failed`**（状态/输出/错误/日志不被粉饰），但：不触发 fail-fast 门、满足下游依赖、
  **不使任务判 failed**。
- 相位内全部步骤为 success/skipped/被容忍的 failed 时任务终态 `success`；任务 `result_summary` 使用相位统计
  （如 `步骤统计：成功 S，跳过 M`；`跳过 M` 仅在 M>0 时出现）作为前缀，并追加 `（T 个步骤失败已按 continue_on_fail 容忍）`，
  告警时间线 `execution_finished` 载荷带 `tolerated_failed_steps`，
  详情页步骤表标注「已容忍」并给出提示条——容忍不等于隐藏。
- 任务失败文案取相位内首个**未容忍**的失败步骤；被容忍的失败不是任务失败源。
- fail-fast 门仍然成立：相位内存在未容忍的失败即不再派发新步骤（在途分支继续跑完，drain 语义不变）。
- 模拟模式（同步 `execute`）同样识别 `continue_on_fail`：模拟步骤失败时继续后续步骤。

**手动重试**：`POST /api/executions/tasks/:task_id/steps/:step_id/retry`，权限 `app:executions:confirm`
（见 §5.7）。语义：

- 前置：任务 `failed`（相位已 drain 到终态——在途步骤全部落账后才允许，避免与并行分支竞态）；步骤为**正向相位、
  未容忍的 `failed`**；任务非模拟模式。被容忍的失败不可重试（下游已按容忍语义推进，重跑会乱序）。
- 效果（单事务，`StepRetryTransactor`）：步骤复位 `pending`、`attempt+1`、`output/error_message/started_at/finished_at` 清空；
  任务 `failed → running`、`finished_at/error_message/result_summary` 清空、`dispatch_status=pending_dispatch`。
  步骤复位以 `status='failed'` 为 CAS 条件，并发重试/步骤已被复位时整体回滚，不留撕裂状态。
- **轮次与日志**：`exec_step.attempt`（从 1 起）；日志条目 `exec_log_stream.attempt` 记录所属轮次，**历史轮次日志保留**，
  列表按 `(attempt, sequence)` 排序，响应带 `attempt` 字段；重试前上一轮错误摘要进入审计 payload。
- **重试授权豁免 fail-fast 门**：`attempt>1` 的 pending 步骤豁免门——相位内并行分支同时失败（A、B 均硬失败）时可逐个重试：
  先重试 A，A 成功后相位仍有硬失败 B，任务再次终态 failed、A 的下游继续被门封锁；B 也重试成功后门打开，下游才解锁。
  其余步骤仍受门约束，重试不会放行无关步骤。租约过期回收（lifecycle worker）把 running 步骤回 pending 时保留 attempt，
  重试授权不因回收丢失。
- **确认**：medium 及以上风险任务必须携带 `confirm_text=CONFIRM`（大小写敏感）；low 风险无需（与创建口径一致）。
  重试**不重新触发审批**——审批授权的是任务计划，重试重放同一计划的同一步骤。
- **前置复核**：重试前复核步骤命令规格仍启用且当前参数可渲染；规格已被禁用/缺失时拒绝（412）并提示修复，
  而不是复活任务后让 agent 每次轮询都因规格不可用报错。
- 审计 `execution/step_retry`（payload：step_id/step_order/attempt/previous_attempt/previous_error/risk_level）；
  alert 来源任务重试成功后追加一条 `execution_started` 时间线（`retry_step_id/attempt`），随后终态时再写一条
  `execution_finished`——终态钩子（巡检回写/通知/时间线）会再次触发，通知可能出现 failed→success 两条，这是如实呈现。
- 回滚互斥：仅 `failed` 可重试，`rollback_pending/rollback_running/rolled_back/rollback_failed` 均不可；
  放弃回滚（`rollback_pending → failed`）后可重试。

### 3.6 条件表达式与 skipped（批次 L5e，决策域 C2）

**安全姿态（决策原文，实施未突破）**：表达式是**闭集声明式 JSON**，非图灵完备——无 eval、无变量、无字符串插值、
无函数调用；**只影响调度（步骤执行/跳过），永不进入命令构造**，与 argv 渲染完全隔离；求值错误按 false 处理且
**可观测不静默**；非法表达式在模板写入期 fail-fast 拒绝。语法与求值单一实现在 `pkg/stepcond`
（runbook 写入期校验与 execution 运行期求值共用，不镜像）。

```json
{ "all": [
  { "path": "steps.1.output.exit_code", "op": "eq", "value": 0 },
  { "not": { "path": "steps.2.status", "op": "eq", "value": "failed" } }
] }
```

- **节点**：`{"all":[...]}` / `{"any":[...]}`（非空数组）/ `{"not":{...}}` / 叶子 `{"path","op","value"}`；一个节点恰为其一，
  未知键拒绝。上限：嵌套 ≤4 层、总节点 ≤32、单组子节点 ≤16、字符串值 ≤256 字符。
- **path 闭集**：`steps.<step_order>.status`（取值 `success/failed/skipped`，仅 `eq/neq`）或
  `steps.<step_order>.output.<field>[.<field>]`（1–3 段，段名 `[A-Za-z_][A-Za-z0-9_]{0,63}`）。`step_order` 为模板步骤序号。
  无参数/环境/任意变量路径。
- **op 闭集**：`eq/neq/lt/lte/gt/gte/contains/exists`。`lt..gte` 值必须为数值；`contains` 值为字符串（实际值为字符串做子串、
  数组做元素匹配）；`exists` 不带 value 且只用于 output 路径；`eq/neq` 值为字符串/数值/布尔（数值按浮点比较，类型不同 eq=false）。
- **写入期校验**（`POST/PUT /api/runbooks/templates`）：语法合法；条件只能引用**本步骤的传递依赖祖先**——祖先在本步骤依赖满足时
  必已完成，求值才有确定输入；引用并行分支/后继/自身/不存在的步骤一律 400。模板无任何 `depends_on` 声明时按 legacy 线性链
  （祖先=全部更小序步骤）判定，与展开层同口径。执行任务展开时再次复核（防模板/快照损坏，失败不入库）。
- **求值时机**：步骤依赖全部满足且（fail-fast 门放行）后，在步骤落账的任务级临界区内求值（`settleStepResult`，agent 回执与三 adapter
  worker 同一路径）。`ExecutableSteps`（全路径唯一调度门）对带条件步骤**自带求值**：条件非 true 一律不可执行（fail-closed），
  所以即使跳过状态持久化失败，条件为 false/出错的步骤也绝不会被派发。
- **skipped**：新步骤终态——条件为 false、求值出错或条件无效。持久化时 `error_message` 写原因（`skipped: condition not met` /
  `skipped: condition eval_error: <细节>` / `skipped: invalid condition: <细节>`），`output` 写
  `{"skipped":true,"skip_reason":"condition_false|eval_error|invalid_condition"}`，审计 `execution/step_skipped`（含细节）。
  跳过落账失败时 `ReportResult`/worker 落账返回错误（可重试），下次落账重新推导补齐。
- **skipped 的依赖语义**：计为"已满足"（**排序约束语义**——skipped 步骤的下游若自身无条件则照常执行，作者需要级联时给下游加条件）；
  引用 skipped 步骤 `output` 的条件按"字段缺席"恒 false（级联跳过）；引用其 `status` 可显式观察 `skipped`。
- **求值错误边界**：被引用步骤不存在/尚未完成（`running/pending`）、`lt..gte` 作用于非数值字段、`contains` 作用于非字符串/数组字段 →
  求值错误（整体 false + 步骤 skipped 且 eval_error 可见）；字段缺席不是错误——除 `exists` 外比较恒 false（含 `neq`）。
  求值不短路：任一子节点出错整体报错，保证错误不被 `any` 里的 true 掩盖。
- **任务终态**：skipped 步骤不使任务失败；相位仅剩 skipped 收尾时（含级联跳过到末尾）任务直接 `success`。
- **回滚**：回滚只物化 forward 且 `success` 的步骤，skipped/被容忍的 failed 不产生回滚步骤；逆拓扑序推导时对不在成功集内的依赖
  （被跳过/被容忍）裁剪，不构成排序约束。
- **模拟模式**：不评估条件（模拟步骤无真实输出可比较），全部步骤照常模拟——模拟无真实副作用，故不 fail-closed。

### 3.7 任务级并发度上限（批次 L5f，决策域 C2）

- **声明**：Runbook 模板 `max_parallel`（0=不限，合法 0..32），创建 Agent/直连任务时快照进 `exec_task.max_parallel`，
  运行期不可变；模板后续修改不影响在途任务。非 Runbook 单步任务恒为 0。
- **语义**：同任务**同相位** `running` 步骤数不得超过上限；DAG 无依赖分支仍是天然并行，上限只限制同时在途数。
  正向与回滚相位各自独立计数（回滚本身串行物化）。
- **两层判定**：① 调度快照级软判定（`ExecutableStepsWithin`）——agent `lease` 与 adapter 扫描只取 `max_parallel - running` 个
  可执行步骤，上限已满的任务在快照级直接跳过（不预插 lease）；② **原子兜底**（`MarkRunningWithCap`）——认领事务内先对任务行
  `SELECT ... FOR UPDATE` 串行化同任务全部认领方，再计数、再 CAS 置位；跨 agent/worker/进程均不会超发（修正 batch 13 登记的
  "并行宽度无平台侧限流"边界；跨进程竞态现由任务行锁覆盖，进程级条纹互斥仍用于落账簿记）。
- 认领落败（他人先得或并发度已满）一律视为 `claimed=false`，agent 路径补偿释放预插 lease 并尝试下一步骤。
- 上限不影响重试授权豁免与 fail-fast 语义；`running` 步骤被租约过期回收回 pending 后释放名额。

### 3.8 拓扑信任门禁：执行链路只消费 verified（adr-huawei-native-first-sync W4）

- Execution 模块自身**不读取** CMDB 关系边；拓扑影响执行的唯一链路是：告警接入 → matcher 资产归属（资源 → 应用）→ Runbook 推荐/执行目标。归属判定是该链路上的拓扑消费门禁。
- **归属硬门禁**：沿 `depends_on` 反向边推导权威应用归属时，只消费信任级 **≥T3（verified）** 的边——门槛常量化在匹配循环内，**不可配置关闭**（ADR 决策 5 纪律底线）。`manual`（默认 T4）/`cloud_sync`（默认 T3）/编织 verified（`ai_weave` T3）可参与归属；编织 inferred（T1）/hypothesis（T0）与 `ai_auto` 名称级边一律不得写入权威归属，因此永远不会影响执行目标选择。
- T1/T2 边只能产生"候选归属"（告警详情展示"归属待确认"并带级别出处），绝不写入告警权威应用字段；hypothesis（T0）边在归属语义中不存在（候选通道也不进入）。
- 门禁行为由 `internal/asset/application/matcher_weave_gate_test.go` 四场景矩阵钉扎（verified 驱动归属/inferred 仅候选/hypothesis 双通道排除/空级别兜底 T0）。

## 4. 任务与步骤模型

ExecutionTask 主要字段：

- 身份与来源：id、name、source_type、source_id。
- 操作与目标：operation_type、target_type、target_id、target_name、environment。
- 风险与状态：risk_level、status、execution_mode、dispatch_status。
- 参数与计划：parameters、rollback_plan、dry_run。
- Runbook：runbook_template_id、runbook_snapshot、runbook_name（由 snapshot 派生）。
- Agent：medium_id、agent_id、lease_id、command_spec_id。
- 结果：result_summary、error_message。
- 人员与时间：created_by、confirmed_by、executed_by、created_at、confirmed_at、started_at、finished_at。
- 审批：approval_id（批次 L5c，high/critical 创建时自动提交的审批单 ID；无审批任务为空串——DTO 以 omitempty 输出）。
- 编排：max_parallel（批次 L5f，任务级并发度上限，0=不限；DTO 以 omitempty 输出）。

ExecutionStep 主要字段：

- id、task_id、step_order、name、action_type、status（`pending/running/success/failed/skipped`，`skipped` 自批次 L5e 起）。
- runbook_step_id 或 command_spec_id。
- parameters/arguments、risk_level、dry_run/dry_run_supported、rollback_plan、timeout_seconds。
- output、error_message、started_at、finished_at。
- 编排控制（批次 L5d/L5e，全部为展开期物化快照，模板后续修改不影响历史任务）：`continue_on_fail`（失败容忍声明）、
  `attempt`（执行轮次，从 1 起，历史行按 1）、`condition`（闭集声明式条件，只读展示，空则省略）。迁移 0113/0114/0115。

公开 DTO 不直接返回数据库自增 ID。Runbook 历史任务使用创建时 snapshot，模板后续更新不改变历史任务。

## 5. HTTP API

### 5.1 创建任务

`POST /api/executions/tasks`，权限 `app:executions:create`。

普通模拟任务示例：

```json
{
  "name": "重启 payment-service",
  "source_type": "alert",
  "source_id": "alert-001",
  "operation_type": "restart",
  "environment": "prod",
  "parameters": { "grace_period_s": 30 },
  "rollback_plan": { "description": "如异常持续，回滚到上一版本" },
  "risk_level": "medium"
}
```

可提供 runbook_template_id 和 dry_run，此时 operation_type 可省略，由模板补充。source_type=alert 时 source_id 必填、状态必须 processing，缺省名称、目标和环境可从告警补充。

成功响应：

```json
{
  "task_id": "task-001",
  "status": "pending_confirm",
  "risk_level": "medium",
  "confirm_url": "/executions?task_id=task-001"
}
```

普通 alert 任务创建后写 execution_created；Agent 创建路径当前不写该时间线，见专项契约差距。

**审批门禁（批次 L5c）**：最终风险 high/critical 时创建响应 `status` 为 `pending_approval`
且不带 confirm_url（审批通过前无确认入口）；响应另含 `approval_id`。审批提交失败则创建整体失败
（任务不落库）。change 来源豁免见 §3.1.2。创建者可在审批中心跟踪/撤回审批单；
审批状态展示要求见工程需求 §4.5.3 确认页语义。

#### Agent 模式与自动介体选择（批次 N2，2026-12-07）

`execution_mode=agent` 创建时必须提供 `command_spec_id`；`medium_id` **可选**：

- 指定 `medium_id`：维持显式校验路径（介体存在、启用、类型/caps/allowed_command_ids 匹配规格）；批次 J4 起同路径叠加维度相干性校验（见下）。
- 缺省 `medium_id`：平台自动选择介体。过滤规则——介体启用；类型在规格 `medium_types` 内且 `allowed_command_ids`/`capabilities` 满足；风险解析不突破 `max_risk_level`；介体下存在 `online`、未禁用且有空余槽位（`free_slots>0`）的 agent；批次 J4 起叠加维度组合匹配。**确定性排序**：维度精确命中数多者优先 → 健康 `online` 优先 → 空余槽位多者优先 → 创建时间早者优先。

**维度组合匹配（批次 J4）**：创建入参 `environment`（既有，此前只参与风险解析）与新增可选 `region`/`network_zone` 共同构成维度约束。逐维度规则：**约束为空不过滤；约束非空时，介体同名字段为空视为通配（维度未标注，保持历史行为）仍可命中，非空则必须精确相等**。显式 `medium_id` 路径同样校验：介体维度与任务约束冲突（双方非空且不等）返回 409/412 如实失败——显式选择不豁免相干性，防止"prod 任务落 dev 介体"的 incoherent 组合。排序时精确命中（双方非空且相等）的维度数多者优先，显式标注维度的介体优先于通配介体。迁移注意：存量全空维度介体不受任何约束过滤，行为与 J4 前一致；运维为介体补标维度后即获得隔离效果，无需停机迁移。
- 无任何匹配介体：返回 `412 FAILED_PRECONDITION`，错误文案带逐介体排除原因（如 `no online agent`、`no free slots`、`risk exceeds max_risk_level`），不做静默降级。
- 自动选择决策写预留审计动作 `execution_medium/select`（task 维度，含候选数/排除原因/命中介体/槽位），创建审计 `medium_selection` 字段同步留痕。
- 巡检建议转执行共用同一选择逻辑：其 `medium_id` 同样可选（批次 N2 起 handler 不再 required），前端转执行对话框默认「自动选择（推荐）」。

### 5.2 列表与详情

- `GET /api/executions/tasks`：page/page_size/status/source_type/source_id/keyword/environment（批次 L4c 全局维度）。注意 `environment` 精确匹配的语义边界：执行任务的 environment 来自介体/创建输入，是目标基础设施环境而非业务线维度的严格归属——作为业务环境近似值参与顶栏切换器过滤，business_line/cluster 维度对执行不适用（adr-global-context-switcher 决策 1.4 矩阵如实登记）。
- `GET /api/executions/tasks/:task_id`：返回 `{ "task": {}, "steps": [] }`。

**数据范围（批次 Z4b 起，批次 G3 调整）**：静态 RBAC 之上叠加对象级收窄，列表、详情与写动作同一谓词：

```text
可见 = source_type <> 'alert'（非告警来源全员可见——批次 G3 决策：
        手动/AI 会话/巡检来源任务无告警归属载体，跨人协作面不收窄）
    OR 本人创建（created_by = 当前用户）
    OR（source_type = 'alert' 且来源告警在 owner_team 派生链内）
```

告警派生腿与告警模块完全同构（`labels.account_id` 直连 + `asset_resource` 兜底，见 alert-contract §8.1/8.2）。范围语义细节：

- **非告警来源全员可见（批次 G3）**：manual / ai_conversation / inspection 来源任务不参与数据范围过滤——它们没有告警归属载体，团队间协作（接手确认、观察执行进展）是有意放开的协作面；创建者腿对非告警来源冗余但仍保留（告警来源任务的创建者可见性不变）。此决策取代 Z4b 的"非创建者不可见他人非告警来源任务"严格语义。
- **创建者腿与团队归属无关**：仅非 team 类型范围（department/region/tag/custom）的用户告警派生腿不存在，但本人创建的执行始终可见——与告警严格空集语义不同，这是有意的：创建者腿是归属事实而非团队派生。
- 详情对象级判定：**任务不存在返回 404 先于范围拒绝 403**（与告警详情/证据详情同一先例）；范围外 403 `PERMISSION_DENIED` 不返回任务字段。
- **写动作对象级收窄（批次 G2 起）**：confirm/reject/execute/rollback（发起/确认/放弃）与详情同一谓词——用户态写动作先经存在性装载（404）再经范围判定（403）后才进入状态机 CAS；范围外用户不得经写动作间接读取或变更告警来源任务。平台内部回调（`RecordExecutionTimelineEvent` 等无用户身份链路）不经过本闸门。
- all/无范围用户不过滤；解析器错误 fail-closed 返回错误不放行；平台内部调用（runbook 推荐确认、AI 会话执行链等无操作者身份的路径）不经过本过滤。

### 5.3 确认或拒绝

`POST /api/executions/tasks/:task_id/confirm`，权限 `app:executions:confirm`。

确认：

```json
{ "confirm": true, "confirm_text": "CONFIRM" }
```

仅 pending_confirm → pending_execute；Agent 任务同时进入 pending_dispatch。

拒绝：

```json
{ "confirm": false }
```

仅 pending_confirm → cancelled，不要求 CONFIRM，并写 reject 审计。重复确认、重复拒绝或非法状态返回错误。

**确认时介体覆盖（批次 J4）**：确认请求可携带可选 `medium_id`，在确认同时改派执行介体——对齐"用户确认页 medium_id 优先于自动选择"的既定选择顺序：

```json
{ "confirm": true, "confirm_text": "CONFIRM", "medium_id": "med-prod-jumpbox-02" }
```

- 适用范围：**仅 execution_mode=agent、单步骤、非 Runbook 展开的任务**（Runbook 展开任务介体由步骤 selector/物化步骤决定，跨介体 DAG 不适用整体改派；其余模式/形态携带 medium_id 返回 400 `INVALID_ARGUMENT`）。
- 校验：介体存在、启用、类型/caps/allowed_command_ids 匹配任务 command_spec；介体 `max_risk_level` 不突破任务**既有** risk_level（确认不重估风险——风险在创建时已分类并展示给确认人，覆盖只改派执行位置）；维度相干性同 §5.1（介体非空维度与任务 environment/region/network_zone 冲突则 412 如实失败，错误文案指明冲突维度）。
- 簿记：任务 `medium_id` 与唯一步骤的 `medium_id` 同事务内随状态流转一并更新；确认审计 payload 携带 `medium_override`（原介体/新介体/任务既有 risk_level）。
- 不携带 `medium_id` 时行为与 J4 前完全一致。

### 5.4 同步模拟执行

`POST /api/executions/tasks/:task_id/execute`，权限 `app:executions:execute`。

- 仅 pending_execute 可执行。
- execution_mode=agent 返回 FAILED_PRECONDITION，必须由 Agent 领取。
- 普通任务 pending_execute → running，串行执行步骤。
- 任一步失败则任务 failed，后续步骤保持 pending；全部成功任务 success。声明 `continue_on_fail` 的步骤失败被容忍：
  步骤如实 failed、后续步骤继续，任务可判 success（摘要带容忍计数，批次 L5d）。条件表达式在模拟模式不求值（§3.6）。
- 无步骤、读取步骤失败或步骤持久化失败不能把任务标记为成功。
- alert 来源写 execution_started/finished。

### 5.5 回滚编排（批次 8）

`POST /api/executions/tasks/:task_id/rollback`——发起回滚，权限 `app:executions:rollback`。
仅 failed 且 execution_mode=agent 任务可发起；事务物化逆序回滚步骤并转 rollback_pending。
响应携带覆盖清单供确认前知情核对：

```json
{
  "task": { "id": "task-001", "status": "rollback_pending" },
  "executable_steps": [{ "step_id": "step-1", "name": "扩容", "step_order": 1, "executable": true, "description": "恢复副本数" }],
  "advisory_steps": [{ "step_id": "step-2", "name": "只读诊断", "step_order": 2, "executable": false, "description": "只读无需回滚" }]
}
```

错误语义：非 failed/非 agent/零可执行/spec 校验失败 → FAILED_PRECONDITION（fail-closed）；重复发起 → 非法流转。

`POST /api/executions/tasks/:task_id/rollback/confirm`——`{"confirm_text":"CONFIRM"}`，rollback_pending → rollback_running，dispatch 回 pending 等 lease。

`POST /api/executions/tasks/:task_id/rollback/cancel`——rollback_pending → failed，pending 回滚步骤事务删除，可重新发起。

### 5.6 查询任务日志

`GET /api/executions/tasks/:task_id/logs?step_id=<step_id>`，权限 `app:executions:read`。

step_id 必填，返回指定任务和步骤的 Agent 日志条目，包含 stream、sequence、**attempt**、content、truncated、redacted、observed_at。
排序 `(attempt, sequence)`：重试后同一步骤的多轮日志按轮次分组，**历史轮次日志保留**；`sequence` 是 per-stream 计数
（stdout/stderr 各自从 1 起）且每个租约重新计数，因此**不能**单独作为全局顺序或去重键。

### 5.7 失败步骤手动重试（批次 L5d）

`POST /api/executions/tasks/:task_id/steps/:step_id/retry`，权限 `app:executions:confirm`。语义全文见 §3.5。

```json
{ "confirm_text": "CONFIRM" }
```

- `confirm_text`：medium/high/critical 风险任务必填且大小写敏感，缺失/不符 → 400 `INVALID_ARGUMENT`；low 风险可省略（空体 `{}`）。
- 成功返回 `{ "task": {...}, "steps": [...] }`（任务 `running`，目标步骤 `pending` 且 `attempt` 已+1）。
- 错误：任务不存在/步骤不存在 → 404；范围外 → 403（404 先于 403，同 G2 写动作口径）；任务非 `failed`、步骤非未容忍的 failed 正向步骤、
  模拟模式任务、命令规格已禁用/缺失/参数不可渲染 → 412 `FAILED_PRECONDITION`；步骤已被并发复位 → CAS 落败返回非法流转。
- 重试后租约/adapter worker 按常规调度该步骤；执行结果走既有 `ReportResult`/adapter 落账路径。

### 5.x 日志实时流（2026-12-06，W2a）

`GET /api/executions/tasks/:task_id/logs/stream?step_id=<step_id>`，权限 `app:executions:read`（与快照查询同权）。`text/event-stream`：每条日志一个 `data: <LogEntryDTO JSON>` 帧，15s `: ping` 注释心跳，`X-Accel-Buffering: no` 禁代理缓冲。**语义**：无 DB 通知机制，服务端 1s 轮询游标增量推送；连接建立即从头重放该步骤全部既有日志（含历史重试轮次），后续增量追加；任务到达终态（success/failed/cancelled）且日志排空后服务端主动关闭流。客户端断开（ctx 取消）即刻退出。**游标语义（批次 L5d 修复）**：服务端以已推送 `log_id` 集合去重——此前按"sequence 单调游标"去重，而 sequence 是 per-stream 计数，会静默丢弃后到的低序号行（如 stdout 已推到 10 后到达的 stderr 第 4 行），重试新轮次的前几行同理。**消费方式**：GET 走 fetch ReadableStream 读取（cookie 认证自动携带，与 chat 流式同构；不用 EventSource）。前端 TaskLogViewer 默认实时订阅，按 `(attempt, sequence, stream)` 去重防重放叠行并在多轮时显示轮次分隔，可关闭实时回退手动刷新。错误以 `event: error` 帧下发（HTTP 状态已 200，无法改码）。

## 6. Runbook 与 Alert 关系

Runbook 非 Agent 路径：

1. 校验 processing、模板 enabled 和步骤。
2. 校验模板/步骤 schema，合并默认与用户参数。
3. 生成多步骤、保存 snapshot、聚合风险。
4. 写 execution_created 和 create_from_runbook 审计。
5. 确认/执行后写 execution_started/finished。

普通 alert 模拟任务时间线：

| 场景 | 事件 | 关键 payload |
| --- | --- | --- |
| 创建 | `execution_created` | execution_id、operation_type、risk_level、dry_run、Runbook 信息 |
| 开始 | `execution_started` | execution_id、operation_type |
| 完成 | `execution_finished` | execution_id、status、result_summary/error |

时间线写入为业务旁路，失败记 Warn，不回滚已创建或已执行任务。审计 `resource_type=execution`、`resource_id=task_id`；普通 alert 创建还写 `resource_type=alert`、`action=execution_create`。

## 7. 数据与完整性

| 迁移 | 作用 |
| --- | --- |
| `0011` | exec_task / exec_step 与基础权限 |
| `0012` | Runbook snapshot、多步参数、风险、dry-run、rollback、timeout |
| `0022` | Agent/Medium/Command Spec/Lease/Log Stream 及任务扩展 |
| `0112` | `exec_task.approval_id`（批次 L5c 审批门禁） |
| `0113` | 批次 L5d：`runbook_step/exec_step.continue_on_fail`、`exec_step.attempt`、`exec_log_stream.attempt` |
| `0114` | 批次 L5e：`runbook_step/exec_step.condition_expr`（JSONB 闭集条件，空对象=无条件） |
| `0115` | 批次 L5f：`runbook_template/exec_task.max_parallel`（0=不限） |

应用层完整性：

- CreateWithSteps 在同一事务创建任务和步骤。
- 创建前至少一步，step.task_id 必须等于 task.task_id。
- StepRepository.Create 拒绝父任务不存在的孤儿步骤。
- `(task_id, step_order)` 唯一。
- Execute 对无步骤任务落 failed，不允许零步骤成功。
- **GORM 持久化纪律（批次 L5b/L5d 复发的同类缺陷）**：① 全量更新一律 map 写法（struct `Updates` 跳过零值）；
  ② `Create` 不得对带 `default:true` 的 bool 字段传 Go 零值 false——GORM 会静默替换为 true。`exec_command_spec.enabled`、
  `exec_medium.enabled`、`runbook_template.enabled` 以及后续审计发现的 `ai_provider`、`alert_source`、`integration_account`、
  `asset_match_rule`、`asset_db_direct_credential`、`inspection_policy`、`kb_category` Go 模型均已去掉 `default` 标签
  （DB 默认值由迁移 DDL 提供，应用层恒显式赋值），`create_default_value_test.go` 与各模块插入绑定测试钉扎；
  此前"创建即禁用"在真实 PG 上落库为 enabled=true（L5b 默认禁用控制失效）；
  ③ `UpdateStatusIf` 只持久化 diff 键集，新增的 mutator 写字段必须同步补 diff 键（批次 L5c 补 finished_at/error_message，L5d 补 result_summary）。
- 重试事务 `ResetStepAndTransition` 与带上限认领 `MarkRunningWithCap` 为 PG 路径，fake 仓储单测无法证明 SQL 行为，
  集成测试在有 PG 的环境运行（`orchestration_controls_test.go`，无库自动 skip）。

## 8. 前端实现

`/executions` 支持列表筛选、详情、步骤输出、CONFIRM、拒绝（confirm=false，2026-12-07 起）、同步执行、Runbook/dry-run 展示和 task_id 深链；步骤日志经 TaskLogViewer SSE 实时流展示（W2a）。批次 L5d–L5f：步骤表抽取为 `ExecutionStepsTable.vue`，呈现依赖/条件/失败容忍/执行轮次/跳过原因与并发度上限，并在 failed 任务的未容忍失败步骤行提供「重试」入口（`StepRetryAction.vue`，medium 及以上风险弹 CONFIRM 对话框）；日志查看器在多轮时按轮次分隔。Runbook 模板编辑器新增失败容忍勾选、条件表达式 JSON 输入与并发度上限；移动/删除步骤时同步重映射 `depends_on` 与条件里的步骤序号引用。Medium/Agent/Command Spec 管理页在 `/executions/resources`（见 execution-agent 契约 §10）。

当前未提供 Agent 任务创建表单（创建入口在告警详情、巡检建议与 AI 助手）、租约/自动匹配专门视图。`web/src/api/execution.ts` 封装任务 CRUD/confirm/reject/execute；日志、Medium、Command Spec 和 Agent 字段由 `web/src/api/execution-resources.ts` 封装。Execution 前端 Vitest 目前仅有 API 载荷级测试（`web/src/api/execution.spec.ts` 钉住 confirm/reject 请求体），无组件级覆盖。

## 9. 验证覆盖

### 单元与 HTTP 测试

现有覆盖状态机、风险、重复确认/执行、非 processing、无步骤、Runbook 多步、snapshot、时间线、持久化和 Handler 权限。Command argv、schema 和输出脱敏另有测试。
批次 L5d–L5f 新增：`pkg/stepcond`（语法闭集/拒绝矩阵/求值/错误可观测）、`domain/dag_orchestration_test.go`（失败容忍、skipped 依赖、重试授权豁免、
条件 fail-closed、并发截取、回滚序裁剪）、`application/orchestration_controls_test.go`（agent 回执全链：容忍/重试/并行失败逐个重试/条件跳过级联/
落账失败可恢复/并发上限与原子兜底/日志轮次/日志流游标/展开物化与拒绝）、`http/step_retry_handler_test.go`、runbook 模板编排声明与 `depends_on` 往返回归。

### E2E 的实际范围

- `e2e-execution.ps1`：processing alert、restart pending_confirm、CONFIRM、模拟 success、execution_created/started/finished；confirm=false 拒绝流转 cancelled 及 cancelled 后重复确认报错（2026-12-07 起）。
- `e2e-runbook.ps1`：Runbook 多步 dry-run 模拟闭环。
- Agent 脚本只覆盖专项契约列出的 fake 控制面路径。
- `e2e-execution-agent.ps1` 批次 L5d–L5f 段：Runbook 模板声明 continue_on_fail/条件/max_parallel 经 API 回显（含依赖图往返不丢失）、
  非法条件 400、失败容忍任务 success、条件跳过、failed 步骤重试 CONFIRM 门槛与权限矩阵——脚本已编码，活体执行留 dev。

核心脚本不覆盖 low 风险、步骤失败、任务日志查询、adapter、完整前端或真实执行。测试和脚本存在不代表本轮已执行通过。
