# 批次 3.5 细化子计划：Notification 模块（新建限界上下文）

> 范围来源：`docs/cloud-observability-agent-roadmap.md`（Notification 上下文设计）+ 架构文档"通知服务 企业微信/钉钉/飞书/邮件"+ documentation-review 缺口"巡检建议通知未落地"。模块当前不存在，全绿field。

## 设计意图（roadmap 权威口径）

- `internal/notification`：通知通道、模板、发送记录、重试、脱敏
- **不直接耦合巡检业务，接收 application 层命令**（其他上下文经端口调用，不反向 import）
- 通道目标：企业微信、钉钉、飞书、邮件、Slack/Webhook
- 迁移表前缀 `notification_*`（通道、模板、发送记录），权限种子 `app:notifications:*`

## 切片设计

### 3.5a 迁移 0077 + domain + 通道/模板 CRUD（基础面）
- migration 0077：`notification_channel`（channel_id/name/channel_type/endpoint_secret_ref 或 webhook_url 密存/enabled/超时/重试配置）、`notification_template`（template_id/name/channel_type/title_template/body_template/enabled）、`notification_message`（message_id/channel_id/template_id/receiver/title/content_rendered/status[pending/sending/success/failed]/attempts/max_attempts/last_error/source_type/source_id/时间戳）
- 表硬约束遵循项目规则（BIGSERIAL id + 业务 id + Go 维护时间戳、无外键）
- 权限种子：`app:notifications:read` / `app:notifications:manage` / `app:notifications:send` + admin 绑定
- domain：Channel/Template/Message 实体 + 状态机 + Repository 接口
- application：通道/模板 CRUD + 测试发送（test_send 不产生业务通知记录？——诚实口径：产生记录并标记 source_type=test）
- 通道类型 v1 落地范围见决策点①

### 3.5b 发送管线（核心）
- application 端口 `NotificationSender`（供其他上下文调用）：`Send(ctx, SendCommand)` —— 渲染模板 → 创建 message(pending) → 同步或异步发送
- v1 语义决策点②：同步直发（简单、失败即显式失败）vs 后台 worker 异步+重试
- 通道适配器：每种类型一个 sender 实现（webhook POST JSON / SMTP 等）；发送内容脱敏（沿用 project 脱敏语义：content 不写入审计明文敏感值）
- 重试：attempts/max_attempts 指数或固定间隔，终态 success/failed；last_error 截断存储
- 发送记录查询 API + 审计（通道增改删、手动发送）

### 3.5c HTTP API + 前端管理（用户面）
- `GET/POST /api/notifications/channels`、`PATCH/:id`、enable/disable、测试发送
- `GET/POST /api/notifications/templates` 同上
- `GET /api/notifications/messages` 发送记录分页（status/channel 过滤）
- 前端：独立菜单"通知中心"或并入系统管理——通道/模板管理 + 发送记录只读列表
- 权限码驱动

### 3.5d 巡检建议通知接入（闭环首个真实用例）
- inspection 建议生成后（或转执行后）经端口发送通知（模板渲染建议摘要）
- 配置开关：哪些事件触发、默认通道绑定——v1 决策点③范围
- 契约登记事件目录，未接通的事件类型如实留白

## 关键决策点（待用户确认）

1. **通道类型 v1 范围**：全部五种（企业微信/钉钉/飞书/邮件/Slack）体量过大。建议 v1 只做**通用 Webhook（自定义 JSON POST）+ 企业微信机器人**两种最常用，其余类型在 domain 枚举预留、sender 显式报 unsupported 并登记契约。是否接受？
2. **发送语义**：建议 v1 **同步直发 + 失败记录 + 手动重发按钮**，异步 worker/自动重试登记为后续（降低首版复杂度与 worker 总量）。还是要求批内异步重试 worker？
3. **巡检接入范围**：建议 v1 只做"建议生成"单事件 + 策略级开关（默认关），其余事件（告警/执行结果）登记未来工作。是否接受？

## 诚实边界（契约登记）

- webhook URL 含 secret 的存储：企业微信/钉钉机器人 URL 本身即凭据——v1 存库明文？不可接受。沿用 integration 凭据加密模式或至少 base64+明文告警登记，决策点①确认后定方案
- 通知内容不保证送达语义（通道端限流/失败即 failed，无人工干预入口 v1）
- 未接入真实通道的端到端验收留 dev（与 integration/observability 口径一致）

## 验证

- 每片：domain/application/http 单测 + 全量 go test/build/vet + 架构检查
- 前端：vitest + tsc + build
- httptest mock webhook server 验证发送管线（不依赖真实通道）
