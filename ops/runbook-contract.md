# Runbook 处置预案工程契约（Execution Phase 2）

本文档定义 Runbook 模板化处置的当前接口和实现边界。Runbook 负责模板、推荐和向 Execution 提供可执行快照，不直接执行真实动作。Execution 状态机、确认和执行代理分别见 `execution-contract.md`、`execution-agent-contract.md`。

## 1. 当前实现状态

| 能力 | 状态 | 边界 |
| --- | --- | --- |
| 模板与结构化步骤 | 已落地 | 创建、分页、详情、全量更新、软停用；至少一个步骤 |
| 告警推荐 | 已落地 | 启用模板按匹配分、风险、更新时间排序；推荐 API 不限制告警状态 |
| Runbook 生成多步任务 | 已落地 | 仅非 Agent 的模拟执行路径展开模板，保存 snapshot |
| 风险与人工确认 | 已落地 | low 为 pending_execute，其余为 pending_confirm；用户只能提高风险 |
| Dry-run | 已落地 | 任务 dry_run 与步骤 dry_run_supported 共同决定有效 dry-run |
| 前端模板管理 | 已落地 | 列表、详情、启停、新建/编辑（全量步骤替换）与删除（软停用）UI 均落地（2026-12-07 起） |
| Command Spec / medium_selector | 已落地（v1） | migration 0076 起步骤携带两字段；Agent 展开见 execution-agent 契约 |
| 步骤依赖 / 跨介体 DAG | 已落地（批次 13，2026-12-10） | migration 0097 起步骤携带 `depends_on`（step_order 序引用）；跨介体编排与并行 DAG 调度语义见 execution-agent 契约专节 |

非目标仍包括图形化编排器、多级审批、自动无人工确认执行，以及由 Runbook 直接调用云 API/K8s/SSH。

## 2. 数据模型与迁移

migration：`0012_init_runbook.up.sql` 建表；`0076_runbook_step_command_spec.up.sql` 新增 `command_spec_id`/`medium_selector`。

步骤字段语义（0076 起）：

- `command_spec_id`：引用 `exec_command_spec` 业务 ID（跨上下文弱引用，无外键；存在性在 Agent 展开时校验）。空串 = 该步骤不可 Agent 展开。
- `medium_selector`：JSON 对象 `{medium_type, environment, region, network_zone, capabilities[]}`（`region`/`network_zone` 为批次 J4 新增维度），全空对象 `{}` 表示不指定。写入时结构校验：`medium_type` 非空必须是契约枚举（jumpbox/target_host/kubernetes_pod/cloud_run_command/database_readonly），`capabilities` 依赖 `medium_type` 非空；`medium_selector` 非空时同步骤必须携带 `command_spec_id`。维度匹配语义（批次 J4，对齐 execution-contract §5.1）：逐维度约束为空不过滤；约束非空时介体同名字段为空视为通配可命中、非空必须精确相等；展开匹配排序为维度精确命中数多者优先 → online 优先 → medium_id 字典序。
- `continue_on_fail`（批次 L5d，migration 0113）：布尔，失败容忍声明——该步骤失败不阻断下游、不触发 fail-fast、不使任务判失败（失败仍如实呈现）。默认 false。语义全文见 `ops/execution-contract.md` §3.5。
- `condition`（批次 L5e，migration 0114 列 `condition_expr`）：闭集声明式条件表达式 JSON 对象，空/省略=无条件执行。语法闭集（`all/any/not` + 叶子 `{path,op,value}`，path 限 `steps.<序号>.status|output.<字段>`，op 限 `eq/neq/lt/lte/gt/gte/contains/exists`）与求值语义见 `ops/execution-contract.md` §3.6，实现单一来源 `pkg/stepcond`。**写入期校验**：语法非法、或引用了本步骤传递依赖祖先之外的步骤（并行分支/后继/自身/不存在）一律 400；模板无任何 `depends_on` 声明时祖先按 legacy 线性链（全部更小序步骤）判定。条件只影响调度，永不进入命令构造。
- `depends_on`（批次 13，migration 0097 起）：int 数组，元素为**同模板步骤 step_order**（序引用——模板 step_id 是服务端生成 UUID，作者编写时无法引用；展开时重映射为物化步骤 ID）。写入时校验：未知序/自引用/重复/环全部拒绝。空数组语义按模板整体分两种：模板内无任何声明时按 step_order 合成线性链（legacy 桥，行为与批次 13 前等价）；有声明时未声明步骤为根（并行入口）。前端编辑器为逗号分隔序号输入。

| 表/字段 | 说明 |
| --- | --- |
| `runbook_template` | 模板、enabled、operation_type、risk_level、匹配条件、parameter_schema、rollback_plan |
| `runbook_step` | step_order、action_type、risk_level、dry_run、parameter/default schema、rollback_plan、timeout_seconds |
| `exec_task.runbook_template_id` | 创建任务使用的模板业务 ID |
| `exec_task.runbook_snapshot` | 创建时的模板与步骤快照，后续模板更新不回写 |
| `exec_task.dry_run` | 任务是否按 dry-run 模拟 |
| `exec_step.runbook_step_id` | 来源步骤业务 ID |
| `exec_step.parameters/risk_level/dry_run/rollback_plan/timeout_seconds` | 展开后的步骤字段 |

`0012` 同时种子 HighCPU + pod + prod 的三步 `Restart service and verify` 模板及 Runbook 权限。

模板字段：

- 模板：name、description、enabled、operation_type、risk_level、match_alert_name、match_resource_type、match_environment、parameter_schema、rollback_plan、`max_parallel`（批次 L5f，migration 0115：任务级并发度上限，0=不限，合法 0..32，超出 400；创建执行任务时快照，模板后续修改不影响在途任务；语义见 `ops/execution-contract.md` §3.7）。
- 步骤：step_order、name、action_type、risk_level、dry_run_supported、default_dry_run、parameter_schema、default_parameters、rollback_plan、timeout_seconds、`command_spec_id`、`medium_selector`（后两者语义见上文"步骤字段语义（0076 起）"）、`depends_on`、`continue_on_fail`、`condition`（响应与请求同形，**详情响应必须回显 `depends_on`/`continue_on_fail`/`condition`**）。

**批次 L5d 修复的存量缺陷（如实登记）**：模板详情/创建响应的步骤 DTO 此前声明了 `depends_on` 字段却从未赋值，详情永远不返回依赖。后果：前端编辑表单依赖输入回显为空，「读详情→回传保存」的全量步骤替换会把整张依赖图清空——DAG 模板被静默退化成 legacy 线性链，改变执行语义且无任何报错。现已回显并有往返回归测试（`orchestration_controls_test.go`）；前端编辑器同批在移动/删除步骤时同步重映射 `depends_on` 与条件里的序号引用。

**`enabled` 缺省语义（批次 L5d）**：创建/更新请求省略 `enabled` 按 `false`（禁用）处理。此前 GORM `Create` 会把零值 false 静默替换为带 `default:true` 标签的 true，导致"创建即禁用"的模板在真实 PG 上落库即启用；现已移除 Go 模型的 default 标签，创建行为与请求一致。需要启用须显式传 `enabled:true`（前端表单默认即为 true）。

## 3. 统一响应与权限

成功响应沿用 `code/message/trace_id/data`，成功码为字符串 `OK`。列表为 PageData，默认 page=1、page_size=20，最大 100。

| 路由 | 权限 | 当前语义 |
| --- | --- | --- |
| `GET /api/runbooks/templates` | `app:runbooks:read` | 分页、keyword、enabled 筛选 |
| `GET /api/runbooks/templates/:template_id` | `app:runbooks:read` | 模板与有序步骤 |
| `POST /api/runbooks/templates` | `app:runbooks:create` | 同事务创建模板和至少一个步骤 |
| `PUT /api/runbooks/templates/:template_id` | `app:runbooks:update` | 全量更新模板并替换全部步骤 |
| `DELETE /api/runbooks/templates/:template_id` | `app:runbooks:delete` | 软停用 enabled=false，不是物理删除 |
| `GET /api/runbooks/recommendations?alert_id=` | `app:runbooks:read` | 推荐启用模板，不直接创建任务 |

未登录返回 401，权限不足返回 403。路由使用静态 RBAC；告警 processing 约束由 Execution 创建任务时另行校验。

## 4. 模板管理语义

### 4.1 创建与更新

创建和更新均要求：

- name、operation_type、risk_level 合法，且至少一个步骤。
- 每个步骤 name、action_type、risk_level 合法，step_order ≥ 1。
- timeout_seconds 未提供或小于等于 0 时默认 300。
- 模板与步骤使用事务写入；更新采用全量步骤替换。

前端启停流程会先读取完整详情，再回传模板和步骤，避免只传 enabled 导致空步骤被拒绝。其他调用方更新时也必须提供完整步骤集合。

### 4.2 删除与历史任务

DELETE 只把 enabled 设置为 false：

- 不再参与推荐和新的执行创建。
- 已存在的执行任务、runbook_snapshot、时间线和审计保留。
- 不物理删除模板和步骤。

`GetForExecution` 会拒绝 disabled 模板和无步骤模板。

## 5. 推荐契约

`GET /api/runbooks/recommendations?alert_id=<alert_id>` 返回 `{ "items": [] }`，每项包含：

| 字段 | 说明 |
| --- | --- |
| `template_id` | 模板业务 ID |
| `name` / `description` | 模板展示信息 |
| `operation_type` / `risk_level` | 操作类型与风险 |
| `matched_reason` | 命中的匹配维度或 wildcard |
| `steps_count` | 当前模板步骤数 |
| `dry_run_supported` | 至少一个步骤支持 dry-run |
| `parameter_schema` | 任务参数 schema |

匹配与排序：

- 环境精确匹配：1000；资源类型精确匹配：100；告警名精确匹配：10；名称包含式模糊匹配：1。
- 空 match 字段为通配；非空字段不匹配则排除。
- 依次按匹配分降序、模板风险升序、更新时间降序。

**状态边界**：推荐 API 只要求告警存在，不限制 new/acknowledged/processing/recovered 等状态。前端只在 processing 显示创建入口，Execution 后端在创建任务时再次强制 processing，不能只依赖前端按钮。

推荐会尝试写 `resource_type=alert`、`action=runbook_recommend` 审计，payload 包含 alert_id 和推荐数量；审计失败不阻断推荐。

## 6. Runbook 创建执行任务

`POST /api/executions/tasks` 在既有字段上接受：

```json
{
  "source_type": "alert",
  "source_id": "alert-001",
  "runbook_template_id": "tpl-001",
  "dry_run": true,
  "parameters": {
    "service_name": "payment-service",
    "replicas": 3
  }
}
```

处理顺序：

1. source_type=alert 时告警必须为 processing，并补充环境、目标资源等缺省字段。
2. 模板必须 enabled 且至少一步；operation_type 未提供时使用模板 operation_type。
3. 校验模板 parameter_schema。
4. 按 step_order 逐步合并 default_parameters 与用户 parameters，用户值覆盖默认值，再校验步骤 parameter_schema。
5. 生成 exec_step，保留 runbook_step_id、action_type、risk_level、dry_run、rollback_plan、timeout_seconds。
6. 保存创建时的 runbook_snapshot，后续模板更新不影响历史任务。
7. 写 execution_created 时间线和 create_from_runbook 审计；确认/执行后回写 execution_started/finished。

### 6.1 风险

任务风险取以下最大值：

- 操作默认风险。
- 模板风险。
- 各步骤风险。
- prod 环境下 script/command/custom 至少 medium。
- 用户 override。

用户 override 只能提高风险，降低返回 INVALID_ARGUMENT。low → pending_execute；medium/high/critical → pending_confirm。low 仍需调用 Execution 执行入口，不是创建后自动执行。

### 6.2 Dry-run

有效步骤 dry-run 为：

```text
task.dry_run && step.dry_run_supported
```

支持 dry-run 的步骤由模拟器输出 dry_run 标记；不支持的步骤保留 `skipped_real_execution`。`default_dry_run` 会保存在模板和 snapshot 中，但当前不会脱离任务 dry_run 单独触发模拟，不能把它解释为默认自动执行 dry-run。

### 6.3 Command Spec / Agent（v1 已落地，批次 3.4）

步骤引用示例：

```json
{
  "action_type": "command",
  "command_spec_id": "cmd_linux_disk_usage",
  "medium_selector": {
    "medium_type": "jumpbox",
    "environment": "prod",
    "capabilities": ["linux.command.readonly"]
  },
  "parameters": { "mount_point": "/" }
}
```

migration 0076 起步骤携带 `command_spec_id`/`medium_selector`（结构校验见 §2）。`execution_mode=agent` 且携带 `runbook_template_id` 时，Execution 侧按模板展开多步 Agent 任务：每步必须携带 `command_spec_id` 且 spec 存在并 enabled，介体选择器在展开时自动匹配，DAG 依赖编排；~~同介体约束，跨介体编排显式失败~~ **批次 13（2026-12-10）解除**：步骤 `depends_on`（step_order 序引用，migration 0097）+ 跨介体 DAG 已落地。详细展开语义、失败边界和审计见 `ops/execution-agent-contract.md` 的 Runbook→Agent 部分与跨介体 DAG 专节。

## 7. 前端实现

- `/runbooks`：分页列表、关键字搜索、模板详情和启停；新建/编辑/删除 UI 已落地（2026-12-07 起）——`TemplateFormDrawer` 复用同一表单：编辑模式先拉取完整详情回填再全量替换步骤（契约 §4.1）；步骤编辑器支持增删、上下移动（step_order 按位置重排）、动作/风险枚举、超时、dry-run 标记、command_spec_id 与结构化 medium_selector（类型/环境/能力逗号分隔），JSON 字段（schema/默认参数/回滚计划）提交前按对象校验；medium_selector 非空必须填 command_spec_id、capabilities 依赖 medium_type（表单拦截，对齐 0076 写入校验）。删除经 popconfirm 明示软停用语义。
- 告警详情：processing 时显示推荐处置入口，选择模板后填写可选任务名、dry-run 和 JSON object 参数。
- dry-run 默认开启，只有推荐结果至少一步支持时显示开关；参数 JSON 必须是 object，数组/标量/非法 JSON 不提交。
- 创建任务后进入 Execution 确认/执行页面，Runbook 页面不直接执行。
- ~~当前没有独立 Runbook 前端 Vitest~~ 2026-12-07 起 `runbookFormLogic.spec.ts` 覆盖表单纯逻辑（JSON 解析/medium_selector 联动校验/载荷组装/步骤排序），组件级交互测试仍未覆盖。

## 8. 审计动作

| resource_type | action | 语义 |
| --- | --- | --- |
| `runbook` | `runbook_create` / `runbook_update` / `runbook_delete` | 模板创建、更新、软停用 |
| `runbook` | `runbook_enable` / `runbook_disable` | enabled 状态变化时在 update 之外追加 |
| `alert` | `runbook_recommend` | 推荐数量与 alert_id |
| Execution Task | `create_from_runbook` | 从模板创建执行任务 |

Runbook 审计均为 best-effort，失败不回滚模板变更、推荐或任务创建。审计不记录 secret、Token 或未脱敏参数。

## 9. 错误与边界

| code | 典型场景 |
| --- | --- |
| `INVALID_ARGUMENT` | 空步骤、非法枚举/schema、disabled 模板、非 processing 告警、降低风险 |
| `UNAUTHENTICATED` | 未登录或 token 无效 |
| `PERMISSION_DENIED` | 缺少 Runbook/Execution 权限 |
| `NOT_FOUND` | 模板或告警不存在 |
| `ALREADY_EXISTS` | 业务唯一键冲突 |
| `UNAVAILABLE` | Runbook loader、AlertReader 或 Execution 依赖未装配 |

## 10. 验证覆盖

### 单元与 HTTP 测试

- 模板创建、全量更新、软停用、空步骤和禁用模板拒绝。
- 匹配、通配、模糊名称、推荐结果、风险和 snapshot 源数据。
- Create/推荐 Handler、权限拒绝、无效参数。
- Execution 单测另覆盖多步生成、风险、dry-run、snapshot 持久化和时间线。

### E2E 的实际范围

`scripts/e2e-runbook.ps1` 覆盖：

1. 创建或复用 processing 告警；
2. 推荐并选择模板；
3. 创建 prod medium 多步 dry-run 任务，状态 pending_confirm；
4. 检查多步与 runbook metadata；
5. CONFIRM 后 pending_execute，模拟执行 success；
6. 首步 dry_run 标记；
7. execution_created/started/finished 时间线。

脚本不覆盖模板 CRUD E2E、非 processing 拒绝、low 风险、步骤失败、完整前端交互、Command Spec 或 Runbook→Agent。测试和脚本存在不代表本轮已执行通过，实际验收需单独记录日期、环境和结果。
