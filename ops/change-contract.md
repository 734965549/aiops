# 变更与发布管理契约

> 模块：`internal/change`（批次 W4b 落地）。变更单是发布动作的统一治理对象：审批、计划、回滚、验证、报告全生命周期留痕。

## 1. 核心语义

- 状态机：

```text
draft -> pending_approval -> approved -> scheduled -> releasing -> verifying -> done
                                        |             |             |
                                        v             v             v
                                     cancelled     rolled_back   rolled_back
```

- `pending_approval -> draft`（审批拒绝/撤回打回，可修改后重新提交）。
- `done / rolled_back / cancelled` 均终态。
- 审批中的变更**冻结**：编辑与手动流转均拒绝（`FAILED_PRECONDITION`）；状态推进只能由审批 listener 完成。
- `releasing/verifying` 不可直接 cancel——必须先回滚（进行中的变更不能凭空消失）。
- 提交审批前置条件：`release_plan` 与 `rollback_plan` 均非空。
- 变更类型：`normal/standard/emergency`；风险等级沿用 `low/medium/high/critical`。

## 2. 权限

| 权限码 | 用途 |
| --- | --- |
| `app:changes:read` | 列表/详情/时间线 |
| `app:changes:write` | 创建/编辑/提交审批/生命周期流转/变更报告 |

审批决定本身走 `app:approvals:approve`（审批引擎契约）。

## 3. 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/changes` | 分页列表：`status/change_type/risk_level/application_id/keyword/mine=true` |
| POST | `/api/changes` | 创建变更（draft） |
| GET | `/api/changes/{change_id}` | 详情（含 timeline 事件流） |
| PUT | `/api/changes/{change_id}` | 编辑（仅 draft） |
| POST | `/api/changes/{change_id}/submit-approval` | 提交审批：`{approver_ids?}`，状态进 pending_approval 并绑定 approval_id |
| POST | `/api/changes/{change_id}/transition` | 生命周期流转：`{status, message?}` |
| POST | `/api/changes/{change_id}/report` | 写入变更报告（done/rolled_back 后） |

`scheduled_at` 使用 RFC3339 格式。`resource_ids` 为逗号分隔业务 ID 列表（v1 简建模）。

## 4. 审批衔接

- `submit-approval` 经审批引擎创建审批单（object_type=change），审批链长度由风险等级决定。
- 审批终态回推：approved -> `approved`；rejected/cancelled -> `draft`。
- 陈旧事件防护：仅当变更处于 `pending_approval` 且审批单 ID 匹配时才回推。

## 5. 数据模型

表 `change_request` / `change_event`（迁移 0084）。对外只暴露业务 ID `change_id`；timeline 为变更自身事件流（created/submit_approval/approved/scheduled/.../done/rolled_back）。
