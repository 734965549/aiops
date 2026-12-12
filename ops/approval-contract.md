# 审批引擎契约

> 模块：`internal/approval`（批次 W4a 落地）。平台级共享审批能力——变更/高风险执行等对象统一经审批引擎流转，各模块不私造审批语义。

## 1. 核心语义

- 状态机：`pending -> approved | rejected | cancelled`（三者均终态）。
- 审批链：按风险等级生成步骤快照——`critical` 两级、`low/medium/high` 单级（多级扩展在 W5）。
- 步骤未指定审批人（`approver_id` 为空）为开放审批：任何持 `app:approvals:approve` 权限者可决定；指定审批人时必须本人操作。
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

## 4. 与 Execution pending_confirm 的关系

- `pending_confirm` 是执行模块自身的**操作确认**语义（CONFIRM 文本确认），管"人是否确认要跑这个动作"。
- 审批引擎管"这个动作是否被授权放行"。W4c 起，高风险变更关联的执行任务在审批通过前不得进入 `pending_execute`——衔接由变更状态机保证（变更 approved 才可 schedule/release），而非修改执行状态机本身。
