# 审批引擎契约

> 模块：`internal/approval`（批次 W4a 落地）。平台级共享审批能力——变更/高风险执行等对象统一经审批引擎流转，各模块不私造审批语义。

## 1. 核心语义

- 状态机：`pending -> approved | rejected | cancelled`（三者均终态）。
- 审批链：按风险等级生成步骤快照——`critical` 两级、`low/medium/high` 单级（多级扩展在 W5）。
- 步骤未指定审批人（`approver_id` 为空）为开放审批：任何持 `app:approvals:approve` 权限者可决定；指定审批人时必须本人操作。
- **四眼守卫（批次 L5c，execution 对象专属）**：object_type=execution 的审批单，申请人本人不得审批任何步骤（Decide 返回 `PERMISSION_DENIED`）——开放审批不再允许自审 execution 对象。change/ticket 对象行为不变（既有边界如实登记：开放审批下自审仍可行，全域推广待复评）。运维后果：单管理员部署中 admin 自建 high/critical 执行任务无法自批，须第二审批身份；逃生舱=申请人撤回审批单。
- 幂等：同一对象（`object_type + object_id`）存在 pending 审批时拒绝重复提交（`ALREADY_EXISTS`）。
- 对象衔接：引擎不反向依赖业务模块。对象方实现 `DecisionListener` 端口由装配层注册，审批终态进程内同步回推；listener 失败不阻塞审批主流程（对象方需具备补偿查询能力）。
- 错误语义（批次 Y1 起 application 翻译层）：审批单不存在 `NOT_FOUND`(404)、非法对象类型 `INVALID_ARGUMENT`(400)、已终态/非法流转 `FAILED_PRECONDITION`(412)、非当前步骤审批人 `PERMISSION_DENIED`(403)；此前未翻译路径一律 500 的缺陷已修复。

## 2. 权限

| 权限码 | 用途 |
| --- | --- |
| `app:approvals:read` | 列表/详情 |
| `app:approvals:write` | 提交/撤回 |
| `app:approvals:approve` | 审批决定 |

## 3. 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/approvals` | 分页列表：`status/object_type/object_id/keyword/mine=true/todo=true`；`todo` 过滤当前用户待审批（当前步骤审批人匹配或开放审批且 status=pending） |
| POST | `/api/approvals` | 提交审批：`{object_type, object_id, title, reason?, risk_level?, approver_ids?}` |
| GET | `/api/approvals/{approval_id}` | 详情（含 steps） |
| POST | `/api/approvals/{approval_id}/decide` | 审批决定：`{approve: bool, comment?}` |
| POST | `/api/approvals/{approval_id}/cancel` | 申请人撤回（仅 pending，仅申请人本人） |

object_type ∈ `change/execution/ticket`；risk_level ∈ `low/medium/high/critical`（缺省 medium）。

## 4. 与 Execution 状态机的衔接

- `pending_confirm` 是执行模块自身的**操作确认**语义（CONFIRM 文本确认），管"人是否确认要跑这个动作"；审批引擎管"这个动作是否被授权放行"——两层语义不合并。
- **批次 L5c 起执行状态机直接接线**：high/critical 风险执行任务创建自动提交审批单（object_type=execution）并进入新状态 `pending_approval`；审批终态经 DecisionListener 回推——approved → pending_confirm（仍须 CONFIRM）、rejected/cancelled → cancelled。change 来源执行任务豁免（变更侧已审批）。全语义见 `ops/execution-contract.md` §3.1.2。
- W4c 变更侧衔接不变：变更 approved 才可 schedule/release；change 模块是引擎首个对象方先例（提交端口+listener 回推 draft/approved）。
