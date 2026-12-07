# Notification 契约

> Notification 限界上下文（2026-12-05 落地 v1，批次 3.5）：通知通道、模板、发送记录。
> 不直接耦合巡检/告警业务，其他上下文经 application 端口以命令方式调用。

## 1. 范围与诚实边界

| 能力 | 状态 | 说明 |
| --- | --- | --- |
| 通用 Webhook 通道 | 已落地 | 自定义 JSON POST `{title, content, timestamp}`，2xx 成功 |
| 企业微信机器人 | 已落地 | markdown 消息，errcode!=0 视为失败；未经真实机器人验收（留 dev） |
| 钉钉/飞书/邮件/Slack | 预留未实现 | 枚举存在，发送时显式报 unsupported，非静默成功 |
| 发送语义 | 同步直发 | 失败即 failed 记录，无自动重试 worker（登记后续）；手动重发走原记录、attempts 累计 |
| 通道凭据保护 | 已落地 | endpoint（bot URL 本身即凭据）列表/详情仅输出 `endpoint_masked`（scheme+host 可见）+ `has_endpoint`；不写入日志/审计明文；网络错误剥离 URL |
| 巡检建议通知 | 已接入（v1） | 策略三字段经 API 配置（notify_enabled/channel/template）；前端策略表单 notify 绑定与编辑能力已落地（2026-12-07 起） |

## 2. 数据模型

- `notification_channel`：channel_id/name/channel_type/endpoint/secret_ref/enabled/timeout_seconds(默认10,上限120)/description
- `notification_template`：template_id/name/channel_type/title_template/body_template/enabled/description
- `notification_message`：message_id/channel_id/template_id/receiver/title/content/status/attempts/max_attempts/last_error(截断500)/source_type/source_id/sent_at

消息状态机：`pending -> sending -> success|failed`；手动重发 failed→pending 重走（attempts 累计不复位）。v1 max_attempts=1 仅语义占位，无自动重试。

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
| 告警/执行结果事件 | 未规划 | 登记未来工作 |

## 5. v1 非目标

- 异步重试 worker / 指数退避；送达率统计；通道级限流
- dingtalk/feishu/email/slack sender 实现
- secret_ref 外部凭据系统对接（当前仅引用字段，无实际解析）
- 真实企业微信机器人端到端验收（留 dev 手动）
