# Alert 告警中心工程契约

本文档定义 Alert 模块的稳定工程契约，供后端实现、前端联调、Webhook 接入和后续 AI / Execution / Audit 串联参考。

现有产品与架构约定来源：

- `docs/AI运维平台技术架构设计.md` §4.4、§9.2、§10
- `docs/AI运维平台项目工程需求文档.md` §4.3
- `docs/AI运维平台核心业务流程图.md` §4
- `docs/AI运维平台页面原型.md` §6、§7

## 1. 范围

第一阶段 Alert 模块先覆盖：

- 接收外部告警，优先支持 Prometheus Alertmanager Webhook。
- 华为云 CES 告警记录拉取接入（已实现，实施状态见 [CES 告警拉取契约](huawei-ces-alert-sync-contract.md)）。
- 将不同来源告警标准化为平台内部 `Alert`。
- 按稳定去重键生成或更新告警记录。
- 支持告警列表、详情、时间线、基础状态流转。
- 支持认领、转派、开始处理、手动恢复、关闭、静默、取消静默、备注。
- 为 AI 分析、执行任务、审计日志预留稳定关联字段。

第一阶段暂不实现：

- 告警规则管理 UI。
- 复杂降噪策略编排。
- 多层事件聚合/Incident 自动生成。
- 通知渠道模板管理。
- 除华为云 CES 外的云厂商告警拉取（通用拉取框架后续再评估；CES 拉取见 `ops/huawei-ces-alert-sync-contract.md`）。

## 2. 统一响应格式

与平台其它接口一致，使用 `httpx.OK` / `httpx.Fail` 封装；成功时 `code` 为字符串 `"OK"`。

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `code` | string | 成功为 `"OK"`；失败为业务错误码 |
| `message` | string | 成功为 `"ok"` |
| `trace_id` | string | 请求追踪 ID |
| `data` | object | 业务数据 |

分页接口统一返回 `PageData<T>`：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `items` | array\<T\> | 列表数据 |
| `total` | number | 总条数 |
| `page` | number | 页码，从 `1` 开始 |
| `page_size` | number | 每页条数，最大 `100` |

## 3. 鉴权与权限

### 3.1 管理与查询接口

除 Webhook 接入接口外，所有 `/api/alerts/**` 接口都要求：

```http
Authorization: Bearer <access_token>
```

建议权限种子如下，格式继续沿用 `app:{resource}:{action}`：

| 权限 code | resource | action | 说明 |
| --- | --- | --- | --- |
| `app:alerts:read` | `alerts` | `read` | 查看告警列表、详情、时间线 |
| `app:alerts:acknowledge` | `alerts` | `acknowledge` | 认领告警 |
| `app:alerts:assign` | `alerts` | `assign` | 转派告警 |
| `app:alerts:update` | `alerts` | `update` | 开始处理、恢复、备注等普通处理动作 |
| `app:alerts:close` | `alerts` | `close` | 关闭告警 |
| `app:alerts:silence` | `alerts` | `silence` | 静默与取消静默 |
| `app:alerts:ingest` | `alerts` | `ingest` | 管理接入源与手动同步拉取源，非 Webhook 调用权限 |

授权失败返回 `PERMISSION_DENIED`（HTTP 403）。未登录或 token 无效返回 `UNAUTHENTICATED`（HTTP 401）。

**当前路由补充**：创建和更新接入源时，代码对所有来源类型都同时挂载 `app:integrations:read`，包括纯 Webhook 源；手动同步也要求该权限。拉取源除此之外还会在 application 层校验绑定账号及其数据范围。列表、详情和删除接入源只要求 `app:alerts:ingest`。

### 3.2 Webhook 接入接口

Webhook 接入接口不使用 Bearer token，避免外部监控系统和用户登录体系耦合。当前使用共享密钥：

```http
X-AIOPS-Webhook-Token: <source secret>
```

服务端必须：

- 按 `source_id` 找到启用中的接入源。
- 校验 token，失败返回 `UNAUTHENTICATED`。
- 限制请求体大小，当前上限为 `1MB`，超出返回 `PAYLOAD_TOO_LARGE`（413）。
- 记录来源 IP、User-Agent、trace_id。
- 对重复请求做幂等处理：`X-Request-ID` 短期幂等键（`source_id + request_id`）。生产多实例须 Redis 共享；`redis.required=false` 单实例开发可降级进程内 MemoryStore（与平台 health 契约一致，不阻塞启动）。

后续可以扩展 HMAC 签名：

```http
X-AIOPS-Signature: sha256=<hex>
X-AIOPS-Timestamp: 1710000000
```

## 4. 领域枚举

### 4.1 告警级别

API 内部枚举使用小写，前端展示可以转成大写。

| 值 | 展示 | 说明 |
| --- | --- | --- |
| `p0` | P0 | 严重故障，核心业务不可用或大范围影响 |
| `p1` | P1 | 高危问题，关键服务明显异常 |
| `p2` | P2 | 中等问题，局部影响或有劣化趋势 |
| `p3` | P3 | 低优先级问题，需要跟进但不紧急 |
| `info` | Info | 信息类提醒 |

级别归一化建议：

| 外部值 | 平台值 |
| --- | --- |
| `critical` / `fatal` / `emergency` / `p0` | `p0` |
| `high` / `major` / `warning` / `p1` | `p1` |
| `medium` / `minor` / `p2` | `p2` |
| `low` / `notice` / `p3` | `p3` |
| `info` / `none` | `info` |

### 4.2 告警状态

| 值 | 展示 | 说明 |
| --- | --- | --- |
| `new` | 新建 | 新告警或恢复后再次触发，未有人认领 |
| `acknowledged` | 已认领 | 已有人接手，但未开始处理 |
| `processing` | 处理中 | 已进入处理过程 |
| `recovered` | 已恢复 | 外部系统已恢复，等待确认关闭 |
| `closed` | 已关闭 | 告警处理完毕，最终态 |
| `silenced` | 已静默 | 告警暂时不提醒，但仍可继续接收更新 |

状态机（人工操作，API 用户动作）：

```mermaid
stateDiagram-v2
    [*] --> new
    new --> acknowledged: acknowledge
    acknowledged --> processing: start_processing
    processing --> recovered: recover
    recovered --> closed: close
    new --> silenced: silence
    acknowledged --> silenced: silence
    processing --> silenced: silence
    silenced --> new: unsilence
    processing --> closed: close
    new --> closed: close
    acknowledged --> closed: close
```

外部接入 resolved（`external_recover`，Webhook / 集成触发，非用户 API）：

```mermaid
stateDiagram-v2
    new --> recovered: external_recover
    acknowledged --> recovered: external_recover
    processing --> recovered: external_recover
    silenced --> recovered: external_recover
```

| 动作 | 触发方 | 允许流转 |
| --- | --- | --- |
| `recover` | 用户 API（`POST .../recover`） | 仅 `processing → recovered` |
| `external_recover` | 外部 Webhook resolved | `new` / `acknowledged` / `processing` / `silenced → recovered` |

约束：

- `closed` 为最终态；外部同一 `dedup_key` 再次 firing 时，应创建新一轮告警或 reopen，第一阶段建议创建新记录。
- `recovered` 表示外部已恢复，但平台仍保留人工关闭动作。
- `silenced` 不等于关闭；静默期间仍更新 `last_seen_at`、`occurrence_count`。
- 人工 `recover` 与外部 `external_recover` 分流：前者遵守上表「人工操作」状态图；后者允许 active 态（含 `silenced`）直接进入 `recovered`，并清除 `silenced_until`，无需先 `unsilence`。
- 外部 `external_recover` 写 `recovered` 事件；`recovered` 重复到达保持幂等，不重复写无意义事件（见 §7.2）。
- 人工 `recover` 与外部 `external_recover` 成功后都会 best-effort 触发恢复补记 hook（当前用于 AI 证据指标补记）；hook 只入队、失败或 panic 不影响状态流转，也不改变人工/外部恢复的事件与审计语义。

### 4.3 告警事件类型

| 值 | 说明 |
| --- | --- |
| `triggered` | 首次触发 |
| `updated` | 同一告警重复触发或标签/注解更新 |
| `recovered` | 外部恢复或手动标记恢复 |
| `acknowledged` | 用户认领 |
| `assigned` | 转派负责人 |
| `processing_started` | 开始处理 |
| `closed` | 关闭 |
| `silenced` | 静默 |
| `unsilenced` | 取消静默 |
| `commented` | 添加备注 |
| `ai_analysis_requested` | 发起 AI 分析 |
| `execution_created` | 基于告警创建执行任务 |
| `execution_started` | 执行任务开始运行 |
| `execution_finished` | 执行任务结束（success/failed） |

## 5. 领域模型

### 5.1 `Alert`

`Alert` 是告警中心的主记录，一条记录代表一轮可处理的告警生命周期。

| 字段 | 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `id` | string | 是 | 告警业务 ID，建议 UUID |
| `external_id` | string | 否 | 外部系统告警 ID；无外部 ID 时可为空 |
| `source` | string | 是 | 来源类型，如 `prometheus_alertmanager` |
| `source_id` | string | 否 | 平台接入源 ID，如 `prod-alertmanager` |
| `source_name` | string | 否 | 来源显示名 |
| `fingerprint` | string | 是 | 外部指纹或平台计算指纹 |
| `dedup_key` | string | 是 | 平台去重键，必须稳定 |
| `name` | string | 是 | 告警名称 |
| `summary` | string | 否 | 一句话摘要 |
| `description` | string | 否 | 详细描述 |
| `severity` | string | 是 | `p0` / `p1` / `p2` / `p3` / `info` |
| `status` | string | 是 | 当前状态 |
| `rule_id` | string | 否 | 外部规则 ID |
| `rule_name` | string | 否 | 外部规则名称 |
| `business_line` | string | 否 | 业务线 |
| `environment` | string | 否 | 环境，如 `prod` / `staging` / `dev` |
| `application_id` | string | 否 | 关联应用 ID |
| `application_name` | string | 否 | 关联应用名 |
| `resource_id` | string | 否 | 关联资源 ID |
| `resource_type` | string | 否 | 资源类型，如 `host` / `pod` / `service` |
| `resource_name` | string | 否 | 资源名称 |
| `owner_user_id` | string | 否 | 归属负责人 |
| `assignee_user_id` | string | 否 | 当前处理人 |
| `labels` | object | 是 | 标准化后标签，空时返回 `{}` |
| `annotations` | object | 是 | 标准化后注解，空时返回 `{}` |
| `occurrence_count` | number | 是 | 同一告警重复触发次数 |
| `first_seen_at` | number | 是 | 首次触发时间，Unix 秒 |
| `last_seen_at` | number | 是 | 最近一次触发/更新，Unix 秒 |
| `recovered_at` | number | 否 | 恢复时间，Unix 秒 |
| `acknowledged_at` | number | 否 | 认领时间，Unix 秒 |
| `closed_at` | number | 否 | 关闭时间，Unix 秒 |
| `silenced_until` | number | 否 | 静默截止时间，Unix 秒 |
| `created_at` | number | 是 | 创建时间，Unix 秒 |
| `updated_at` | number | 是 | 更新时间，Unix 秒 |

### 5.2 `AlertEvent`

`AlertEvent` 记录告警时间线，用户操作、外部恢复、AI 分析入口都应该落一条事件。

| 字段 | 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `id` | string | 是 | 事件业务 ID |
| `alert_id` | string | 是 | 所属告警 ID |
| `event_type` | string | 是 | 见 §4.3 |
| `actor_type` | string | 是 | `system` / `user` / `integration` |
| `actor_id` | string | 否 | 用户 ID 或接入源 ID |
| `actor_name` | string | 否 | 展示名 |
| `message` | string | 否 | 时间线展示文案 |
| `payload` | object | 是 | 结构化扩展数据，空时返回 `{}` |
| `created_at` | number | 是 | 创建时间，Unix 秒 |

### 5.3 `AlertSource`

`AlertSource` 是外部接入源配置。当前已落地 Alertmanager/通用 Webhook 与华为云 CES Pull；`signoz`、`zabbix` 等类型可作为 Webhook 来源标识保存，但不代表已有对应专用拉取 Adapter。

| 字段 | 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `id` | string | 是 | 接入源 ID |
| `name` | string | 是 | 显示名 |
| `type` | string | 是 | `prometheus_alertmanager` / `huawei_ces` / `signoz` / `zabbix` / `custom_webhook` |
| `delivery_mode` | string | 是 | `webhook` / `pull`，迁移后存量源为 `webhook` |
| `enabled` | boolean | 是 | 是否启用 |
| `secret_masked` | string | 否 | 密钥掩码，接口永远不返回明文 |
| `environment` | string | 否 | 默认环境 |
| `business_line` | string | 否 | 默认业务线 |
| `description` | string | 否 | 备注 |
| `account_id` | string | 否 | 拉取源绑定的云账号 ID（integration account）；Webhook 源为空。见拉取契约 §4 |
| `pull_config` | object | 否 | 拉取配置（`pull_interval_seconds`、`severity_map`、`region_filter`），见拉取契约 §4.2 |
| `last_sync_at` | number | 否 | 最近一次拉取完成时间，Unix 秒 |
| `last_sync_status` | string | 否 | 最近一次拉取结果：`success` / `partial` / `failed` / 空 |
| `created_at` | number | 是 | 创建时间，Unix 秒 |
| `updated_at` | number | 是 | 更新时间，Unix 秒 |

上述拉取扩展字段已随 CES 功能上线。Webhook 源输出 `delivery_mode=webhook`，省略拉取配置和同步结果字段。详细语义见 [CES 告警拉取契约](huawei-ces-alert-sync-contract.md) §4、§8。

### 5.4 `AlertSilence`

第一阶段可只实现轻量静默，复杂 matcher 后续再扩展。

| 字段 | 类型 | 必有 | 说明 |
| --- | --- | --- | --- |
| `id` | string | 是 | 静默业务 ID |
| `alert_id` | string | 否 | 针对单条告警静默 |
| `matcher` | object | 否 | 后续扩展标签 matcher |
| `reason` | string | 是 | 静默原因 |
| `starts_at` | number | 是 | 开始时间，Unix 秒 |
| `ends_at` | number | 是 | 结束时间，Unix 秒 |
| `created_by` | string | 是 | 创建人用户 ID |
| `created_at` | number | 是 | 创建时间，Unix 秒 |

当前只实现单告警静默记录。2026-12-06（W4c）起提供到期自动恢复 worker：`alert_silence.worker_enabled` 开启后按 `worker_scan_interval_s`（默认 60s）扫描 `status=silenced 且 silenced_until < now` 的告警，恢复语义与手动 Unsilence 一致（silenced → new、清 silenced_until、写 unsilenced 事件与审计，actor=system，审计 payload reason=silence_expired）；单轮批量上限 100，单条失败不阻断其余。静默期内已被外部 resolved 等改变状态的告警不受影响。**2026-12-17 起单实例部署默认启用**（配置加载默认 true），显式配置 `false` 可关闭；未启用 worker 时到期仍需手动取消静默或由外部 resolved 进入 recovered。当前未实现 worker leader election，多实例/水平扩展必须只保留一个后台 worker 实例（Compose 单实例默认可用；K8s 参考 `deployments/kubernetes.md` 的 `aiops-worker` 单副本形态）。

## 6. 接入契约

### 6.1 Prometheus Alertmanager Webhook

- Method: `POST`
- Path: `/api/alerts/ingest/alertmanager/:source_id`
- 鉴权: 否（使用 `X-AIOPS-Webhook-Token`）

#### 请求头

| Header | 必填 | 说明 |
| --- | --- | --- |
| `X-AIOPS-Webhook-Token` | 是 | 接入源共享密钥 |
| `X-Request-ID` | 否 | 外部请求 ID；有则用于辅助幂等 |

#### 请求体

兼容 Alertmanager 默认 Webhook payload，核心字段如下：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `receiver` | string | 否 | Alertmanager receiver |
| `status` | string | 是 | `firing` / `resolved` |
| `alerts` | array | 是 | 告警数组 |
| `groupLabels` | object | 否 | 分组标签 |
| `commonLabels` | object | 否 | 公共标签 |
| `commonAnnotations` | object | 否 | 公共注解 |
| `externalURL` | string | 否 | Alertmanager 地址 |

单条 `alerts[]` 映射：

| Alertmanager 字段 | 平台字段 | 说明 |
| --- | --- | --- |
| `fingerprint` | `fingerprint` / `external_id` | 优先使用外部 fingerprint |
| `status` | 状态事件 | `firing` 触发/更新，`resolved` 恢复 |
| `labels.alertname` | `name` / `rule_name` | 告警名 |
| `labels.severity` | `severity` | 按 §4.1 归一化 |
| `labels.env` / `labels.environment` | `environment` | 环境 |
| `labels.business_line` / `labels.team` | `business_line` | 业务线 |
| `labels.service` / `labels.app` / `labels.application` | `application_name` | 应用 |
| `labels.instance` / `labels.pod` / `labels.node` | `resource_name` | 资源 |
| `annotations.summary` | `summary` | 摘要 |
| `annotations.description` | `description` | 描述 |
| `startsAt` | `first_seen_at` | 首次触发 |
| `endsAt` | `recovered_at` | 恢复时间 |

#### 响应 `data`

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `accepted` | number | 接收数量 |
| `created` | number | 新建告警数量 |
| `updated` | number | 更新告警数量 |
| `recovered` | number | 恢复告警数量 |
| `ignored` | number | 无效 payload、无 active 的 resolved、已 recovered 重复 resolved 等忽略数量（**不**含静默忽略；§4.2 静默期间仍更新 `last_seen_at` / `occurrence_count`） |

响应示例：

```json
{
  "code": "OK",
  "message": "ok",
  "trace_id": "abc123",
  "data": {
    "accepted": 2,
    "created": 1,
    "updated": 1,
    "recovered": 0,
    "ignored": 0
  }
}
```

### 6.2 通用 Webhook

- Method: `POST`
- Path: `/api/alerts/ingest/webhook/:source_id`
- 鉴权: 否（使用 `X-AIOPS-Webhook-Token`）

通用 Webhook 请求体建议直接贴近平台标准字段：

```json
{
  "external_id": "alert-123",
  "status": "firing",
  "name": "CPU 使用率过高",
  "severity": "p1",
  "summary": "payment-service CPU > 85%",
  "description": "CPU 使用率连续 5 分钟超过阈值",
  "business_line": "payment",
  "environment": "prod",
  "application_name": "payment-service",
  "resource_type": "pod",
  "resource_name": "payment-xxx-1",
  "labels": {
    "cluster": "prod-01",
    "namespace": "payment"
  },
  "annotations": {
    "runbook_url": "https://example.com/runbook"
  },
  "starts_at": 1710000000,
  "ends_at": 0
}
```

## 7. 去重与幂等

### 7.1 去重键

平台必须为每条接入告警生成 `dedup_key`。

优先级：

1. 如果外部提供稳定 `external_id` 或 `fingerprint`：`dedup_key = sha256(source_id + "\x00" + external_id_or_fingerprint)`
2. 如果无稳定外部 ID：`dedup_key = sha256(source_id + "\x00" + rule_name + "\x00" + resource_name + "\x00" + selected_labels)`

`selected_labels` 建议只纳入稳定标签：

- `alertname`
- `job`
- `instance`
- `cluster`
- `namespace`
- `pod`
- `node`
- `service`
- `app` / `application`
- `env` / `environment`

不建议纳入会频繁变化的标签，例如 request id、pod hash、message 文本。

### 7.2 幂等规则

- 同一 active 告警重复 firing：更新 `last_seen_at`、`labels`、`annotations`、`occurrence_count`，写 `updated` 事件。
- 同一告警 resolved：状态转 `recovered`，写 `recovered` 事件。
- 同一 resolved 重复到达：保持 `recovered`，不重复写无意义事件。
- `recovered` 后同一 `dedup_key` 再次 firing：重新打开当前 lifecycle，状态转 `new`，清 `recovered_at` 同认领/处理人信息，写 `triggered` 事件。
- `closed` 后同一 `dedup_key` 再次 firing：第一阶段创建新告警记录（新 lifecycle）。
- Webhook 响应 `ignored` 计数：空 `name`、无 active 告警时收到 `resolved`、已 `recovered` 重复 `resolved` 等；**静默告警 firing 仍走 `updated`，不计入 `ignored`**（§4.2）。
- Webhook 带 `X-Request-ID` 时，可将 `source_id + request_id` 作为短期幂等键；存储实现见 §3.2（生产 Redis，开发可 Memory）。
- 幂等缓存写入失败时，接口返回可重试错误（如 `503` / `UNAVAILABLE`），**不**对调用方伪装成功；同 key 并发请求在缩短的 processing 窗口内等待。极端情况下 marker 过期后仍无缓存时，后续重试可能再次执行 ingest（依赖调用方重试与告警 dedup_key 去重兜底）。

### 7.3 数据库唯一约束建议

第一阶段建议：

- `alert_alert.alert_id` 唯一。
- `alert_alert.dedup_key + lifecycle_seq` 唯一。
- active 告警查询索引：`status, severity, last_seen_at`。
- 来源查询索引：`source_id, external_id`。

如果数据库支持部分索引，可加 active dedup 约束：仅 `status != 'closed'` 时 `source_id + dedup_key` 唯一。

## 8. API 契约

### 8.1 告警列表

- Method: `GET`
- Path: `/api/alerts`
- 鉴权: 是（Bearer + `app:alerts:read`）

#### 查询参数

| 参数 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `page` | number | `1` | 页码 |
| `page_size` | number | `20` | 每页条数，最大 `100` |
| `status` | string | 空 | 状态筛选，可多值逗号分隔 |
| `severity` | string | 空 | 级别筛选，可多值逗号分隔 |
| `source` | string | 空 | 来源类型 |
| `source_id` | string | 空 | 接入源 ID |
| `business_line` | string | 空 | 业务线 |
| `environment` | string | 空 | 环境 |
| `application_id` | string | 空 | 应用 ID |
| `resource_id` | string | 空 | 资源 ID |
| `assignee_user_id` | string | 空 | 处理人 |
| `keyword` | string | 空 | 搜索 `name` / `summary` / `resource_name` |
| `active_only` | boolean | `false` | 只查未关闭告警 |
| `from` | number | 空 | 首次触发起始时间，Unix 秒 |
| `to` | number | 空 | 首次触发结束时间，Unix 秒 |

#### 响应

返回 `PageData<Alert>`。`active_only=true` 当前只排除 closed，recovered 和 silenced 仍可属于 active 查询结果。

**数据范围过滤（批次 2 起）**：列表路由在静态 RBAC 之上叠加 Identity 数据范围过滤——用户具备 team 类型范围时，仅返回归属账号 `owner_team` 在用户允许集合内的告警。归属派生链：`labels.account_id` 直连优先，`resource_id` 经 `asset_resource` 反查归属账号兜底；两条链都无归属信息的告警对非 all 用户不可见（严格语义，fail-closed）。无数据范围或 all 范围用户不过滤；仅持有非 team 类型范围（department/region/tag/custom）的用户在 v1 视为无 team 约束载体——按严格语义列表返回空集并登记为组织维度预留。详情路由自批次 Z4a 起接入同一 owner_team 派生链对象级收窄（见 §8.2）；**写动作自批次 G2 起接入同一谓词的对象级收窄**（acknowledge/assign/start-processing/recover/close/silence/unsilence/comments/ai-analysis 入口统一经 `getMutableAlert` 闸门：存在性装载先行 404、范围判定随后 403，范围外用户不得经写动作间接读取或变更范围外告警；ai-contract §10.6.4 登记的"写路径间接读取"边界随之关闭）；AI 分析读取告警对象时的数据范围校验（§9.2 / ai-contract §10.6.4）是独立调用链，载体为告警自身 labels（team/department/region/tags），与列表过滤的账号归属载体不同——两层防御语义已在 ai-contract §10.6.4 登记差异，不能反推两边口径一致。

### 8.2 告警详情

- Method: `GET`
- Path: `/api/alerts/:alert_id`
- 鉴权: 是（Bearer + `app:alerts:read`）

**数据范围（批次 Z4a 起）**：静态 RBAC 之上叠加与列表相同的 owner_team 派生链对象级校验——team 范围用户只能读取归属账号 `owner_team` 在允许集合内的告警；范围外返回 403 `PERMISSION_DENIED` 且不返回任何告警字段。语义分离与证据详情先例一致：**告警不存在返回 404 先于范围拒绝 403**；两条派生链都无归属信息的告警对非 all 用户不可见（fail-closed 严格语义）；仅非 team 类型范围（department/region/tag/custom）用户 v1 严格拒绝；all/无范围用户不校验。

#### 查询参数

| 参数 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `event_limit` | number | `200` | 时间线返回最近 N 条事件；最大 `1000`（超过按 `1000` 处理），非法或 `<= 0` 返回 400 `INVALID_ARGUMENT` |

详情时间线默认只返回最近 200 条（仍按时间升序），避免高频重复触发告警累计上万条 `updated` 事件时全量响应与前端一次性渲染导致页面卡死；完整事件仍保留在 `alert_event`，需要更多历史时可通过 `event_limit` 显式申请。

响应 `data`：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `alert` | Alert | 告警主记录 |
| `events` | array\<AlertEvent\> | 最近 `event_limit` 条时间线事件，按时间升序 |
| `events_total` | number | 该告警事件总数 |
| `events_truncated` | boolean | 是否发生截断（`events_total > events.length`） |
| `event_limit` | number | 本次生效的条数上限 |
| `related` | object | 关联对象摘要，第一阶段可返回空对象 |

### 8.2.1 告警详情友好展示

前端默认使用友好视图，但必须保留原始字段追溯能力，不得改写后端原始 labels / annotations / ID：

- 环境枚举显示中文及原值，例如 `prod` → `生产环境（prod）`；严重程度 `critical` → `严重（critical）`；Region 使用已验证的中文映射，未知值原样保留。
- 标签、注解使用中文字段名，原始 key 在字段旁或“原始字段”视图中展示；`summary` / `description` 分别显示为“规则摘要” / “规则描述”。
- 云账号、项目、实例等 ID 不翻译，使用等宽字体并提供复制；敏感 key 继续按既定规则掩码，不能因新增复制或原始视图泄露。
- 应用未匹配时显示“未匹配应用”并提供 `/assets?tab=match-rules` 排查入口；资源名称存在但未注册时明确显示“未注册资源”，不得再用统一的 `—` 混淆缺失、未匹配和未注册。
- “友好字段 / 原始字段”切换只影响展示，不改变 API 响应、AI 上下文或审计原文。未知 key 和值必须完整保留，长 ID 不以 tooltip/title 截断兜底。
- 指标语义目录优先于原始摘要生成可读标题与描述。`SYS.RDS / oldest_transaction_duration` 显示为“最长事务存活时长”，含义为当前数据库中存在的最长事务存活时长；`600000ms` 显示为 `10 分钟（600000ms）`。指标含义与排查建议分开展示，未知指标保留原始摘要和描述，不生成编造解释。
- 原始资源 ID 不得作为唯一标题或资源名。详情按 `cloud_resource_id`（兼容 `postgresql_cluster_id` / `rds_cluster_id`）+ `account_id` + 可选 `region` / `cloud_resource_type` 调用 `/api/assets/resources/resolve`：唯一匹配显示真实资源名和应用名；`unregistered` 显示未同步状态及原始 ID；`ambiguous` 显示候选数量且不得默认选择。
- 原始摘要、原始描述、指标名、原始阈值和原始资源 ID 必须在“原始摘要与描述”或“原始字段”视图中保留并可复制；语义转换只用于友好展示。
- 时间线被截断（`events_truncated=true`）时，前端必须显示“仅展示最近 X 条事件，共 Y 条”提示，不能让用户误以为历史事件丢失。

### 8.3 认领告警

- Method: `POST`
- Path: `/api/alerts/:alert_id/acknowledge`
- 鉴权: 是（Bearer + `app:alerts:acknowledge`）

请求体：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `message` | string | 否 | 认领备注 |

约束：

- 允许状态：仅 `new`（§4.2 人工状态图；`silenced` 须先 `unsilence` 回到 `new`）。
- 成功后状态：`acknowledged`。
- 写入 `acknowledged` 事件。
- 非法状态返回 `INVALID_ARGUMENT`。

### 8.4 转派告警

- Method: `POST`
- Path: `/api/alerts/:alert_id/assign`
- 鉴权: 是（Bearer + `app:alerts:assign`）

请求体：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `assignee_user_id` | string | 是 | 新处理人用户 ID |
| `message` | string | 否 | 转派原因 |

约束：

- 允许状态：除 `closed` 外均可转派（`new` / `acknowledged` / `processing` / `recovered` / `silenced`）。
- 成功后写入 `assigned` 事件。
- 非法状态（如 `closed`）返回 `INVALID_ARGUMENT`。

### 8.5 开始处理

- Method: `POST`
- Path: `/api/alerts/:alert_id/start-processing`
- 鉴权: 是（Bearer + `app:alerts:update`）

约束：

- 允许状态：`acknowledged`。
- 成功后状态：`processing`。
- 写入 `processing_started` 事件。

### 8.6 手动标记恢复

- Method: `POST`
- Path: `/api/alerts/:alert_id/recover`
- 鉴权: 是（Bearer + `app:alerts:update`）

请求体：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `message` | string | 否 | 恢复说明 |

约束：

- 允许状态：仅 `processing`（§4.2 人工 `recover`；外部 Webhook resolved 走 `external_recover`，见 §4.2 / §7.2）。
- 成功后状态：`recovered`。
- 写入 `recovered` 事件。
- 非法状态返回 `INVALID_ARGUMENT`。

### 8.7 关闭告警

- Method: `POST`
- Path: `/api/alerts/:alert_id/close`
- 鉴权: 是（Bearer + `app:alerts:close`）

请求体：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `resolution` | string | 是 | 关闭原因或处理结论 |

约束：

- 允许状态：`new` / `acknowledged` / `processing` / `recovered`（§4.2；`silenced` 须先 `unsilence`）。
- 成功后状态：`closed`。
- 写入 `closed` 事件。
- 非法状态返回 `INVALID_ARGUMENT`。

### 8.8 静默告警

- Method: `POST`
- Path: `/api/alerts/:alert_id/silence`
- 鉴权: 是（Bearer + `app:alerts:silence`）

请求体：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `reason` | string | 是 | 静默原因 |
| `duration_s` | number | 是 | 静默时长，秒 |

约束：

- 允许状态：`new` / `acknowledged` / `processing`（§4.2 人工状态图；`recovered` / `closed` / `silenced` 不可静默，`silenced` 须先 `unsilence` 或走其它流转）。
- `duration_s` 必须大于 `0`，当前最大为 `30d`。
- 成功后状态：`silenced`。
- 写入 `silenced` 事件。
- 非法状态返回 `INVALID_ARGUMENT`。

### 8.9 取消静默

- Method: `POST`
- Path: `/api/alerts/:alert_id/unsilence`
- 鉴权: 是（Bearer + `app:alerts:silence`）

约束：

- 允许状态：`silenced`。
- 成功后状态：`new`。
- 写入 `unsilenced` 事件。
- 非法状态返回 `INVALID_ARGUMENT`。

### 8.10 添加备注

- Method: `POST`
- Path: `/api/alerts/:alert_id/comments`
- 鉴权: 是（Bearer + `app:alerts:update`）

请求体：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `message` | string | 是 | 备注内容，建议最长 `2000` 字符 |

约束：

- 允许状态：除 `closed` 外均可备注。
- 成功后写入 `commented` 事件。
- 非法状态（如 `closed`）返回 `INVALID_ARGUMENT`。

### 8.11 发起 AI 分析入口

- Method: `POST`
- Path: `/api/alerts/:alert_id/ai-analysis`
- 鉴权: 是（Bearer + `app:alerts:update`）

请求体（均可选，省略时使用默认值）：

| 字段 | 类型 | 默认 | 说明 |
| --- | --- | --- | --- |
| `time_range` | string | `30m` | 分析时间范围 |
| `include_logs` | boolean | `false` | 是否包含日志 |
| `include_metrics` | boolean | `false` | 是否包含指标 |
| `include_changes` | boolean | `false` | 是否包含变更 |

约束：

- `closed` 告警不可发起。
- 成功后写入 `ai_analysis_requested` 时间线事件。
- 实际 AI 分析由前端再调 §9.2 `POST /api/ai/analyze-alert`（或后端编排调用）。

### 8.12 接入源管理

管理外部告警接入源（§5.3 `AlertSource`）；Webhook 路径参数 `:source_id` 即此处配置的 ID。接口返回 `secret_masked`，**永不**返回明文 `secret`。

- 列表、详情、删除：Bearer + `app:alerts:ingest`。
- 创建、更新：当前路由对全部来源类型同时要求 `app:alerts:ingest` + `app:integrations:read`；拉取源另行校验绑定账号授权。

#### 8.12.1 列表接入源

- Method: `GET`
- Path: `/api/alerts/sources`

响应 `data`：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `items` | array\<AlertSource\> | 接入源列表 |

#### 8.12.2 获取接入源

- Method: `GET`
- Path: `/api/alerts/sources/:source_id`

响应 `data`：单条 `AlertSource`（含 `secret_masked`）。

#### 8.12.3 创建接入源

- Method: `POST`
- Path: `/api/alerts/sources`

请求体：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `id` | string | 是 | 接入源 ID，用于 Webhook URL |
| `name` | string | 是 | 显示名 |
| `type` | string | 否 | 默认 `prometheus_alertmanager` |
| `delivery_mode` | string | 否 | 默认为 `webhook`。拉取源显式传 `pull`——`type=huawei_ces`（CES）或 `type=zabbix`（批次 F6b，§6.4） |
| `enabled` | boolean | 否 | 默认 `true` |
| `secret` | string | Webhook 必填 | Webhook 共享密钥（落库哈希，响应用掩码）。拉取源拒绝该字段 |
| `account_id` | string | 拉取源必填 | 绑定已启用且有 `alerts` 能力的华为云接入账号 |
| `pull_config` | object | 否 | 仅拉取源可配置，省略时使用默认值 |
| `environment` | string | 否 | 默认环境 |
| `business_line` | string | 否 | 默认业务线 |
| `description` | string | 否 | 备注 |

响应 `data`：创建后的 `AlertSource`。

#### 8.12.4 更新接入源

- Method: `PUT`
- Path: `/api/alerts/sources/:source_id`

请求体字段同创建，省略时保留原值。禁止更改 `id`、`delivery_mode` 及拉取源的 `type/account_id`。Webhook 源可轮换 `secret`。拉取源更新 `pull_config` 时以传入对象替换配置并应用默认值；application 层会重新校验绑定账号及其数据范围。

响应 `data`：更新后的 `AlertSource`。

#### 8.12.5 删除接入源

- Method: `DELETE`
- Path: `/api/alerts/sources/:source_id`

响应 `data`：`{ "deleted": true }`。

### 8.13 手动同步拉取源（已实现）

- Method: `POST`
- Path: `/api/alerts/sources/:source_id/sync`
- 鉴权: Bearer + `app:alerts:ingest` + `app:integrations:read`，校验绑定账号读取授权

约束：

- 仅启用的 `delivery_mode=pull` 源可用，Webhook 源返回 `INVALID_ARGUMENT`。公开 Webhook 拒绝拉取源。
- 同步有明确执行时限。执行结果成功记录后返回 `code=OK` 和 `data.status`（`success/partial/failed`），包括成功、忽略和失败的记录数及失败 scope。
- 各实例通过共享租约互斥。同源进行中重复触发返回 `ABORTED`（409）。
- 完整语义、响应示例与错误码见 `ops/huawei-ces-alert-sync-contract.md` §8、§9、§10。

## 9. 与其它模块关系

### 9.1 Asset

Alert 只保存关联资源/应用的快照字段，真正资源详情由 Asset 模块提供。

实现方式：

- Asset 模块维护 `asset_application` / `asset_resource` 注册表（`POST /api/assets/applications`、`POST /api/assets/resources`）。
- Alert 接入（`IngestService`）经 `AssetMatcher` port 自动匹配；创建、firing 更新和外部恢复事件都会尝试补齐关联，匹配失败不阻断告警入库。
- 匹配优先级：用户配置的启用了的匹配规则优先；其次是 `application_name` / `service` / `app` / `application` 默认应用名匹配及 `resource_name`、`namespace`、`pod`、`node`、`instance` 资源匹配；最后云告警用 CMDB 精确坐标补齐缺口。
- 云资源精确坐标要求 labels 同时含 `cloud_resource_id` 与 `account_id`；`region` 存在时必须一致。`resource_type` 不做硬过滤，只在同账号同 Region 出现云 ID 冲突时用于收窄候选，因为 CES namespace 类型可能比 CMDB 按维度拆分的 `cloud_resource_type` 粗（如 SYS.VPC → eip/subnet/vpc）。无唯一候选时不选第一条。**EVS 兜底**：`resource_type=evs` 且 `cloud_resource_id` 直查无命中时，按 `labels.volume_id = cloud_resource_id` 精确查询 `sync_status=active` 的云同步资源（CES SYS.EVS 事件告警的 `AdditionalInfo.ResourceId` 是卷 volume_id，而 CMDB 行以卷名/磁盘名作为 `cloud_resource_id`）；active 候选仍须唯一，多候选或无候选都不猜。
- CMDB 云资源命中后先使用资源自身显式归属的非 `cloud-*` 业务应用；若资源仍挂在云同步容器应用下，再沿 `target_resource_id=该资源` 的手工 `depends_on` 反向边查找上游业务资源。所有有效上游必须收敛到同一个非 `cloud-*` 应用才写入；多个业务应用共享同一资源时只关联资源、不猜应用。
- 匹配成功后写 `application_id` / `resource_id`，并把 CMDB 中的应用名/资源名写入 `application_name` / `resource_name` 快照；未命中仍保存原始云资源 ID/名称，前端可显示「待关联资源」。

### 9.2 AI

推荐前端流程：

1. `POST /api/alerts/:alert_id/ai-analysis` — Alert 模块写 `ai_analysis_requested` 时间线事件（§8.11）。
2. `POST /api/ai/analyze-alert` — AI 模块返回分析结果（鉴权 `app:ai.analysis:analyze`）。

```http
POST /api/ai/analyze-alert
```

请求体至少包含：

```json
{
  "alert_id": "alert-001",
  "time_range": "30m",
  "include_logs": true,
  "include_metrics": true,
  "include_changes": true
}
```

响应示例（与技术架构设计 §6.3.1 对齐）：

```json
{
  "code": "OK",
  "message": "ok",
  "data": {
    "conversation_id": "conv-001",
    "summary": "payment-service CPU 持续升高，可能导致请求超时。",
    "risk_level": "medium",
    "recommendations": [],
    "references": []
  }
}
```

AI 模块加载告警后，向 provider 传入的 `payload.alert` 为完整告警快照，包含 `id/name/summary/description/severity/status/source/rule_name/business_line/environment/application_id/application_name/resource_id/resource_name/resource_type/occurrence_count/first_seen_at/last_seen_at/recovered_at/labels/annotations`，时间字段为 Unix 秒。为兼容既有 provider，payload 同时保留 `alert_name`、`alert_summary`、`alert_severity`、`application_name`、`resource_name`、`labels` 平铺字段。`include_metrics=true` 时 payload 还包含只读指标证据 `evidence`（含状态、统计摘要、破限点数与证据 ID），语义与降级枚举见 [AI 契约 §9](ai-contract.md#9-告警分析-evidence-语义)。migration `0060` 起，实际送入模型的 CES 数据点先定稿并保存到 `obs_evidence_ref.payload`，同时记录查询参数、窗口、采集时间、SHA-256 与截断元数据；快照写失败时证据降级，不携带未持久化指标。migration `0061` 起，RDS for PostgreSQL 长事务告警还注入 `postgres_activity`（历史会话、等待事件、Top SQL 的脱敏快照），响应 `data.diagnosis` 明确事实、根因状态、假设与缺失证据，语义见 [AI 契约 §10.21](ai-contract.md#1021-rds-for-postgresql-历史会话证据migration-0061)。无可用 provider 时，本地摘要优先使用 `description`，其次 `summary`。

当前告警 AI 弹窗展示风险、摘要、建议和引用，尚未完整渲染可选 `diagnosis`；AI 助手回答卡片已有结构化诊断展示。验收告警页时不能用后者替代前者。步骤 9 起弹窗默认勾选日志/指标/变更、时间范围留空表示按告警时间自动；`include_logs=false` 真正跳过日志/链路并在 `data.evidence_notes` 写“用户未选择日志”，`time_range` 复用统一分析窗口并在 `data.analysis_window` 回显，详见 [AI 契约 §9.0](ai-contract.md#90-弹窗开关统一时段与取证预算步骤-9)。

**数据范围**：读取告警快照前按当前用户的数据范围校验告警对象（`owner_user_id` / `labels.department` / `labels.team` / `labels.region` / `labels.env|environment|business_line|tags`，完整映射见 [AI 契约 §10.6.4](ai-contract.md#1064-数据范围映射告警对象)）。数据范围不匹配返回 403 `PERMISSION_DENIED`，不返回任何告警字段，并写 `action=analyze_alert`、`result=denied` 审计。告警列表与详情接口的数据范围口径不在本节范围内。

**历史告警读时兜底**：AI 读取通过数据范围校验后，会对缺少 `application_id` 或 CMDB `resource_id` 的历史告警按同一 AssetMatcher 做 best-effort 兜底解析，用于本次分析快照；该兜底不落库、不改写已确认归属，失败只保留原始快照。若历史 `resource_id` 等于 `labels.cloud_resource_id`（即原始云 ID），可在内存快照中替换为 CMDB 内部 resource_id；其他非空值视为接入期确认结果，不覆盖。

**历史告警归属持久化回填**：后台 `AlertAssetBackfillService` 按 `alert_alert.asset_backfill_at IS NULL AND (application_id = '' OR resource_id = '')` 逐批（每批 500，单轮最多 4 批）扫描最近告警，复用同一 AssetMatcher 解析 CMDB 归属并持久化写回；每次尝试无论命中与否都写 `asset_backfill_at`（migration 0122）与 `updated_at`，避免无法归属的告警被无限重扫。只补齐空归属；已有非空 `application_id` 不被覆盖，已有原始云 `resource_id` 命中时升级为 CMDB 内部 resource_id；匹配/写库失败不写标记，留待下一轮重试；每轮写 `alert`/`asset_backfill` 汇总审计。历史仍在 AI 读取时保留读时兜底，二者不冲突。

### 9.3 Execution

从告警创建执行任务时，Execution 任务应保留：

| 字段 | 说明 |
| --- | --- |
| `source_type` | 固定 `alert` |
| `source_id` | `alert_id` |
| `risk_level` | 由执行计划评估 |

Alert 时间线写 `execution_created` / `execution_started` / `execution_finished` 事件，payload 中保存 `execution_id` 与 `status`（结束时）。完整 API 见 `ops/execution-contract.md`。

### 9.4 Audit

用户对告警的关键操作会尝试写 Operation Audit（落库 `audit_operation`，查询 `GET /api/audits`）：

- 告警处理：`acknowledge`、`assign`、`start_processing`、`recover`、`close`、`silence`、`unsilence`、`comment`、`ai_analysis_requested`。
- Webhook/CES 单条实际变更：`ingest`，payload 区分 created/updated/recovered；重复观测不追加逐条审计。
- 接入源：`source_create`、`source_update`、`source_delete`。
- CES 轮次：`alert_source_sync`，语义见拉取契约 §11。

| 字段 | 值 |
| --- | --- |
| `resource_type` | 告警为 `alert`，接入源为 `alert_source` |
| `resource_id` | `alert_id` 或 `source_id` |
| `action` | 上述动作编码 |

Alert 人工操作、Webhook、Source CRUD 和 CES 轮次的审计写入均为 best-effort，失败不回滚主业务。CES 轮次先提交最终同步状态，再独立尝试写 `alert_source_sync`，二者不是同一事务。Execution 创建/开始/结束通过 Alert 时间线关联，具体审计归 Execution 模块。

## 10. 错误语义

| code | HTTP | 场景 |
| --- | --- | --- |
| `INVALID_ARGUMENT` | 400 | 参数缺失、枚举非法、状态流转非法 |
| `UNAUTHENTICATED` | 401 | Bearer 无效，或 Webhook token 无效 |
| `PERMISSION_DENIED` | 403 | 用户无权限；含 AI 分析时告警对象不满足当前用户数据范围（§9.2） |
| `NOT_FOUND` | 404 | 告警、接入源不存在 |
| `ALREADY_EXISTS` | 409 | 唯一约束冲突（接入源、告警 `dedup_key+lifecycle_seq`、静默记录等并发/重复写入） |
| `FAILED_PRECONDITION` | 412 | CES 拉取源运行期发现集成账号已停用或 provider 不符（创建/更新时同类问题返回 `INVALID_ARGUMENT`） |
| `ABORTED` | 409 | CES 拉取源租约冲突，见 §8.13 |
| `PAYLOAD_TOO_LARGE` | 413 | Webhook 请求体过大 |
| `UNAVAILABLE` | 503 | Alert 服务或依赖存储未配置；Webhook 幂等结果缓存写入失败（§7.2，可重试） |

状态流转非法统一返回 `INVALID_ARGUMENT`，message 可以带具体原因，例如：

```json
{
  "code": "INVALID_ARGUMENT",
  "message": "alert status cannot transition from closed to processing",
  "trace_id": "abc123"
}
```

## 11. 数据表与迁移

当前核心表：

| 表名 | 说明 |
| --- | --- |
| `alert_alert` | 告警主表，包含 dedup_key 与 lifecycle_seq |
| `alert_event` | 告警时间线事件 |
| `alert_source` | 外部接入源配置及同步状态 |
| `alert_silence` | 单告警静默记录 |
| `alert_source_sync_lease` | CES 拉取源级租约，migration 0046 |

主要迁移：

- `0007_init_alert`：核心表、唯一约束与 Alert 权限种子。
- `0046_alert_source_pull`：Pull 账号、配置、最近同步状态与源级租约。
- `0047_alert_source_pull_state`：`delivery_mode` 和按 scope 保存的 `sync_state`。

`labels`、`annotations`、`payload` 使用 JSONB；对外使用业务 ID；数据库时间使用 TIMESTAMPTZ，API 输出 Unix 秒。`alert_source` 的接入方式、配置、同步状态与游标语义见 [CES 告警拉取契约](huawei-ces-alert-sync-contract.md) §4.1。

## 12. 验收标准与证据边界

核心验收至少覆盖：接入源与共享 token、firing/resolved、重复去重、关闭后新 lifecycle、列表/详情/时间线、全部人工状态动作、审计，以及 AI 分析入口。CES Pull 另按拉取契约 §13 验收。

### 12.1 单元、集成与前端测试

现有测试覆盖状态机、dedup、secret、Webhook 鉴权与请求级幂等、Source 创建/更新与创建审计、Pull 准入、CES 游标/恢复/租约/规则富化、Handler 权限和分页，以及前端详情语义、复制、掩码、资源解析和 AI 助手入口。测试文件存在不代表本轮已执行通过，运行结论应单独记录。

### 12.2 E2E 的实际覆盖

| 脚本 | 当前覆盖 |
| --- | --- |
| `scripts/e2e-alert.ps1` | Alertmanager 源创建、firing、重复 firing、resolved、关闭后新 lifecycle、认领、开始处理、手动恢复、AI 分析入口与时间线 |
| `scripts/e2e-alert-sync.ps1` | 非生产 fake 华为账号、Pull 源创建、Webhook 源 sync 返回 400、三轮拉取、独立恢复、重复观测、最近同步状态和 `alert_source_sync` 审计 |

`e2e-alert.ps1` 不包含转派、静默/取消静默、备注、无效 token、通用 Webhook 或完整 UI 验收。`e2e-alert-sync.ps1` 不包含真实 CES、多实例租约争抢、worker 定时调度、账号权限负向和全部规则富化分支。这些项目必须结合单元测试、专项接口或 UI/真实账号验收，不能从脚本名称推断通过。

2026-06-13 的历史联调记录只代表当时环境，不作为当前版本的执行证据；当前验收应重新记录日期、环境、脚本版本和结果。

## 13. 后续扩展

第二阶段可以继续补：

- SigNoz / 日志告警接入（Webhook 或拉取式，可复用 CES 拉取端口）。
- Zabbix 接入。
- 告警规则与静默规则管理。
- 告警聚合成 Incident。
- 通知策略与升级策略。
- 告警降噪规则：时间窗口、标签聚合、维护窗口、重复压缩。
- 与 Asset 自动关联的更强 matcher。

华为云 CES 告警拉取已落地（实现状态见契约内「实施状态」节）：`ops/huawei-ces-alert-sync-contract.md`。


## §6.3 Zabbix Webhook 接入（批次 7b）

`POST /api/alerts/ingest/zabbix/:source_id`——Zabbix webhook media type 推送接入，鉴权/幂等/响应包络与 §6.1/§6.2 相同。

**载荷约定**（`ZabbixWebhookPayload`）：Zabbix 消息模板用户可定制，平台兼容官方/社区模板通行字段：

- 标识：`event_id`（作 external_id/fingerprint，幂等与状态流转锚点，**模板必须包含**）
- 名称别名：`event_name` → `trigger_name` → `subject` 依次回退
- 严重度 `event_severity`：兼容文本（disaster/high/average/warning/information/not_classified）与数字字符串 0-5；映射 disaster|high→critical、average|warning→warning、其余→info
- 状态 `event_status`：`PROBLEM`→firing，`RESOLVED`/`OK`→resolved
- 资源：固定 `resource_type=host`，`host`/`host_name` 别名；`host_ip`、`trigger_id` 进 labels
- 时间：`event_date`+`event_time`（`2006.01.02`+`15:04:05`，按接入端本地时区）；resolved 取 `recovery_date`+`recovery_time`；缺失回退接收时刻
- `message` 进 annotations，`business_line`/`environment` 可覆盖接入源默认值

**Zabbix 侧配置**：创建 webhook media type 指向 `https://<platform>/api/alerts/ingest/zabbix/<source_id>`，消息模板建议 JSON 携带上述字段；认证头同其他 ingest 入口（§3.2）。

**已知边界**：单事件单告警（Zabbix 每次触发一个 event 一次推送）；恢复推送必须与问题推送共享同一 `event_id` 才能闭环状态流转。

## §6.4 Zabbix API 拉取接入（批次 F6b，2026-12-14）

Zabbix 拉取源（`type=zabbix` + `delivery_mode=pull`）复用 CES 拉取同一套编排基建：
共享租约/游标推进/轮次审计/手动 sync 端点与后台 worker（语义见 CES 拉取契约 §7-§11，不再重复）。

**与计划字面的偏差（如实登记）**：计划表述为 problem.get 轮询，但 problem.get 的
`time_from/time_till` 按**问题创建时刻**过滤——游标推进后长寿命问题的恢复事件
永远落在窗口外（恢复丢失不可接受）。实现采用 `event.get`（object=0/source=0 trigger 事件）：
每次状态变迁都是独立事件（`value=1` 问题发生 / `value=0` 恢复）且各有单调时钟，
时间游标天然覆盖两类变迁；firing 检测时效同为轮询间隔，不劣于 problem.get 形态。

**账号与凭据**：绑定 `provider=zabbix` 的 integration account（能力声明 `alerts`）；
v1 仅 `auth_type=api_token`（Zabbix 5.4+ Bearer 认证，`Authorization: Bearer <token>` 头）——
user.login 用户名/口令会话流程不支持（登记边界；Zabbix 5.4 起 API token 为推荐形态）。
凭据材料：`base_url`（Zabbix 前端根，api_jsonrpc.php 路径由客户端拼接）+ `api_token`；
两者缺一按配置错误显式失败，不静默降级。token 只在请求头使用，不落日志/审计/响应。

**拉取语义**：

- 单合成 scope（region=`zabbix`，无 project）——Zabbix 无 region/project 维度；
  游标键 `zabbix/` 复用 CES 同一套 sync_state 机制。`region_filter` 对 zabbix 源是无意义输入，
  创建/更新时显式拒绝（不静默忽略）。
- 窗口 `[cursor, roundCutoff]` 含边界 1s 重叠——重复事件由 ingest 幂等吸收（eventid 幂等键）；
  新 scope 首轮回溯 3600s，不导入全部历史。
- 单轮事件硬顶 2000：触顶时游标只推进到末条事件时钟（进度不丢，同秒剩余事件下轮重扫幂等吸收）；
  同一秒超过 2000 触发事件的病理场景会造成重复扫描不推进（如实登记边界，操作层可忽略）。
- 状态预归一：value=1→`alarm`、value=0→`ok`（CES 词汇），由 alert 层统一映射 firing/resolved——
  单一状态映射点，不在适配器复制状态机。
- 严重度：`severity_map` 键区间 zabbix `"0".."5"`（0 not_classified/1 information→info、2 warning→p3、
  3 average→p2、4 high→p1、5 disaster→p0 默认映射），与 CES `"1".."4"` 区间按源类型区分校验。
- 资源：`resource_type=host`，host id/name 取自事件 hosts[0]；trigger_id 进 labels。
- 恢复闭环：firing 与恢复是两条独立事件记录——同一窗口内先后到达时按序入库；
  问题发生与恢复都落在两轮间隙的"快闪"事件，只要事件本身在窗口内就会被捕获（event.get 语义保证），
  与 problem.get 形态的快漏语义不同。
- 错误语义：event.get 调用失败该轮 scope 记 incomplete+failure_code，游标不推进（下轮重试）；
  凭据/配置错误显式失败，不产生静默空轮。

**拉取分派**：`AlertSyncService` 单一编排入口不变——组合适配器按绑定账号 provider 分派
（zabbix→event.get 适配器，其余→CES observability 适配器）。worker 定时轮询对 zabbix 源自动生效
（`IsPullSource` 闭集扩展）。

**审计**：`alert_source_sync` 轮次审计与 CES 同构（scope 计数/状态/耗时），无 zabbix 专属动作。
