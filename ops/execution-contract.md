# Execution 执行任务工程契约

本文档定义 Execution 任务、步骤、风险、确认/拒绝、同步模拟执行和告警时间线的当前契约。Runbook 展开见 `runbook-contract.md`，Agent 控制面见 `execution-agent-contract.md`。

## 1. 当前实现状态

| 能力 | 状态 | 边界 |
| --- | --- | --- |
| 任务创建与查询 | 已落地 | 来源 alert/manual/ai_conversation/inspection；alert 创建必须 processing |
| 风险与确认 | 已落地 | low 直达 pending_execute，其余 pending_confirm；CONFIRM 大小写敏感 |
| 拒绝 | 已落地 | confirm=false 将 pending_confirm 转为 cancelled；前端详情操作区提供"拒绝"按钮（2026-12-07 起，二次确认模态框明示终态后果） |
| 同步模拟执行 | 已落地 | 顺序执行步骤，失败停止；不调用真实 SSH/K8s/云 API |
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
| `POST /api/executions/tasks/:task_id/rollback` | `app:executions:rollback` |
| `POST /api/executions/tasks/:task_id/rollback/confirm` | `app:executions:rollback` |
| `POST /api/executions/tasks/:task_id/rollback/cancel` | `app:executions:rollback` |
| `POST /api/executions/tasks/:task_id/execute` | `app:executions:execute` |

用户路由在静态 RBAC 之上，自批次 Z4b 起叠加任务数据范围过滤（见 §5.2）；批次 G2 起范围校验覆盖**读路径与写动作**（列表/详情/确认/拒绝/执行/回滚同一谓词，写动作 404 先于 403）。Medium、Command Spec 和 Agent 路由权限见专项契约，不能笼统写成所有 Agent 接口都要求用户 Bearer。

## 3. 领域枚举与状态机

### 3.1 任务状态

| 状态 | 说明 |
| --- | --- |
| `pending_confirm` | 中高风险，等待确认或拒绝 |
| `pending_execute` | 低风险直进或已确认；Agent 任务此时才可被 lease |
| `running` | 正在执行步骤 |
| `success` / `failed` | 终态 |
| `cancelled` | confirm=false 拒绝后的终态 |
| `rollback_pending` | 回滚已发起待确认（批次 8）；回滚步骤已物化但不可调度 |
| `rollback_running` | 回滚确认后执行中；Agent 可 lease 回滚相位步骤 |
| `rolled_back` / `rollback_failed` | 回滚终态；rollback_failed 需人工介入，不重试 |

```text
create(low)                    -> pending_execute
create(medium/high/critical)   -> pending_confirm
pending_confirm + CONFIRM      -> pending_execute
pending_confirm + confirm=false -> cancelled
pending_execute + execute      -> running
running + all steps success    -> success
running + any step failure     -> failed

# 回滚链路（批次 8）
failed           + POST rollback          -> rollback_pending（事务物化逆序回滚步骤）
rollback_pending + POST rollback/confirm  -> rollback_running（CONFIRM 文本）
rollback_pending + POST rollback/cancel   -> failed（放弃；pending 回滚步骤事务删除，可重发）
rollback_running + 全部回滚步骤成功        -> rolled_back
rollback_running + 任一回滚步骤失败        -> rollback_failed
```

没有 pending_execute/running 的通用取消接口。回滚为一次性：rolled_back/rollback_failed 终态后不可再发起。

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
  pending 步骤天然不可调度（无 skipped 状态，如实登记）。回滚步骤继承其正向步骤的介体（语义必然——撤销动作必须发生在原执行介体上；批次 13 起按步骤 medium_id 物化，与跨介体 DAG 兼容）。
- **放弃语义**：rollback_pending 可放弃回 failed——pending 回滚步骤事务删除（从未执行无证据损失，
  审计行保留全轨迹），放弃后可重新发起。
- **权限**：`app:executions:rollback`（migration 0093 种子，admin）独立于 confirm——回滚是真实生产操作。
- **审计**：`rollback_initiate/rollback_confirm/rollback_cancel`（resource_type=execution）。
- 边界：非 agent 模式不支持（模拟步骤无真实效果可撤销）；rollback_failed 为人工介入终态。


### 3.2 来源类型

| 来源 | 当前用途 |
| --- | --- |
| `alert` | 告警处置，必须 processing，模拟路径回写时间线 |
| `manual` | API/Agent 手工任务 |
| `ai_conversation` | AI 助手生成待确认执行计划 |
| `inspection` | Inspection Recommendation 转执行 |

### 3.3 操作类型与风险

支持 restart、scale、script、runbook、command、custom。`diagnose` 不是当前任务 operation_type；Command Spec 的 action_type=diagnose 会生成 operation_type=command 的 Agent 任务。

风险为 low/medium/high/critical：

- restart/scale/custom 默认 medium。
- script/runbook 非 prod 默认 low，prod 默认 medium。
- Runbook 叠加模板、步骤和 prod command/script/custom 风险。
- Agent 叠加 Medium 类型、max_risk_level、Spec 和环境风险。
- 用户 override 只能提高，降低返回 INVALID_ARGUMENT。

### 3.4 执行模式

- `simulated`：默认，使用同步模拟执行。
- `agent`：确认后由 Agent lease/log/result，不能调用同步 execute。
- `adapter`：平台直连模式已落地（批次 9/11/12）——创建时由介体类型派生（cloud_run_command→adapter，其余→agent），调度不经 agent lease 而由平台 worker 直联执行；未经真实环境联调，验收边界见 execution-agent-contract.md 各专节。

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

ExecutionStep 主要字段：

- id、task_id、step_order、name、action_type、status。
- runbook_step_id 或 command_spec_id。
- parameters/arguments、risk_level、dry_run/dry_run_supported、rollback_plan、timeout_seconds。
- output、error_message、started_at、finished_at。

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
- 任一步失败则任务 failed，后续步骤保持 pending；全部成功任务 success。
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

step_id 必填，返回指定任务和步骤的 Agent 日志条目，包含 stream、sequence、content、truncated、redacted、observed_at。

### 5.x 日志实时流（2026-12-06，W2a）

`GET /api/executions/tasks/:task_id/logs/stream?step_id=<step_id>`，权限 `app:executions:read`（与快照查询同权）。`text/event-stream`：每条日志一个 `data: <LogEntryDTO JSON>` 帧，15s `: ping` 注释心跳，`X-Accel-Buffering: no` 禁代理缓冲。**语义**：无 DB 通知机制，服务端 1s 轮询游标增量推送；连接建立即从头（sequence 0）重放该步骤全部既有日志，后续增量追加；任务到达终态（success/failed/cancelled）且日志排空后服务端主动关闭流。客户端断开（ctx 取消）即刻退出。**消费方式**：GET 走 fetch ReadableStream 读取（cookie 认证自动携带，与 chat 流式同构；不用 EventSource）。前端 TaskLogViewer 默认实时订阅，sequence 去重防重放叠行，可关闭实时回退手动刷新。错误以 `event: error` 帧下发（HTTP 状态已 200，无法改码）。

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

应用层完整性：

- CreateWithSteps 在同一事务创建任务和步骤。
- 创建前至少一步，step.task_id 必须等于 task.task_id。
- StepRepository.Create 拒绝父任务不存在的孤儿步骤。
- `(task_id, step_order)` 唯一。
- Execute 对无步骤任务落 failed，不允许零步骤成功。

## 8. 前端实现

`/executions` 支持列表筛选、详情、步骤输出、CONFIRM、拒绝（confirm=false，2026-12-07 起）、同步执行、Runbook/dry-run 展示和 task_id 深链；步骤日志经 TaskLogViewer SSE 实时流展示（W2a）。Medium/Agent/Command Spec 管理页在 `/executions/resources`（见 execution-agent 契约 §10）。

当前未提供 Agent 任务创建表单（创建入口在告警详情、巡检建议与 AI 助手）、租约/自动匹配专门视图。`web/src/api/execution.ts` 封装任务 CRUD/confirm/reject/execute；日志、Medium、Command Spec 和 Agent 字段由 `web/src/api/execution-resources.ts` 封装。Execution 前端 Vitest 目前仅有 API 载荷级测试（`web/src/api/execution.spec.ts` 钉住 confirm/reject 请求体），无组件级覆盖。

## 9. 验证覆盖

### 单元与 HTTP 测试

现有覆盖状态机、风险、重复确认/执行、非 processing、无步骤、Runbook 多步、snapshot、时间线、持久化和 Handler 权限。Command argv、schema 和输出脱敏另有测试。

### E2E 的实际范围

- `e2e-execution.ps1`：processing alert、restart pending_confirm、CONFIRM、模拟 success、execution_created/started/finished；confirm=false 拒绝流转 cancelled 及 cancelled 后重复确认报错（2026-12-07 起）。
- `e2e-runbook.ps1`：Runbook 多步 dry-run 模拟闭环。
- Agent 脚本只覆盖专项契约列出的 fake 控制面路径。

核心脚本不覆盖 low 风险、步骤失败、任务日志查询、adapter、完整前端或真实执行。测试和脚本存在不代表本轮已执行通过。
