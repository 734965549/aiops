# internal/ai 模块说明

AI 上下文承载 Provider 配置、工具权限网关、告警分析、AI 会话与只读 Agent Loop、记忆/知识、分享、多模态和证据诊断。稳定接口以 `ops/ai-contract.md` 为准；本文先固定 Provider 与工具网关的当前实现，其他子能力仍按各自契约和后续复核记录判断完成边界。

AI 不是执行器。平台内置对话只读工具只负责取数；批次 L5h 唯一的提议工具也只生成进入 Execution 状态机的待确认/待审批任务。工具网关存在不代表可以绕过 Execution 直接派发或运行命令。

## 1. Provider 与工具网关能力边界

| 能力 | 当前实现 | 完成边界 |
| --- | --- | --- |
| Provider 配置 | 列表、同 ID 新增/全量更新、删除；数据库落库并同步当前进程注册表 | 无健康检查、测试连接、默认标记、分页或独立启停路由 |
| Provider 协议 | 类型 `a/b/c` 三种执行器 | 类型 b 是当前分析与助手主路径；类型 c 只是可选内部服务协议 |
| 密钥 | `api_key` 经 Integration Vault AES-GCM 加密，列表只返回 `has_api_key` | 不返回 `api_key` 或 `****` 字段；空白更新保留旧密钥，不能借此清空 |
| 工具授权 | 复用 Identity RBAC、数据范围、AI 工具权限和确认标志 | 静态路由、直接调用和对话内置工具的数据范围入口不同，不能混写 |
| 直接工具调用 | `POST /api/ai/tools/invoke` 授权后向指定 Provider 转发 | 不是平台内置工具的统一执行入口；返回数据由对应 Provider/Executor 决定 |
| 对话内置工具 | 23 个只读工具经 `Gateway.Validate` 校验后由 AI application 本地执行 | 不经 AI Provider 转发；模型补全仍只使用启用中的类型 b |
| 执行类工具 | 部分权限种子和通用转发能力存在 | 无平台内置 Execution 执行器；除批次 L5h 独立开放的 `execution.tasks.propose` 提议工具外，Agent Loop 不接收执行类工具 |

## 2. 本轮相关路由与权限

| 方法与路径 | 权限 | 当前用途 |
| --- | --- | --- |
| `GET /api/ai/providers` | `app:ai.providers:read` | 从数据库读取全部 Provider，按 provider_id 升序 |
| `POST /api/ai/providers` | `app:ai.providers:write` | 同 ID upsert；不是通用部分更新 |
| `DELETE /api/ai/providers/:id` | `app:ai.providers:delete` | 删除数据库记录并移除当前进程运行时配置 |
| `POST /api/ai/tools/invoke` | 入口 `app:ai.tools:invoke`，随后网关继续校验 | 直接工具调试与外部 Provider 转发 |
| `POST /api/ai/analyze-alert` | `app:ai.analysis:analyze`，内部工具复用同一权限 | 读取告警后调用动态选择的 Provider |
| `GET /api/ai/chat/models` | `app:ai:chat` | 只列出运行时启用中的类型 b 模型摘要 |

Provider 路由使用 `AuthorizeStatic`，只检查 RBAC，不按 Provider 的 owner/team/region 做数据范围隔离。直接 `/tools/invoke` 的路由中间件没有跳过数据范围：绑定了非 all 数据范围的用户会因路由缺少对象上下文而在入口得到 403；进入 Handler 后，网关还会按请求中的对象字段、可选 resource/action 和 tool_code 再校验一次。

AI 工具权限字典和角色绑定属于 Identity：

- 字典读取：`GET /api/identity/ai-tool-permissions`，需要 `app:identity.ai_tool_permissions:read`，后端支持 `permission_mode` 过滤。
- 角色绑定查询/全量替换：`GET|PUT /api/identity/admin/roles/:role_id/ai-tool-permissions`，分别需要上述读权限和 `app:identity.access_control:write`。
- 权限替换写 `identity_role / set_role_ai_tools` 审计，失败不回滚已完成的授权变更。

## 3. Provider 生命周期与配置语义

### 3.1 数据库与运行时

```text
API 启动
  -> ai_provider 为空时才写入 ai.providers YAML 种子
  -> 从数据库读取、解密并加载到进程内 ProviderRegistry
  -> 单条解密/配置失败只跳过该条，不阻断 API 启动

页面/API upsert
  -> 校验配置与出站 URL
  -> 写 ai_provider
  -> 再更新当前进程 ProviderRegistry
```

数据库是列表和持久化事实源，运行时注册表是实际调用事实源。启动时加载失败的记录仍可能在列表里显示 `enabled=true`，该字段不是运行时健康状态。数据库写入与内存更新不是跨资源事务；多实例之间也没有配置变更广播，其他实例不会因本进程写入而自动刷新。

删除是数据库硬删除加当前进程运行时移除；当前仓储对不存在的 ID 也返回成功，响应仍可为 `{ "deleted": true }`。Provider CRUD 当前只写应用日志，没有 `provider_create/update/delete` 操作审计。

### 3.2 upsert 是全量替换

除 `api_key` 外，省略字段不会保留旧值：

- `headers` 省略会写为空对象。
- `enabled` 在 Go 请求结构中是普通 bool，省略即为 false；前端新建表单默认 true，但 API 调用方不能依赖该默认值。
- `model`、`description`、`reasoning_effort` 和 `vision_enabled` 按本次请求覆盖。
- 类型 a/c 的 `model` 不会被服务端强制清空；它只对类型 b 执行器有实际意义。
- 新增必须提供非空 `api_key`；更新省略、空串或全空白都保留原密文。没有单独的密钥清除接口。
- `timeout_ms<=0` 由应用归一化为 300000ms。迁移 `0048` 的数据库默认值仍是 30000ms，GORM 模型和应用默认值是 300000ms；经应用写入通常使用后者。
- `reasoning_effort` 只接受空、`low/high/max`；`vision_enabled` 只影响类型 b 图片输入。YAML 种子当前不下发这两个字段，分别按空和 false 处理。

支持的执行器是 a/b/c，但服务端没有独立的未知类型白名单拒绝；未知类型可能完成 URL 校验并落库，调用时才因缺少 executor 返回 `UNAVAILABLE`。联调和生产配置只能使用已支持类型。

### 3.3 密钥、headers 与出站安全

- 只有 `api_key` 使用专用密文列，响应不含明文或掩码字段。
- `headers` 以 JSONB 保存并在 Provider 管理列表原样返回，不是秘密存储；不要把 Authorization、Token 或其他敏感值放入自定义 headers。
- 只接受 HTTP/HTTPS，禁止重定向；默认拦截私有、链路本地、metadata、组播和未指定地址，loopback 仅在 dev 或显式配置允许时可用。
- `ai.outbound_allowed_hosts` 非空时按精确主机或点号后缀白名单限制；保存和真正 Dial 前都做地址校验。
- 保存时的校验会解析 DNS，但不调用模型或工具端点。因此保存成功、`enabled=true` 和 `has_api_key=true` 都不证明网络、凭据、配额或模型可用。

### 3.4 协议与选择顺序

| 类型 | 当前协议 | 必填与结果边界 |
| --- | --- | --- |
| `a` | `POST <base_url>/v1/tools/invoke`，`Authorization: Bearer <api_key>` | base_url/api_key；响应体上限 1MiB |
| `b` | `POST <base_url>/chat/completions`，OpenAI 兼容 JSON/SSE | base_url/api_key/model；非流式响应上限 4MiB，含有限重试和保守降级 |
| `c` | `POST <base_url>/api/tool/invoke`，默认 `X-API-Key: Bearer <api_key>` | base_url/api_key；响应体上限 1MiB，兼容可选 ai-orchestrator |

直接 `/tools/invoke` 始终使用请求指定的 provider_id，不自动换 Provider。告警分析从运行时启用项按类型 `b → c → 其他`、同类型按 provider_id 升序选择；没有持久化的“默认 Provider”字段。对话模型目录只含启用中的类型 b，默认取 provider_id 最小的项；请求/会话显式选择的模型不可用时，按对话契约回退默认项。

## 4. 工具网关的三条调用链

```text
A. 直接调试
   POST /api/ai/tools/invoke
     -> 入口 RBAC / 数据范围
     -> Gateway.Validate（可选操作权限 + AI 工具权限 + confirmed）
     -> 指定 ProviderRegistry.Invoke
     -> 类型 a/b/c 外部执行器

B. 告警分析
   AnalyzeService 读取告警并收集已授权证据
     -> Gateway.Invoke(动态 Provider, alarm.analyze)
     -> 类型 b 生成分析，或类型 a/c 转发内部分析服务

C. AI 会话 / Agent Loop
   ChatService 对每个内置工具调用 Gateway.Validate
     -> RequiredPermission=app:ai:chat，SkipDataScope=true
     -> 具体 Alert / Observability / Integration / Asset Port 再做对象或账号数据范围校验
     -> 本地生成只读观测
     -> 单独通过类型 b ChatClient 调用模型
```

因此，`alarm.analyze` 在告警分析链中会交给 Provider，在对话链中只是本地读取告警快照；不能把同一 tool_code 理解为永远走同一个外部端点。

### 4.1 授权与确认的实际语义

| permission_mode | 行为 |
| --- | --- |
| `read_only` | 不要求 `confirmed=true` |
| `require_confirm` | 默认要求 confirmed；`permits_unconfirmed_invoke=true` 时允许未确认调用 |
| `deny` | 无论 confirmed 与否都拒绝 |

数据库列 `allow_confirm` 当前直接映射为响应字段 `permits_unconfirmed_invoke`。现有 `execution.runbook`、`inspection.runs.create`、`execution.tasks.propose` 种子同时是 `require_confirm` 且该标志为 true，所以绑定这些定义的 admin 在通用工具网关中可以在未勾选 confirmed 时通过。这与工具调试页“require_confirm 类工具必填”的绝对文案不完全一致，只代表工具网关确认豁免，不会绕过 Execution 自身的 pending_confirm/CONFIRM 状态机。

`allowed=false` 是业务拒绝，通常仍返回 HTTP 200 + `code="OK"`，前端必须继续检查 `allowed/reason/mode`。`allowed=true` 只表示授权通过且 Executor 已返回；类型 b 还可能在 `data.degraded=true` 中给出保守降级结果，不能把它解释为真实模型分析成功。

### 4.2 当前对话内置只读工具

`toolgateway/builtin.go` 登记前 14 个通用内置只读工具；批次 L5h 的 `runbooks.list` 由 `chat_tool_registry.go` 补充登记。下列工具均要求对应 AI 工具权限，并允许在受限 Agent Loop 中申请：

| tool_code | 本地执行能力 |
| --- | --- |
| `alarm.analyze` | 读取当前告警快照 |
| `metrics.query` | 查询并定稿指标证据 |
| `postgres.activity.query` | 查询 RDS for PostgreSQL 历史会话证据 |
| `alert.rules.list` | 查询告警规则 |
| `alert.rules.health` | 批量规则历史曲线体检 |
| `rds.backup.query` | 查询 RDS 备份策略与最近备份记录 |
| `accounts.list` | 列出当前用户可见的启用 Integration 账号 |
| `resource.analyze` | 读取当前资源上下文并推导云查询参数 |
| `resources.list` | 查询本地云同步资源清单 |
| `assets.get` | 读取 CMDB 应用/资源详情（批次 J5a，含非云资源） |
| `changes.list` | 浏览变更单（批次 J5b，应用/状态/风险/时间窗过滤） |
| `logs.search` | 自由检索日志（批次 J5c，区别于 logs.query 锚点补查） |
| `traces.search` | 自由检索链路（批次 J5d，区别于 trace.query 锚点补查） |
| `topology.get` | 读取服务依赖拓扑快照（批次 J5d） |
| `runbooks.list` | 列出可被提议执行的 Runbook 模板（批次 L5h；真实来源是 `chat_tool_registry.go`，需 `app:runbooks:read`，默认参数值不进入模型输入） |

**提议类写入口（批次 L5h，用户决策开放）**：`execution.tasks.propose` 位于独立的 `buildChatProposalRegistry`（不混入只读注册表，测试钉扎恰好 1 个条目），仅 `ai.execution_propose_enabled`（默认 true）开启时对模型可见/可达；模型只能以当前用户身份提议**待人工确认**的 Runbook 任务（闭集参数 Schema、来源 `ai_conversation` 恒 `pending_confirm`、每回合 2 个/每会话 5 个未终态配额、`app:executions:create` 二次校验、审计 `execution_propose`），`execution.tasks.dispatch` / `execution.command.run` 永远不可达。详见 `ops/ai-contract.md` §10.12.3；装配见 `cmd/api/wire_ai_execution.go`，适配器见 `infrastructure/execution/proposal_adapter.go` 与 `infrastructure/runbook/catalog_adapter.go`。

P1-5 定点补查六工具（`postgres.session.lifecycle` / `postgres.db_log.query` / `workload.resolve` / `trace.query` / `logs.query` / `changes.query`）与 P1-6 两工具（`app.metrics.query` / `rds.parameters.query`）经 `chat_tool_registry.go` 登记、同样进入 Agent Loop 白名单（契约 §10.28/§10.29）；上表 15 个与这两组 8 个合计 23 个内置只读工具。

`execution.runbook`、`execution.media.list`、`execution.tasks.dispatch` 和 `inspection.*` 等种子不等于平台内置对话工具已经实现；它们不在对话注册表。部分工具可在通用直接调用入口按权限转发给外部 Provider，但是否返回真实结果由 Provider 决定，不代表平台内置能力。`logs.search` 与 `execution.tasks.propose` 已分别按只读/提议工具落地，不再适用本段限制。

## 5. 审计边界

- Provider upsert/delete：只有应用日志，日志使用脱敏字段；没有操作审计动作。
- 直接 `/tools/invoke`：Handler 在调用后 best-effort 写 `resource_type=ai`、`resource_id=tool_code`、`action=tool_invoke`，Payload 含 provider_id/tool_code/resource/action/result；当前不写 `allowed/mode/reason`。只要 Gateway 没返回 Go error，即使 `allowed=false`，仍记为 `result=success`，不能据此判断业务已执行。
- 告警分析：写 `analyze_alert`，模型或工具降级记为 partial；不是由 Gateway 自动再写一条完整的 `tool_invoke`。
- 对话内置工具：ChatService 写详细 `tool_invoke`，含 allowed/mode/status/reason/evidence_id/result；对话再写 `chat_message`。这些记录与 Provider 配置日志不是同一审计通道。
- 以上操作审计均按现有 best-effort 口径处理，不与业务或 Provider 调用组成统一事务；Payload 不含 api_key，服务端也没有通用任意文本脱敏保证。

## 6. 前端实现与差距

入口为 `/system/ai-config`：

- `ProviderManager.vue`：列表、新增/编辑、启停和删除；类型 b 的 model、reasoning_effort、vision_enabled 与后端一致。
- `ToolConsole.vue`：选择 Provider，填写 tool_code/resource/action/payload/confirmed，展示原始 JSON，并对 `allowed=false` 弹出 reason。
- Identity 权限管理页：加载 AI 工具字典并对角色做全量绑定替换；403 时保留结构并禁用操作。

当前差距：

- 没有 Provider 健康状态或测试连接按钮，也没有启用状态筛选。
- 页面只显示“已配置/未配置”，不存在掩码值；表单提示中的“只显示掩码”不代表 API 返回 `****`。
- 页面编辑不携带 headers，会把通过 API/YAML 配置的自定义头清空。
- 工具调试页没有 owner_id/dept/team/region/tags 输入，也没有按工具定义动态阻止未确认提交。
- 对话右侧“可用工具”是固定目录，不读取当前角色的实际授权或 `permits_unconfirmed_invoke`。
- ProviderManager、ToolConsole 和 AI 工具角色授权没有专项前端 Vitest；页面错误主要依赖统一请求拦截器。

## 7. 迁移与验证覆盖

| 迁移 | 当前作用 |
| --- | --- |
| `0001/0002` | AI 工具权限表、Provider/直接调用 RBAC、基础工具与 admin 绑定 |
| `0010/0015/0016/0017` | 告警分析权限、工具权限管理、admin 权限修复 |
| `0020/0022` | Inspection/Execution 工具权限种子；不代表平台内置执行器 |
| `0048` | `ai_provider` 基表，无 Provider 记录种子 |
| `0053` | `ai_session_share` 会话只读分享；只存 token SHA-256，无外键 |
| `0055/0056` | 规则查询、账号/资源发现工具权限 |
| `0057` | Provider `reasoning_effort` |
| `0059` | Provider `vision_enabled` 与会话图片字段 |
| `0061/0062/0063` | PostgreSQL 历史会话、批量规则体检与 RDS 备份查询工具权限 |

已有覆盖：

- `provider_service_test.go`：空库种子、数据库优先、坏密钥跳过、更新保留 key、新增必须 key、reasoning 校验、脱敏和删除。
- `handler_test.go`：Provider 列表不返回 api_key、CRUD 参数/错误和直接调用主路径。
- `provider_test.go` / `outbound_test.go`：注册表生命周期、禁用、拒绝后不调用 Provider、出站限制、鉴权错误和响应脱敏。
- `chat_completion*.go` 测试：类型 b 协议、重试、降级、流式和多模态的部分行为。
- `provider_repository_test.go` 当前主要是 headers 与表名，不是完整 PostgreSQL CRUD 集成测试。

`e2e-ai-mock-provider.ps1` 是其他 AI E2E 的共享 fixture：创建保留 ID 的类型 b mock Provider，并在结束时删除。它不是完整 Provider CRUD E2E。现有 `e2e-ai-*.ps1` 主要验证 mock/fake 下的对话、证据、规则和 Loop，没有直接 `/tools/invoke`、Provider 全量更新、角色工具权限绑定或真实外部模型的完整专项验收；部分脚本在无 active 告警时还可能 SKIP 后正常退出。

本轮只静态核对，未运行 Go 测试、前端 Vitest 或 AI E2E，不形成运行通过结论。

## 8. AI 会话与 Agent Loop

### 8.1 路由、归属与历史范围

| 方法与路径 | 权限 | 当前语义 |
| --- | --- | --- |
| `GET /api/ai/chat/models` | `app:ai:chat` | 启用中的类型 b 模型摘要，含 vision_enabled |
| `POST /api/ai/chat/sessions` | `app:ai:chat` | 创建当前用户会话，写 chat_session 审计 |
| `GET /api/ai/chat/sessions?limit=20` | `app:ai:chat` | 当前用户会话，1–100 条，updated_at/id 倒序 |
| `GET /api/ai/chat/sessions/:session_id` | `app:ai:chat` | 会话及**最近 200 条**消息，按时间升序 |
| `POST /api/ai/chat/sessions/:session_id/messages` | `app:ai:chat` | 同步执行同一对话编排并返回最终回答 |
| `POST /api/ai/chat/sessions/:session_id/messages/stream` | `app:ai:chat` | SSE 事件流，不是逐字渲染最终 JSON |
| `POST /api/ai/chat/sessions/:session_id/messages/:message_id/feedback` | `app:ai:chat:feedback` | 仅 assistant 消息，valid/invalid 覆盖 |
| `POST /api/ai/chat/sessions/:session_id/archive` | `app:ai:chat` | active → archived，历史只读 |
| `POST /api/ai/chat/sessions/:session_id/unarchive` | `app:ai:chat` | archived → active，可继续提问 |
| `DELETE /api/ai/chat/sessions/:session_id` | `app:ai:chat` | 同事务删除消息和会话，重复删除 404 |

会话归属由 application 的 `loadOwnedSession` 校验，跨用户返回 403，未找到返回 404。会话列表只按 user_id 过滤；静态 RBAC 不替代归属检查。详情不是全量历史分页接口，超过 200 条时只返回最新窗口，不能据响应长度判断数据库总消息数。

归档/恢复在目标状态相同时不推进 updated_at，但仍写 `chat_session_status` 审计；归档后仍可重放已生成回答，新提问才返回 409。删除只保证消息和会话在同一数据库事务，后续审计仍是 best-effort。

### 8.2 一次发送的事务与执行顺序

```text
校验 content/images/client_message_id/provider_id
  -> 校验会话归属
  -> client_message_id 命中则重放或 409（先于归档检查）
  -> 加载最近 12 条模型历史
  -> AppendMessage(user + title/context/updated_at，同一事务)
  -> gather：工具权限、对象/账号数据范围、只读观测
  -> 记忆/知识注入
  -> 类型 b 模型 + 受限 Agent Loop
  -> finalizeAnswer：服务端 actions/证据过滤/执行提议权限校验
  -> AppendMessage(assistant + updated_at，另一事务)
  -> chat_message 审计与最终 answer 事件（best-effort）
```

用户消息和助手消息是两个事务，不是一次原子提交。模型、采集、取消或助手落库失败时，已保存的用户消息不会自动删除；只有走到取消检查点时才按取消语义处理并写 `chat_canceled`。审计不进入上述事务。

`finalizeAnswer` 会额外调用 `execution.tasks.propose` 的工具权限校验，把结果追加到 `tool_calls` 并写 `tool_invoke` 审计，然后生成 `execution.propose` action。**finalize 这一步只是权限检查，本身不创建 Execution Task**；该 action 对应的真实任务仍由前端调用 `POST /api/executions/tasks`。批次 L5h 起，如果模型已在 Loop 内显式调用 `execution.tasks.propose` 且参数合法，该调用会创建待确认/待审批任务并生成 `view.execution` action，不能与 finalize 的权限校验混为一谈。

### 8.3 消息幂等与模型选择

幂等键只在同一会话内生效，0050 的部分唯一索引兜底并发：

- 已存在用户消息和后续 assistant：返回首次 assistant 的 message_id、answer、tool_calls、references 和状态，不重新取数/调用模型，审计带 `replayed=true`。
- 只有用户消息没有 assistant：409 `FAILED_PRECONDITION`，无论上次仍在处理还是已经中断，调用方都不能假定正在运行。
- 并发撞唯一索引后回到上述两个分支；未传 key 不提供幂等。
- 服务端不比较请求内容 hash。相同 key 即使 content/context/provider_id 不同，也按首次结果重放，调用方必须为新的提问使用新 key。
- 会话级串行锁已落地（2026-12-04，PG advisory lock，见 `chat_lock.go`）：同一会话同一时刻只允许一条消息处理中，覆盖用户消息落库到回答落库全程；不同 key 的并发消息不属于该幂等保证。`FindAssistantAnswer` 取该用户消息之后的第一条 assistant，不是独立的外键关联。

模型选择优先级为请求 provider_id > 会话 context.provider_id > provider_id 最小的启用类型 b。请求或会话指定模型不可用时回退默认并在 uncertainties 首条说明；没有可用默认模型时返回 degraded/model_unavailable。

顶层 `provider_id` 只在会话尚未保存模型时写入会话上下文。已有模型后，API 调用方若要持久切换，需同时更新 `context.provider_id`；否则只影响本次请求。当前前端会同时发送顶层和 context 两个字段，因此页面切换可以保存，但不能把该行为推广到只传顶层字段的自定义客户端。

### 8.4 受限 Agent Loop 的实际约束

- 只读白名单为 23 个本地工具（循环内清单以 `chat_tool_registry.go` 注册表为准；工具目录元数据见 `toolgateway/builtin.go`）。批次 L5h 起 `execution.tasks.propose` 在独立提议注册表中、仅在提议端口装配时可达；其它执行类工具申请只生成 denied 观测，不调用 Execution。
- 批次 4.2 起 v2 是唯一内核（旧文本协议循环已删除）：模型以原生 tool_calls 申请取数，或输出自由文本最终回答；平台不再解析 JSON 回答信封。
- 取数轮模型调用硬顶 4（引擎 maxRounds，含无进展轮），单轮最多 4 个不同 `tool_code+params` 申请；同工具不同参数可分别执行。4 轮耗尽仍未产出最终文本时追加一次无工具收尾调用（先按 prompt 预算裁剪）；收尾成功返回正常回答，收尾仍返回工具请求或空文本则 degraded/agent_loop_exhausted，校验元数据与审计记 `forced_final=true`（旧 `forced_convergence` 键退役）。
- 单次 prompt 受模型 `context_window_tokens` 约束（未配置时用 `ai.chat_prompt_token_budget`，默认 32768）：引擎逐轮裁剪（历史→points→低优先级观测→记忆），裁剪到最小仍超限返回 degraded/prompt_budget_exceeded，不调用模型。输出侧由 provider `max_output_tokens` 或 `ai.chat_max_output_tokens`（默认 4096）决定，随请求下发 `max_tokens`，且不超过窗口一半。
- 整回合总预算默认 600 秒；超时返回 degraded/turn_budget_exceeded。
- 轮内同参数去重；跨轮不去重（批次 4.2 行为差异：重复申请再次执行，死循环防护由 maxRounds 硬顶保证）。
- 未注册工具（含 `execution.command.run` / `execution.tasks.dispatch` 等未开放执行工具，或提议端口关闭时的 `execution.tasks.propose`）申请按拒绝观测落账（`allowed=false`、`reason=tool is not allowed in agent loop`），原因经 tool-role 结果消息反馈模型；工具结果均经 tool-role 消息回传，user prompt 不重渲染。
- `loop_rounds` 是实际执行过工具调用的轮数（纯文本最终回合不计），单发回答为 0；所有工具观测进入 tool_calls 和详细 tool_invoke 审计。

**证据覆盖限制**：`ListAlarmRules` 不携带完整资源明细，规则资源优先通过 CES `ListAlarmRuleResources` 补全并用其 count 校正 `resource_count`，并透传 `resource_level` / `product_name`（维度名）；资源分组型规则再展开分组（单次规则列表最多 10 条、每条最多 3 个实例样本）；仍无资源维度时按 namespace + 规则维度名从本地云同步资源发现最多 3 个实例兜底（`scope_source=resource_discovery`，此时 `resource_count` 为空），并按规则名/描述中的引擎线索优先匹配同引擎实例，避免 PG 规则抽到 MySQL 实例。每条规则对最多 3 个实例取数、取越限最严重的样本；只有连实例发现也取不到时才 `no_resource_scope`。单次体检默认预算 400 次指标查询（总超时 180s、6 并发），按广度优先分配：先保证每条规则至少 1 个实例，剩余预算轮转补全全部实例（单规则上限 200），覆盖不全标记 sampled；有数据规则额外做近 24h/60s 分钟级复核（`recent_*`），`point_count=0` 的规则追加近 1 小时/60s 探测（`probe_point_count`，单次最多 6 条），区分“近期无数据”和“窗口无点”。进入 Prompt 的曲线最多 288 点，峰值时刻（`peak_at`/`peak_at_local`）、破限片段、越限时长与 `breach_by_hour`/`breach_top_hours`/`breach_days` 时段画像在降采样前按全量序列计算并保留（统计时区取 `app.timezone`，空值/非法回退 UTC）；规则窗口小于 60s 时按 recent_*（24h/60s）给出近似频率并注明口径，不再要求 1s 原始数据。系统提示词只保留安全边界、输出 schema、工具协议与“无证据不定根因”的通用约束，不固化具体领域成因或平台能力声明；模型可基于 `breach_top_hours`/`breach_days` 自行形成假设，并申请 `rds.backup.query` 获取备份策略与最近备份记录验证，未取得证据时列入 uncertainties。排查时应先核对 `scope_source`、`dimension_name`、`checked_resources`/`sampled`、`probe_point_count`、截断标记、聚合 period 与实际执行轮数，再决定是否缩窗复查。

### 8.5 SSE、取消与模型重试

服务端事件为 `stage/tool/delta/answer/error`：

- stage 为 gathering/thinking/answering；tool 是每次工具观测摘要；delta 分 thinking 与 answer。
- thinking delta 可在前端过程面板展示，answer delta 只计数，不渲染半成品 JSON；最终回答仍以 answer 事件的完整结构为准。
- 每 15 秒发送 `: ping` 注释，业务事件与心跳在同一 ResponseWriter 上串行写入；前端忽略注释和未知事件。
- 请求体错误在写 SSE 头之前返回 400；开始 SSE 后的会话不存在、归档、幂等冲突等通过 error 事件返回。
- 客户端取消或事件回调失败在 before_gather/before_model/before_persist/before_answer 检查点停止，不写 assistant，保留 user，并写 chat_canceled。
- assistant 落库后的最终 answer 推送是 best-effort：此时客户端断开不会回滚 assistant，也不会补写取消审计，不能绝对表述为“任何断流都不落回答”。

模型流式首段非空 SSE 行预算 60 秒，之后按连续无字节空闲计时，代码默认 180 秒，可由 `ai.stream_idle_timeout_s` 调整；任意非空行（含注释心跳）都会重置。整回合仍受 600 秒总预算限制。

未向客户端输出任何 delta 前，429、5xx、网络错误、首段/空闲超时、空响应可按预算最多尝试 3 次；其他 3xx/4xx 不重试。已输出 delta 后不重试，读流中断、空闲超时、空内容或输出长度超限会尽量形成 incomplete 并落库。429 的 Retry-After/配额恢复时长只保留时长信息，不写原始响应体。

### 8.6 独立工作台的当前差距

`useChat` 独立工作台使用流式接口，会话列表、创建/详情、归档/恢复/删除、模型切换、实时工具、停止和执行提议均已接线，但当前实现与理想交互仍有差距：

- ChatPanel 在归档提示前先清空输入和附图，不能保证“归档拦截不丢输入”。
- ModelControl 支持 disabled，但 ChatPanel 没有传 sending，生成期间模型选择器并未禁用。
- 刷新按钮只刷新会话列表；已加载会话没有通用的手动重新获取当前详情入口，409 文案所说的“刷新会话”需要额外导航或重新加载页面。
- 重试复用原 client_message_id。已有 degraded/incomplete 回答时只会重放旧结果，不会再次调用模型；乐观消息也没有按 message_id 去重，可能本地重复显示。
- 历史详情加载会清空重试内容，却仍恢复 failed/incomplete 状态，因此历史回答的重新提问按钮可能不可用。
- 无 answer/error 的连接中断最终按 failed 显示，即使回读已找到落库回答；主动 stop 与传输中断需要区分验收。
- 右侧工具目录仍是固定简表（只列部分工具，且不随 `ai.execution_propose_enabled` 动态隐藏 execution.tasks.propose），每个工具只显示最后一次状态；完整多轮调用已在 AnswerCard 按 round 分隔渲染。
- 同步 `sendChatMessage` 封装超时已对齐为 660 秒（2026-12-04，`CHAT_SYNC_TIMEOUT_MS`：600 秒回合预算 + 60 秒余量，与 nginx/server 超时链一致）；独立工作台走 SSE，不受该同步封装超时影响。

### 8.7 会话与 Loop 验证覆盖

已有后端测试覆盖 domain 状态/标题/上下文、ChatService 创建/归属/归档/删除、同步与 SSE、顺序和并发幂等、取消、模型选择与回退、Loop 白名单/轮数/轮内去重与申请硬顶/提议工具边界、工具参数和多种降级。Handler 测试覆盖 DTO、列表 limit、SSE 头/事件、错误和会话生命周期；toolgateway 测试覆盖模型重试、限流、部分输出和多模态。SessionRepository 当前测试主要是表名与 JSON 序列化，不是 PostgreSQL 事务/唯一索引集成测试。

前端现有 useChat Vitest 主要覆盖跨会话并发和同会话串行，SSE parser 覆盖基本分片/多行 data/取消识别，另有工具原因、AnswerCard 复制与建议来源徽标测试。上述归档输入、模型禁用、重试重放、历史重试、409 回读、模型切换和完整 Loop 展示没有专项前端测试。

`e2e-ai-assistant.ps1` 覆盖同步主路径、执行提议、顺序幂等、反馈、归档/恢复、删除和部分审计；degraded 仍可能只做结构断言，业务会话/消息/执行任务/审计保留，只有 probe 会话删除。`e2e-ai-stream.ps1` 覆盖 SSE、429、部分输出、可选慢流、归档、幂等和取消，`-SkipSlow` 会跳慢流，业务数据不清理。`e2e-ai-agent-loop.ps1` 覆盖只读 Loop、提议工具缺参 `invalid_argument`、发现工具和耗尽降级（`loop_rounds == 4`），并断言缺参提议不创建 `ai_conversation` 任务；没有 active 告警会打印 SKIP 后 exit 0，也没有覆盖全部预算、轮内去重/申请硬顶分支。三者都是 API/curl 脚本，不是浏览器 UI 验收。

本轮仅静态复核，未运行 Go 测试、前端 Vitest 或这些 E2E，不形成运行通过结论。

## 9. 相似案例记忆与知识沉淀

### 9.1 记忆案例的生命周期

当前只有 AI 助手回答的 `valid` 反馈会沉淀案例；`invalid` 只对已有案例降分。`source_type` 枚举包括 `chat_message`、`alert_analysis` 和 `knowledge_item`，但后两者没有实际写入方：

```text
SubmitFeedback(valid)
  -> 解析 assistant 回答 JSON
  -> degraded=false 且 summary 非空才沉淀（incomplete/降级回答不会入记忆）
  -> 按 AlertReader 读取会话告警生成指纹；失败仅省略 signature
  -> 记录 chat_message、source_message_id、application/resource、keywords、summary/recommendations/risk_level
  -> ai_memory_case 按 (user_id, source_message_id) 部分唯一索引幂等；重复反馈返回 created=false

SubmitFeedback(invalid)
  -> 按 user_id + source_message_id 查已有案例
  -> quality_score -2；score<=-2 转 retired；不存在时 no-op
```

`quality_score=1` 表示第一次 valid；`invalid` 不要求案例仍在 active，`ApplyFeedback` 对 retired 继续降分但不会再改回 active。手动启用只是恢复检索，质量分保持原值。

检索只查当前用户、`status=active` 的案例，最多 3 条。SQL `match_rank` 与领域优先级一致：`alert_signature` 精确命中 3、`application_id` 或 `resource_id` 命中 2、keywords 全文命中 1；同分按 `quality_score`、`updated_at`。signature 的维度只取 `instance_id/cloud_resource_id/pod/node`，keywords 由摘要、建议、告警名、资源类型和用户问题按分隔符切词生成，PostgreSQL 端用 `simple` 分词。回答 `references` 的 memory_case label 是“历史案例：<摘要>”，摘要最多 80 runes，无 URL。

自动 valid/invalid 引起的沉淀或降分不写独立操作审计；其事实反映在 `chat_feedback` 与 `chat_message.memory_used/memory_status`。管理端手动启停才写 `memory_review`；目标状态相同时幂等返回当前案例且不写审计。0051 无外键，案例删除不随会话删除级联。

### 9.2 知识条目、审核与反馈统计

`ai_knowledge_item` 只有 `active` 会注入；`draft` / `disabled` 不进 Prompt，也不产生 references。注入按 scope 匹配 global/application/resource_type，取数先由仓储筛 active 目标，再按 hit_count 倒序、updated_at 倒序选择；单次最多 5 条，标题+内容累计最多 3000 runes，超长条目直接跳过而非截断。附加段由服务端生成，固定包含 item_id、标题和内容，不接受模型或前端覆盖。

命中统计在回答落库后执行；`valid` 反馈给本轮 references 中的条目 useful_count +1，并评估自动停用。`invalid` 不减 useful_count，只执行评估：active、`hit_count>=5` 且 `useful_count=0` 时转 disabled，清空 reviewer 并写 `knowledge_review(auto_disable)`。该评估 best-effort，不阻断反馈接口。

管理接口：

| 方法与路径 | 当前语义 |
| --- | --- |
| `GET /api/ai/knowledge/items` | status/scope 精确过滤；limit 1–100 默认 20，offset 分页 |
| `POST /api/ai/knowledge/items` | manual 来源固定 draft |
| `PUT /api/ai/knowledge/items/:item_id` | 全量替换 scope/scope_ref/title/content；active 回 draft 并清空 reviewer，但保留 hit/useful 计数与 origin |
| `POST /api/ai/knowledge/items/:item_id/review` | activate/disable 前只校验存在；activate/disable 分别写 reviewed_by/reviewed_at |
| `DELETE /api/ai/knowledge/items/:item_id` | 硬删除；重复删除 404；审计 `knowledge_review(action=delete)` |
| `POST /api/ai/knowledge/aggregate` | 反馈聚合，见 §9.3 |

| `POST /api/ai/memory/cases/:case_id/status` | active/retired 间流转；同状态幂等返回当前案例且不写审计 |

自动停用属于机器状态变更，仍归在 `knowledge_review`，审计 actor 为空。没有单独的条目历史或版本接口。

### 9.3 反馈聚合与边界

```text
POST /api/ai/knowledge/aggregate
  -> application_id 必填
  -> 读取当前操作者在该应用下 status=active 的记忆案例
  -> 不足 min_cases 返回 insufficient_cases，不建条目
  -> 足够时按 scope=application + origin=feedback_aggregate 查同一条目
  -> 不存在则 created；draft/disabled 则 updated；active 则 skipped_active 且不覆盖
```

`min_cases<=0` 使用 3。它只是“至少需要多少案例”的阈值，服务端没有将其限制为最大 20 的入参校验；仓储聚合取数上限固定为 20，传入更大阈值通常只会得到 insufficient_cases。生成条目 ID 固定为 `agg-<application_id>`，内容按案例列出摘要和最多 2 条建议，单条摘要最多 300 runes；标题为“应用 <id> 历史有效经验”。聚合只读当前操作者自己的案例，不跨用户聚合。

### 9.4 管理端与验证边界

- 记忆管理路由要求 `app:ai:memory:manage`（0054），知识管理要求 `app:ai:knowledge:manage`（0052），未注入授权适配器时对应路由不注册。管理端是静态 RBAC；列表能按 `user_id` 查询其他用户案例，但没有对象级数据范围过滤。
- `GET /api/ai/memory/cases` 支持 status/user_id/application_id/resource_id/keyword/limit/offset；keyword 对 summary/keywords/application_id/resource_id ILIKE。`session_id` 有值才返回。
- MemoryManager 页面目前只传 status/keyword/user_id，`limit=100`，未使用 application_id/resource_id/offset，也没有分页控件；详情未展示 session_id。KnowledgeManager 未展示审核人/审核时间/创建者，聚合 UI 固定默认 min_cases=3，激活/停用没有二次确认（仅删除有）。两者均无前端 Vitest。
- 后端已有 domain、service、management、aggregate、chat 注入、analyze similar_cases 和 Handler 测试；仓储测试主要是 JSON 序列化口径，不是 PostgreSQL 检索/索引集成测试。
- `e2e-ai-memory.ps1` 不使用管理列表、不校验 quality_score/幂等；首条回答 degraded 会 SKIP 后 exit 0，业务会话/消息/审计保留，案例最终为 retired。它没有直接覆盖 9.9.1 的管理口径、跨用户、error 或 memory_review。
- `e2e-ai-knowledge.ps1` 需要 0052+0054 和 dev/mock，finally 只删除残留条目、retire 残留案例、清理 mock，会话不删。它部分覆盖 draft/激活/注入/停用/valid/聚合/记忆列表/retire，不覆盖 403、编辑回草稿、自动停用、聚合幂等/skipped_active/insufficient_cases 的全部断言或 UI。

本轮仅静态核对，未执行 Go 测试、前端 Vitest 或这两个 E2E，不形成运行通过结论。

## 10. 会话只读分享与图片输入

### 10.1 分享路由与装配

| 方法与路径 | 权限 | 当前语义 |
| --- | --- | --- |
| `POST /api/ai/chat/sessions/:session_id/shares` | `app:ai:chat` | owner 创建只读分享，返回一次性明文 token |
| `GET /api/ai/chat/sessions/:session_id/shares` | `app:ai:chat` | owner 查询会话全部分享记录（含撤销/过期） |
| `DELETE /api/ai/chat/sessions/:session_id/shares/:share_id` | `app:ai:chat` | owner 撤销分享，幂等 |
| `GET /api/ai/chat/shares/:token` | `app:ai:chat` | 任意具备权限的登录用户只读访问共享会话 |

分享是 ChatService 的可选能力：`SetShares` 未注入仓储时四个接口返回 503 `UNAVAILABLE`，其余对话能力不受影响；`cmd/api/main.go` 当前已注入 `ai_session_share` 仓储，因此标准装配下能力可用。创建/列表/撤销先经 `loadOwnedSession` 校验归属，非 owner 返回 403；访问分享不校验会话归属。分享路由挂在 `chatHandler != nil` 分支下，与其它会话路由一致。

### 10.2 分享生命周期与安全语义

```text
CreateShare
  -> 校验归属 -> TTL 归一化（0=默认 168h，合法区间 1–720h）
  -> 统计同会话 active 且未过期的链接数，>=10 返回 409
  -> 生成 32 字节随机 token（base64url，43 字符），落库只存 SHA-256 十六进制
  -> 审计 chat_share_create（payload 含 session_id/share_id/expires_at/result）
  -> 明文 token 与 share_url=/ai-assistant/shared/<token> 只在本次响应返回

ViewSharedSession
  -> 按 token 哈希查记录 -> Usable 校验（撤销/过期不可用）
  -> 加载会话与最近 200 条消息（同 §8.1 详情窗口）
  -> 审计 chat_share_view 按访问者 user_id 记录
```

- 过期、已撤销、token 不存在、会话已删除统一返回 404，不能区分“曾经存在过”；撤销时跨会话的 `share_id` 也按 404 处理，避免探测。
- 删除会话**不会级联删除**分享记录（0053 无外键，仓储也没有删除方法）；链接失效由访问时“会话不存在 → 404”保证，`ai_session_share` 中的残留记录会一直存在。
- 撤销幂等：已撤销再撤销返回当前视图且不更新数据，但**每次调用仍会写一条 `chat_share_revoke` 审计**，与记忆状态幂等不写审计的口径不同。
- 分享列表按 `created_at` 倒序返回全部记录，不返回 token 或哈希；已归档会话的分享仍可访问（归档只限制新提问）。
- 审计 payload 不含 token、消息正文或回答内容；访问日志与请求日志中间件通过 `pkg/transport/http.RedactSensitivePath` 把 `/api/ai/chat/shares/<token>` 脱敏为 `/api/ai/chat/shares/<redacted>`。
- 分享不改变数据范围判断：能打开链接的充要条件是已登录且具备 `app:ai:chat`，不做对象级数据范围过滤。

### 10.3 图片输入（migration 0059）

`normalizeChatImages` 校验：最多 3 张；仅接受 `data:image/(png|jpeg|webp);base64,` 前缀；base64 解码后单张 ≤2MB 且非空。远程 URL、其它 MIME、非法 base64、空 payload 都是 400 `INVALID_ARGUMENT`。文本为空但带图时服务端补默认提问“请分析这张图片。”；文本与图片均为空在写 SSE/落库之前返回 400。

视觉门控发生在**幂等重放与归档校验之后、用户消息落库之前**：本轮实际模型未开启 `vision_enabled` 时返回 400，不落用户消息、不调用模型。本轮模型按 请求 `provider_id` > 会话 `context.provider_id` > 默认模型 解析，请求/会话指定的 provider 不在目录中时按默认模型的视觉开关判断，运行时无模型目录时直接 400。归档会话带图发送先命中归档 409，不会走到视觉校验。

```text
sendMessage
  -> normalizeChatImages（400 不落库）
  -> 幂等重放 / 归档校验
  -> chatVisionSupported(requestedProviderID)（400 不落库）
  -> AppendMessage(user, images 落 images_json)
  -> generateAnswer：首轮 + Loop 各轮模型调用均携带 images
```

- 类型 b 执行器把带图 user 消息构造为 OpenAI 兼容 content 数组（`text` + `image_url`）；无图消息仍是纯字符串，报文不变。registry 未实现视觉通道时 `completeModel` 明确报错，正常流程已被前置校验拦截。
- 送入模型的会话历史（最近 12 条）只保留 Role/Content 文本，不回放历史图片；图片只在当前回合的模型调用中携带。
- `ai_session_message.images_json`（JSONB，可空）只写 user 消息；assistant 消息不写。会话详情与分享访问的消息视图返回 `images`（omitempty，仅 user 消息非空时）。
- `chat_message` 审计 payload 增加 `image_count`；图片 base64 不进入日志、审计 payload 或 Prompt 文本字段；记忆/知识沉淀不读取图片内容。

### 10.4 前端实现与差距

- `ProviderManager.vue` 以「视觉能力」开关维护 `vision_enabled`；`GET /api/ai/chat/models` 返回 `vision_enabled`，聊天页据此启用/禁用图片按钮。
- `ChatImagePicker.vue` 支持点击上传与粘贴（ChatPanel 的 paste 事件转 `addImageFiles`）；≤300KB 原样读取，>300KB 经 canvas 缩放最长边 1280 后按 JPEG 0.85 重编码，压缩后仍超 2MB 拒绝；预览条可删除，非视觉模型下按钮禁用且粘贴给出提示。
- `ChatUserMessage.vue` 用 `ChatMessageImages.vue`（a-image，可点击预览）渲染用户附图缩略图；独立工作台与全局浮层共用同一图片通道。重试复用同一 `client_message_id` 并重新携带附图，服务端按幂等重放，不重复调用模型。
- `ShareDialog.vue` 提供 1/7/30 天有效期选项，生成后弹窗内展示完整链接并复制，历史分享可撤销；token 不持久化。
- **当前差距**：`SharedSession.vue` 的用户气泡只渲染文本，未复用 `ChatMessageImages`，因此分享页不展示附图——API 已返回 `images` 字段，仅前端渲染缺失，验收 9.16.6 的“分享页只读展示图片”当前不成立。ShareDialog/SharedSession/useChat 图片链路也没有专项 Vitest（`imageInput.spec.ts` 只覆盖工具函数本身）。

### 10.5 验证覆盖

- `chat_share_test.go`：token 哈希与默认 TTL、TTL/owner 校验、active 上限、只读 active 链接、过期与已删会话隐藏、owner 与跨会话撤销、未装配 503。
- `chat_images_test.go`：normalize 规则（数量/MIME/远程 URL/非法 base64/空 payload/超限）、视觉通道调用与落库、纯图片默认提问、非视觉模型 400 不落库、无目录 400；`chat_vision_test.go`：同步/流式多模态报文与无图纯文本报文。
- `e2e-ai-assistant.ps1` 的 share 步骤覆盖创建 24h 分享、访问链接、撤销后 404 与 `chat_share_create/revoke/view` 审计；不覆盖分享列表接口、过期链接、owner 边界、active 上限（由单测覆盖）与跨账号语义（需人工）。**图片链路没有任何 AI E2E**，报文与拒绝语义依赖单测，视觉效果需真实模型人工验证。

## 11. 全局浮层与消息排队

对话状态与排队全部在前端 `useChat` 组合式函数内维护，后端没有排队或会话锁概念；同一会话的并发消息仍按 §8.3 幂等语义处理（不同 key 各自成轮，无串行保证）。

### 11.1 挂载与生命周期

```text
BasicLayout（登录后的统一布局）
  -> provide(ChatControllerKey, useChat())  // 全应用唯一控制器实例
  -> AIAssistantOverlay 通过 useSharedChat() inject 同一控制器
  -> 独立工作台 /ai-assistant 同样 inject，浮层与工作台共享会话、消息与队列
```

- 控制器挂在布局层，路由切换不销毁：跨页导航时后台生成与本地消息保留；登出或布局卸载时 `onUnmounted` 中止全部流并清空队列。
- 所有状态只在内存中，不写 localStorage；刷新页面即丢失排队条目与乐观消息，正在生成的回合由服务端按取消检查点或正常完成落库。
- 浮层是右侧抽屉（480px，窄于 560px 时全宽），`unmount-on-close` 只卸载面板 DOM，控制器状态不随之丢失。

### 11.2 浮层入口与页面上下文

- 入口：顶栏「AI 助手」按钮、快捷键 `Alt + A`（toggle，带确认弹窗等场景也可用）、告警详情的「问 AI 助手」。前两者为默认入口；告警页 `askAI` 先 `syncAlertAIContext` 写入告警上下文，再以 `openOverlay({ selectSession: true })` 打开**会话选择器**。
- 默认入口打开时若尚无激活会话，自动加载会话列表并选中最近会话；选择器入口只列会话不自动打开，可继续历史会话或新建会话（新建会话携带当前页面上下文，如 `alert_id`）。
- 抽屉顶部展示 `aiContext.summary`；页面上下文写入方与字段见契约 §10.8（告警详情、资产、执行、观测查询写资源级字段，路由切换只保留同页资源，其余清理）。`stores/aiContext.spec.ts` 覆盖凭证类自由文本丢弃、`execution_id` 视为资源级、同页保留与显式选择器入口等 6 项。
- 「完整工作台」、回答引用导航（`onNavigate`）和「生成执行计划」成功后都会先关闭浮层再跳转；执行提议跳转 `/executions?task_id=` 并进入 pending_confirm。

### 11.3 同会话排队

```text
send(content)
  -> 归档会话直接拦截提示，不进队列
  -> 目标会话 state.sending=true 时：构造 QueuedChatMessage 入队后返回
       （content/images/context/provider_id/client_message_id 均按入队时刻快照冻结）
  -> 否则 sendNow 直接发送

sendNow 完成/失败 finally
  -> sendNextQueued：取出队首自动发送，直到队列清空
```

- 队列条目独立生成 `client_message_id`；排队期间切换页面、模型或上下文不影响已入队条目的快照。
- 生成中点击停止：按钮文案变为「停止并清空队列」，`stop()` 清空当前会话队列并中止当前流；服务端按取消检查点保留 user、不写 assistant。
- 队列管理（置顶/删除/清空）只作用于**当前激活会话**的队列；后台会话的队列需要切回该会话才能管理，会话列表以「生成中」标记后台在途会话。
- 删除会话会先中止该会话流并清空其队列，再调用删除接口。
- 已归档会话的排队条目发送时被服务端 409 拒绝，队列不会因此整体终止：剩余条目会逐条尝试、逐条失败，最后一条错误留在面板。
- 重试按钮复用旧幂等键与附图（§8.6 缺口不变）；若当前会话生成中，重试同样进入队列而非并发请求。

### 11.4 跨会话并发

每个会话有独立 `SessionChatState` 与 `AbortController`，不同会话可同时生成，互不串消息；`selectSession` 命中本地已加载、生成中或有队列的状态时直接接管本地状态，不回源覆盖乐观消息。同步阻塞只存在于同一会话内。

### 11.5 验证覆盖与差距

- `useChat.spec.ts`：1 个用例覆盖跨会话并发、同会话第二条入队、首条完成后自动发送与列表 `sendingSessionIds` 标记。
- `BasicLayout.spec.ts`：4 个用例覆盖共享控制器跨页语义——路由重挂载不换控制器实例、在途流不被中止（整布局卸载才 abort）、跨页队列顺序/置顶/删除与「停止并清空队列」。
- `AIAssistantOverlay.spec.ts`：4 个用例覆盖选择器不自动打开、选择历史会话、带告警上下文新建会话与默认入口自动选中。
- `QueuedMessageList.spec.ts`：1 个用例覆盖置顶/删除/清空事件透传；`chatSessionState.ts` 类型无独立测试。
- 当前差距：归档会话排队逐条失败、删除会话清理、`Alt + A` 快捷键与窄屏宽度无专项测试；排队条目与乐观消息不持久化，刷新后丢失，不能把浮层当作可恢复的工作区。

## 12. RDS PostgreSQL 会话证据与场景诊断

### 12.0 场景化诊断架构

`internal/ai/engine/scenario.go` 定义场景包接口：`Match` 负责按指标/资源/标签打分，`EvidencePlan` 声明证据需求，`DeriveFacts`/`Classify`/`Recommendations` 生成平台确定性事实、根因分类与建议，`PromptAppendix` 注入场景约束。当前注册顺序为 `generic`（兜底）、`pglongtx`、`hostsat`、`rdsconn`、`elb`、`evs`、`dms`、`dcs`、`rdsinst`、`ecsproc`、`obs`；生产装配（`cmd/api/ai_scenarios.go`，由 `main.go` 调用 `registerAIScenarios()`）、application 测试与 replay runner 两处必须同步注册（`internal/ai/application/scenario_testmain_test.go`、`internal/ai/replay/engine_runner.go`）。

`EvidencePlan` 是采集门控的权威来源：Chat 首轮、analyze-alert、告警触发采集、手动补采与直连证据回读统一按场景是否声明 `postgres_activity` 判定；伴随资源指标由场景包导出规格。场景化自动预采还覆盖 `application_log`/`trace`/`topology`（CMDB 依赖/别名 + 告警应用名候选、非 RDS 服务级 trace、Pod 级 `k8s.pod.name` 回退）与 `rds_parameters`/`application_metrics`（参数白名单全量、有工作负载解析时核心应用指标白名单），未自动取到的证据仍作为缺口如实暴露，不得由场景或模型伪造。

`hostsat` 已从简单 cpu/mem/disk saturation 扩展为 ECS 主机切片：匹配 `SYS.ECS`/`AGT.ECS` 的 CPU/内存/磁盘使用率告警；除主指标与跨 namespace 伴随指标外，还按 EvidencePlan 接入 14 天逐小时 `metric_periodicity`、近期变更，以及 `ai.process_metrics_enabled=true` 时按 hash 字典序稳定排序后的 agent top-5 进程 CPU/内存序列。初始指标取数把 CES 告警 `period=1` 正确理解为“原始周期”枚举而不是 1 秒：`AGT.ECS` 按 60s、`SYS.ECS` 按 300s 主流粒度偏好，并按 1440 点上限随窗口上调；这是保守近似，不伪装精确还原 Xen/KVM 原始采样间隔。事实层把告警主指标阈值/持续模式、最多 8 条伴随测量、周期画像与最多 5 条合并进程事实分开；分类只确认 `cpu_saturation`/`memory_saturation`/`disk_saturation` 的饱和状态与已有统计支持的模式；越限片段统计缺失时模式为未知，不得默认成持续型或阵发型。阈值判定按告警规则 operator 解释（仅 `>`/`>=` 高水位方向可确认饱和），不会把伴随、进程或周期证据当作主指标，也不会在没有证据时断言进程、流量或定时任务是负载驱动因。

### 12.1 触发与两条取数入口

PostgreSQL 会话证据自动采集由场景 `EvidencePlan` 门控：`pglongtx` 匹配 `SYS.RDS + oldest_transaction_duration` 长事务告警，`rdsconn` 匹配 `SYS.RDS + rds083_conn_usage`（含采集层别名）连接使用率告警。两类场景都会生成 `diagnosis`；不匹配这些场景的普通文本对话不会出现 PostgreSQL 会话诊断，通用告警仍可能只有指标事实或保持 `undetermined`。

```text
Chat gather    collectPostgresObservation：场景 EvidencePlan 声明 postgres_activity 才自动取数（先 checkTool 校验 AI 工具权限）
Chat Loop      refreshPostgresObservation：模型显式申请 postgres.activity.query；
               params 支持 from/to（必须成对，缺省取告警证据窗口）与 limit
               （正数为期望行数上限；缺省/0/超过配置时按 ai.postgres_evidence_row_limit 生效）
Analyze        collectPostgresEvidence：告警分析入口，同样先校验工具权限与场景 EvidencePlan
               -> derivePostgresEvidenceQuery：account/region/project/instance/窗口按告警或资源上下文推导，
                  应用日志检索提示按场景包分流（pglongtx/rdsconn 关键字不同）
               -> PostgresCollector.Collect（ak_sk 账号 + 数据范围校验 + 15s 预算）
               -> finalizePostgresEvidence：聚合 v2 会话生命周期，先定稿独立 Top SQL/等待事件快照，
                  再落库 activity；存在锁信号时派生并落库独立 postgres_lock 快照，最后进入诊断与模型
               -> pglongtx: buildPostgresDiagnosis；rdsconn: scenario DeriveFacts/Classify
```

查询参数不允许自由指定连接地址或实例：`instance_id` 从告警 labels（`rds_instance_id`/`rds_cluster_id`/`cloud_resource_id`）、指标维度或资源 `cloud_resource_id` 推导；缺失时按 `no_rds_instance` 跳过。

#### 12.1.1 伴随资源证据（design §5.5）

analyze-alert 与 Chat 首轮在对应分析/指标工具授权和账号级数据范围通过后，按场景包导出的伴随规格并发按需采集可选指标：`pglongtx` 为 `rds001_cpu_util`、`rds002_mem_util`、`rds083_conn_usage`、`disk_io_usage` 4 项；`rdsconn` 为 `rds001_cpu_util`、`rds002_mem_util`、`disk_io_usage`、`rds042_database_connections`、`active_connections` 5 项（告警主指标 `rds083_conn_usage` 不重复采集）；`hostsat` 为 ECS 跨 namespace 伴随集：实例 CPU/磁盘读写速率/网络出入带宽/网络连接数走 `SYS.ECS`（偏好 300s），内存使用率与 IO wait 走 `AGT.ECS`（偏好 60s），告警主指标按采集层归一化后的指标身份剔除（AGT 别名不重复、SYS 原生跨层互证保留），且实例级查询只保留 `instance_id` 维度；实例维度不可定位时不发起 provider 查询；编排层保留逐指标 `skipped` 观测，coverage/缺口以 `missing` 与具体原因如实表达未采集。`elb` 为 ELB 切片伴随集：`m9_abnormal_servers`、`ma_normal_servers`、`l4_in_bps_usage`、`l4_out_bps_usage`、`l4_con_usage`、`l7_qps_usage`、`l7_con_usage` 7 项全部走 `SYS.ELB`、只保留 `lbaas_instance_id` 维度、偏好 300s，告警主指标按名称剔除不重复采集；L4 实例上 L7 指标无数据点进入覆盖缺口。`dms` 为 DMS 切片伴随集：`current_partitions`、`group_msgs`、`topic_messages_remained`、`consumer_messages_remained`、`messages_remained`、`network_bandwidth_usage` 6 项走 `SYS.DMS`、只保留 `kafka_instance_id` 维度、偏好 300s，告警主指标按名剔除；`dcs` 为 DCS 切片伴随集：`memory_usage`/`cpu_usage` 两项走 `SYS.DCS`、沿用告警标签实例/节点维度、偏好 300s，告警主指标按名剔除；EVS 场景不声明伴随指标（事件型告警无可靠伴随容量维度）。RDS 伴随查询复用告警的 account/region/project/namespace/dimensions/窗口/period/aggregator；ECS 伴随查询复用账号/项目/窗口/aggregator，并按场景规格覆盖 namespace、维度键与偏好 period。两类伴随查询都清空告警 threshold/operator；每个指标独立定稿并落 `ai.metric_evidence.v1` 快照。`ResourceEvidence`/`resource_saturation` 只是送入本轮诊断的聚合视图（`ai.resource_saturation_view.v1`），不是额外持久化证据；聚合视图同样按 `evidence_payload_max_bytes` 裁剪，超限先丢弃 points 保留统计，避免伴随维度绕开输入预算；逐维度失败和零数据点保留在 observations / `resource_saturation_collection`；零数据点序列不生成资源瓶颈事实，也不进入聚合视图。`pglongtx` coverage 的 `resource_saturation_metrics` 全可用为 `ok`、部分可用为 `partial`、无数据/维度缺失跳过/规格未覆盖为 `missing`，采集或权限失败导致全不可用为 `failed`、collector 未运行为 `optional_missing`；`rdsconn` 当前通过 `missing_evidence` 暴露缺口，尚无独立 coverage v2 剖面。首版不做告警触发后台批量预采，因为 CES 历史指标在恢复后仍可查询。

### 12.2 采集与脱敏边界

- Collector 校验 `no_account/no_region/invalid_rds_instance_id`（仅允许 `[A-Za-z0-9-]{1,128}`）、时间范围非法或超 7 天时按 `skipped` 返回；账号非 `ak_sk` 按 `unsupported`；数据范围不足按 `permission_denied`；账号/凭据/project_id 解析失败按 `error`。
- 三组接口（历史会话、等待事件、Top SQL）共享 `ai.postgres_evidence_timeout_ms` 总预算（默认 15000ms）；每页最多 1000 行，每类分页上限由 `ai.postgres_evidence_row_limit` 控制（默认 2000，显式更小 limit 优先），分页保留上游 `total_count`（省略时 -1，达到预算行数仍按 `truncated=true`）。历史会话是主证据：主接口失败整体 error/permission_denied；等待事件或 Top SQL 失败保留会话事实，进 `missing_evidence/collection_errors`，不改写成“没有等待/没有 SQL”。
- 实例时区：RDS 时间文本不带时区。采集器用不超过总预算 20% 且封顶 2s 的可选 `ListInstances` 查询读取实例 `time_zone`；成功时把无时区采样/事务/查询时间规范化为带 offset 的 RFC3339 并写 `sample_time_timezone`，失败时保留原文、内部按 UTC 计算轮次/覆盖范围并记录 `limitations=sample_time_timezone_unresolved_assume_utc`，不阻断主证据。
- 脱敏在映射层完成：用户名转 `user_hash`（SHA-256 前 16 位）；客户端地址 IPv4 保留 `/24`、IPv6 保留 `/64` 网段，非 IP 标识哈希化；`sql_statement` 原文不保存，只留规范化空白后的 `sql_hash`、深度 0 关键字解析的 `sql_operation` 和最长 300 runes 的 `sql_summary`。摘要把字符串/数字字面量统一替换为 `?`，移除行注释、嵌套块注释与 dollar-quoted 内容；未闭合字符串从起点截断，异常 SQL 不会泄露原文。
- 定稿快照先落库再进入模型：activity 使用 `schema_version=ai.postgres_activity.v2`，原始采样先按 pid 聚合为 `session_lifecycles` 并按指标全量点降采样前的 `breach_episode_windows` 生成 `session_rounds`；原始 `sessions/wait_events/top_sql` 不嵌入 v2 payload。Top SQL（聚合后）与等待事件分别落 `ai.postgres_top_sql.v1`/`ai.postgres_wait_events.v1` 独立快照，各有 evidence_id、`source_evidence_id`、独立字节预算和截断计数。activity payload 超限先压缩生命周期明细序列（完整首末采样保留，每个保留 pid 至少保留诊断优先级最高的一条状态转移），再按轮次均衡淘汰低优先级 pid；维度快照编码/落库失败只让该维度 fail-closed 并进入 missing_evidence，activity 存储未装配或写库失败时原本 `ok` 的结果仍整体 **fail-closed** 转为 `error`（`postgres_snapshot_store_disabled`/`postgres_snapshot_persist_failed`）并清空 evidence_id。非 OK 结果清空记录、`retained_count=0` 并追加 `postgres_activity`/`postgres_lock` 缺失。
- 生命周期排序：锁等待优先，其次最大事务时长倒序、最后采样时间倒序、session id 升序；`evidence_type=postgres_activity`。v1 历史快照仍按 `sessions/wait_events/top_sql` 解码用于证据详情、会话复用与回放。
- 锁阻塞派生：存在 `wait_event_type=Lock` 或非哨兵 `blocked_process_id`（有效值或需留证的畸形值）时，服务端把阻塞当前会话的 PID 数组规范化为独立 `evidence_type=postgres_lock`、`schema_version=ai.postgres_lock.v1` 快照；edge 只携带 blocked/blocking PID、`captured`、采样时间、数据库名、会话状态、等待事件、应用名和 Query ID，不携带用户名、客户端地址或 SQL 摘要。阻塞者不在同窗口采样页时 `captured=false`；畸形数组进 `collection_errors`，所有锁等待都无有效阻塞者时进 `missing_evidence=postgres_lock`，仅部分缺失时记 `limitations=partial_blocking_chain`。RDS 历史会话 API 不返回锁模式/对象，`limitations` 固定显式记录；源 activity 截断只记 `source_activity_truncated` limitation，lock 自身 payload 超限才设置 lock 的 `truncated` 并从尾部丢 edge。lock 编码/落库失败同样 fail-closed（`postgres_lock_snapshot_encode_failed`/`postgres_lock_snapshot_persist_failed`）。

### 12.3 诊断结构与根因边界

```text
buildPostgresDiagnosis
  -> facts = 告警/长事务指标事实 + 伴随资源指标事实（first/peak/last/破限点/保留点）
           + 最多 6 条会话事实（状态、事务时长、采样、应用、Query ID、等待事件、SQL 操作/摘要、阻塞进程）
           + 最多 3 条锁阻塞 edge 事实（独立 postgres_lock evidence_id，pointer=/edges/{i}）
           + 最多 3 条与会话 Query ID 匹配的 Top SQL 脱敏事实（不匹配不进入）
  -> root_cause 分类：lock_wait > idle_in_transaction > active_long_query > undetermined（未达到 lock 留证门槛的锁信号不覆盖其他直接证据分类）
  -> undetermined 时生成空闲事务/活跃长 SQL/锁等待三类待验证假设
  -> evidence_coverage = postgres.long_transaction.v2（告警/指标/资源解析/activity/lock/可选证据逐项状态）
  -> 平台生成分类/事实/缺口；summary/recommendations 由模型引用具体事实生成，失败或无事实锚点时模板兜底
```

| code | 判定 | status | 输出约束 |
| --- | --- | --- | --- |
| `lock_wait` | 存在锁等待信号，且独立 `postgres_lock` 快照已落库并含至少一条 blocked/blocking edge | suspected | 只能陈述锁等待和直接阻塞者；“阻塞链根因仍需人工复核”；不断言阻塞者根因或是否应终止会话；只有 wait 信号或 lock 未留证时保持 undetermined 并列出 `postgres_lock` 缺失 |
| `idle_in_transaction` | 会话 `idle in transaction` 且事务时长 >0 | confirmed | 只确认分类；应用为何未结束事务仍未定；应用日志无证据或精确候选零条目时追加 `application_logs` 缺失 |
| `active_long_query` | 会话 `active` 且事务时长 >0 | suspected | 慢因需结合 Query ID/执行计划/等待事件，不臆造 |
| `undetermined` | 无现场、采集失败或窗口内无可分类会话 | undetermined | 列出缺失证据与三类假设；不能反推“当时不存在长事务” |

> **实施状态（2026-12-11）**：P0-1 已修复 `blocked_process_id="[]"` 锁信号误判；P0-2 已落地 v2 生命周期、轮次均衡保留、Top SQL/等待事件独立快照和可配置拉取上限。P0-3 已落地：数据库日志每侧按 `ai.postgres_db_log_row_limit`（默认 1000）分页拉取、错误日志解析 pid 并派生 `session_end_events`（`ops/ai-contract.md` §10.21，未经真实 RDS 日志样本校准）。P0-4 已落地：确定性时间线事实/同时开启簇/时长上限推断、覆盖度 v2（`application_cause_required` 组 + `gap_code`）。P0-5 已落地：应用日志按时间锚点/WARN+/关键字白名单检索，未配置 LTS 前置跳过（`lts_not_configured`）。剩余偏离：，IP 精确匹配结果不进入本次诊断归属（P1）。处理方案见 `docs/ai-diagnosis-evidence-completeness.md` §3、§6。

`Client/ClientRead` 等待在事实中固定附注“数据库等待客户端下一命令，不是锁等待”。模型输出中的 diagnosis 字段会被忽略（解析时重置为 nil 后由服务端重建）；回答重放保留原 diagnosis；诊断 JSON 序列化保证 facts/hypotheses/missing_evidence/evidence_ids 为空数组而非 null。

#### 12.3.1 RDS 连接使用率诊断（rdsconn）

`rdsconn` 处理 `SYS.RDS + rds083_conn_usage` 连接使用率告警；`conn_usage`/`connections`/`connection_usage` 只作为采集层别名参与匹配。场景复用 PostgreSQL 会话现场、锁、Top SQL、等待事件、数据库日志、应用日志、trace、连接来源工作负载和 K8s 事件证据，并追加 5 项 RDS 伴随指标。

确定性事实与分类边界：

```text
连接使用率阈值观测（connection_saturation_breach 或 connection_metric_observation，pointer=/metrics/{i}）
  -> 越限模式（connection_usage_pattern：持续型/阵发型）
  -> 最新会话状态分布 / idle in transaction 连接 / 锁阻塞 / 连接来源工作负载 / max_connections
  -> Classify：只要使用率越过阈值即输出 rds_connection_saturation(high)
```

`rds_connection_saturation` 只确认“连接使用率已越限”这个状态；连接泄漏、业务增长、连接池配置或 `max_connections` 不匹配等驱动因仍保持未定。会话分布仅是已保留样本分布，不得外推全实例并发；`application_name` 只是客户端自报线索。`rds_parameters` 与 `application_metrics` 未自动取到时进入 `missing_evidence`，不得推断参数或连接池配置。平台建议禁止直接终止会话/重启数据库；持续型越限优先验证连接持有与业务增长，阵发型优先关联定时任务、批处理、发布和重试风暴。

analyze-alert 无 Agent Loop，一次性链路会自动采集指标、伴随指标与 PostgreSQL 会话族证据，但不会自动执行所有可选补查工具；模型失败或未产出时用场景分类与平台建议兜底，`recommendation_items.source_id=rdsconn.v1`。Chat v2 工具循环结束后会用最新证据重跑 `DeriveFacts`/`Classify`，避免沿用首轮陈旧结论。

#### 12.3.2 ELB 告警诊断（elb）

`elb` 处理 `SYS.ELB` 命名空间下的健康检查、后端服务器数量与负载使用率告警：`healthCheckUnhealthy`、`healthCheckRecovery`、`m9_abnormal_servers`、`ma_normal_servers`、`l4_in_bps_usage`、`l4_out_bps_usage`、`l4_con_usage`、`l4_new_con_usage`、`l4_in_pps_usage`、`l4_out_pps_usage`、`l7_qps_usage`、`l7_con_usage`（大小写不敏感；`resource_type=elb` 提高匹配分）。证据计划 `metrics` 为必需，`resource_saturation`/`metric_periodicity`/`recent_changes`/`application_log`/`trace`/`topology` 为可选；应用日志/trace/拓扑按场景化自动预采链采集（无候选/无权限/失败时如实进入 `missing_evidence`）。

事实与分类边界：

```text
告警主指标（事件型 healthCheckUnhealthy/healthCheckRecovery 或数值型 m9/ma/usage）
  -> 事件型指标窗口内可能无样本点：只确认告警事件与规则条件存在，不臆造峰值/时长/后端数量
  -> 数值主指标按 operator 保守判定：m9_abnormal_servers 仅高水位 >/>= 命中确认异常后端；
     ma_normal_servers 仅低水位 </<= 命中确认无正常后端；usage 指标仅高水位命中确认资源越限
  -> 7 项 SYS.ELB 伴随指标（后端健康数量 + L4 带宽/连接 + L7 QPS/连接）只陈述测量峰值/最新值与时刻，不臆造阈值
  -> Classify：elb_backend_health_abnormal / elb_backend_health_recovered /
     elb_bandwidth_saturation / elb_connection_saturation / elb_qps_saturation / elb_packet_rate_saturation
```

`elb_backend_health_abnormal` 只确认健康检查异常、存在异常后端或无正常后端的状态；后端 ECS 进程/端口、安全组/网络、健康检查配置与节点故障等驱动因仍未定。`healthCheckRecovery` 只确认恢复事件，不代表根因已查明。伴随指标在 L4/L7 实例上部分无数据点时按覆盖缺口如实呈现。平台建议不得直接重启实例或修改负载均衡配置；analyze-alert 模型失败或未产出时以场景分类与平台建议兜底，`recommendation_items.source_id=elb.v1`。Chat v2 工具循环结束后用最新证据重跑 `DeriveFacts`/`Classify`。

#### 12.3.3 EVS / DMS / DCS 告警诊断（evs / dms / dcs）

`evs` 处理 `SYS.EVS` 事件型指标 `deleteVolume`/`extendVolume`/`resizeVolume`/`attachVolume`/`detachVolume`/`retypeVolume` 与 `disk_device_write_await`/`disk_device_read_await`（大小写不敏感；`resource_type=evs` 提高匹配分）。证据计划 `metrics` 为必需，`metric_periodicity`/`recent_changes`/`topology`/`application_log` 为可选并登记 gap tool；无伴随指标。事件型指标窗口无样本时只确认告警事件与规则条件存在（`evs_volume_event_observation`），分类码按事件分别为 `evs_volume_delete_event`/`evs_volume_extend_event`/`evs_volume_resize_event`/`evs_volume_attach_event`/`evs_volume_detach_event`/`evs_volume_retype_event`；性能指标仅高水位 `>`/`>=` 命中阈值时确认 `evs_disk_io_latency_high`，其余情况为观测事实或 `undetermined`。平台建议不得直接删除、卸载或扩容云硬盘，`recommendation_items.source_id=evs.v1`。EVS 卷 ID 资产匹配兜底见 `ops/alert-contract.md` §9.1。

`dms` 处理 `SYS.DMS` 的 `current_partitions`/`group_msgs`/`messages_remained`/`topic_messages_remained`/`consumer_messages_remained`/`network_bandwidth_usage`；证据计划 `metrics` 必需，`resource_saturation`/`metric_periodicity`/`recent_changes`/`application_log`/`trace` 可选；伴随采集其余 5 项（只保留 `kafka_instance_id` 维度、偏好 300s）。高水位命中阈值时确认 `dms_partition_count_high`/`dms_message_backlog_high`/`dms_bandwidth_saturation`；事实含阈值越限/观测、持续型/阵发型模式、伴随测量与 14 天周期画像；驱动因保持未定。平台建议不得删除 Topic、重置消费偏移或重启实例，`source_id=dms.v1`。

`dcs` 处理 `SYS.DCS` 的 `memory_usage`/`cpu_usage`；证据计划 `metrics` 必需，`resource_saturation`/`metric_periodicity`/`recent_changes`/`application_log`/`trace` 可选；伴随采集另一项（沿用告警标签实例/节点维度、偏好 300s）。高水位命中阈值时确认 `dcs_memory_saturation`/`dcs_cpu_saturation`；事实含阈值越限/观测、持续型/阵发型模式、伴随测量与 14 天周期画像；驱动因保持未定。平台建议不得清空数据、执行 `FLUSHALL`/`FLUSHDB` 或重启实例，`source_id=dcs.v1`。

#### 12.3.4 RDS 实例通用 / ECS 进程异常 / OBS 告警诊断（rdsinst / ecsproc / obs）

`rdsinst` 作为 `SYS.RDS` 兜底场景（评分低于 `pglongtx`/`rdsconn`）覆盖磁盘使用率、CPU/内存、慢查询、复制延迟、磁盘写时延、MDL 锁数量与实例重启/磁盘满/恢复/故障/主备切换事件；事件型零样本只确认事件存在，资源指标仅高水位命中确认越限状态；证据计划声明会话现场、数据库日志、参数、应用指标、伴随指标、周期画像、日志/trace/变更等，未覆盖进入缺失证据。

`ecsproc` 匹配 `SYS.ECS`/`AGT.ECS` 的 `proc_zombie_count`，高水位命中确认 `ecs_proc_zombie_high`，伴随 SYS CPU/磁盘速率与 AGT 内存/IO wait（只保留 `instance_id`）；`obs` 兜底匹配 `SYS.OBS`，事件型（`setBucketPolicy` 等）零样本只确认事件，`request_put_size_le_1MB_latency` 高水位确认 `obs_put_latency_high`。两类场景均接入 `PromptAppendix`、缺失证据链与 `source_id={ecsproc,obs}.v1` 平台建议。

#### 12.3.5 场景化自动预采与历史归属回填

- analyze-alert 与 Chat 首轮按场景 `EvidencePlan` 声明自动预采 `application_log`/`trace`/`topology`；服务候选来自 CMDB 依赖/别名解析（支持云资源锚点与已关联应用锚点 `observability_service_names`/应用名）及告警应用名兜底。非 RDS trace 使用 `ServiceScope` 服务级检索（`server_address_match=service_scope`）；工作负载属性零命中时日志/调用链尝试 `k8s.pod.name` Pod 级回退（`matched_pod`/`source_pod`）。结果以证据信封 + 观测进入模型上下文，权限拒绝/无候选/失败不伪造 ok 信封。
- `rds_parameters`（白名单参数全量）与 `application_metrics`（有 workload_resolution 无歧义工作负载时查询 hikaricp active/pending/max、druid active、jvm live threads）已纳入 analyze-alert 一次性自动预采与 Chat 首轮；证据独立快照并进入 payload/user prompt 与证据引用。
- 历史告警 `application_id`/`resource_id` 持久化回填：后台 `AlertAssetBackfillService` 按 `alert_alert.asset_backfill_at`（migration 0122）逐批扫描缺归属告警，复用 AssetMatcher 写回并写汇总审计；已有业务归属不覆盖，原始云 `resource_id` 命中升级为 CMDB ID，失败不标记待重试。

### 12.4 前端展示与差距

- AnswerCard 首屏按“结论优先”只展示摘要、关键证据缺口提示和前 3 条推荐操作；诊断结论、已确认事实、分析依据、影响、缺失证据、工具/引用和生成追踪默认收进「查看分析依据」折叠区。low/info 且无需确认时不显示风险标签；复制全文 Markdown 仍包含完整诊断结构。`AnswerCard.spec.ts` 覆盖折叠布局与 diagnosis 各区块渲染。
- 告警页 AI 分析弹窗复用共享 `DiagnosisSection`/`AnswerEvidenceGaps`/`RootCauseConfirmPanel` 展示完整 `diagnosis`（`AlertAIAnalysisResult.vue`，2026-12-04 起），证据 ID 可打开公共证据抽屉；旧“弹窗不展示 diagnosis”的登记已失效。
- ~~未实现告警触发后的平台主动采集~~ 告警触发主动采集已落地（migration 0067，`ops/ai-contract.md` §10.23）；交互式诊断仍读取华为已采样的历史窗口，不能冒充告警时刻快照。

### 12.5 验证覆盖

- application：`postgres_chat_test.go`（双入口 diagnosis、工具拒绝不取数、失败产生缺失证据、独立维度快照进入 provider payload/user prompt）、`postgres_evidence_finalizer_test.go`（排序落库、fail-closed、截断计数、四类判定、idle confirmed 边界、无阻塞者不声称、重放保留、模型 diagnosis 忽略、JSON 空数组）、`postgres_activity_v2_test.go`（多轮均衡保留、真实指标破限轮次、时区归一化、维度超时/落库失败与部分降级）与 `resource_saturation_test.go`（四维度推导/并发采集/聚合视图/partial 覆盖度/analyze+Chat 集成/引用校验）。`rdsconn` 新增 `evidence_plan_orchestration_test.go`（5 项伴随指标与 GapTool 注册）、`evidence_collect_test.go`（告警触发采集入队）、`postgres_derive_hints_test.go`（场景化应用日志提示）、`chat_engine_facts_test.go`（场景显式标记优先于共享 PostgreSQL 证据推断）与 `rdsconn_analyze_test.go`（analyze-alert 自动采集、分类、references 不吞 PostgreSQL 证据）；`elb` 新增 `internal/ai/scenario/elb/`（匹配/证据计划/7 项伴随/事实/分类/缺失证据/建议）与 `elb_analyze_test.go`（analyze 伴随采集、事件型零样本、shaping、回放场景断言），回放样例 `elb-health-unhealthy-001` 纳入基线；`evs`/`dms`/`dcs` 新增各自场景包（`internal/ai/scenario/{evs,dms,dcs}/` 单测）、`scenario_evs_dms_dcs_test.go`（GapTool 注册、analyze 伴随/事件分类、shaping、场景标记）与回放样例 `evs-delete-volume-event-001`/`dms-partition-high-001`/`dcs-memory-high-001` 纳入基线；Asset 侧 `matcher_evs_test.go` 覆盖 EVS volume_id 兜底与 stale 行过滤；`rdsinst`/`ecsproc`/`obs` 新增场景包单测；`scenario_auto_evidence_test.go` 覆盖应用日志/trace/拓扑自动预采、RDS 参数/应用指标自动预采与 Chat 首轮同源；`asset_observability_resolution_app_test.go` 覆盖应用锚点服务别名解析；`scenario_observability_test.go` 覆盖 ServiceScope trace 与 Pod 级回退；Alert 侧 `asset_backfill_test.go` 覆盖历史归属持久化回填与标记语义。
- infrastructure：`postgres_collector_test.go`（分页+脱敏、可配置行数上限、超时保留部分页、部分证据保留、会话权限拒绝、非法窗口、total unknown、ctx 取消、SQL 摘要脱敏与 300 runes）、`postgres_history_timezone_test.go`（实例时区规范化、查询失败降级和 limitation）与 `rds_history_client_test.go`（total unknown、过期 ctx）。
- E2E：`scripts/e2e-postgres-history.ps1 -AlertId <长事务告警>` 需真实云账号与支持历史会话的实例，使用 mock 模型；验证工具 ok、diagnosis 结构与 idle confirmed 边界；权限不足显式失败不伪造成功。finally 只清理 mock provider，**会话与证据保留**；9.17.2 的 IAM 权限缺口组合需人工验证。

## 13. ai-orchestrator 与类型 c 参考协议

`cmd/ai-orchestrator` 是类型 c 的内部编排参考实现，**不是必需组件**：主对话只用类型 b，告警分析按 `AnalysisProviderID` 优先 b → c → 其他启用项选择，只有环境里没有任何类型 b 时类型 c 才会接管分析（对话仍返回 degraded/model_unavailable）。

### 13.1 平台侧调用（toolgateway）

- 类型 c 注册为 `InternalServiceExecutor`：`POST <base_url>/api/tool/invoke`，鉴权头 `X-API-Key: Bearer <api_key>`；base_url/api_key 必填，响应体上限 1MiB，非 2xx 统一 `UNAVAILABLE`。
- 出站目标经平台侧 `ValidateOutboundURL` / `ai.outbound_allowed_hosts` 校验；SSRF 防护在平台侧，编排服务自身不内置。
- 两条调用链可达：直接 `POST /api/ai/tools/invoke`（转发任意 tool_code）与告警分析（固定 `alarm.analyze`，payload 含 `alert`/`evidence`；场景 EvidencePlan 声明 PostgreSQL 会话证据时另含 `postgres_activity` 及锁/Top SQL/等待事件/数据库日志/连接来源/应用日志/trace/K8s 事件等已落库子证据，`recent_changes`、`metric_periodicity` 与 `similar_cases` 按启用/场景声明/采集命中情况平级出现）。对话内置工具不经 Provider 转发。

### 13.2 服务侧行为（cmd/ai-orchestrator）

```text
配置（全部环境变量，缺一启动失败）：
  AIOPS_AI_ORCH_ADDR（默认 :8090）、AIOPS_AI_ORCH_API_KEY（必填）
  AIOPS_AI_ORCH_MODEL_BASE_URL / MODEL_API_KEY / MODEL_NAME（必填）
  AIOPS_AI_ORCH_MODEL_PATH（默认 /v1/chat/completions）、AIOPS_AI_ORCH_TIMEOUT_S（默认 30）

POST /api/tool/invoke（兼容 /v1/tools/invoke）
  -> X-API-Key 校验（剥离 Bearer 前缀后常数时间比较；兼容裸 key）
  -> 仅接受 tool_code=alarm.analyze；请求体上限 2MiB
  -> 固定 system prompt + {alert, evidence, task} user prompt
     （存在的 resource/PostgreSQL 会话族/连接来源/log/trace/K8s 事件/recent_changes/metric_periodicity/similar_cases 可选证据键一并注入；
     校验重试时平台会附加 validation_feedback，参考实现原样并入 user prompt）
     （temperature 0.2、response_format=json_object；模型响应上限 4MiB）
  -> 429/5xx/网络错误按预算重试 2 次；解析失败要求 summary 非空
  -> references 与 payload.evidence 中的 evidence_id 合并去重
  -> 任何模型/解析失败：HTTP 200 返回保守降级结果
GET /healthz：仅进程存活
```

关键边界：

- 服务**不落库、不执行动作**；日志只记 `tool_code`/`duration_ms`/`tokens`/`degraded`，不落告警内容、payload 或模型密钥。
- 以 `payload.alert`、`payload.evidence`、`payload.resource_saturation` 与 `payload.resource_saturation_collection` 为基础构建 Prompt，并消费存在的 PostgreSQL 会话族、连接来源、日志、调用链、K8s 事件、近期变更与相似案例键：`postgres_activity`、`postgres_lock`、`postgres_top_sql`、`postgres_wait_events`、`postgres_db_log`、`workload_resolution`、`application_log`、`trace`、`k8s_workload_events`、`recent_changes`、`metric_periodicity`、`similar_cases`；缺失键不臆造。结构化 `diagnosis` 由平台侧场景包生成（与 provider 类型无关），长事务场景继续覆盖 summary/recommendations，`rdsconn` 在模型失败或未产出时用平台分类与建议兜底。
- 模型/解析失败时返回 HTTP 200 保守降级对象（固定 summary、`risk_level=info`、保留 evidence 引用、uncertainty 注明不可用）并显式携带 `degraded=true`；平台据此把该轮分析记为 `provider_degraded` 并审计 `partial`，与类型 b 降级语义对齐。
- HTTP server 超时：ReadHeader 5s / Read 30s / Write 90s，优雅关机 10s；日志固定 json/stdout、服务名 `aiops-ai-orchestrator`。

### 13.3 部署与验证边界

- 部署模板已落地：`deployments/Dockerfile.ai-orchestrator`、`deployments/docker-compose.ai-orchestrator.yml` 与 `deployments/kubernetes.md` 编排服务章节；Makefile `build` 同步产出 `aiops-ai-orchestrator` 二进制。服务应部署在内网，密钥外部注入。
- 前端 ProviderManager 类型下拉提供「C - 内部服务」；`model` 字段仅类型 b 显示（类型 a/c 的 model 不会被服务端强制清空，但对执行器无意义）。
- 验证：`cmd/ai-orchestrator/analysis_test.go` 覆盖成功、鉴权、未知 tool、证据键消费、降级标记与引用去重；专项 E2E 为 `scripts/e2e-ai-orchestrator.ps1`（自包含，覆盖鉴权拒绝/证据消费/降级标记）。契约 §9.4 的真实内网部署仍需环境验收。
## 证据交互与手动补采

- assistant answer JSON 固定携带 `analysis` 回放元数据（provider/model、prompt 版本、分析时间、trace_id）；诊断与追问对话使用 `chat.system.v4`（自由文本协议），短问候/闲聊使用 `chat.system.casual.v2` 并带 `conversation_mode=casual`；analyze-alert 使用 `analysis.system.v6`（v3 起扩展固定证据枚举并在安全护栏后追加所选场景包 `PromptAppendix`；v4 起明确 `similar_cases` 只作历史参考、必须以当前证据为准；v5 起固定枚举 `metric_periodicity`，并把伴随资源表述泛化到磁盘 IO/网络；v6 起注入 `analysis_window` 与 `evidence_notes`，要求写明实际分析时段且不把用户未选择的日志/调用链写成数据缺失）。历史 `chat.system.v2/v3`、`chat.system.casual.v1`、`analysis.system.v2/v3/v4/v5` 仅用于回放识别。
- casual 分流只在无告警/资源上下文且输入是短问候/明确闲聊时生效：不预取 `accounts.list`，不注入记忆/知识，不生成执行动作；前端 AnswerCard 用普通气泡展示，不显示风险标签、证据/影响/建议或“上下文不足”。带上下文、带图片或包含诊断意图的消息仍走完整诊断链路。
- `POST /api/ai/chat/sessions/:session_id/evidence/recollect` 是 design §5.6 的补采入口：v1 仅开放 `postgres_activity`，不接受 SQL/命令/任意实例；适用性同样按场景 EvidencePlan 判定，当前覆盖 `pglongtx` 与 `rdsconn`。结果标记 `collection_timing=ai_query`，证据以 context 关联告警/会话/assistant 消息。
- 诊断回答的 AnswerCard 在「查看分析依据」折叠区内展示缺失/失败证据分区与生成追踪信息；补采结果只提示可继续提问，不冒充告警发生时现场。`conversation_mode=casual` 的普通闲聊气泡例外，不渲染这些诊断区块。

## 回答引用校验重试与建议来源标注

- Chat 与 analyze-alert 使用同一引用校验语义：模型文本中的 `ev-<uuid>` 必须属于本次运行且 `status=ok`。
- 首次校验失败时，服务端把无效/失败 ID 和本次可用 ok 证据 ID 作为 `validation_feedback` 追加到原输入，要求模型重答一次且不得再申请工具；重试通过则采用新回答，失败/非法/仍违规则回退到首次回答的服务端清洗版。审计只记录计数、字段、证据 ID 与 `retry_outcome`，不记录原文或完整 Prompt。
- `recommendation_items` 现在与 `recommendations` 逐条对齐：平台模板为 `platform_rule`；显式引用有效证据为 `evidence`；显式携带本轮注入知识 item_id 为 `knowledge_item`；其余为 `general_practice`。服务端不做文本相似度归因，避免伪造知识来源。
- 前端 AnswerCard 对四类来源渲染不同徽标；`recommendations` 字符串数组契约不变。

## 分析输出独立留存

migration 0068 起，`analyze-alert` 与每条 assistant 回答会 best-effort 写入 `ai_analysis_output`：模型最终结构化输出（合法时）、服务端最终回答、hash、校验摘要、证据锚点、覆盖度、provider/model/prompt_version 与 trace。该表不保存完整 Prompt、凭据或 API key；首版不开放查询 API，当前 Chat 回放仍读取 assistant answer JSON。raw/final 默认保留 180 天、总预算 1 GiB，到期/超预算仅清空内容并保留元数据/hash。稳定契约见 `ops/ai-contract.md` §10.6.2.1。
