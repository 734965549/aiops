# Notification 契约

> Notification 限界上下文（2026-12-05 落地 v1，批次 3.5）：通知通道、模板、发送记录。
> 不直接耦合巡检/告警业务，其他上下文经 application 端口以命令方式调用。

## 1. 范围与诚实边界

| 能力 | 状态 | 说明 |
| --- | --- | --- |
| 通用 Webhook 通道 | 已落地 | 自定义 JSON POST `{title, content, timestamp}`，2xx 成功 |
| 企业微信机器人 | 已落地 | markdown 消息，errcode!=0 视为失败；未经真实机器人验收（留 dev） |
| 钉钉/飞书 | 已实现（2026-12-07） | 钉钉 markdown / 飞书 text 机器人 POST；errcode/code 业务失败显式判定；错误文案不回显 endpoint；加签验证已支持（HMAC-SHA256，密钥经 secret_ref 配置，见 §5 interim 语义）；真实机器人验收留 dev |
| 邮件 | 已实现（2026-12-07） | SMTP/STARTTLS 与 SMTPS 隐式 TLS；endpoint 协议 `smtp(s)://[user:pass@]host[:port]?from=..&to=..`（凭据级敏感）；PLAIN 认证；RFC 2047 主题编码；错误文案不回显 endpoint；协议级测试覆盖明文/认证路径，STARTTLS/TLS 升级路径留 dev 真实服务器验收 |
| Slack | 已实现（2026-12-07） | Slack Incoming Webhook 文本消息；HTTP 200 且 body 为 `ok` 才算成功（`channel_not_found` 等配置类失败显式判定）；错误文案不回显 endpoint 与上游 body；真实 workspace 验收留 dev |
| 发送语义 | 同步直发 + 自动重试 worker | 失败即 failed 记录；自动重试 worker 已于 2026-12-07 落地，2026-12-17 起单实例默认启用（见 §4）；手动重发走原记录、attempts 累计 |
| 通道凭据保护 | 已落地 | endpoint（bot URL 本身即凭据）列表/详情仅输出 `endpoint_masked`（scheme+host 可见）+ `has_endpoint`；不写入日志/审计明文；网络错误剥离 URL |
| 巡检建议通知 | 已接入（v1） | 策略三字段经 API 配置（notify_enabled/channel/template）；前端策略表单 notify 绑定与编辑能力已落地（2026-12-07 起） |

## 2. 数据模型

- `notification_channel`：channel_id/name/channel_type/endpoint/secret_ref/enabled/timeout_seconds(默认10,上限120)/description
- `notification_template`：template_id/name/channel_type/title_template/body_template/enabled/description
- `notification_message`：message_id/channel_id/template_id/receiver/title/content/status/attempts/max_attempts/last_error(截断500)/source_type/source_id/sent_at

消息状态机：`pending -> sending -> success|failed`；手动重发与自动重试均 failed→pending 重走（attempts 累计不复位）。~~v1 max_attempts=1 仅语义占位，无自动重试~~ 2026-12-07 起 max_attempts 由配置 `notification.retry_max_attempts`（默认 3）写入新建消息。

## 3. HTTP API

统一前缀 `/api/notifications`，权限码 `app:notifications:{read,manage,send}`：

| Method/Path | 权限 | 说明 |
| --- | --- | --- |
| `GET /channels` | read | 分页，channel_type/keyword 过滤；endpoint 脱敏 |
| `POST /channels` | manage | 创建（endpoint 明文仅此一次输入） |
| `PATCH /channels/:channel_id` | manage | 部分更新；endpoint 空串保持原值 |
| `POST /channels/:channel_id/enable` `/disable` | manage | 幂等启停 |
| `POST /channels/:channel_id/test` | send | 连通性测试发送，source_type=test |
| `GET /templates` / `POST /templates` | read/manage | 模板列表/创建 |
| `PATCH /templates/:template_id` + enable/disable | manage | 更新/启停 |
| `GET /messages` | read | 发送记录分页，channel_id/status/source_type 过滤 |
| `POST /messages/:message_id/resend` | send | 手动重发，仅 failed 状态可重发 |

审计动作：`notification_channel_created/updated/enabled/disabled`、`notification_template_created/updated/toggled`、`notification_message_resent`。

## 4. 发送语义与事件目录

`SendCommand`（application 端口）：channel_id 必填，template_id 可空（空=直发 title/content 原文）；模板渲染 `{key}` 占位符，未提供的 key 保留原样不硬失败（通知无命令执行风险，硬失败会阻断关键告警）。

- 模板 channel_type 与通道类型不一致显式拒绝
- 通道/模板 disabled 显式拒绝
- 渲染后 content 为空显式拒绝
- 发送失败不丢记录：message 先落库再投递，终态 success/failed 均可查

source_type 事件目录：

| source_type | 状态 | 说明 |
| --- | --- | --- |
| `manual` | 已落地 | 手动/API 直发 |
| `test` | 已落地 | 通道连通性测试 |
| `inspection_recommendation` | 已接入 | 巡检 run 建议落库后按策略发送一封摘要（非逐条）；`notify_enabled` 默认关；需绑定 notify_channel_id；发送失败不阻断 run |
| `inspection_recommendation_accepted` | 已接入（2026-12-08） | 建议采纳事件；复用策略级 notify 绑定（与建议生成通知同一受众）；仅真实状态流转触发，幂等重复请求不重发；发送失败不阻断流转 |
| `inspection_recommendation_dismissed` | 已接入（2026-12-08） | 建议忽略事件；语义与 accepted 相同 |
| `alert_firing` | 已接入（2026-12-07） | 仅 `occurrence_count=1`（新建告警记录）发送；重复触发/恢复后重开不通知——按告警合并摘要噪音控制；告警记录即生命周期容器（closed 重开产生新记录） |
| `alert_recovered` | 已接入（2026-12-07） | 人工恢复与外部 resolved 均触发；同 alert_id 已有恢复通知记录则去重跳过（flap 不重复通知）；去重查询失败 fail-closed 跳过 |
| `execution_finished` | 已接入（2026-12-07） | 模拟执行与 Agent 执行终态均触发（runbook 编排中间步骤不触发）；执行任务经人工确认链天然低频，逐终态一封不做合并 |
| `ticket_created` | 已接入（2026-12-08，批次 X2） | 工单创建事件；平台级配置 `notification.ticket_events_channel_id` 绑定（空=不发送）；低频人工事件不做去重，见 ops/ticket-contract.md §7 |
| `ticket_transitioned` | 已接入（2026-12-08，批次 X2） | 工单状态流转事件；绑定与语义同上 |
| `ticket_assigned` | 已接入（2026-12-08，批次 X2） | 工单负责人指派事件；绑定与语义同上 |

## 4.1 自动重试 worker（2026-12-07 落地）

配置（`notification.*`，默认全部有兜底值）：

| 键 | 默认 | 语义 |
| --- | --- | --- |
| `retry_worker_enabled` | true | worker 开关；2026-12-17 起面向单实例部署默认启用，显式 `false` 关闭。当前无 worker leader election，多实例/水平扩展必须只保留一个后台 worker 实例 |
| `retry_scan_interval_s` | 60 | 扫描间隔 |
| `retry_max_attempts` | 3 | 新建消息最大尝试次数（含首次）；无论 worker 是否启用都写入消息，worker 只是消费者 |
| `retry_base_backoff_s` | 60 | 指数退避基数：第 n 次失败后等待 base*2^(n-1)，封顶 30 分钟 |
| `retry_batch_size` | 20 | 单轮扫描处理上限，故障风暴时多余记录留待后续轮次 |
| `alert_events_channel_id` | 空 | 告警事件通知通道（须为运行时已创建 channel_id）；空 = 不发送告警事件 |
| `alert_events_template_id` | 空 | 告警事件模板；空 = 默认内容格式。可用变量：alert_id/alert_name/severity/status/environment/resource_name/application_name/occurrence_count |
| `execution_events_channel_id` | 空 | 执行终态通知通道；空 = 不发送 |
| `execution_events_template_id` | 空 | 执行终态模板。可用变量：execution_id/task_name/operation_type/status/risk_level/environment/target_name/execution_mode |
| `ticket_events_channel_id` | 空 | 工单事件通知通道（批次 X2）；空 = 不发送 |
| `ticket_events_template_id` | 空 | 工单事件模板。可用变量：ticket_id/title/category/priority/status/actor/creator_name/assignee_name |

语义约束：

- 候选为 `status=failed 且 attempts<max_attempts`，退避窗口到期判定在内存完成（`updated_at` 为最近失败时间）。
- 重投前置校验失败（通道禁用/删除/类型无 sender）**不消耗 attempts**：消息保持 failed 留待配置修复后重试。
- 与手动重发并发互斥经条件重置（`WHERE status='failed'`）：只有一路翻转状态，避免并发双投；尽管如此，当前仍无统一 worker leader election，多实例部署必须按 `deployments/kubernetes.md` 只保留一个后台 worker 实例。
- 逐次重试写日志不写审计——attempts/last_error 已在记录上累计，按次审计会产生与告警量正比的噪音；手动重发保持显式审计 `notification_message_resent`。
- 投递仍走原同步管线；worker 在扫描 goroutine 内串行投递，慢通道（超时上限 15s）会拉长单轮时长但不会影响其他轮次正确性。
- max_attempts 变更只影响新建消息；存量 failed 记录按自身 max_attempts 判定（v1 时期=1 的记录不会自动重试，仍可手动重发）。

## 5. v1 非目标

- ~~异步重试 worker / 指数退避~~（2026-12-07 已落地，见 §4.1）；送达率统计；通道级限流
- ~~dingtalk/feishu sender 实现~~（2026-12-07 已落地：钉钉 markdown / 飞书 text 机器人 POST，errcode/code 业务失败显式判定，错误文案不回显 endpoint）；~~email/slack sender 实现~~（2026-12-07 已落地，见 §1 能力表）
- 钉钉/飞书机器人**加签验证**已支持（2026-12-07）：`secret_ref` 存放加签密钥本体（interim 语义——与 endpoint 同为凭据级敏感：入库不回显、错误文案不外泄、更新省略时保留）；外部凭据系统落地后由解析层透明替换，sender 无感知。钉钉签名在 URL 查询串（毫秒时间戳），飞书签名在消息体（秒时间戳）。密钥验证失败时机器人侧报 sign 类 errcode/code，走既有失败/重试路径。真实机器人端到端验收留 dev/生产环境
- secret_ref 外部凭据系统对接（当前仅引用字段，无实际解析）
- 真实企业微信机器人端到端验收（留 dev 手动）
