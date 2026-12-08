# Ticket 工单与协同契约

> 2026-12-08 批次 W2 落地（greenfield `internal/ticket`）。需求来源：`docs/AI运维平台项目工程需求文档.md` §4.8。
> 统一响应结构 `code/message/trace_id/data`，成功码 `"OK"`；错误语义遵循全局契约。

## 1. 范围与诚实边界

- 落地：工单 CRUD、分类/优先级、负责人指派、参与人/关注人、状态机流转、评论（v1 不可变）、多态关联（alert/resource/execution/change/incident）、操作审计、静态 RBAC。
- 未落地（后续批次）：E2E 脚本（W2e）、附件上传、AI 生成处理复盘（W3 事件复盘联动时评估）（需求提及但 v1 不含——对象存储依赖未建）、工单通知联动、数据范围过滤（静态 RBAC 与 inspection 同口径）。

## 2. 数据模型（migration 0081）

- `ticket`：ticket_id（业务 ID）、title、description、category（general/alert/change/incident/problem）、priority（low/medium/high/critical）、status、creator_id/name、assignee_id/name、resolved_at/closed_at。
- `ticket_participant`：唯一索引 (ticket_id, user_id, role)，role ∈ participant/watcher。
- `ticket_comment`：comment_id 业务 ID；v1 创建后不可编辑/删除（审计可信）。
- `ticket_link`：唯一索引 (ticket_id, object_type, object_id)，幂等关联。

## 3. 状态机

```text
open -> in_progress -> resolved -> closed
open -> closed（直接关闭）
in_progress -> open（退回未开始）
resolved -> in_progress（驳回重开，清除 resolved_at）
closed 为终态：拒绝一切状态/内容变更（412 FAILED_PRECONDITION）
```

- 同态转换非法；未知状态值 400。
- resolved 写入 resolved_at；closed 写入 closed_at；重开清除 resolved_at。
- closed 工单仍可评论（事后复盘记录不属于状态变更）。

## 4. API 目录（前缀 `/api/tickets`，全部受保护）

| 方法/路径 | 权限 | 语义 |
| --- | --- | --- |
| `GET /` | `app:tickets:read` | 分页列表；过滤 status/category/priority/assignee_id/creator_id/keyword（title+description ILIKE）/`mine=true`（当前用户创建/负责/参与任一命中） |
| `POST /` | `app:tickets:write` | 创建；category 默认 general、priority 默认 medium；创建者自动成为 participant |
| `GET /:id` | `app:tickets:read` | 聚合详情：工单 + participants + comments + links |
| `PUT /:id` | `app:tickets:write` | 编辑标题/描述/分类/优先级；closed 拒绝（412） |
| `POST /:id/transition` | `app:tickets:write` | 状态流转 `{status}`；非法转换 412 |
| `POST /:id/assign` | `app:tickets:assign` | 指派负责人 `{assignee_id, assignee_name}`；负责人自动成为 participant；closed 拒绝 |
| `POST /:id/comments` | `app:tickets:write` | 评论 `{content}`；空内容 400 |
| `POST /:id/participants` | `app:tickets:assign` | 添加参与人/关注人 `{user_id, display_name, role}`；幂等 |
| `DELETE /:id/participants/:user_id?role=` | `app:tickets:assign` | 移除参与人/关注人 |
| `POST /:id/ai-summary` | `app:tickets:write` | AI 一键摘要（批次 W2d）：类型 b 模型结构化单发，输入为标题/描述/状态/参与人/关联/评论时间线；输出纯文本三段以内不落库（易失视图）；无启用模型 503、空输出 503；审计 `ai_summary` 只记动作与输入规模不含输出全文 |
| `POST /:id/links` | `app:tickets:write` | 关联对象 `{object_type, object_id}`；类型白名单 alert/resource/execution/change/incident；幂等 |
| `DELETE /:id/links/:object_type/:object_id` | `app:tickets:write` | 解除关联；不存在 404 |

## 5. 审计

资源类型 `ticket`；动作目录：`create`/`update`/`transition`/`assign`/`comment`/`add_participant`/`remove_participant`/`add_link`/`remove_link`。payload 只含业务字段（标题/状态/对象 ID），无敏感内容。写入 best-effort 与平台口径一致。

创建入口（2026-12-08，W2d）：告警详情动作区「创建工单」按告警事实预填标题/描述/优先级（severity p0→critical/p1→high/其他→medium），创建成功自动建立 alert 关联并跳转工单列表；可见性按状态口径与动作区一致，RBAC 服务端强制。详情抽屉「AI 摘要」按钮调 `:id/ai-summary` 展示结果。

前端 `/tickets` 已落地（2026-12-08）：列表/筛选/我的工单/新建弹窗/详情抽屉（状态流转按钮按状态机可用项渲染、指派、关联对象管理、评论）。

## 6. 权限种子（migration 0081）

`app:tickets:read`/`write`/`assign` 三权限，admin 角色默认绑定；资源名 `tickets`。
