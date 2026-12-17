# Ticket 工单与协同契约

> 2026-12-08 批次 W2 落地（greenfield `internal/ticket`）。需求来源：`docs/AI运维平台项目工程需求文档.md` §4.8。
> 统一响应结构 `code/message/trace_id/data`，成功码 `"OK"`；错误语义遵循全局契约。

## 1. 范围与诚实边界

- 落地：工单 CRUD、分类/优先级、负责人指派、参与人/关注人、状态机流转、评论（v1 不可变）、多态关联（alert/resource/execution/change/incident）、操作审计、静态 RBAC、数据范围过滤（批次 G1，见 §9）、E2E 脚本（W2e）、事件通知（批次 X2，见 §7）、AI 摘要（W2d）与 AI 处理复盘（批次 X3，不落库易失视图）、附件上传/下载/删除（批次 X4 本地存储 v1；dev/prod compose 默认启用，空目录配置仍可关闭，见 §8）。
- 未落地（后续批次）：无。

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
| `POST /:id/ai-postmortem` | `app:tickets:write` | AI 处理复盘（批次 X3）：同一类型 b 模型端口结构化单发，输入在摘要事实基础上含解决/关闭时间；输出 markdown 四段式（事件经过/根因分析/处置过程/改进措施）不落库（易失视图，是否沉淀知识库由人决定）；输入截断策略：最多最近 30 条评论、单条评论限 300 字符，截断在输入尾部如实标注；无启用模型 503、空输出 503；审计 `ai_postmortem` 记动作/输入规模/截断标记，不含输出全文 |
| `POST /:id/links` | `app:tickets:write` | 关联对象 `{object_type, object_id}`；类型白名单 alert/resource/execution/change/incident；幂等 |
| `DELETE /:id/links/:object_type/:object_id` | `app:tickets:write` | 解除关联；不存在 404 |
| `POST /:id/attachments` | `app:tickets:write` | 附件上传（批次 X4）：multipart 字段 `file`；扩展名白名单（.log/.txt/.md/.csv/.json/.yaml/.yml/.png/.jpg/.jpeg/.gif/.webp/.zip/.tar/.gz/.tgz，大小写不敏感），可执行文件与脚本一律拒绝；单文件默认 10MB 上限（`ticket.attachment_max_bytes` 可配）超限 413；closed 工单拒绝上传（412）但历史附件仍可下载；存储未配置 503 |
| `GET /:id/attachments` | `app:tickets:read` | 附件元数据列表（storage_path 不对外暴露） |
| `GET /:id/attachments/:attachment_id/download` | `app:tickets:read` | 流式下载，文件名经 RFC 5987 编码；closed 工单允许（复盘证据可查阅）；跨工单引用他人 attachment_id 一律 404（不泄露存在性侧信道） |
| `DELETE /:id/attachments/:attachment_id` | `app:tickets:read`（路由基线）+ 服务内判定 | 删除：uploader 本人或 write 权限持有者可删（write 经授权链软校验，校验服务异常按无权限 fail-closed）；元数据与文件双删，文件删除失败不阻断但如实审计 `file_removed` |

## 5. 审计

资源类型 `ticket`；动作目录：`create`/`update`/`transition`/`assign`/`comment`/`add_participant`/`remove_participant`/`add_link`/`remove_link`。payload 只含业务字段（标题/状态/对象 ID），无敏感内容。写入 best-effort 与平台口径一致。

创建入口（2026-12-08，W2d）：告警详情动作区「创建工单」按告警事实预填标题/描述/优先级（severity p0→critical/p1→high/其他→medium），创建成功自动建立 alert 关联并跳转工单列表；可见性按状态口径与动作区一致，RBAC 服务端强制。详情抽屉「AI 摘要」按钮调 `:id/ai-summary` 展示结果；「AI 复盘」按钮调 `:id/ai-postmortem` 以安全最小 markdown 渲染（复用 ai-assistant `markdownLite`，先转义无原始 HTML 注入）展示，「存为知识库草稿」将复盘经 sessionStorage 一次性传递到知识库新建编辑器预填（批次 X3：内容最长约 800 字不宜放 URL query；读取后即清除，入库与否由人在编辑器中决定——人工策划原则）。

前端 `/tickets` 已落地（2026-12-08）：列表/筛选/我的工单/新建弹窗/详情抽屉（状态流转按钮按状态机可用项渲染、指派、关联对象管理、评论）。

## 6. 权限种子（migration 0081）

`app:tickets:read`/`write`/`assign` 三权限，admin 角色默认绑定；资源名 `tickets`。

## 7. 事件通知（批次 X2，2026-12-08）

工单生命周期事件经 Notification 模块发送（Ticket 定义端口、Notification 实现，方向同 inspection 先例）：

| 事件 | source_type | 时机 |
| --- | --- | --- |
| 工单创建 | `ticket_created` | `POST /` 成功落库后 |
| 状态流转 | `ticket_transitioned` | `POST /:id/transition` 成功流转后（内容含真实 from→to） |
| 负责人指派 | `ticket_assigned` | `POST /:id/assign` 成功更新后 |

- **绑定方式**：平台级配置 `notification.ticket_events_channel_id` / `notification.ticket_events_template_id`（Viper，默认空=不发送），与告警/执行事件同一全局配置绑定先例。工单是 ad-hoc 对象、无 inspection policy 那样的 per-object 绑定载体，故不采用 per-policy 绑定——若未来需要按类别/优先级分流，须先修订本节。
- **事件范围 v1**：评论不通知（高频低价值）；参与人/关注人增删、关联增删、编辑不通知（语义弱、噪音大于价值）。
- **噪音控制**：工单为低频人工驱动事件，不做告警 firing/recovered 式去重——每次事件发送一条。
- **best-effort**：未绑定通道、未装配端口或发送失败均不影响工单主链路；失败语义体现在通知发送记录本身（`notification_message` failed + 自动重试 worker 可接管），不写工单审计。
- **模板变量**：`ticket_id/title/category/priority/status/actor/creator_name/assignee_name`。

附带修复（同批）：`transition` 审计载荷的 `from_status` 此前在状态赋值后读取、与 `to_status` 恒相等（审计事实失真）——已改为变更前捕获，存量审计行不回溯修正。

## 8. 附件存储（批次 X4，2026-12-08）

**架构**：文件本体存本地磁盘（`ticket.attachment_dir` 配置根目录），数据库 `ticket_attachment` 只存元数据与相对路径（migration 0092）。存储相对路径以 `ticket_id/attachment_id.ext` 组织，不带原始文件名——文件名注入无法改变存储位置。

**安全防线**：
- 路径逃逸防护：拒绝绝对路径、开头分隔符、盘符/UNC、`..` 段与越出根目录的解析结果（跨平台一致，`attachment_storage_test.go` 钉住）。
- 文件名输入校验（批次 X8，活体验收修复）：multipart 文件名含 `/` 或 `\` 一律 400 拒绝——不做静默 `path.Base` 归一化（契约语义是拒绝而非裁剪；存储路径本就不含原始文件名，此为纯输入校验语义）。 实现注意（X9）：Go multipart 的 `FileHeader.Filename` 已被 `filepath.Base` 清洗，且 `mime.ParseMediaType` 按 RFC 2045 反转义会吃掉反斜杠——校验必须基于 Content-Disposition 的**未反转义原始扫描**（`attachments_rawfilename_test.go` 钉住正斜杠/反斜杠/盘符各形态）。
- 超限 413 的完整语义（批次 X8 修复）：除附件自身上限外，全局 `server.max_request_body_bytes`（默认同为 10MB）在 multipart 开销下通常**先于**附件 cap 触发；表单解析阶段与流式读取中段两种截断形态统一映射 413，不出现 400/500。
- 写入流式限长：超过上限截断读取并清理半成品（`.part` 临时文件原子 Rename 落位，下载方不会读到半成品）。
- 下载文件名 RFC 5987 百分号编码——不注入原始字节进 header。

**诚实边界（必须周知）**：
- **单实例语义**：多实例部署时各实例只持有本机副本，附件不一致；未挂持久卷时容器重建/宿主机清理文件即失且不可恢复。生产级对象存储（S3/OBS）适配器为后续切片，`AttachmentStorage` 端口已隔离介质差异。
- **配置语义**：`ticket.attachment_dir` 空即功能关闭，上传/下载端点 503（诚实降级）；构造失败降级关闭记 Warn 日志，不阻断进程启动。2026-12-17 起 `configs/config.example.yaml` 与 dev/prod compose 默认配置本地目录并挂命名卷，单实例开箱可用；显式置空仍可关闭。
- 存储根目录权限 0750 + 服务账户隔离是部署侧防线；符号链接层级的完整防护依赖部署侧不放置恶意链接（威胁模型内为低危——写入路径由服务端 ID 生成，用户不控制目录结构）。
- 工单无删除语义，附件行不级联清理；附件删除为显式动作（uploader 或 write 持有者）。

**审计动作**：`attachment_upload`（attachment_id/filename/size_bytes）、`attachment_delete`（attachment_id/filename/file_removed）——均不含文件内容。

## 9. 数据范围（批次 G1 起）

静态 RBAC 之上叠加对象级收窄，列表、详情、全部写动作（更新/流转/指派/评论/参与人/关联）、附件操作与 AI 摘要/复盘同一谓词：

```text
可见 = 无 alert 类型链接（无告警归属载体的协同对象全员可见——对齐批次 G3
        非告警来源执行同口径：跨人协作面不收窄）
    OR 本人相关（creator / assignee / participant / watcher——协同关系腿，工单特有）
    OR 任一 alert 链接的告警在 owner_team 派生链内
```

语义细节：

- **谓词设计对照**（execution-contract §5.2）：工单与执行任务同为协同对象。无 alert 链接的工单 ↔ 非告警来源执行任务（无归属载体，全员可见）；有 alert 链接的工单 ↔ 告警来源执行任务（归属链收窄），差异只在协同关系腿——工单是多人协作载体，creator/assignee/participant/watcher 的显式协作关系必须始终保有访问权（execution 无对应物，只有创建者腿）。
- **告警派生腿**与 alert/execution 模块完全同构（`labels.account_id` 直连 + `asset_resource` 兜底，见 alert-contract §8.1）；多个 alert 链接时任一命中即可见。
- **链接即收窄**：为工单补充 alert 链接会把可见性从"全员"收窄为"相关方+归属团队"——这是有意的安全方向（链接后工单内容通常承载该告警的处置细节，不得经工单侧门泄露给告警范围外用户）；解除全部 alert 链接即恢复全员可见。
- **404 先于 403**：对象不存在返回 404，存在但范围外返回 403 `PERMISSION_DENIED` 且不返回工单字段；范围判定前先完成存在性装载（remove_participant/remove_link 此前不做存在性装载，G1 一并补齐）。
- 仅非 team 类型范围（department/region/tag/custom）的用户告警派生腿不成立——无 alert 链接的工单仍全员可见，有 alert 链接的仅剩协同关系腿。
- all/无范围用户不过滤；解析器错误 fail-closed 返回错误不放行；todo 待办聚合按操作者本人身份经同一过滤链路（`AssigneeID` 与数据范围叠加）；无操作者身份的平台内部路径不经过本过滤。
- 附件可见性与所属工单同一谓词（列表/下载/上传/删除各端点独立判定）；AI 摘要/复盘的范围闸门先于工单全文取证——AI 输入携带工单全文，不得先取证后拒绝。
