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
- 错误语义（批次 Y1 起 application 翻译层）：变更不存在 `NOT_FOUND`(404)、非法类型/风险等级 `INVALID_ARGUMENT`(400)、非法状态流转 `FAILED_PRECONDITION`(412)；此前未翻译路径一律 500 的缺陷已修复。

## 2. 权限

| 权限码 | 用途 |
| --- | --- |
| `app:changes:read` | 列表/详情/时间线 |
| `app:changes:write` | 创建/编辑/提交审批/生命周期流转/变更报告 |

审批决定本身走 `app:approvals:approve`（审批引擎契约）。

## 3. 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/changes` | 分页列表：`status/change_type/risk_level/application_id/keyword/mine=true/business_line/environment/cluster`（后三者为全局维度快照精确匹配，migration 0111） |
| POST | `/api/changes` | 创建变更（draft） |
| GET | `/api/changes/{change_id}` | 详情（含 timeline 事件流） |
| PUT | `/api/changes/{change_id}` | 编辑（仅 draft） |
| POST | `/api/changes/{change_id}/submit-approval` | 提交审批：`{approver_ids?}`，状态进 pending_approval 并绑定 approval_id |
| POST | `/api/changes/{change_id}/transition` | 生命周期流转：`{status, message?}` |
| POST | `/api/changes/{change_id}/report` | 写入变更报告（done/rolled_back 后） |
| POST | `/api/changes/{change_id}/analyze-risk` | AI 风险分析（批次 W4e）：结构化输入单发，结论存 `ai_risk_analysis` |

`scheduled_at` 使用 RFC3339 格式。`resource_ids` 为逗号分隔业务 ID 列表（v1 简建模）。

维度快照字段（`business_line/environment/cluster`，adr-global-context-switcher 决策 1.2）：

- 创建/编辑时从 `application_id` 关联应用**拷贝快照**，不接受请求体手工指定；snapshot 语义——应用后续改维度不回溯历史变更单。
- 无应用可解析或应用自身该维度为空时落哨兵值 `unknown`（存储值永不为空串——空串在任何筛选下不可见等于静默消失）；`unknown` 与真实值同等参与精确匹配，不伪造归属。
- 维度解析的系统级错误使写入失败而非静默写 `unknown`（防腐蚀筛选语义）。

## 3.1 发布步骤编排（批次 W4c）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| PUT | `/api/changes/{change_id}/steps` | 整体替换步骤定义：`{steps: [{name, batch_label?, pause_before?, runbook_template_id?, target_type?, target_id?, target_name?}]}`；仅 draft/approved/scheduled 可定义 |
| POST | `/api/changes/{change_id}/steps/{step_no}/complete` | 完成当前 active 步骤并推进下一步 |
| POST | `/api/changes/{change_id}/steps/{step_no}/resume` | 人工恢复 pause_before 暂停的步骤（前置步骤必须全部完成，禁止跳步） |

编排语义：

- 进入 `releasing` 时第一步自动激活（pause_before 首步除外，需人工 resume）。
- 携带 `runbook_template_id` 的步骤激活即生成 Execution 任务（`source_type=change`，风险等级继承变更——high/critical 在执行侧强制 `pending_confirm`，执行闭环不被编排绕过）。
- `pause_before` 步骤不会自动激活——灰度观察语义：人工确认前一批次无恙后 resume。
- 进入 `verifying` 的前置条件：存在步骤时须全部 done/skipped。
- 步骤完成/恢复均写事件时间线与审计。

## 4. 审批衔接

- `submit-approval` 经审批引擎创建审批单（object_type=change），审批链长度由风险等级决定。
- 审批终态回推：approved -> `approved`；rejected/cancelled -> `draft`。
- 陈旧事件防护：仅当变更处于 `pending_approval` 且审批单 ID 匹配时才回推。

## 5. 数据模型

表 `change_request` / `change_event`（迁移 0084）。对外只暴露业务 ID `change_id`；timeline 为变更自身事件流（created/submit_approval/approved/scheduled/.../done/rolled_back）。

## 6. AI 风险分析（批次 W4e）

- 输入证据（结构化、可查证，缺失维度如实标注"无数据"，不臆造依赖拓扑/负载指标）：
  - 变更事实：类型/申报风险/应用/版本/关联资源/发布计划/回滚方案/验证清单
  - 同应用历史变更：总数/回滚次数/回滚率（变更模块自有的真实数据）
  - 应用当前活跃告警数（new/acknowledged/processing；平台无 firing 状态，firing 是接入侧概念）
- 模型：类型 b 结构化单发（与工单摘要同一先例，不经用户工具权限网关）。
- 结论存于 `ai_risk_analysis` + `ai_risk_analyzed_at`，写 `risk_analyzed` 事件与审计。
- 可用时机：draft/pending_approval（审批决策前的风险参考）。

## 7. 发版事件接入（规划，**未实现**）

> 实施做法见 `docs/ai-landing/phase-3-change-relation.md` 步骤 12。落地前不得当作可用接口。

- 目的：自动记录"谁在什么时间发了什么版本"，供 AI 排障对齐时间线。
- 与变更单的区别：变更单管审批和流程；发版事件只记录事实，不需要审批，可用 `change_id` 关联。
- 为什么不用变更单补录：`finished_at` 由状态流转写入，不能填写过去的时间；`draft` 又不会被当作诊断证据。
- 计划数据来源：优先由平台只读拉取 CodeArts 流水线执行记录；推送接口为可选补充。
- 计划接口：`POST /api/changes/release-events/ingest/:source_id`（令牌鉴权，可选）、`POST /api/changes/release-events`（手工补录，`app:changes:write`）、`GET /api/changes/release-events`（`app:changes:read`）。
- 幂等键：`source_id + external_id`；状态只能前进。
- 边界：不接收代码内容、环境变量和密钥；AI 不能触发发版或回滚。
