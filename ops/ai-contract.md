# AI 模块对外 API 契约

## 1. 范围

本文档描述 AI 模块当前对外暴露的 provider 管理接口、工具调用接口、告警分析接口，以及 AI 运维助手（会话 + 对话）接口，供前端联调、联调环境配置和后续运维接入使用。

AI 助手只做分析、解释、建议与执行计划，不直接执行任何动作；真实执行必须进入 Execution 状态机并人工确认。

## 2. 统一响应格式

与平台其它接口一致，使用 `httpx.OK` / `httpx.Fail` 封装；成功时 `code` 为字符串 `"OK"`（**不是**数字 `0`）。完整字段说明与 `/healthz`、`/readyz` 示例见 `health-contract.md`。

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `code` | string | 成功为 `"OK"`；失败为业务错误码 |
| `message` | string | 成功为 `"ok"` |
| `trace_id` | string | 请求追踪 ID |
| `data` | object | 业务数据 |

## 3. 权限模型

AI 接口均挂载在 `/api/ai` 下并要求登录，但不同入口的授权方式不能合并描述：

| 入口 | 权限与数据范围 |
| --- | --- |
| Provider 列表/upsert/删除 | 分别为 `app:ai.providers:read`、`app:ai.providers:write`、`app:ai.providers:delete`；使用 `AuthorizeStatic`，不按 Provider 做对象数据范围过滤 |
| 直接 `POST /api/ai/tools/invoke` | 入口先要求 `app:ai.tools:invoke`，再由 Gateway 校验可选 resource/action 对应权限、数据范围、AI 工具权限与 confirmed |
| `POST /api/ai/analyze-alert` | 入口和内部 `alarm.analyze` 都使用 `app:ai.analysis:analyze`；告警读取端口先做对象数据范围校验，网关再复核 |
| `POST /api/ai/alert-cluster-analysis` | 入口使用 `app:ai.analysis:analyze`；锚定告警经 AlertReader 对象数据范围校验，相关告警逐条按同范围过滤；只读聚合，不调用模型 |
| 对话内置工具 | 每个工具以 `app:ai:chat` + tool_code 做 RBAC/工具权限校验并跳过通用对象检查；Alert、Integration、Observability、Asset 的具体 Port 再按对象或账号收口数据范围 |

未认证返回 401 `UNAUTHENTICATED`。路由或入口鉴权失败返回 403 `PERMISSION_DENIED`；进入直接工具调用后，Gateway 的业务拒绝通常返回 HTTP 200 + `code="OK"` + `data.allowed=false`，必须检查 `reason`。

直接 `/tools/invoke` 的路由中间件没有 `SkipDataScope=true`，也没有从请求体提取对象字段。绑定非 all 数据范围的用户会因入口缺少对象上下文得到 403，即使请求体填写了 owner/dept/team/region/tags 也不会先进入 Handler；无数据范围或 all 范围用户才进入后续 Gateway 校验。

`POST /api/ai/analyze-alert` 不再按 resource/action 拼接内部权限码。若工具网关返回 `allowed=false`，分析仍返回本地兜底摘要，但 `analyze_alert` 审计记为 `result=partial` 并在 `tool_error` 记录 `authorization_denied: ...`。

## 4. Provider 管理接口

### 4.1 获取 provider 列表

- Method: `GET`
- Path: `/api/ai/providers`
- 鉴权: 是

#### 响应示例

列表接口**不返回** `api_key` 字段，也不返回单独的 `****` 掩码值；通过 `has_api_key` 表示是否已配置密钥。`model` 仅对类型 `b` 执行器有意义，但服务端不会强制清空类型 `a` / `c` 已保存的 model。列表还包含 `headers`、`reasoning_effort`、`vision_enabled`、`context_window_tokens` 和 `max_output_tokens`；headers 会原样返回，不应当作秘密字段使用。

```json
{
  "code": "OK",
  "message": "ok",
  "trace_id": "abc123",
  "data": [
    {
      "id": "demo-http-a",
      "name": "Demo HTTP Provider A",
      "type": "a",
      "base_url": "http://127.0.0.1:9000",
      "model": "",
      "has_api_key": true,
      "timeout_ms": 300000,
      "headers": {
        "X-Client-Name": "aiops"
      },
      "enabled": true,
      "description": "通用 HTTP API Key 工具提供方样例"
    },
    {
      "id": "ark",
      "name": "火山方舟",
      "type": "b",
      "base_url": "https://ark.cn-beijing.volces.com/api/v3",
      "model": "ep-20241128xxxxx",
      "has_api_key": true,
      "timeout_ms": 300000,
      "headers": {},
      "enabled": true,
      "description": "平台直连模型"
    }
  ]
}
```

### 4.2 新增或更新 provider

- Method: `POST`
- Path: `/api/ai/providers`
- 鉴权: 是

#### 请求体

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `id` | string | 是 | provider 唯一标识 |
| `name` | string | 是 | provider 显示名称 |
| `type` | string | 是 | provider 类型，`a` / `b` / `c` |
| `base_url` | string | 是 | provider 基础地址；类型 `b` 填含版本段的模型 API 根地址（如 `https://ark.cn-beijing.volces.com/api/v3`、`https://api.openai.com/v1`），平台只追加 `/chat/completions` |
| `model` | string | 类型 `b` 必填 | 模型名或推理接入点 ID（如 `ep-20241128xxxxx`） |
| `api_key` | string | 新增必填；更新可省略 | 调用凭据；更新时省略、空串或全空白均保留原密钥，不能通过空白更新清除 |
| `timeout_ms` | number | 否 | 非流式请求总时长上限；`<=0` 由应用归一化为 `300000`。流式对话使用首块 60s + 空闲默认 180s（`ai.stream_idle_timeout_s` 可调），总时长受 `ai.turn_budget_s` 约束 |
| `reasoning_effort` | string | 否 | 思考型模型推理强度 `low` / `high` / `max`，随 chat/completions 发送；空串不发送。不支持该参数的模型可能 400 |
| `headers` | object | 否 | 额外请求头；省略会写为空对象。JSONB 原样保存并在列表返回，不得放敏感值 |
| `enabled` | boolean | 否 | 是否启用；后端普通 bool 零值为 false，API 省略不会自动变成 true |
| `description` | string | 否 | 备注说明；按本次请求覆盖 |
| `vision_enabled` | boolean | 否 | 类型 b 是否接受图片输入；省略/未传为 false |
| `context_window_tokens` | number | 否 | 类型 b 模型上下文窗口（token）；0/省略表示未配置，使用全局 `ai.chat_prompt_token_budget`；正值必须 ≥1024，AI 助手按“窗口 - 输出上限”计算输入预算（provider 覆盖全局） |
| `max_output_tokens` | number | 否 | 类型 b 单次输出上限（`max_tokens`）；0/省略表示使用全局 `ai.chat_max_output_tokens`（默认 4096）；正值必须 ≥256 且小于已配置的 `context_window_tokens`；实际下发不超过窗口的一半 |

该接口是**同 ID 全量 upsert**，不是通用 PATCH。除 api_key 外，省略字段不会保留旧值：model、headers、enabled、description、reasoning_effort、vision_enabled、context_window_tokens、max_output_tokens 都按本次请求覆盖。~~前端 Provider 编辑当前未携带 headers，因此页面普通保存也会清空既有自定义头~~ **2026-12-07 已修复**：编辑表单携带 headers 编辑器并显式回传解析结果（留空 = 明确清除），不再静默丢失。

#### 请求示例

```json
{
  "id": "demo-http-a",
  "name": "Demo HTTP Provider A",
  "type": "a",
  "base_url": "http://127.0.0.1:9000",
  "api_key": "demo-api-key",
  "timeout_ms": 300000,
  "headers": {
    "X-Client-Name": "aiops"
  },
  "enabled": true,
  "description": "通用 HTTP API Key 工具提供方样例"
}
```

### 4.3 删除 provider

- Method: `DELETE`
- Path: `/api/ai/providers/:id`
- 鉴权: 是

### 4.4 持久化、运行时与密钥约定

- Provider 配置落库到 `ai_provider`（迁移 `0048`，字段扩展见 `0057/0059/0064/0065`），数据库是列表和持久化事实源；`ai.providers` YAML 仅在数据库为空时作为种子写入，之后不会覆盖已有配置。
- 页面入口位于「系统设置 → AI 配置 → Provider 管理」；AI 运维助手页只负责对话，不再承载 AI 配置。
- 启动时从数据库解密并加载到当前进程的运行时注册表；新增/更新/删除同步写库并更新**当前进程**，本实例无需重启。数据库与内存不是同一事务，多实例之间没有变更广播，不能宣称其他副本已即时刷新。
- 单条 Provider 启动加载失败只跳过该条并记录 Warn，不阻断 API 启动；列表仍从数据库读取，可能继续显示 `enabled=true`。enabled 是配置状态，不是运行时健康或在线状态。
- `api_key` 复用 Integration Credential Vault 的 AES-GCM 机制保存为密文；接口只返回 `has_api_key`，不回显明文或独立掩码字段。新增必填，更新留空保留原密钥。
- Provider CRUD（upsert/delete）写 `resource_type=ai`、`action=provider_upsert/provider_delete` 操作审计（2026-12-03 补齐），payload 使用 ProviderConfig.AuditFields 脱敏，不写 api_key 或 headers。
- 删除为数据库硬删除并移除当前进程运行时配置；不存在的 ID 当前也可返回 `{ "deleted": true }`，不要依赖 404 做重复删除判断。
- 告警分析动态选择 Provider：启用项按类型 `b → c → 其他`，同类型按 provider_id 升序。没有持久化的默认 Provider 字段；直接工具调用始终使用请求指定的 provider_id。

保存（upsert）只校验配置和出站 URL/DNS，不调用真实模型或工具端点；连通性验证走独立的测试连接接口（§4.6，W3a 落地），0106 起探测结果持久化并在列表返回（验收 9.7.16 健康状态展示）。

### 4.5 出站限制

- 仅允许 HTTP/HTTPS，禁止重定向；默认拦截私有、链路本地、metadata、组播和未指定地址。
- loopback 仅在 dev 或 `ai.outbound_allow_loopback=true` 时允许。
- 私有地址（RFC1918/ULA）仅在 `ai.outbound_allow_private=true` 时放行（批次 G8）——
  该配置仅供 compose 化 E2E 封闭容器网络（`deployments/docker-compose.e2e-evidence.yml`，
  API 需访问同网络 mock provider），**生产与常规 dev 严禁开启**；私有放行不隐含 loopback 放行，
  link-local/metadata/组播/未指定地址永不放行。
- `ai.outbound_allowed_hosts` 非空时启用主机白名单，支持精确主机与点号后缀匹配。
- 注册和实际 Dial 前都执行地址校验；这不是对上游凭据、模型能力或业务响应的验证。
- 类型 a/c 的工具响应体上限 1MiB；类型 b 的非流式模型响应上限 4MiB。上游非 2xx 不会把原始响应正文直接作为平台错误消息返回。

### 4.6 测试连接（W3a；0106 起结果持久化）

- Method: `POST`
- Path: `/api/ai/providers/:id/test`
- 鉴权: 是（`app:ai.providers:write`）
- 语义：类型 b 以 max_tokens=1 的最小补全探针一次覆盖网络可达/鉴权有效/模型存在三类故障，探测超时上限 15s；类型 a/c 暂无语义化探针，返回 `FAILED_PRECONDITION` 错误而非虚假的"可达"。
- 响应 `{ ok, latency_ms, detail? }`：detail 为脱敏错误类别（配置或出站策略拒绝/不可达/对端报错），不含密钥或 URL 认证参数。
- 0106 起探测结果持久化到 `ai_provider.last_probe_at/last_probe_ok/last_probe_detail/last_probe_latency_ms`（专用更新路径，不经过全量 upsert——probe 路径不持有密钥密文）；持久化失败只降级记 Warn，不翻转探测结论。类型 a/c 返回错误时不写库（无有效探测发生，保留最近一次真实结果）。列表接口（§4.1）随行返回四个字段：`last_probe_at` 为 unix 秒、0 表示从未探测（区别于探测失败）。
- 测试连接属管理操作，与 CRUD 同样写操作审计的边界：probe 本身不产生业务副作用，调用频率低，按 W3a 现状不强制逐次审计。

## 5. 工具调用接口

### 5.1 调用工具

- Method: `POST`
- Path: `/api/ai/tools/invoke`
- 鉴权: 是

#### 请求体

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `provider_id` | string | 是 | 使用哪个 provider |
| `tool_code` | string | 是 | 工具编码 |
| `resource` | string | 否 | 资源域 |
| `action` | string | 否 | 动作 |
| `owner_id` | string | 否 | 数据归属人 |
| `dept` | string | 否 | 部门 |
| `team` | string | 否 | 团队 |
| `region` | string | 否 | 区域 |
| `tags` | array<string> | 否 | 标签 |
| `confirmed` | boolean | 否 | 是否已人工确认 |
| `payload` | object | 否 | 工具调用负载 |

#### 请求示例

```json
{
  "provider_id": "demo-http-a",
  "tool_code": "alarm.analyze",
  "resource": "alarm",
  "action": "analyze",
  "dept": "platform",
  "confirmed": true,
  "payload": {
    "alarm_id": "a-123",
    "severity": "critical"
  }
}
```

#### 响应说明

HTTP 200 且 `code` 为 `"OK"` 时，`data` 内仍可能 `allowed=false`；前端须检查 `data.allowed`，不能只判断 HTTP 或外层 code。

- `allowed=true`：授权通过且 Executor 已返回，不等于外部系统业务成功；类型 b 还可能返回 `data.degraded=true` 的保守分析。
- `allowed=false`：`reason` 说明 RBAC、数据范围、工具权限或确认拒绝，Provider 不会被调用。
- `mode`：授权结果可携带的 `read_only/require_confirm/deny` 工具模式，部分拒绝响应会省略。
- `provider`：实际使用的 provider_id；`data` 为 Executor 返回的 map，不是统一工具业务 DTO。

直接调用使用请求指定的 provider_id，不自动回退。Provider 不存在返回 404，禁用返回 412，缺少执行器或上游不可用通常返回 503；这些与 `allowed=false` 的业务拒绝分开处理。

#### 5.2 工具模式与确认

| permission_mode | Gateway 行为 |
| --- | --- |
| `read_only` | 不要求 confirmed |
| `require_confirm` | 默认要求 confirmed=true；`permits_unconfirmed_invoke=true` 时允许未确认调用 |
| `deny` | 始终拒绝 |

Identity 响应中的 `permits_unconfirmed_invoke` 来自数据库列 `allow_confirm`。现有 `execution.runbook`、`inspection.runs.create`、`execution.tasks.propose` 种子均为 require_confirm 且该标志为 true，因此 admin 的通用工具网关调用可以在未勾选 confirmed 时通过。工具调试页“require_confirm 类工具必填”只是当前 UI 提示，不是服务端无条件约束；该豁免也不替代 Execution 自身的确认状态机。

工具字典和角色授权由 Identity 提供：`GET /api/identity/ai-tool-permissions` 需要 `app:identity.ai_tool_permissions:read`，支持 permission_mode 过滤；`GET /api/identity/admin/roles/:role_id/ai-tool-permissions` 使用同一读权限，`PUT` 全量替换需要 `app:identity.access_control:write`。授权变更写 `identity_role / set_role_ai_tools` 审计，审计失败不回滚已完成的绑定变更。 当前用户实授工具并集经 `GET /api/identity/me/ai-tool-permissions` 暴露（0106 批次，`app:identity.profile:read`——与 me/permissions 同级）：按 tool_code 去重排序，含 permission_mode/permits_unconfirmed_invoke/description，deny 条目同样返回；与授权判定同一数据源（LoadUserGrantContext），无第二套权限解释。ToolConsole 工具目录以此渲染（§8.2）。

#### 5.3 直接调用审计

Handler best-effort 写 `resource_type=ai`、`resource_id=tool_code`、`action=tool_invoke`，Payload 含 provider_id/tool_code/resource/action/result，以及 Go error 或拒绝原因时的 error。result 三态（2026-12-03 修正语义）：Go error 时为 `failure`；无 error 但 `allowed=false`（权限拒绝、缺少确认等业务拒绝）时为 `denied` 并把 reason 记入 error 字段；真正获准执行为 `success`。审计失败不回滚 Provider 调用或 HTTP 响应。

## 6. 观测与执行工具边界

AI 工具网关必须区分外部 Provider 通用转发、平台内置只读工具、任务提议和真实执行。下表中的 cloud.* 是规划命名出处；其实现映射见 §10.12.2（批次 J5d 关闭：前三个由专门工具实现，后两个由 `traces.search` / `topology.get` 实现，均不注册 cloud.* 别名）。

| tool_code | 建议模式 | 说明 |
| --- | --- | --- |
| `cloud.resources.list` | read_only | 查询资源 |
| `cloud.metrics.query` | read_only | 查询指标 |
| `cloud.logs.search` | read_only | 查询日志 |
| `cloud.traces.query` | read_only | 查询链路 |
| `cloud.topology.get` | read_only | 查询拓扑 |
| `execution.media.list` | read_only | 查询可用执行介体和健康状态 |
| `execution.tasks.propose` | require_confirm | 根据 AI 建议创建待确认 Execution Task |
| `execution.tasks.dispatch` | deny | 不允许 AI 直接分发或执行任务 |
| `execution.command.run` | deny | 不允许 AI 直接运行自由命令 |

约束：

- AI 可以调用只读观测工具获取上下文。
- AI 可以调用 `execution.tasks.propose` 生成待确认任务（批次 L5h 起模型可在 Agent Loop 内直接调用，边界见 §10.12.3），但任务必须进入 Execution 状态机。
- AI 不得直接调用执行代理、SSH、K8s exec、云厂商写 API、数据库写操作。
- AI 生成的命令必须匹配 Execution 模块中的 Command Spec，并由运维人员确认后才能执行。
- 执行介体、代理、租约和日志回传契约见 `ops/execution-agent-contract.md`。

> 2026-12-03：只读工具已注册化（adr-ai-diagnosis-engine-v2 决策 3 阶段 1）：循环只做"查注册表 → 调用执行器"，新增只读工具只需在 chat_tool_registry.go 登记，不再修改循环编排；行为不变，回放与基线一致。
> 状态（2026-12，P1-6 更新）：对话/Agent Loop 的内置只读工具共有 25 个（批次 L5h 起含 `runbooks.list`，见 §10.12.3）：既有 9 个（`alarm.analyze`、`metrics.query`、`postgres.activity.query`、`alert.rules.list`、`alert.rules.health`、`rds.backup.query`、`accounts.list`、`resource.analyze`、`resources.list`）加 P1-5 定点补查 6 个（`postgres.session.lifecycle`、`postgres.db_log.query`、`workload.resolve`、`trace.query`、`logs.query`、`changes.query`，参数溯源约束见 §10.28）加 P1-6 证据补全 2 个（`app.metrics.query`、`rds.parameters.query`，见 §10.29）加批次 J5 资产/变更/日志/链路/拓扑 5 个（`assets.get` / `changes.list` / `logs.search` / `traces.search` / `topology.get` / `cmdb.topology.get`，均见 §10.12.1）加 2026-12-23 多告警聚合 `alert.cluster.analyze`（migration `0130`，见 §9.5/§10.12.1）。它们由 AI application 经受控 Port 本地执行，不经 AI Provider 转发；模型补全只使用类型 b。cloud.* 系列已于批次 J5d 关闭（§10.12.2）；`execution.tasks.propose` 已于批次 L5h 作为**唯一的提议类写入口**开放给 Agent Loop（独立于只读注册表，见 §10.12.3）。Execution/Inspection 等权限种子不代表已有本地实现（`logs.search` 已于批次 J5c 落地为内置工具）；通用 `/tools/invoke` 只能按权限把请求转发给指定外部 Provider，不能据此保证平台业务语义。

## 7. Provider 类型说明

| 类型 | 说明 |
| --- | --- |
| `a` | 通用 HTTP API Key 接入：平台按 `POST <base_url>/v1/tools/invoke` 转发工具调用 |
| `b` | 平台直连模型：`base_url` 为含版本段的根地址（OpenAI 填 `https://api.openai.com/v1`，方舟填 `https://ark.cn-beijing.volces.com/api/v3`），平台追加 `/chat/completions`；`model` 必填，`response_format={"type":"json_object"}`，解析 `choices[0].message.content` 并做分析 JSON 校验 |
| `c` | 内部服务接入：兼容旧 `ai-orchestrator` 参考实现，按 `POST <base_url>/api/tool/invoke` 调用 |

类型 `b` 是推荐路径：平台内置固定 system prompt（服务端构建，不接受调用方 payload 覆盖），告警快照和指标证据由 AnalyzeService 组装为 user 消息。模型不可达、429、5xx、空响应或输出无法解析时，平台返回保守降级结果并标记 `degraded=true`，审计记为 `partial`。类型 `c` 仅为可选参考实现，不再是必需组件。

AI 运维助手（§10）只使用类型 `b` 做对话补全：没有启用中的类型 `b` 时对话返回 `status=degraded`、`degraded_reason=model_unavailable`，仍返回已获取的只读上下文，不返回任何执行建议。

## 8. 前端页面交互建议

### 8.1 Provider 管理页（系统设置 → AI 配置）

- 左侧列表展示 ID、名称、类型、model、密钥是否已配置、enabled 和健康状态列；行内提供"测试连接"按钮（W3a），测试完成后刷新列表呈现持久化的最近探测结果（0106）。列表上方提供类型与启用状态筛选（客户端过滤——provider 为个位数配置项无分页）；健康列区分"未探测"（类型 b 从未测试）、"不支持探测"（类型 a/c 无语义探针）、"正常/失败"（含时延或脱敏错误详情 tooltip）。
- 右侧表单可新增、编辑和删除；类型 b 必须填写模型/Endpoint，可设置 timeout、reasoning_effort、vision_enabled、context_window_tokens（上下文窗口，0 表示用全局预算）、max_output_tokens（输出上限，0 表示用全局默认）、headers（2026-12-07 起）和 enabled。
- API Key 新增必填，编辑留空保留；页面只显示“已配置/未配置”，没有独立掩码值。
- headers 编辑器为 JSON object 文本（键值均须字符串，空输入 = 明确清除）；编辑时回填既有值并显式回传，普通保存不再清空自定义头；保存后刷新列表，本实例运行时同步生效。
- 页面没有独立 403 保留结构状态，错误主要依赖统一请求拦截器；headers 编辑辅助有专项 Vitest（`providerHeaders.spec.ts`），无组件级 ProviderManager 覆盖。

### 8.2 工具调用页

- 先选择 Provider，再选择或填写 tool_code、resource/action、对象上下文、payload 和 confirmed；返回区展示原始 JSON，allowed=false 时弹出 reason。
- 工具编码下拉按当前用户角色实授目录渲染（`GET /api/identity/me/ai-tool-permissions`，0106 批次落地），选项标注只读/需确认/拒绝模式；仍允许手填目录外编码调试（确认要求由后端裁决，勾选框常显保留确认能力）。deny 条目如实呈现并标注，不是静默缺失。
- confirmed 区域按工具定义动态化：require_confirm 无豁免时警示"必须勾选"、有 permits_unconfirmed_invoke 豁免时提示可选、read_only 说明无需确认、deny 隐藏勾选框并说明调用将被拒绝；切换工具时重置确认勾选，不沿用上一工具的状态。表单提供 owner_id/dept/team/region/tags 对象上下文字段（数据范围校验输入，API 封装与后端 DTO 同源支持）。
- 该页只验证通用转发，不是 23 个对话内置只读工具的本地执行调试器；目录/确认提示/标签解析纯逻辑有专项 Vitest（`toolCatalog.spec.ts`，0106 批次）；直接 `/tools/invoke`、Provider CRUD 与角色工具绑定的端到端 E2E 已落地（`scripts/e2e-ai-tooling.ps1`，批次 J6）。

### 8.3 错误语义

| code | HTTP | 说明 |
| --- | --- | --- |
| `OK` | 200 | 成功 |
| `INVALID_ARGUMENT` | 400 | provider / invoke 请求参数非法 |
| `UNAUTHENTICATED` | 401 | 未登录或 token 无效 |
| `PERMISSION_DENIED` | 403 | 路由/入口 RBAC 或数据范围拒绝；进入 Gateway 后的工具业务拒绝通常为 200 + allowed=false |
| `NOT_FOUND` | 404 | 直接调用的 Provider 不存在 |
| `FAILED_PRECONDITION` | 412 | Provider 禁用或运行时配置不满足调用条件 |
| `UNAVAILABLE` | 503 | registry/gateway/executor 未配置或上游不可用 |
| `INTERNAL` | 500 | 持久化或平台内部错误 |

前端判断成功应使用 `code === "OK"`，勿使用数字 `0`。

## 9. 告警分析 evidence 语义

`POST /api/ai/analyze-alert` 在 `include_metrics=true` 时，AI 模块会根据告警快照（账号、区域、命名空间、指标、维度、结构化阈值）调用只读指标查询，并把定稿且已持久化的证据注入 provider payload 的 `evidence` 字段。collector 未装配时该能力关闭，不影响既有分析链路。

### 9.0 弹窗开关、统一时段与取证预算（步骤 9）

- **`include_logs=false` 真正生效**（后端缺省仍为 `false`，外部调用兼容；前端弹窗默认勾选）：跳过应用日志、PostgreSQL 数据库日志与调用链（trace）采集——`PostgresCollector` 不再调用 DB 日志/应用日志/trace 端口，场景化观测跳过 `application_log`/`trace` 但保留 `topology`。结果 `data.evidence_notes` 写入“用户未选择日志，已跳过应用日志、数据库日志与调用链采集”；`diagnosis.missing_evidence`、假设缺失项与覆盖度不再把这四项算作数据缺失（覆盖度条目状态 `not_applicable`、`reason=用户未选择日志`，无 `gap_code`/`gap_tool`）。
- **时间范围参与取数**：弹窗 `time_range` 复用步骤 7 统一分析窗口（`resolveAnalysisWindowFor`）——为空/`auto` 按告警时间窗口推导（`source=alert`）；`30m`/`2h`/`1d` 按当前时间向前时长（`source=time_range`）；`昨天 14:00-16:00` 等自然语言范围按 `app.timezone` 解析（`source=question`）。指标、伴随饱和度、周期画像、PostgreSQL、日志/链路、变更、参数、应用指标统一使用该窗口。响应 `data.analysis_window` 回显 `{from,to,source,timezone,label,note?}`；payload 同含 `analysis_window`，类型 b prompt 版本 `analysis.system.v6` 要求正文按 `label` 写明分析时段，并说明 `evidence_notes` 不得写成数据缺失。
- **取证阶段总预算**：与 AI 助手一致使用 `ai.evidence_chain_timeout_s`（默认 90s，`AnalyzeService.SetEvidenceChainBudget`，由 `cmd/api` 装配同一配置项）；超时由各采集器按 ctx 取消语义降级为缺口/失败证据，不阻塞后续模型调用。
- **前端弹窗**：日志/指标/变更三个选项默认勾选；时间范围留空即“按告警时间自动”；`analyzeAlert` 与 AI 助手同步请求共用 `CHAT_SYNC_TIMEOUT_MS=660_000` 并透传 `AbortSignal`；等待时展示进度提示与“取消分析”，失败原因保留在弹窗内（`分析失败：<原因>`），主动取消静默处理、不弹出网络错误提示。

### 9.1 payload.evidence

```json
{
  "status": "ok",
  "evidence_id": "ev-...",
  "schema_version": "ai.metric_evidence.v1",
  "provider": "huawei_cloud",
  "trace_id": "trace-...",
  "window_start": 1762828500,
  "window_end": 1762830900,
  "collected_at": 1762831000,
  "period": 300,
  "aggregator": "max",
  "original_count": 2,
  "retained_count": 2,
  "metrics": [
    {
      "namespace": "SYS.ECS",
      "metric": "cpu_util",
      "unit": "%",
      "threshold": 90,
      "operator": ">",
      "first": 62.1,
      "peak": 97.4,
      "last": 95.2,
      "breach_points": 4,
      "points": [[1762830000, 62.1], [1762830300, 97.4]],
      "labels": {"instance_id": "i-001"},
      "evidence_id": "ev-..."
    }
  ]
}
```

`status` 取值：

| status | 含义 |
| --- | --- |
| `ok` | 取数成功；可能包含 metrics，也可能为空序列 |
| `skipped` | 证据不可取，`reason` 为 `no_account` / `no_region` / `no_namespace` / `no_metric` / `no_dimensions` / `collector_disabled` |
| `permission_denied` | 用户无该账号数据权限，未发起云查询 |
| `unsupported` | 账号认证方式（如 agency）暂不支持指标查询 |
| `error` | 账号解析或指标查询失败，已降级；`reason` 不包含凭据或底层原始错误 |

`points` 为 `[Unix 秒, 值]`。单条定稿快照上限由 `ai.evidence_payload_max_bytes` 控制（默认 32768 字节）：超限时先丢弃 `points` 仅保留统计摘要，仍超限则丢弃 `metrics` 并保留状态、证据 ID、查询与截断元数据；`truncated=true`、`original_count` 与 `retained_count` 记录裁剪前后点数。对话路径在大小裁剪前还会按 §10.6.6 做每序列最多 288 点的降采样，并携带 `sampling.strategy=stride_first_last`。

持久化顺序固定为“采集 → 定稿/裁剪 → 写 `obs_evidence_ref.payload` 与 `payload_hash` → 交给模型”。AI 查询初始记录为 `collecting`，只有快照写入成功才转为 `ok`；写入失败时返回 `status=error`、`reason=evidence_snapshot_persist_failed`，移除指标和支持性引用，不允许模型把未落库数据当作事实。已进入 collector 的非 OK 终态也会尽力保存失败快照，其 ID 可进入工具观测和审计，但不能作为支持性 `references`。

### 9.2 边界

- 只读：仅调用指标查询，不触发执行、不修改告警或云资源；证据快照、证据引用和查询审计由 Observability 落库。
- 能力：绑定账号需声明 `metrics` 能力；未声明或 provider 不支持时降级为 `error`，不中断分析。
- 项目：优先使用告警 `labels.project_id` 指定 project；缺失时回落账号 project_id。多项目账号应确保告警来自 CES 拉取（已写入 `project_id`），避免静默查到空序列。
- 窗口：按告警首次触发前 30 分钟到最近触发后 10 分钟推导；最长 6.5 天，超长告警优先保留最近数据，避免超过查询接口 7 天上限。
- 粒度：初始指标证据优先沿用告警规则评估粒度，并按 1440 点上限向上选择可查询的 CES 聚合粒度。告警注解 `ces_period_s` 是 CES 告警 period 枚举：`1` 表示“指标原始周期”而非 1 秒。由于告警上下文不能精确还原所有服务/虚拟化形态的原始采样间隔，平台不把 `1` 伪造成精确秒数：`AGT.ECS` 与其他云服务先按 60s 主流粒度偏好，`SYS.ECS` 按 300s 主流粒度偏好，长窗口仍按点数上限继续上调；越限时长只按最终聚合 period 口径推算。
- 身份：取数继承当前分析用户身份与账号数据范围；权限不足返回 `permission_denied`，不中断分析。
- 凭据：AK/SK 只在 provider 适配层使用，不进入 payload、Prompt、日志或审计明文。
- 事件类告警没有指标维度时自然返回 `skipped`，分析结果仍可返回本地摘要。

### 9.3 对 provider 的要求

provider 应同时消费 `payload.alert` 与 `payload.evidence`，在无证据或证据降级时明确说明不确定性。`references` 建议引用证据 `evidence_id`（如 `observability evidence ev-...`），便于平台回放与审计。

### 9.4 type b 平台直连与 type c 参考协议

类型 `b` 是默认分析路径：平台直接调用模型 API，无需额外编排服务。prompt 由服务端固定构建；`POST /api/ai/analyze-alert` 返回 `summary` / `risk_level` / `recommendations` / `references`，模型异常时降级为保守结果。类型 b 可验证数据库快照与实际模型消息内容一致；类型 a/c 只能保证发往外部 provider 的请求 payload 与定稿快照一致，不宣称可验证 provider 内部的二次编排。

类型 `c` 的内部 AI 编排服务仅作为兼容参考实现：平台按现有 `POST /api/ai/tools/invoke` 调用，`tool_code=alarm.analyze`，`payload` 包含 `alert` 与 `evidence`；当告警所选场景的 `EvidencePlan` 声明 `postgres_activity`（当前 `pglongtx` 长事务与 `rdsconn` RDS 连接使用率）时，另含 `postgres_activity`、`postgres_lock`、`postgres_top_sql`、`postgres_wait_events`、`postgres_db_log`、`workload_resolution`、`application_log`、`trace` 与 `k8s_workload_events`（各项只在对应独立快照存在时出现）；`recent_changes` 在请求启用变更证据且采集成功时平级出现，`metric_periodicity` 在场景声明且 14 天 hourly 画像采集成功时平级出现，`similar_cases` 在记忆命中时出现，引用校验重试时另含 `validation_feedback`。参考实现把这些可选证据键注入模型 user prompt，缺失不臆造。参考实现位于 `cmd/ai-orchestrator`，监听 `POST /api/tool/invoke`（兼容 `/v1/tools/invoke`，另有仅进程存活的 `GET /healthz`），使用 `X-API-Key` 鉴权（平台发送 `Bearer <api_key>`，服务剥离前缀后常数时间比较，兼容裸 key）；模型侧通过 `AIOPS_AI_ORCH_MODEL_BASE_URL`、`AIOPS_AI_ORCH_MODEL_API_KEY`、`AIOPS_AI_ORCH_MODEL_NAME` 配置，另有 `AIOPS_AI_ORCH_ADDR`（默认 `:8090`）、`AIOPS_AI_ORCH_API_KEY`（必填）、`AIOPS_AI_ORCH_MODEL_PATH`（默认 `/v1/chat/completions`）与 `AIOPS_AI_ORCH_TIMEOUT_S`（默认 30）。请求体上限 2MiB，模型响应上限 4MiB，429/5xx/网络错误重试 2 次；平台 provider 注册示例：

```json
{
  "id": "ai-orchestrator",
  "name": "AI Orchestrator",
  "type": "c",
  "base_url": "http://ai-orchestrator.internal:8090",
  "api_key": "<secret>",
  "timeout_ms": 60000,
  "enabled": true
}
```

部署注意：

- `analyze` 总时延 = evidence 预算（默认 5s）+ provider 时延；provider `timeout_ms` 建议不超过 20s。平台 `server.write_timeout_s` 默认 660s（2026-12-03 起，对齐回合预算链），一般不再截断分析响应；显式调低 write_timeout 的部署需重新评估该约束。
- 编排服务应部署在内网，`ModelBaseURL` 由运维通过环境变量配置并限制出站范围；平台侧另有 `ai.outbound_allowed_hosts` / `ValidateOutboundURL` 防护，本参考服务未内置 SSRF 校验。

服务直接返回分析对象（平台 toolgateway 再包装为 `data`）：

```json
{
  "summary": "...",
  "risk_level": "medium",
  "recommendations": ["建议操作...", "建议创建 xx 处置任务..."],
  "references": ["observability evidence ev-..."],
  "uncertainties": ["证据仅覆盖 ... 分钟"]
}
```

服务只做分析与建议，不得返回可直接执行的命令；处置必须由人经 Runbook / Execution 链路确认。服务不持久化告警数据与模型密钥，日志仅记录耗时、token 计数和降级状态。~~与类型 b 的降级语义差异~~ **2026-12-08 起降级语义对齐（批次 W1e）**：编排服务模型/解析失败时返回 HTTP 200 保守分析对象（固定保守 summary、`risk_level=info`、保留 evidence 引用与不确定性说明）并显式携带 **`degraded=true`**——平台据此把该轮分析记为 `provider_degraded` 并审计 `partial`，与类型 b 口径一致，降级不再静默伪装成正常分析；场景化结构化 `diagnosis` 仍始终由平台侧生成，不依赖编排服务返回。参考实现自 2026-12-08 起消费 PostgreSQL/日志/相似案例证据；键清单对齐为 `postgres_activity`/`postgres_lock`/`postgres_top_sql`/`postgres_wait_events`/`postgres_db_log`/`workload_resolution`/`application_log`/`trace`/`k8s_workload_events`/`recent_changes`/`similar_cases`（注入模型 user prompt，缺失不臆造）。部署模板已落地：`deployments/Dockerfile.ai-orchestrator` + `deployments/docker-compose.ai-orchestrator.yml`（`?` 插值 fail-closed，密钥必须外部注入）+ `deployments/kubernetes.md` 编排服务章节（ClusterIP 不挂 Ingress、NetworkPolicy 建议）；专项 E2E `scripts/e2e-ai-orchestrator.ps1`（自包含无需平台 API，覆盖鉴权拒绝/证据消费/降级标记）；Makefile `build` 同步产出 `aiops-ai-orchestrator` 二进制。

## 9.5 多告警聚合与拓扑爆炸半径（2026-12-23）

`POST /api/ai/alert-cluster-analysis`（`app:ai.analysis:analyze`）以一条锚定告警为起点做确定性聚合，不调用模型：
- 请求 body：`{alert_id, window_minutes?, max_alerts?}`；`window_minutes` 默认 60（上限 1440），`max_alerts` 默认 50（上限 200，超出截断并记录 limitation）。
- 相关告警：按锚定告警的 `application_id` / `resource_id` 读取窗口内候选（`AlertClusterReader` 适配器），逐条做数据范围校验，未授权告警静默跳过；锚定告警始终纳入并标记 `is_anchor=true`。
- 输出 `groups[]`（同应用/同资源/同名规则/共享关键标签）、`root_cause_candidates[]`（确定性候选：`shared_resource_scope`/`shared_application_scope`/`shared_rule_scope`/`shared_label_scope`/`single_alert_scope`，带 confidence 与 basis）、`alerts[]`、`timeline[]` 与 `limitations[]`。
- 爆炸半径 `blast_radius`：经 CMDB 拓扑证据端口读取锚点 T1+ 关系（T0 假设边排除），按无向关系最多 2 跳展开，输出 `nodes[]`（含 depth/relation/关联 alert_ids）与 `edges[]`；拓扑不可用、锚点不在子图或无锚点时如实 `skipped`/`error` 并写 limitations，不伪造覆盖面。
- 该接口只读，不写审计（与观测查询只读口径一致）；探针/聚合结果不得覆盖既有告警状态或触发执行。
- 同一聚合能力经只读工具 `alert.cluster.analyze`（migration `0130`，参数见 §10.12.1）开放给 AI 助手 Agent Loop：`alert_id` 缺省回退当前告警上下文，锚定告警与相关告警同样经 `AlertReader`/`AlertClusterReader` 数据范围校验，无锚点时 `status=skipped`、`reason=no_alert_anchor`。

## 10. AI 运维助手会话与对话

### 10.1 范围与安全边界

AI 运维助手通过自然语言查询状态、分析告警、生成排查步骤与执行计划。服务端固定编排（核心业务流程图 §16）：

1. 接收用户消息 + 页面上下文；
2. 按上下文执行只读工具权限校验并取数（告警快照、指标证据）；
3. 调用平台直连模型（类型 `b`）生成结构化回答；
4. 由服务端补齐可执行动作、确认语义与证据引用；
5. 会话与消息落库，工具调用、对话、反馈与归档/删除全部写审计。

约束：

- AI 不能直接执行、分发或调度任何任务；`execution.tasks.dispatch` / `execution.command.run` 保持不可达。
- 执行类入口只返回「生成执行计划」动作，前端调用既有 `POST /api/executions/tasks`（`source_type=ai_conversation`），任务进入 Execution `pending_confirm`，需人工输入 `CONFIRM` 后才会执行。
- 凭据、`api_key`、AK/SK、Token 不进入 prompt、日志、审计明文或前端持久化状态。
- 工具调用继承当前用户身份，服务端二次校验 RBAC 与工具权限；`allowed=false` 是业务拒绝，前端必须展示 `reason`。
- AI 模块所有 JSON 请求体必须为有效 UTF-8；服务端在解码前校验原始字节，含非法字节（如 GBK 控制台编码污染）直接返回 `INVALID_ARGUMENT`，防止 `encoding/json` 静默替换为 U+FFFD 后损坏入库。

### 10.2 权限码

| 权限码 | 说明 |
| --- | --- |
| `app:ai:chat` | 创建会话、查询会话、发送消息（含流式，§10.17）、归档/恢复/删除会话（§10.13）、创建/查看/撤销会话只读分享（§10.18） |
| `app:ai:chat:feedback` | 提交回答有效/无效反馈 |
| `app:ai:knowledge:manage` | 知识条目管理：新建/编辑/审核/删除/反馈聚合（§10.15，migration `0052`） |
| `app:ai:memory:manage` | 记忆条目管理：检索/手动停用启用（§10.19，migration `0054`） |

迁移 `0049` 只把 `app:ai:chat` 和 `app:ai:chat:feedback` 绑定到内置 `admin`；知识、记忆等权限由各自后续迁移绑定。工具权限沿用既有种子：`alarm.analyze`、`metrics.query`（只读），`execution.tasks.propose`（`require_confirm`；批次 L5h 前仅用于生成执行计划入口的权限判断，L5h 起同时是 Agent Loop 提议工具的权限依据，见 §10.12.3）。

### 10.3 创建会话

- Method: `POST`
- Path: `/api/ai/chat/sessions`
- 鉴权: 是（`app:ai:chat`）

请求体：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `title` | string | 否 | 会话标题，缺省为「新会话」，首条用户消息会补充标题 |
| `context` | object | 否 | 页面上下文，见 §10.8 |

响应 `data`：

```json
{
  "session_id": "9b0f...",
  "title": "新会话",
  "status": "active",
  "context": {
    "page": "alerts",
    "page_title": "告警详情",
    "alert_id": "alt-1",
    "application_id": "app-1",
    "resource_id": "i-001",
    "resource_type": "ecs",
    "time_range": "30m"
  },
  "created_at": "2026-01-02T03:04:05Z",
  "updated_at": "2026-01-02T03:04:05Z"
}
```

### 10.4 会话列表

- Method: `GET`
- Path: `/api/ai/chat/sessions?limit=20`
- 鉴权: 是（`app:ai:chat`）

`limit` 取值 1–100，默认 20；按 `updated_at` 倒序返回当前用户的会话数组。

### 10.5 会话详情

- Method: `GET`
- Path: `/api/ai/chat/sessions/:session_id`
- 鉴权: 是（`app:ai:chat`）

返回 `{ session, messages[], has_more_messages }`，只取**最近 200 条消息**并按时间升序；`assistant` 消息带结构化 `answer`，并含 `tool_calls` 与 `references`。`has_more_messages=true` 表示存在更早历史，可经 §10.25 向前翻页。会话不属于当前用户时返回 403 `PERMISSION_DENIED`，不存在返回 404。

### 10.6 发送消息（同步返回回答）

- Method: `POST`
- Path: `/api/ai/chat/sessions/:session_id/messages`
- 鉴权: 是（`app:ai:chat`）

请求体：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `content` | string | 是（无图片时） | 用户问题，最长 4000 字符；纯图片消息见 §10.20 |
| `context` | object | 否 | 覆盖会话上下文；其中 provider_id 为空时保留会话已选模型 |
| `provider_id` | string | 否 | 本轮模型，最长 64 字符；优先级见 §10.6.7 |
| `client_message_id` | string | 否 | 幂等键，最长 64 字符；同一会话内重复提交返回首次结果，见 §10.6.5 |
| `images` | string[] | 否 | 用户附图，规则见 §10.20 |

响应 `data`（节选）：

```json
{
  "session_id": "9b0f...",
  "message_id": "m-assistant-1",
  "status": "ok",
  "answer": {
    "summary": "当前告警可能由实例 CPU 持续升高导致。",
    "evidence": ["告警 HighCPU（级别 p1，状态 firing）", "observability evidence ev-..."],
    "impact": ["影响 payment-service 支付链路"],
    "recommendations": ["建议生成执行计划，由人工在执行确认页确认"],
    "risk_level": "medium",
    "require_confirm": true,
    "actions": [
      { "code": "execution.propose", "label": "生成执行计划", "allowed": true, "target": "/executions" },
      { "code": "view.alert", "label": "查看告警详情", "allowed": true, "target": "/alerts?alert_id=alt-1" },
      { "code": "view.metrics", "label": "查看指标", "allowed": true, "target": "/observability" }
    ],
    "rollback": "缩容回原实例数",
    "uncertainties": ["缺少最近变更记录"],
    "insufficient_context": false
  },
  "tool_calls": [
    { "tool_code": "alarm.analyze", "allowed": true, "mode": "read_only", "status": "ok" },
    { "tool_code": "metrics.query", "allowed": false, "status": "denied", "reason": "tool permission denied" },
    { "tool_code": "execution.tasks.propose", "allowed": true, "mode": "require_confirm", "status": "ok", "summary": "生成执行计划的权限校验（真实执行仍须人工确认）" }
  ],
  "references": [
    { "type": "alert", "id": "alt-1", "label": "HighCPU", "url": "/alerts?alert_id=alt-1" },
    { "type": "observability_evidence", "id": "ev-...", "label": "指标证据 ev-...", "url": "/observability" }
  ],
  "context": { "page": "alerts", "alert_id": "alt-1", "time_range": "30m" },
  "created_at": "2026-01-02T03:04:10Z"
}
```

#### 10.6.1 `status` 语义

| status | 说明 |
| --- | --- |
| `ok` | 模型正常返回并通过结构校验 |
| `degraded` | 模型未配置、调用失败、输出非法或预算耗尽；`answer.degraded=true` 且 `answer.degraded_reason` 为 `model_unavailable` / `model_failed` / `model_output_invalid` / `agent_loop_exhausted` / `turn_budget_exceeded` / `prompt_budget_exceeded` / `provider_rate_limited`，保留已获取的只读上下文。`stream_interrupted` / `output_truncated` 也会写入 `degraded_reason`，但对外 `status` 为 `incomplete`（见下行与 §10.17.7） |
| `insufficient_context` | 模型显式声明上下文不足（`answer.insufficient_context=true`） |
| `incomplete` | 流式生成中断但已保留部分输出/已获取观测；`answer.incomplete=true`、`answer.incomplete_reason` 为 `stream_idle_timeout` / `stream_first_chunk_timeout` / `stream_read_error` / `empty_model_response` / `output_truncated`（另见 §10.17.7）。不按普通失败处理 |

`degraded_reason` / `incomplete_reason` 的枚举以本表为前后端统一事实源；前端兜底文案表按键名一一对应（`web/src/views/ai-assistant/composables/answerPresentation.ts`），新增原因码时两端同步更新。

#### 10.6.2 `answer` 字段

`summary` / `evidence` / `impact` / `recommendations` / `risk_level` / `require_confirm` / `actions` / `rollback` / `uncertainties` / `insufficient_context` / `incomplete` / `incomplete_reason` / `conversation_mode` / `analysis`。`analysis` 是回放元数据：`provider_id/provider_name/model/prompt_version/analyzed_at/trace_id`；诊断与追问 Chat prompt 版本当前均为 `chat.system.v4`（见下文回答协议 v4），普通对话为 `chat.system.casual.v2`，analyze-alert 为 `analysis.system.v6`（v3 起扩展固定证据枚举并在安全护栏后追加所选场景包的 `PromptAppendix`；v4 起明确 `similar_cases` 只作历史相似案例参考、必须以当前证据为准；v5 起把 `metric_periodicity` 纳入固定证据枚举/任务提示，把伴随资源表述泛化到磁盘 IO/网络，并说明 ECS 聚合视图中的 `proc_<hash>_cpu/mem` 进程级测量只缩小复核范围、不单独证明因果或排除未列进程；v6 起注入 `analysis_window` 与 `evidence_notes`，要求按 label 写明分析时段且不把用户未选择的日志/调用链写成数据缺失；历史 `analysis.system.v2`/`v3`/`v4`/`v5` 仅用于回放识别）；历史回答中的 `chat.system.v2` / `chat.system.v3` / `chat.system.casual.v1` 只用于回放识别。该结构随 assistant answer JSON 落库，历史重放保留首次值。追问模式（`conversation_mode=followup`）：会话已有 assistant 回答后的后续提问自动切换；模型用自然 Markdown 自由作答（`summary` 为多段正文、不限长度），`evidence` 等数组按需填写，证据引用内联 `(ev-...)`；前端按聊天气泡渲染正文、证据折叠展示，风险/确认标签仅在模型显式升级风险或涉及变更动作时出现。v4 起首轮诊断与追问使用同一自由文本协议，`conversation_mode=followup` 只影响服务端风险/确认语义的收窄与前端展示，不再切换 prompt。平台事实层（根因分类、证据校验、降级兜底）在追问模式下继续生效，但不再用模板覆盖模型正文（降级/空正文除外）。

- `risk_level`：`low` / `medium` / `high` / `info`；模型返回 `critical` 时按 `high` 呈现。
- `actions` 由服务端按权限生成，**不采信模型输出**：
  - `execution.propose`：诊断回答生成后校验 `execution.tasks.propose` 工具权限，将该校验追加到 `tool_calls` 并写 `tool_invoke` 审计，再生成 action；`allowed=false` 时带 `reason`。此记录（summary 为"权限校验"）只证明做过权限检查，不表示创建了 Execution Task；批次 L5h 起同一 `tool_code` 另可能出现模型真实调用 `execution.tasks.propose` 的条目（summary 为"已创建待人工确认的执行任务…"，data 含 task_id；两者以 summary 与 status 区分，真实提议另写审计 `execution_propose`）；`conversation_mode=casual` 的普通对话不生成该校验或 action；
  - `view.alert` / `view.metrics`：只读跳转入口，`target` 为前端路由；
  - `memory_case` 类型引用只在 §10.14 记忆命中时出现，无 `url`，`id` 为 `case_id`（阶段 1）。
- `require_confirm`：模型声明或 `risk_level` 为 medium/high 时为 `true`。该字段只表达“建议需要人工确认”，不替代 Execution 状态机的确认。
- `uncertainties` 必须保留，前端需展示；降级回答必须给出不确定性说明。
- 回答协议 v4（`chat.system.v4`，Hermes 式自由文本）：模型最终回答是自然 Markdown 正文，v4.1 起无信封、chat 请求不再强制 response_format=json_object；申请只读工具时发起原生工具调用（native tool_calls），工具结果经 tool 角色消息回传（批次 4.2 起为唯一协议，system prompt 不再包含 `tool_requests` JSON 措辞）。`summary` 直存正文原文，服务端不再要求 evidence/impact/recommendations 四段式数组——证据由服务端按本轮实际取数附加，诊断与执行动作仍由服务端确定性构建（不信任模型输出）。旧版 v2/v3 JSON answer 仅按历史回放路径识别（v2 内核不解析模型输出信封）；v2/v3 prompt 常量仅用于历史元数据解读。前端按 `analysis.prompt_version` 识别 v4 回答：正文气泡渲染（markdownLite 安全渲染），证据/诊断折叠为附件，无"推荐操作"分节标题；服务端构建的 execution.propose 动作仍以附件卡渲染。
- 模型调用失败（`model_failed`）与输出校验失败（`model_output_invalid`）的降级回答在 `uncertainties` 首条携带消毒后的真实失败原因（形如 `模型调用失败：model provider returned status 401`）：剥离 `[CODE]` 错误码前缀、URL 查询串与任何疑似凭据片段（Bearer/sk-/api_key/token 等），最长 160 字符。前端失败横幅优先展示该细节，无细节时按 `degraded_reason` 给兜底文案；非降级失败（SSE error 事件 / 流中断）展示后端 error 事件消息或中断提示。
- `conversation_mode=casual` 只用于无告警/资源上下文且用户输入为短问候/明确闲聊的成功回答：服务端不预取账号、不注入记忆/知识、不生成执行动作，使用普通对话 Prompt，并强制 `evidence/impact/recommendations/uncertainties` 为空、`risk_level=info`、`require_confirm=false`、`insufficient_context=false`；前端按普通气泡渲染，不展示风险标签或诊断报告区块。模型失败、降级、生成中断、带告警/资源上下文或问题包含运维诊断意图时不得标记 casual。
- 诊断回答采用“结论优先”展示契约：前端首屏只突出 summary、关键证据缺口提示和最多前 3 条 recommendations；诊断结论、事实、分析依据、影响、缺失/失败证据、工具/引用和生成追踪默认折叠在「查看分析依据」中。low/info 且无需确认时不显示风险标签；medium/high、critical 归并后的 high、`require_confirm`、degraded、incomplete 或 insufficient_context 仍必须可见。折叠不改变 answer JSON 或复制全文内容。

#### 10.6.2.1 分析输出独立留存（migration 0068，P1-3）

每次 `analyze-alert` 与每条 assistant 回答除原有审计/消息落库外，还会 best-effort 写入 `ai_analysis_output`，用于审计取证与后续回放增强；首版**不开放查询 API**，写入失败只记 Warn 日志，不阻断诊断主链路。

- `run_type=analyze_alert` 时 `run_id` 为本次 `conversation_id`；`run_type=chat_message` 时 `run_id` 为 assistant `message_id`，并按 `run_type+run_id` 幂等。
- `raw_output` 是模型最终结构化 answer JSON：Chat 路径保存解析成功时提取出的原始 JSON 对象；analyze-alert 保存 provider 返回的结构化 data。模型未输出合法结构化 JSON、输出非法被降级或无模型调用时 `raw_output=null`，不伪造原始输出。
- `final_answer` 是服务端引用校验、确定性平台覆盖和动作补齐后的最终回答；Chat 的回答仍以 `ai_session_message.content` 作为当前回放数据源。
- 表内保留 provider/model/prompt_version/trace、分析对象关联（alert/session/message/analysis run）、事件窗口、`validation` 摘要、`evidence_refs` 与 `evidence_coverage`。`validation` 只含计数、字段名和证据 ID，不含原文；证据 payload hash 仍在 `obs_evidence_ref` 中，通过 `evidence_id` 回放 join 校验。
- 不保存完整 Prompt、凭据、API key 或 Authorization 内容；输入可通过版本化 prompt、会话问题/上下文和证据快照重建。
- 单条 raw+final 内容上限由 `ai.analysis_output_max_bytes` 控制（默认 64KiB）；极端超限时优先丢弃 raw，仍超限则只保留元数据/hash，`truncated=true`。hash 始终按清理/裁剪前原始内容计算。
- 输出内容默认保留 180 天（`ai.analysis_output_retention_days`），raw+final 总容量预算默认 1 GiB（`ai.analysis_output_storage_budget_bytes`）。留存 worker 与证据清理共用 `ai.retention_cleanup_interval_s`（默认 3600 秒）；到期或超预算按最旧优先清空 `raw_output/final_answer` 并写 `output_purged_at/output_purge_reason`，保留行、hash、校验摘要、证据锚点和覆盖度。清理成功写 `ai_analysis_output/analysis_output_retention_cleanup` 审计，不含输出内容。

#### 10.6.3 工具调用与审计

- 诊断消息先做确定性意图路由，再决定是否预取（批次 W10d，ADR 决策 5 生产接线）：首轮或 `alert_id`/`resource_id`/`application_id`/`time_range`/`from`/`to` 变化为 `refresh`，执行本节的证据计划预取；其余非闲聊追问默认 `reuse`，**不再重新执行完整预取**，而是按 `ai_session` 读回本会话已落库证据并以原 `evidence_id` 注入；模型仍需更多数据时通过 native 工具循环增量补采。`page/page_title/provider_id` 变化不构成诊断对象变化。无可用复用证据（读回为空、payload 已清理、schema 不支持或当前状态证据过期）时安全降级为 `refresh` 重新按当前权限采集，并在校验/审计元数据记录 `evidence_reuse_fallback`。
- **从问题里识别资源（步骤 8，2026-12-26；同日修订）**：无告警上下文的诊断请求会从问题提取候选词（引号内容、含 `-`/`_` 的英文数字串、长度 ≥10 且含字母数字的实例 ID、长度 ≥4 的无横线英文/数字名如 `orderdb`，排除常见技术词/闲聊词；过滤日期与纯数字），经与 `assets.get` 相同的资产详情读取接口（`GetAssetDetailsForAgent`，对象级数据范围已在读取层过滤）按“名称/云资源 ID/业务 ID 完全一致 > 前缀一致 > 包含”排序。仅**唯一完全一致**时设为分析对象并走自由提问同源取证；多个完全一致或问题明确说了多个时最多处理 5 个（每个最多 2 个关键指标、并发 ≤3、整体受 `evidence_chain_timeout_s` 约束，超出记 `not_analyzed`）；“N 个小时/N 个慢 SQL”等计数不视为多资源；只有前缀/包含模糊命中时列最多 5 个候选、不自动取证；没命中说明没有找到对应资源；查询被权限拒绝时不泄露资源是否存在；问一类对象（如“4 个 MySQL 从库”）而无具体名称时先反问主库或业务名，但页面已选资源且问题未点名其他实例（如“这台 RDS 实例 CPU 为什么高”）时直接使用页面资源、不反问。命中应用（如 `app-e2e`）时返回应用信息（`status=application` + `applications` 含名称/ID/环境/服务别名/资源数），不得当作没找到，也不自动取资源指标。页面上下文与问题资源冲突时以问题资源为准并在回答中说明。识别结果以 `subject_resolution`（`status=unique/multiple/fuzzy/application/not_found/denied/unavailable/needs_clarification`、`resources`、`applications`、`not_analyzed`、`conflict`、`note`）进入 user prompt。
- `refresh` 诊断消息在 gather 阶段先执行 `accounts.list`（未配置时跳过），把当前用户可见的集成账号清单注入观测，供模型选择 `account_id`；短问候/闲聊被服务端判定为 casual 时不执行该预取。`reuse` 轮次不自动执行 `accounts.list`、指标、PostgreSQL、资源饱和或 recent_changes 预取。
- 上下文中的 `alert_id` 在 `refresh` 轮次触发告警快照读取：先做 `alarm.analyze` 的 RBAC 与工具权限校验，再由 `AlertReader.GetForAnalysis` 按当前用户的数据范围校验对象（映射见 §10.6.4）；校验通过后，缺失 CMDB 归属的历史告警会按告警接入同一 AssetMatcher 做 best-effort 读时补齐（不落库、不覆盖已确认归属、失败降级为原始快照）；可推导指标查询条件时触发 `metrics.query` 权限校验并采集只读指标证据。`reuse` 轮次优先从最新 `alert_snapshot` 证据重建告警上下文。
- 无 `alert_id` 但会话带 `resource_id` 时触发 `resource.analyze`：读取资源并推导 `account_id/region/namespace/dimensions`；资源数据范围由 Asset 应用层按账号归属团队/区域收口（拒绝记为 `allowed=false`、`status=denied`、`reason=data_scope_denied`）。
- **自由提问资源告警历史自动取证（步骤 11 遗留修正，2026-12-27）**：无告警上下文且资源已确定（问题唯一命中或页面资源）时，在自由提问取证链内自动按统一分析窗口查询该资源告警历史（`AlertResourceHistoryReader.ListForResourceWindow`；资源引用匹配 CMDB `resource_id` 及告警 labels 的 `cloud_resource_id`/`rds_cluster_id`/`instance_id`，按首末发生/恢复时间与窗口重叠筛选；逐条经对象级数据范围校验，未授权告警静默跳过不泄露；先校验 `alarm.analyze` 工具权限）。结果以 `tool_code=alarm.analyze`、`status=ok`、`data.source=resource_alert_history` 观测注入：`alert_count`、`alerts`（`alert_id`/`name`/`rule_name`/`severity`/`status`/`occurrence_count`/首末恢复时间及本地时间；最多展示 20 条并带 `truncated`）与 `from/to/time_label/time_source/timezone`；无记录时 summary 固定为“分析时段内未查到该资源的告警记录”。模型必须依据该观测陈述告警数量/规则/时段，不得声称没有告警或未被规则覆盖。**已知缺陷**：时段过滤发生在取最新 100 条之后，告警多的资源会漏报，且 `truncated` 不反映这种情况，见 §10.12.4。
- **告警规则零结果口径（2026-12-27）**：`alert.rules.list` 返回 `rule_count=0` 时 summary 写“未查到告警规则（<namespace>，按当前查询条件）”并附 `scope_note`；`skipped`/`unsupported`/`error` 同理只能表述为“未查到告警规则”并说明查询条件/原因，禁止推断“未被规则覆盖/没有告警规则”或据此建议新建规则；是否存在告警以资源告警历史/告警快照观测为准。
- 模型可在 Agent Loop 中申请 `alarm.analyze`、`metrics.query`、`postgres.activity.query`、`alert.rules.list`、`alert.rules.health`、`rds.backup.query`、`accounts.list`、`resource.analyze`、`resources.list`、P1-5 定点补查六工具（§10.28）、P1-6 证据补全两工具（`app.metrics.query` / `rds.parameters.query`，§10.29）与 J5 泛化观测工具（`assets.get` / `changes.list` / `logs.search` / `traces.search` / `topology.get` / `cmdb.topology.get`，§10.12.1）、`alert.cluster.analyze`（多告警聚合与爆炸半径，§9.5/§10.12.1）与批次 L5h 的 `runbooks.list`（只读目录）；批次 L5h 起另可申请唯一的提议类工具 `execution.tasks.propose`（独立注册表，仅 `ai.execution_propose_enabled` 开启时可见/可达，§10.12.3）；`execution.tasks.dispatch` / `execution.command.run` 等其它执行类工具永远在白名单之外。
- 每次工具校验/调用都写入审计：`resource_type=ai`、`resource_id=session_id`、`action=tool_invoke`，payload 含 `tool_code/allowed/mode/status/reason/evidence_id/result`，不含 prompt 与凭据。
- 回答写入审计：`action=chat_message`，含 `status/risk_level/require_confirm/tool_codes/tool_denied/reference_count/provider_id/tokens/degraded_reason/incomplete_reason/intent/evidence_reuse_skipped/evidence_reuse_fallback`。
- 会话级证据复用读路沿用证据详情的账号级数据范围校验，但不写 `evidence_get` 用户查阅审计；复用证据只在 `chat_message` 审计的证据清单与 `answer.validation` 中聚合留痕。权限收紧后被拒证据不进入 Prompt；复用不重复落库、不重复生成 evidence_id。历史类证据（metrics/alert_snapshot 等）会话内可复用，PostgreSQL 现场族当前状态证据（postgres_activity/postgres_lock/postgres_top_sql/postgres_wait_events/postgres_db_log/application_log/trace）按 5 分钟 TTL 复用，过期后须由模型显式申请刷新或触发 fallback；独立落库的 Top SQL/等待事件/锁/日志在读回时按 `source_evidence_id` 或同 trace 重新挂回 activity 运行时视图；若会话内存在多次 activity 补采，诊断观测只使用采集时间最新的一份，旧证据仍可作为引用与审计锚点。
- 数据范围校验口径：
  - 告警快照的对象级数据范围在 `AlertReader` 收口（`POST /api/ai/analyze-alert` 与对话共用同一入口），拒绝时不返回任何告警字段；
  - 对话路径把拒绝降级为一次观测：`alarm.analyze` 的 `allowed=false`、`status=denied`、`reason=data_scope_denied`，不产生告警 `references`，也不返回 `view.alert` 跳转入口，模型仍可基于其它上下文（或降级结果）作答；
  - 工具校验固定 `SkipDataScope=true` 且排在对象读取之前：告警/资源的数据范围由各自读取端口判断，而 `metrics.query`、`postgres.activity.query`、`alert.rules.list`、`alert.rules.health`、`rds.backup.query`、`accounts.list`、`resources.list`、`runbooks.list`、`execution.tasks.propose` 没有通用对象上下文（后两者另校验业务权限码，见 §10.12.3）；账号级范围由观测取数、规则/资源查询、账号发现端口二次校验。在此强制通用对象数据范围会把正常对话误判为“缺少对象上下文”。

  - **账号级数据范围的多区域语义（2026-12-21 多区域收口）**：AI 证据采集、观测证据查看、告警账号绑定的账号级校验与资产同步同一参照——`owner_team` 与账号**每个** region 逐一校验，任一 region 越权即拒绝（此前只校验 `regions[0]`，多区域账号部分越权会被放行）。`resources.list`（`ListCloudResourcesForAgent`）授权范围与查询过滤严格一致：指定 `region` 时只校验该区域并按其过滤（部分区域用户可查询自己区域内资源的逃生口）；未指定时逐一校验账号全部配置区域、任一越权即 403，且查询显式收敛到账号配置区域集合（已移除区域的残留行不随无过滤查询返回）。
  - 分析路径在读取通过后会把同一份对象上下文随 `alarm.analyze` 工具请求下发，由网关复核（纵深防御）。
- 对话历史最多取最近 12 条送入模型；单条历史内容截断，不读取全量会话。

#### 10.6.4 数据范围映射（告警对象）
平台告警没有独立的部门/团队/区域/tag 字段，对象上下文按以下固定映射生成后交给统一授权服务：

| 告警字段 | 授权入参 | 说明 |
| --- | --- | --- |
| `owner_user_id` | `object_owner` | 匹配 `custom` 范围的 `owner_ids` |
| `labels.department` / `dept` / `department_id` | `object_dept` | 平台告警无独立部门字段 |
| `labels.team` / `owner_team` / `team_id` | `object_team` | |
| `labels.region` / `region_id` | `object_region` | CES 拉取源会写入 `region` |
| `labels.env` / `environment` / `business_line` / `tags`，以及归一化后的 `environment`、`business_line` 字段 | `object_tags` | 支持逗号/分号/竖线分隔；去重后最多 16 个；仅这些键参与 tag 匹配 |

判定语义：

- 用户无数据范围或具备 `all` 范围 → 不按对象过滤；
- 用户具备 `department` / `team` / `region` / `tag` / `custom` 范围时，对象对应维度缺失或不匹配 → 403 `PERMISSION_DENIED`（fail-closed，不做“没标注就放行”）；
- 数据范围守卫未装配（读取端口未注入授权适配器）→ 503 `UNAVAILABLE`，不放行；
- `owner_user_id` 只参与对象级校验，不进入 provider payload，也不写入日志正文；
- 拒绝审计：分析路径 `action=analyze_alert`、`result=denied`、`scope_denied=true`、`reason`；对话路径为 `action=tool_invoke` 的同名原因。日志只记录 `user_id` / `alert_id` / `reason`。

##### 10.6.4.1 载体分歧评估与结论（批次 Z4c，2026-12 登记）

平台当前存在**两条不同的告警可见性判定载体**，本评估登记其并存合理性与收敛方向：

| 路径 | 载体 | 语义问题 |
| --- | --- | --- |
| AI 分析/对话（本节） | labels 维度链（`labels.team`/`region`/`tags` 等映射授权入参） | "告警属性是否落在用户职能范围内"——多维属性匹配 |
| 告警列表/详情/执行派生腿（alert-contract §8.1/8.2、execution-contract §5.2） | 账号派生链（`labels.account_id`→`integration_account.owner_team` + `asset_resource` 兜底） | "告警归属账号在哪个团队"——归属判定 |

**分歧代价**：同一告警可能列表可见而 AI 拒绝（或反之）——例如告警归属账号 `owner_team=ops` 但 labels 未写 `team` 维度时，team 范围用户在列表可见、AI 分析被 fail-closed 拒绝。v1 接受该割裂，因为两路径回答的问题不同：处置归属问题（列表）适合账号派生链（信任锚是平台管理员登记的 owner_team），属性范围问题（AI 多维数据范围）只有 labels 链能表达 department/region/tag/custom 维度。

**labels 载体安全性评估**：labels 由接入源写入，推送方可操纵自建告警的 labels。但操纵方向只能扩大**推送方自己的告警**在他人 AI 路径的可见性（噪音注入），无法扩大对**他人告警**的读取——机密性方向不受影响；噪音注入由接入源鉴权与审计覆盖。因此 labels 链保留为 AI 路径载体不构成越权读取风险。

**收敛候选方向（留待后续评估，不在本批次实施）**：告警接入完成 AssetMatcher 归属确认后，把归属账号的 `owner_team` 回填进 `labels.team`（不覆盖源显式提供的值），使两条载体在 team 维度天然收敛；department/region/tag 维度仍属 labels 链独有。该回填是有损操作（源 labels 语义与平台归属语义混合），实施前需单独评估。

**写动作边界登记**：~~告警状态流转写动作（acknowledge/assign/close）当前只有静态 RBAC——team 范围用户可对范围外告警执行写动作并读回响应中的告警字段（间接读取通道）。写动作对象级收窄是已登记后续切片~~ **已关闭（批次 G2，2026-12-13）**：写动作经 `getMutableAlert` 统一闸门接入账号派生链对象级判定（写是处置权问题，归属语义而非本节 labels 链——与登记方向一致），404 先于 403，间接读取通道关闭；执行任务写动作（confirm/reject/execute/rollback）同批收窄（execution-contract §5.2）。

#### 10.6.5 消息幂等（`client_message_id`）

客户端可选的幂等键，用于「请求超时后重试」不产生重复消息与重复模型调用。

- 落库：`ai_session_message.client_message_id`（migration `0050`），仅 user 消息写入；`(session_id, client_message_id)` 上有一个 `WHERE client_message_id <> ''` 的部分唯一索引，并发重复提交由数据库兜底。
- 首次提交：正常落用户消息、校验工具、调用模型、落回答。
- 重复提交（已有对应回答）：**原样返回首次结果**——相同的 `message_id`、`answer`、`tool_calls`、`references`、`status`；不新增消息、不再调用模型、不再采集指标证据。审计仍写一条 `action=chat_message`，并带 `replayed=true` 与 `client_message_id`。重放先于归档检查，因此事后归档不影响已生成结果重放。
- 重复提交（用户消息已落库但回答缺失，如服务端中断）：返回 **409 `FAILED_PRECONDITION`**，message 提示上一次请求仍在处理或已中断；客户端应重新获取会话详情确认实际状态，该响应不能证明原请求仍在运行。
- 并发重复提交：插入撞唯一索引后回落到上面的分支（有回答则重放，无回答则 409）。
- 未提供 `client_message_id`：行为与之前一致（每次都是新消息），不承诺幂等。
- 服务端不比较 content/context/provider_id 的 hash；相同 key 即使请求内容不同也返回首次结果。新的提问必须使用新 key，degraded/incomplete 也已落库的回答同样会重放。
- ~~后端没有会话级串行锁~~ **2026-12-04 起装配会话级串行锁**：PG `pg_try_advisory_lock(hashtext(session_id))`（连接级，进程崩溃/连接断开由数据库自动释放），幂等重放检查之后、用户消息落库之前非阻塞获取，覆盖落库到回答落库全程。锁被占用时：同 client_message_id 已落库仍返回 409 `FAILED_PRECONDITION`（语义不变）；不同 key 并发返回 409 `FAILED_PRECONDITION`（"session has another message being processed"），客户端应刷新会话确认状态后重试，不静默排队。未装配锁端口时退化为无串行保护（与历史行为一致）。`FindAssistantAnswer` 取该用户消息之后的第一条 assistant，不是独立外键关联。
- 边界：本能力只保证「同一会话内同一幂等键最多一条用户消息 + 至多返回一次相同结果」，不是端到端 exactly-once；流式模型调用在未产生任何增量前可内部退避重试（见 §10.17.7），已产生增量后不重试。

#### 10.6.6 Prompt 时间基准与可读引用

- user prompt 顶层固定带 `now`（服务端当前 Unix 秒，Agent Loop 每轮重新取值）与 `analysis_window`（`from/to/source/label/timezone/note`，统一分析窗口）；未显式传时间的工具默认使用 `analysis_window`，显式 `from/to` 以 `now` 为基准且优先于默认窗口；禁止从规则 ID、告警 ID 或其他标识符推断时间。最终回答与工具结果均须写明实际分析时段。
- 指标观测 `summary` / `data` 带 `metric_label`（常见 CES 指标中文名映射；未映射时为空，模型必须保留原始指标代码并注明“未映射”，禁止臆造含义）与 `point_count`（定稿前原始数据点数）。`point_count=0` 时 summary 明确写“无数据点”，模型应先调整时间窗口重查或说明该窗口无数据。`data.metrics` 携带该次查询定稿后的序列（`first`/`peak`/`peak_at`/`peak_at_local`/`last`/`breach_points`/`breach_episodes`/`breach_episode_windows`/`breach_duration_seconds`/`longest_breach_seconds`/`breach_by_hour`/`breach_top_hours`/`breach_days`/`breach_first_at`/`breach_first_at_local`/`points`）：先基于全量序列计算峰值时刻、破限片段统计与本地时段分布，再按每序列 ≤288 点做 `stride_first_last` 降采样并保留首末点，最后按快照字节上限裁剪；统计量按全量计算，降采样不丢失峰值时刻、越限时长、连续破限片段窗口或时段分布。`breach_by_hour` 是 24 个桶（index 0-23 对应本地 0-23 时）的越限点数，`breach_days` 是出现越限的本地自然日数，`timezone` 标明统计时区；各 `*_local` 字段为对应时区的可读时间文本。`retained_point_count` 是最终保留点数，`truncated` / `sampling` 标明裁剪口径。`data.evidence_id` / `schema_version` / `trace_id` / `collected_at` / `window_start` / `window_end` / `period` / `aggregator` / `timezone` 与 `dimensions` 标明证据身份和查询口径。该份序列与 `obs_evidence_ref.payload` 完全相同，禁止落库后再次独立降采样；快照写失败时观测降级为 `error`，不携带指标或支持性引用。模型应基于这些数值收敛作答，不得换参数重查同一窗口。
- 规则观测每条规则带 `metric_label`；回答引用规则时使用可读形式「规则名（指标中文名 操作符 阈值，采样窗口 Xs，级别）」，`rule_id` / `evidence_id` 只作为括号内的证据引用，不得把机器 ID 当作唯一指代。
- 推荐操作必须逐条结构化：目标规则（名称+ID）、调整字段、现值→建议值、理由与风险；涉及多条规则逐条列出，禁止只写“部分规则需调整”式笼统结论。诊断回答必须精炼：summary 不超过 120 字且最多 3 句，不复述整串指标数值；recommendations 最多 3 条，evidence/impact/uncertainties 各最多 3 条，详细数值保留在结构化观测和证据字段中。

#### 10.6.7 可选模型列表与切换

- Method: `GET`
- Path: `/api/ai/chat/models`
- 鉴权：是（`app:ai:chat`，普通用户可调）

响应 `data`：`[{ "provider_id": "...", "name": "...", "model": "...", "vision_enabled": false }]`，仅**运行时启用中的类型 b**，按 `provider_id` 升序；不含 `base_url` / `api_key` / `headers` / `timeout_ms` 等运维字段。数据库 enabled 但启动加载失败的 Provider 不会出现在该运行时目录中。

切换语义：

- 创建会话时 `context.provider_id` 可选，写入会话上下文；发送消息时顶层 `provider_id` 与 `context.provider_id` 均可选。
- 本轮优先级：顶层请求 `provider_id` > 会话 `context.provider_id` > 默认（provider_id 最小的启用类型 b）。
- 顶层 provider_id 只在会话尚未保存模型时写入上下文；已有模型后如需持久切换，自定义客户端必须同时更新 `context.provider_id`，否则只影响本次请求。当前前端同时发送两个字段，因此页面切换可以保存。
- 所选模型不存在/被禁用且存在默认模型时**不失败**：回退默认模型，`answer.uncertainties` 首条写入「所选模型 X 不可用，已回退 Y」；没有默认模型时返回 degraded/model_unavailable。
- 审计：`chat_message` 同时记录 `provider_id`（实际使用）、`requested_provider_id`（请求/会话选择）与 `provider_fallback`（是否回退）。
- 前端在会话中可切换模型，选择从下一条消息生效；当前 ChatPanel 没有把 sending 传给 ModelControl 的 disabled，**生成期间选择器实际未禁用**。后端按每次请求的 provider_id 选择本轮模型。
- 换模型不改变 RBAC、工具权限与审计口径；工具调用继续继承当前用户身份。

### 10.7 提交回答反馈

- Method: `POST`
- Path: `/api/ai/chat/sessions/:session_id/messages/:message_id/feedback`
- 鉴权: 是（`app:ai:chat:feedback`）

请求体：`{ "feedback": "valid" | "invalid" }`。仅支持 `assistant` 消息，重复提交覆盖为最后一次结果；审计 `action=chat_feedback`。

### 10.8 页面上下文

```json
{
  "page": "alerts",
  "page_title": "告警详情",
  "alert_id": "alt-1",
  "application_id": "app-1",
  "resource_id": "i-001",
  "resource_type": "ecs",
  "execution_id": "task-1",
  "time_range": "30m",
  "from": 1798236000,
  "to": 1798239600,
  "namespace": "SYS.RDS",
  "metric": "rds001_cpu_util",
  "provider_id": "ark-primary"
}
```

| 字段 | 长度上限 | 说明 |
| --- | --- | --- |
| `page` / `page_title` | 64 / 128 | 页面标识与标题，仅用于展示 |
| `alert_id` | 64 | 告警详情 / 告警来源的执行任务 |
| `application_id` | 64 | 应用上下文 |
| `resource_id` | 128 | 资源上下文（资产页选中资源、执行任务目标资源、观测查询维度中的实例 ID） |
| `resource_type` | 64 | 资源类型（如 `ecs` / `pod`），缺失时不传 |
| `execution_id` | 64 | 执行任务详情 |
| `time_range` | 32 | 时间范围标签（如 `30m` / `2h`），无 `from`/`to` 时作为时长换算成 `[now-duration, now]` |
| `from` / `to` | int64 Unix 秒 | 页面选择的分析时段；必须同时提供、`from < to` 且跨度 ≤ 30 天，非法范围返回 400 `INVALID_ARGUMENT`；优先于 `time_range` |
| `namespace` | 128 | 观测页选中的 CES 命名空间（仅业务字段，不存标签原文或曲线数据） |
| `metric` | 128 | 观测页选中的指标代码（仅业务字段） |
| `provider_id` | 64 | 当前选择的对话模型（§10.6.7）；会话中可切换，从下一条消息生效 |

- 字段均为可选业务标识；服务端只做长度裁剪与去空白，不信任前端做权限判断。
- **统一分析窗口（2026-12-26 步骤 7；同日修订）**：所有自动取证与工具默认时间都从 `resolveAnalysisWindow` 的同一结果派生，优先级为 `问题里写明的时间 > 页面选择 from/to > time_range 时长 > 告警时间 > 默认最近 1 小时`。规则按 `app.timezone` 换算：`今天/昨天/前天 + HH:MM–HH:MM`（也支持 `14点到16点`）按对应日期计算；`今天早上/上午`=当天 06:00–12:00；`昨天下午`=前一天 12:00–18:00；`昨晚`=前一天 18:00 到当天 06:00；`今早`=当天 06:00–12:00；`最近 N 分钟/小时/天/周`（支持 `半小时` 与中文数字，如`最近一小时`/`两天`/`一周`）=当前往前推；`M 月 D 日/号早上`、`M-D`、`M/D`（`12-24`/`12/24`）=该日 06:00–12:00 或整天（年份取最近的过去）；裸 `HH:MM–HH:MM` / `14点到16点`=当天该时段（还没到则前一天）；完整日期/时间段按字面解析（步骤 10 起支持跨天完整日期时段 `YYYY-MM-DD HH:MM–YYYY-MM-DD HH:MM`）；结束晚于现在时截到现在，超过 30 天按 30 天截断；规则认不出时用默认窗口并在回答中说明。解析结果以 `analysis_window`（`from/to/source/label/timezone/note`）进入 prompt，工具结果与最终回答都写明实际时段，例如「12-24 06:00–12:00（北京时间）」。
- **追问刷新与证据窗口一致（2026-12-26 修订）**：同一会话追问中出现新的时间表达（`parseQuestionAnalysisWindow` 命中）、资源候选词（`extractSubjectCandidateTerms` 命中）或切换资源意图（如`换成另一个实例`）时，意图路由强制 `refresh`，不得复用上一轮旧证据；复用旧证据（无新时间/资源）时，`analysis_window` 直接取自复用指标证据的 `window_start/window_end`（`source=reused_evidence`），避免新问题标签与旧证据窗口不一致。
- 指标粒度随窗口自动调整（未显式指定 `period` 时）：最多 1440 点；超过 7 天时 `period ≥ 3600`；窗口最长 30 天。变更类证据默认窗口起点比分析窗口开始早 24 小时，覆盖故障前可能引入问题的变更。
- 前端按页面写入资源级上下文，其余页面只写页面级上下文；发送消息时随请求携带，会话创建时也会保存一份。写入方：

| 页面 | 写入的上下文 |
| --- | --- |
| 告警中心（打开详情） | `alert_id` + `application_id` + `resource_id` + `resource_type` + `time_range=30m` |
| 资产管理（选中应用 / 高亮资源） | `application_id`；高亮资源时补 `resource_id` + `resource_type`（云资源优先 `cloud_resource_type`） |
| 执行中心（打开任务详情） | `execution_id`；来源为告警时补 `alert_id`，目标为资源时补 `resource_id` + `resource_type` |
| 观测查询（指标查询成功后） | `resource_id`（维度里的 `instance_id` / `cloud_resource_id` / `rds_cluster_id` 等）+ `resource_type`（按命名空间映射）+ `time_range`（按时间选择器换算）；点击“分析这段”时补写 `namespace` + `metric` + `from`/`to`（本次查询的实际时段），预填问题并打开 AI 助手，不自动发送 |
| 资源详情 → 指标（资源级 MetricsTab） | 点击某条指标的“分析这段”：写 `resource_id` + `resource_type`（`cloud_resource_type` 优先）+ `namespace` + `metric` + `from`/`to`（按 1h/6h/24h 档位换算）；预填问题并打开 AI 助手 |
| 应用详情 → 指标（应用级 AppMetricsTab） | 点击某个资源指标的“分析这段”：写该行 `resource_id` + `resource_type` + `namespace` + `metric` + `from`/`to`（按档位换算）；预填问题并打开 AI 助手 |
| 其它页面 / AI 助手独立页 | 仅 `page` + `page_title`（进入 AI 助手页时保留来源页面资源，便于连续追问） |

- 上下文只存业务 ID 与标题，禁止写入凭据、Token、告警正文、任务参数、标签明文或自由文本。**步骤 10 起，页面上下文允许写入 6 个指标趋势字段（`resource_id` / `resource_type` / `namespace` / `metric` / `from` / `to`）**：`namespace` 为 CES 命名空间、`metric` 为指标代码、`from`/`to` 为本次趋势查询的实际 Unix 秒窗口，只允许业务字段，不写入标签原文、曲线数据或凭据；点击“分析这段”预填的问题是浏览器草稿，需用户确认发送才进入会话与模型调用。切换页面或清空资源上下文时这些字段一并清空；后端收到 `metric` 时把它作为主指标（沿用 `namespace`）再补充 1 个同资源伴随指标，`from`/`to` 优先于 `time_range` 进入统一分析窗口。指标查询失败/无资源标识时“分析这段”按钮禁用并展示原因。
- **问题资源优先于页面资源（步骤 8）**：无告警上下文的自由提问若在问题中识别到唯一/多个资源，以问题中的资源为准；与页面上下文 `resource_id` 冲突时只加载问题资源并在回答中说明冲突，不自动回退页面资源。页面已选资源且问题未点名其他实例（如“这台 RDS 实例 CPU 为什么高”“最近 2 个小时有没有异常”）时直接使用页面资源、不反问；问题只命中模糊候选或未命中时保留已有页面上下文流程并附 `subject_resolution` 说明（有页面资源才继续自动取证）。`resource.analyze` 支持可选 `resource_id`，传参经 `AssetReader.GetForAnalysis` 校验数据范围后切换本轮分析资源；不传时沿用会话 `resource_id`。
- 退出详情或切换页面时清空资源级字段；`execution_id` 与 `resource_id` 一样被视为资源级上下文（有值时不会被路由切换覆盖）。
- 全局浮层与独立工作台共用同一前端控制器（`useChat`，BasicLayout 提供）：顶栏按钮或 `Alt + A` 为默认入口；告警详情「问 AI 助手」先写入告警上下文再以会话选择器打开浮层，新建会话携带 `alert_id` 等当前上下文。上下文随每条消息发送，排队条目按入队时刻快照冻结（§10.9）。

### 10.9 前端状态映射与当前差距

| UI 状态 | 当前判定与展示 |
| --- | --- |
| AI 思考中 / 查询工具中 / 生成回答中 | gathering/thinking 归入思考中，tool 事件切入查询工具，answering 显示生成中；thinking delta 展示过程文本，answer delta 只计数 |
| 用户主动停止 | AbortController 中断后回读会话，移除本地乐观消息；命中取消检查点时服务端保留 user、不写 assistant 并记 chat_canceled |
| 连接中断 | 流结束无 answer/error 时抛 ABORTED；当前工作台回读后仍可能把 UI 标为 failed，即使已经找到落库回答，不能与主动停止混为一谈 |
| AI 回答失败 | degraded 且 reason 为 model_unavailable/model_failed/model_output_invalid/provider_rate_limited，展示对应原因 |
| AI 未得出结论 | degraded 且 reason 为 agent_loop_exhausted/turn_budget_exceeded/prompt_budget_exceeded，按橙色 inconclusive 展示已获取证据 |
| AI 回答生成中断 | status=incomplete 或 answer.incomplete=true，按普通回答卡保留内容并展示 incomplete_reason |
| AI 无足够上下文 | status=insufficient_context 或 answer.insufficient_context=true |
| AI 建议需人工确认 / 不可执行 | 分别由 answer.require_confirm 和 execution.propose.allowed=false 驱动 |

重试 key 语义（2026-12-07 复核已实现）：**回答降级/失败时使用新 key 真正重新调用模型**（旧 key 命中服务端幂等只会原样重放失败记录，无意义）；仅当上一轮回答完整且非降级时复用旧 key（此时重试等价幂等回放，适用于流中断后取回已落库回答的场景）。中断场景经失败后回读服务端会话收敛：服务端已落库的回答会回到本地，未落库则服务端无可回放内容、换新键重发本就正确。验收时应区分“幂等重放”与“使用新 key 真正重新提问”，不能把按钮存在解释为已满足重新生成。

前端排队与浮层行为（纯前端，后端无队列/会话锁，同会话并发仍由幂等语义兜底）：

- 同一会话生成中继续发送会进入本地队列；条目的 content/images/context/provider_id/client_message_id 按入队时刻快照冻结，当前回答结束后自动逐条发送。生成中的「停止」会同时清空队列并中止当前流。
- 队列持久化（2026-12-07 起）：未发送的排队条目写 sessionStorage（标签页级、关闭即焚，不写跨会话 localStorage——对齐原"不落持久层"安全意图的折中），刷新页面后按会话分组恢复并自动续发；条目携带幂等键，命中服务端重放不重复落消息。恢复时若服务端仍在处理（SSE 取消未生效的罕见竞态），409 冲突把消息重新排回队首并停止级联，避免整队被逐条击穿。图片 base64 超配额时降级为去图持久化。
- 队列管理（置顶/删除/清空）只作用于当前激活会话；后台会话的队列需切回才能管理，会话列表以「生成中」标记后台在途会话。
- 不同会话并发生成互不影响；本地已加载/生成中/有队列的会话切回时直接接管本地状态，不回源覆盖乐观消息。
- 控制器在布局层创建：路由切换不丢状态（跨页不中断），但全部状态不写 localStorage，刷新页面即丢失排队条目与乐观消息；正在生成的回合由服务端按取消检查点或正常完成落库。
- 已归档会话的排队条目发送时被服务端 409 拒绝，队列逐条尝试、逐条失败，不整体终止。

### 10.10 存储与迁移

- 迁移 `0049_ai_session`：`ai_session`（`session_id` 业务唯一列、`user_id`、`title`、`context_json`、`status`）与 `ai_session_message`（`message_id` 业务唯一列、`session_id`、`role`、`content`、`tool_calls_json`、`references_json`、`feedback`）。
- 迁移 `0050_ai_session_message_idempotency`：`ai_session_message.client_message_id`（+ `(session_id, client_message_id)` 部分唯一索引），支撑 §10.6.5 消息幂等；幂等补齐，不改写已发布的 `0049`。
- 迁移 `0053_ai_session_share`：`ai_session_share`（`share_id` 业务唯一、`session_id`、`owner_user_id`、`token_hash` 唯一、`status`、`expires_at`），支撑 §10.18 会话只读分享；只存 token 哈希，无外键，时间戳由 Go 维护。
- 迁移 `0060_obs_evidence_snapshot`：扩展 Observability `obs_evidence_ref`，保存 CES 定稿 payload、SHA-256、查询参数、窗口、采集时间、状态与截断元数据；不在本切片新增证据详情 API 或前端证据抽屉。
- `assistant` 消息的 `content` 保存结构化回答 JSON；读取时由服务端解析为 `answer` 字段（含 degraded/degraded_reason/incomplete，保证重放状态一致）。会话详情单次只读最近 200 条（更早历史经 §10.25 向前翻页）。
- 每次 `AppendMessage` 把一条消息与会话 updated_at/标题/上下文更新放在同一事务；用户消息和助手消息是两个事务，后续失败不会自动删除已保存的用户消息。
- 会话归属用户：跨用户访问返回 403；不暴露自增 `id`。模型历史另只取最近 12 条，且与详情 200 条窗口不是同一口径。
- 归档只更新 status 与 updated_at（保留历史消息）；目标状态相同则不推进 updated_at，但仍写状态审计。删除在同一事务内先删消息再删会话，避免孤儿消息；审计在事务后 best-effort。归档/删除不新增迁移。

### 10.11 已知限制与 P1 待办

- **告警上下文数据范围过滤已完成**：`AlertReader.GetForAnalysis` 按 §10.6.4 校验对象数据范围，`POST /api/ai/analyze-alert` 与 AI 助手共用同一入口；拒绝时分析返回 403 并写 `result=denied` 审计，对话降级为 `reason=data_scope_denied` 观测。后续新增告警读取入口必须复用该入口，不要绕过。
- **会话归档/删除已完成**：见 §10.13，前端入口在会话列表（归档 / 恢复 / 删除，均二次确认）。
- **消息幂等已完成**：见 §10.6.5（`client_message_id` + 部分唯一索引），前端每次提问生成幂等键、重试复用同一值。
- **资源级上下文已完成**：告警、资产、执行、观测四类页面按 §10.8 写入资源级字段；`execution_id` 为 `0050` 之后新增的上下文维度（仅上下文 JSON，无表结构变更）。
- **相似案例记忆（阶段 1）已完成**：见 §10.14（migration `0051_ai_memory_case`）。
- **知识沉淀（阶段 2）已完成**：见 §10.15（migration `0052_ai_knowledge_item`，人工录入 + 反馈聚合生成 draft + 审核激活 + scope 注入 + 低效自动停用），管理页签在「系统设置 → AI 配置 → 知识沉淀」。
- **受限 Agent Loop（阶段 3）已完成**：见 §10.16（≤4 轮工具循环、80000 token 预算、每轮 RBAC 复核、`loop_rounds` 审计）；批次 L5h 起循环除只读取数外仅开放独立提议工具 `execution.tasks.propose`（§10.12.3），其它执行类工具不可达。
- **流式与取消检查点已落地**：见 §10.17（SSE 事件级推送、取消检查点不写 assistant 并写 `chat_canceled`）；assistant 落库后的最终 answer 推送失败不回滚，不能概括为所有断流都不落回答。同步接口 §10.6 保留不变。
- **会话分享已完成**：见 §10.18（对内只读链接 + 1–720 小时有效期 + owner 撤销；不提供匿名/对外访问）。
- **记忆手动管理已完成**：见 §10.19（migration `0054`，管理员检索与手动停用/启用，写 `memory_review` 审计）；回答注入范围不因管理接口扩大。
- **工具范围扩展已落地**：当前对话只读工具为 `alarm.analyze` / `metrics.query` / `postgres.activity.query` / `alert.rules.list` / `alert.rules.health` / `rds.backup.query` / `accounts.list` / `resource.analyze` / `resources.list` / `runbooks.list`（§10.12.1、§10.21、§10.12.3）加 P1-5 定点补查六工具（`postgres.session.lifecycle` / `postgres.db_log.query` / `workload.resolve` / `trace.query` / `logs.query` / `changes.query`，§10.28）与 P1-6 两工具（`app.metrics.query` / `rds.parameters.query`，§10.29）与批次 J5 泛化观测工具 `assets.get` / `changes.list` / `logs.search` / `traces.search` / `topology.get` / `cmdb.topology.get`（§10.12.1）与多告警聚合工具 `alert.cluster.analyze`（§9.5/§10.12.1）；`cloud.*` 规划命名已经泛化映射裁决关闭，不另起炉灶（§10.12.2）。
- **当前前端差距**：~~重试复用旧 key 会重放旧回答~~（2026-12-07 复核：已实现降级换键重生成/中断复键回放的分流语义，见 §10 前端段）；~~多轮工具目录不是完整时间线~~（2026-12-07 复核：服务端 data.ToolCalls 跨轮累积有序落库，AnswerCard 以 tool_code+下标作 key 完整渲染；轮次分组元数据已于 2026-12-07 补齐：round 字段贯穿，按轮分隔渲染，见 §10.13）。~~详情无通用手动刷新入口~~ 已于 2026-12-04 修复：输入区工具栏提供手动刷新按钮（`refreshActiveSession` → `GET /chat/sessions/{id}` 回读），生成中禁用（服务端 assistant 未定稿，回读会覆盖本地流式增量）。~~归档提示前会清空输入、生成中模型选择未禁用~~ 已于 2026-12-03 修复：归档会话发送在清空输入框前拦截且发送按钮禁用，已输入内容保留；生成中模型切换禁用。
- **同步客户端预算语义**：`web/src/api/ai.ts` 的同步 sendChatMessage 超时为 660 秒（常量 `CHAT_SYNC_TIMEOUT_MS`），与超时预算链对齐（2026-12-04 由 90 秒上调）：后端默认回合预算 `ai.turn_budget_s=600` + 60 秒余量，同 `server.write_timeout_s=660`、`deployments/nginx/web.conf` `proxy_read_timeout 660s` 一致，长回合同步调用一次等到结果。若超时仍发生（网络/代理中断），以同一 `client_message_id` 重试的真实语义为：回答已落库则幂等重放首次结果；仍在处理（或已中断未落库）则返回 409 `FAILED_PRECONDITION`，调用方应刷新会话详情等待收口，不存在"重试续等落库"行为。独立工作台使用 SSE 不受该预算约束。
- **验证边界**：E2E 均为 API/curl + mock/fake，不是浏览器 UI 或真实模型验收；部分脚本保留业务数据，Agent Loop 无 active 告警会 SKIP 后 exit 0，必须看实际输出。
- **诊断链路已知偏差（2026-12 复核，按源码核对；处理方案见《诊断引擎 v2》架构决策（`docs/adr-ai-diagnosis-engine-v2.md`，提议中），未修复前以本条为准；质量度量与降级排障见 `docs/ai-quality-evaluation.md`）**：
  - ~~每条诊断/追问消息都会重新执行 §10.6.3 的完整预取~~ **已于 2026-12 批次 W10d 修复**：生产链路在预取前完成 casual/reuse/refresh 路由；追问默认复用会话内已落库证据，首轮或诊断对象变化才重新全量预取，模型可经 native 工具循环增量补采。剩余边界：`recent_changes` 按 W10a 设计不是快照证据，reuse 轮次不会自动重查；resource-only 会话的细粒度资源上下文不能从历史证据完整重建，模型需要新口径时应显式调用只读工具。
  - ~~降级回答进入模型历史~~ **已于 2026-12-03 修复（ADR 决策 6）**：degraded/incomplete 的 assistant 消息保留在会话界面与审计，但不再进入后续轮次的模型输入；连续重复的相同用户问题折叠为一条；拉取窗口扩大为 24 条过滤后取最近 12 条，避免有效历史被挤占。
  - PostgreSQL 长事务场景下，v4 自由文本回答不携带 `recommendations`；首轮诊断（非 followup）与降级回答会被服务端用平台模板补齐（`recommendation_items.source_type=platform_rule`），追问不补齐。前端因此在首轮与降级回答上仍渲染“推荐操作”分节，与本节“无推荐操作分节标题”的 v4 描述不一致；~~模板文案把 `application_name` 自报值直接表述为“应用”~~ **已于 2026-12-03 修复（决策 6）**：事实、明细与建议模板统一改为“application_name 自报为 xxx”/“…的连接方”措辞，不再把自报身份写成已验证应用。
  - ~~Agent Loop 的工具申请通过解析模型文本中的 `{"tool_requests":...}` 实现，未使用 provider 原生 function calling；输出形态偏离时进入 `model_output_invalid`~~ **已于 2026-12 批次 4.2 落地为原生工具调用并在本轮完成协议一致性收尾**：system/user prompt 中残留的 `tool_requests`/`answer JSON` 旧措辞已清除（含闲聊 `{"text":...}` 信封与追问 JSON 契约死代码），模型要么发起 native `tool_calls` 要么输出自由文本；引擎补齐 §10.16.2 轮内去重与单轮 ≤4 个不同 `tool_code+params` 硬顶（未受理调用经 tool 消息如实反馈原因，审计记 `tool_calls_deduped`/`tool_calls_capped`）。
  - ~~场景逻辑耦合：长事务诊断……尚无场景注册机制~~ **引擎 v2 场景包注册机制已落地（2026-12）**：`internal/ai/engine/scenario.go` 提供显式注册表（装配层注册、无 init 隐式注册），根因分类/证据覆盖/建议模板/派生事实归属 `internal/ai/scenario/pglongtx`、`hostsat`、`rdsconn`、`elb`、`evs`、`dms`、`dcs`、`generic` 场景包。剩余耦合收窄为编排层 DTO 映射：Chat 应用层仍按场景签名分支补齐兜底整形状态与应答 DTO（`chat_engine_facts.go` 等），属编排关注点而非诊断逻辑。

### 10.12 演进方向与推迟项（2026-11 决策，规则体检与上下文发现已落地）

2026-11 的「规则体检」场景先落地了 `alert.rules.list` 与自由参数 `metrics.query`；「上下文不足」场景随后补齐 `accounts.list` / `resource.analyze` / `resources.list`（migration `0056`）；批量规则体检 `alert.rules.health` 与规则单位/资源范围透传随后落地（migration `0062`）。日志/变更类泛化工具与 `cloud.*` 系列已关闭（批次 J5，§10.12.1/§10.12.2）；`execution.tasks.propose` 工具化已于批次 L5h 按用户决策开放（§10.12.3）。工具清单、参数 schema、权限、降级语义与审计口径见 §10.12.1。

#### 10.12.1 规则体检与上下文发现只读工具

- **已落地**：`alarm.analyze`、自由参数 `metrics.query`、`postgres.activity.query`、`alert.rules.list`、`alert.rules.health`、`rds.backup.query`、上下文发现三件套 `accounts.list` / `resource.analyze` / `resources.list`、P1-5 定点补查六工具与 P1-6 `app.metrics.query` / `rds.parameters.query`。除 §10.12.3 的独立提议工具 `execution.tasks.propose` 外，执行类工具仍不可达。
- **上下文发现解决的问题**：无告警上下文时模型拿不到 `account_id/region/namespace/instance_id`；`accounts.list` 提供账号清单，`resource.analyze` 从资产页/观测页带入资源上下文，`resources.list` 让模型在纯对话场景发现实例。
- **推迟清单已清空**：`assets.get` / `changes.list` / `logs.search` / `traces.search` / `topology.get` 已分别于批次 J5a-d 落地（均见下方参数节）；cloud.* 系列的关闭裁决见 §10.12.2；变更类对象的数据范围口径已于 J5b 定义为与变更管理 UI 同口径（对象无范围元数据，如实登记）。
- **为什么先做规则体检**：告警规则查询 Port 已存在（`AlertRuleQueryPort`），指标查询已有成熟证据链与数据范围校验；用 namespace 过滤即可覆盖数据库类规则的 MVP 场景。

**工具与权限**

| tool_code | 模式 | 权限 | 说明 |
| --- | --- | --- | --- |
| `alert.rules.list` | read_only | AI 工具权限 `alert.rules.list`（migration `0055`，仅 admin） | 按 namespace 查询告警规则及阈值字段 |
| `alert.rules.health` | read_only | AI 工具权限 `alert.rules.health`（migration `0062`，仅 admin） | 按规则批量取历史曲线并统计峰值/破限比例 |
| `rds.backup.query` | read_only | AI 工具权限 `rds.backup.query`（migration `0063`，仅 admin） | 查询 RDS 自动备份策略与最近备份记录，账号范围与 metrics.query 同口径 |
| `app.metrics.query` | read_only | AI 工具权限 `app.metrics.query`（migration `0102`，仅 admin） | 按 workload_resolution 溯源的工作负载查询连接池/JVM 线程等应用指标白名单（§10.29） |
| `rds.parameters.query` | read_only | AI 工具权限 `rds.parameters.query`（migration `0102`，仅 admin） | 查询 RDS 实例参数真实值（log_disconnections/超时参数等白名单，§10.29） |
| `metrics.query` | read_only | AI 工具权限 `metrics.query`（既有种子） | 自由参数，服务端校验后取指标证据 |
| `postgres.activity.query` | read_only | AI 工具权限 `postgres.activity.query`（migration `0061`，仅 admin） | 查询 RDS for PostgreSQL 历史会话证据，详见 §10.21 |
| `alarm.analyze` | read_only | AI 工具权限 `alarm.analyze`（既有种子） | 重新读取当前告警快照，无参数 |
| `accounts.list` | read_only | AI 工具权限 `accounts.list`（migration `0056`，仅 admin） | 列出当前用户可见的启用账号（脱敏摘要，上限 10 条） |
| `resource.analyze` | read_only | AI 工具权限 `resource.analyze`（migration `0056`，仅 admin） | 读取会话选中的资源（业务 ID 或 cloud_resource_id），推导账号/区域/namespace/主维度 |
| `resources.list` | read_only | AI 工具权限 `resources.list`（migration `0056`，仅 admin） | 按账号查询本地云同步资源（source=cloud_sync） |
| `assets.get` | read_only | AI 工具权限 `assets.get`（migration `0108`，仅 admin） | 按业务 ID 或关键词读取 CMDB 应用/资源详情（含非云资源），见下方参数节 |
| `changes.list` | read_only | AI 工具权限 `changes.list`（migration `0109`，仅 admin） | 自由浏览变更单（应用/关键词/状态/风险/时间窗过滤），区别于 changes.query 的证据锚点补查，见下方参数节 |
| `logs.search` | read_only | AI 工具权限 `logs.search`（migration `0002` 既有种子，仅 admin；本批次补齐本地实现） | 自由日志检索（服务/关键词/级别/时间窗），区别于 logs.query 的锚点补查，见下方参数节 |
| `traces.search` | read_only | AI 工具权限 `traces.search`（migration `0110`，仅 admin） | 自由链路检索（服务/操作/trace_id/时延/时间窗），区别于 trace.query 的锚点补查，见下方参数节 |
| `topology.get` | read_only | AI 工具权限 `topology.get`（migration `0110`，仅 admin） | 服务依赖拓扑快照（节点/边白名单，体积硬顶截断），见下方参数节 |
| `cmdb.topology.get` | read_only | AI 工具权限 `cmdb.topology.get`（migration `0128`，仅 admin） | CMDB 资源关系拓扑（T1+ 一跳依赖，按资源/应用锚点；数据范围由 asset 用例层对象级校验），见下方参数节 |
| `alert.cluster.analyze` | read_only | AI 工具权限 `alert.cluster.analyze`（migration `0130`，仅 admin） | 按锚定告警聚合窗口内相关告警并计算 CMDB T1+ 拓扑爆炸半径（确定性只读，不调用模型；告警数据范围由 AlertReader 校验），见下方参数节 |

执行路径：在**对话/Agent Loop**中，`alarm.analyze` 由 AI application 经 AlertReader 本地读取；`metrics.query` / `alert.rules.list` 经 `MetricEvidencePort` / `AlertRuleListPort`，`postgres.activity.query` 经 `PostgresEvidencePort`，`alert.rules.health` 经 `RuleHealthPort` 组合规则与指标查询，`rds.backup.query` 经 `RDSBackupPort` 组合 RDS `ShowBackupPolicy` / `ListBackups`，`accounts.list` 经 `AccountListPort`，`resource.analyze` / `resources.list` 经 `AssetReader` / `ResourceDiscoveryPort`。这些内置工具均不经 `ProviderRegistry` 转发。只有在 `POST /api/ai/analyze-alert` 或直接 `/tools/invoke` 链中，`alarm.analyze` 才会继续交给 AI Provider 执行。`toolgateway` 负责工具权限校验与内置工具清单登记（`internal/ai/toolgateway/builtin.go`），工具权限均落在 `iam_ai_tool_permission` + `iam_role_ai_tool_permission`。

**`metrics.query` 参数 schema（native `tool_calls` function arguments）**

| 字段 | 类型 | 必填 | 约束 |
| --- | --- | --- | --- |
| `account_id` | string | 否 | 缺省依次回退告警标签 `account_id` 与资源上下文；最终仍缺失则 `status=skipped`、`reason=no_account` |
| `region` | string | 否 | 缺省依次回退告警 `region` 与资源 `region`；≤128 字符 |
| `project_id` | string | 否 | 未传 `resource_id` 时缺省取告警 `project_id`；传 `resource_id` 时只取资源 `project_id` 标签或模型显式参数，不回退告警/页面资源；≤128 字符 |
| `namespace` | string | 否 | 未传 `resource_id` 时缺省依次回退告警 `ces_namespace`、资源 `labels.namespace` 与云类型映射；传 `resource_id` 时仅取该资源推导或模型显式参数；匹配 `^[A-Za-z0-9_.:-]{1,128}$` |
| `metric` | string | 否 | 缺省取告警 `metric_name`；资源上下文不推导指标名（模型必须指定）；≤128 字符 |
| `resource_id` | string | 否 | CMDB 资源业务 ID；经 `AssetReader.GetForAnalysis` 读取并校验数据范围后推导账号、区域、项目、命名空间与主维度；与 `dimensions` 指向不同对象时返回 `status=invalid_argument` |
| `dimensions` | object<string,string> | 否 | 提供时**替换**推导维度；未传 `resource_id` 时缺省先取告警标签维度，再取资源主维度（如 `rds_cluster_id`）；传 `resource_id` 时缺省取该资源主维度、不回退告警标签；≤20 对，key≤64、value≤128；最终不能为空 |
| `from` / `to` | int64 Unix 秒 | 否 | 必须同时提供或同时省略；未显式提供时统一使用会话 `analysis_window`（问题时间 > 页面 from/to > time_range > 告警时段 > 默认最近 1 小时）；显式提供时优先且必须 `from < to`、跨度 ≤ 30 天 |
| `period` | int 秒 | 否 | 默认 300，最小 10 |
| `aggregator` | string | 否 | 缺省沿用告警注解 `ces_filter` |

- 参数优先级：未传 `resource_id` 时为模型显式参数 > 告警推导 > 当前页面资源上下文；传了 `resource_id` 时，`account_id` / `region` / `project_id` / `namespace` / `dimensions` 只能来自该资源或模型显式参数，不得用告警标签或当前页面资源补齐，缺失返回 `status=skipped` 与具体原因（`no_account` / `no_region` / `no_namespace` / `no_metric` / `no_dimensions`）。`resource_id` 经 `AssetReader.GetForAnalysis` 读取并做对象级数据范围校验（拒绝时 `status=denied`、`reason=data_scope_denied`，不返回资源信息）；与 `dimensions` 同时提供且指向不同对象时返回 `status=invalid_argument`；`project_id` 只取资源 `project_id` 标签或模型显式参数，不回退告警/页面资源。
- 窗口：普通查询最大 **7 天**；超过 7 天最长 **30 天**，且 `period` 不得小于 **3600**（小时级）；任何情况下点数（`window/period + 1`）不得超过 **1440**。服务端在 AI 层先校验，观测 QueryService 再校验一次（纵深防御）。
- 阈值语义：`threshold` / `operator` 只从告警结构化条件继承；当模型覆盖 `metric` 且与告警 `metric_name` 不同时，证据不再携带告警阈值，避免破限点误判。
- 指标别名归一化：`namespace=SYS.RDS` 时常见通用名（`cpu_util`/`mem_util`/`disk_util`/`conn_usage`/`connections`/`replication_lag` 等）服务端归一化为 CES 真实代码（`rds001_cpu_util`/`rds002_mem_util`/`rds039_disk_util`/`rds083_conn_usage`/`rds046_replication_lag`），避免错误指标名取回空序列被误判上下文不足。ECS 另有保守身份修正：`mem_usedPercent`/`disk_usedPercent` 统一为 CES 官方混合大小写；`AGT.ECS` 下 `cpu_util`/`mem_util`/`disk_util`/`disk_util_inband` 视作 SYS 风格别名并分别映射到 `cpu_usage`/`mem_usedPercent`/`disk_usedPercent`；`SYS.ECS` 下出现 `mem_usedPercent`/`disk_usedPercent`/`cpu_usage`/`cpu_usage_iowait` 等 agent 专属指标时改用 `AGT.ECS` 查询。`SYS.ECS` 原生 `cpu_util`/`mem_util`/`disk_util` 不改写，保留 Xen 带外口径；其他命名空间不归一化。
- 数据范围：取数前按 `account_id` 解析账号并过 `AccountAccessAuthorizer`；拒绝时工具权限本身已通过，观测记为 `allowed=true`、`status=permission_denied`、`reason=no access to integration account for evidence`，审计 `result=partial`。
- 证据：观测 `summary` 含指标中文名与原始数据点数（`无数据点` / `N 点`）；`data` 含 `metric`、`metric_label`、`metric_count`、`point_count`、`retained_point_count`、`evidence_ids`、`evidence_id`、`schema_version`、`from`/`to`/`period`、`window_start`/`window_end`、`collected_at`、`aggregator`、`dimensions`、`timezone`、`truncated`/`sampling` 与 `metrics`（定稿序列，≤288 点/序列含首末，统计量按全量计算，含 `peak_at`/`peak_at_local`、破限片段/时长、`breach_episode_windows`（全量点推导的连续破限起止点）、`breach_by_hour`/`breach_top_hours`/`breach_days`/`breach_first_at_local` 时段画像）。序列先定稿并写入 migration `0060` 的 `obs_evidence_ref.payload`（含 SHA-256 `payload_hash`），再进入 Prompt；写失败返回 `error`，不生成支持性引用。最终回答 `references` 仅对 `status=ok` 的快照包含 `observability_evidence`。

**`alert.rules.list` 参数 schema（native `tool_calls` function arguments）**

| 字段 | 类型 | 必填 | 约束 |
| --- | --- | --- | --- |
| `account_id` | string | 否 | 缺省依次回退告警标签与资源上下文；最终缺失则 `status=skipped`、`reason=no_account` |
| `region` | string | 否 | 缺省依次回退告警 `region` 与资源 `region`；≤128 字符 |
| `namespace` | string | **是**（可回退告警 `ces_namespace` 或资源 namespace） | 匹配 `^[A-Za-z0-9_.:-]{1,128}$`；数据库类规则示例 `SYS.RDS` |
| `keyword` | string | 否 | ≤100 字符，按规则名/描述过滤（provider 支持时） |
| `limit` | int | 否 | 默认 **50**，最大 **50**；超过上限返回 `status=invalid_argument` |

- 返回规则字段：`rule_id`、`name`、`namespace`、`severity`、`enabled`、`description`（≤300 runes）、`metric`、`metric_label`（常见 CES 指标中文名，未映射为空）、`operator`、`threshold`、`unit`（provider 规则策略量纲，如 `%` / `ms` / `MiB`，未提供时省略）、`window_seconds`、`labels`（≤20 对）、`resource_count`（关联资源/资源分组总数）、`resources`（前 3 个关联资源的维度样本，用于按规则范围取数）。
- provider 支持矩阵（2026-11）：
  - huawei `ak_sk`：✅ 真实 CES V2 `ListAlarmRules`（单页 100、最多 10 页）；`region` 缺省取账号第一个区域，`project_id` 按 `extra_config.region_projects` / 账号配置解析；`keyword` 由服务端本地过滤（先取上限 500 条再截断到 `limit`）。
  - huawei `auth_type=none`：✅ fake provider（联调/CI）。
  - huawei `agency`：❌ 返回 `status=unsupported` 与稳定 reason，不视为内部错误。
- 数据范围：`region` 不在账号区域列表中返回 `status=error`（invalid_argument），由 AI 层映射为 `status=error` 而非 unsupported。
- 证据：观测 `data` 含 `namespace`、`rule_count`、`scope_note`、`evidence_id`，每条规则含 `metric_label`；最终回答 `references` 含 `observability_evidence`。`rule_count=0` 时 summary 为“未查到告警规则（<namespace>，按当前查询条件）”，`scope_note` 明确仅代表本次查询条件范围、不得推断未被规则覆盖；`skipped/unsupported/error` 只表述为“未查到告警规则”。

**`alert.rules.health` 参数 schema（native `tool_calls` function arguments）**

| 字段 | 类型 | 必填 | 约束 |
| --- | --- | --- | --- |
| `account_id` / `region` / `namespace` | string | 否 | 与 `alert.rules.list` 相同的告警/资源上下文回退；`namespace` 最终必须可确定 |
| `keyword` | string | 否 | ≤100 字符，按规则名/描述过滤 |
| `limit` | int | 否 | 默认 **10**，最大 **20**；超过返回 `status=invalid_argument` |
| `from` / `to` | int64 Unix 秒 | 否 | 必须同时提供或同时省略；缺省最近 **30 天**（`now-2592000 .. now`） |
| `period` | int 秒 | 否 | 默认 **3600**；超过 7 天窗口不得小于 3600；点数（`window/period+1`）≤1440 |
| `aggregator` | string | 否 | 默认 **max**；支持 `avg/average/max/min/sum/variance` |

- 执行口径：按 `namespace/keyword/limit` 拉取规则；`ListAlarmRules` 本身不携带完整资源明细，规则资源优先通过 CES `ListAlarmRuleResources` 补全（单次列表最多补全 10 条规则、每条最多 200 个实例），并用其返回的 `count` 校正 `resource_count`；规则返回的 `resource_level` / `product_name`（如 `SYS.RDS,rds_instance_id`）会透传为 `resource_level` / `dimension_name`。资源分组型规则再经 `ListResourceGroupsServicesResources` 展开；仍无资源维度时（云产品级/展开失败），按 `namespace` + 规则维度名从本地云同步资源发现实例兜底（`scope_source=resource_discovery`，此时 `resource_count` 置空表示总数未知，`scope_note` 给出未匹配原因），并按规则名/描述中的引擎线索（postgresql/mysql/sqlserver）优先匹配同引擎实例。每条规则在预算内**尽量覆盖全部关联实例**（先每条 1 个，再轮转补全，单规则上限 200，最多 6 并发）；统计取越限最严重（breach_ratio > breach_points > peak）的样本；`sampled=true` 表示只覆盖部分实例，`checked_resources` 为实际实例数，`scope_source` 标明来源（rule / resource_group / resource_discovery），`resource_group_count>0` 表示规则按资源分组关联。
- **资源分组展开**：CES 资源分组/云产品级规则只有 resource_group_id、没有 dimensions 时，provider 会在 `alert.rules.list` 阶段按分组展开实例维度并回填 `resources`；展开失败只降级该规则（Warn 日志），仍为空时按 `no_resource_scope` 呈现。不能把 `no_resource_scope` 简化为“云端没有数据”。
- 逐规则状态：无指标名（事件规则）→ `skipped/no_metric`；规则无资源维度且实例发现兜底也未取到样本 → `skipped/no_resource_scope`（附 `scope_note`）；单条取数失败 → `error` + 稳定 reason；总预算（默认 180s）耗尽 → 剩余规则 `skipped/rule health query timeout`；单次体检主指标查询总数超过 400 时，剩余样本 → `skipped/rule health query budget exhausted`。预算按**广度优先**分配：先保证每条规则至少 1 个实例曲线，剩余预算再轮转补全全部实例；近端复核（每条规则最多 1 次）与零数据探针（最多 6 条）不占用主查询预算；单条失败不阻断其它规则。
- 统计字段：`point_count`、`first`、`min`、`avg`、`p95`、`peak`、`peak_at`、`peak_at_local`、`last`、`breach_points`、`breach_ratio`、`breach_episodes`、`breach_duration_seconds`、`longest_breach_seconds`（后三项按规则 `operator/threshold` 与请求 `period` 推算）、`breach_by_hour`（24 桶本地小时分布）、`breach_top_hours`（越限最多的小时摘要，最多 3 个）、`breach_days`（越限本地自然日数）、`breach_first_at` / `breach_first_at_local`（首个越限时刻）。时段画像基于全量序列在降采样前计算，`timezone` 为观测级统计时区（来自 `app.timezone`，非法/空值回退 UTC）。`unit` 优先取 CES 数据点单位，缺失时回退规则策略单位。
- 近端分钟级复核：对每条有数据的规则，在最差实例上追加一次近 24 小时、`period=60` 的查询，返回 `recent_window_seconds` / `recent_period` / `recent_point_count` / `recent_breach_points` / `recent_breach_ratio` / `recent_breach_episodes` / `recent_breach_duration_seconds`（累计越限 = breach_points × 60s）/ `recent_longest_breach_seconds`（最长连续越限，不是累计），用于判断规则窗口较小时的触发频率。60s 是 CES 可用的最细历史粒度，1s/15s 精确频率不可还原；模型按 `recent_*` 给出近似结论并注明口径，不得把“无法还原 1s 频率”列为数据缺失而拒绝给结论，也不得把最长连续越限写成累计越限。
- 零数据探测：`point_count=0` 的规则会对该样本追加一次近 1 小时、`period=60` 的探测，返回 `probe_point_count` / `probe_period` / `probe_window_seconds`。`probe_point_count>0` 说明主窗口无点但近期有数据（保留期/窗口问题）；`=0` 说明近期也无数据（事件型指标无事件、指标未上报或维度不匹配）。单次体检最多探测 6 条规则。
- **曲线与预算**：长窗口 period 可能是小时级 max 聚合，不能还原规则原始秒级窗口；进入 Prompt 的每条曲线定稿为最多 **288 点**，峰值时刻（`peak_at`/`peak_at_local`）、越限持续时长与 `breach_by_hour`/`breach_days` 时段画像均在降采样前基于全量序列计算，因此裁剪不会丢失时刻、持续性与周期性证据。跨轮重复申请不去重、会再次执行并消耗轮次（§10.16），模型不应依赖重复申请获得新证据。大规则集在总查询预算内可能只覆盖部分实例，不能仅凭页面有峰值就宣称证据充分；需要短窗口、指定实例复查时由模型继续申请。
- **根因证据口径**：系统提示词只保留安全边界、输出 schema、工具协议与“无证据不定根因”的通用约束，不固化具体领域成因或产品能力声明。规则体检返回 `breach_by_hour` / `breach_days` / `breach_top_hours` 等时段画像；模型可申请 `rds.backup.query` 获取备份策略与最近备份记录后自行对齐时段。未取得备份窗口等环境证据时必须在 uncertainties 中列出，不得假设备份窗口；阈值调整必须说明可能掩盖的真实故障。平台能力以实际工具/动作清单为准，不在提示词中硬编码。
- 证据：每条成功规则携带 `evidence_id`（对应一次 `metrics` 证据快照）；最终回答 `references` 最多追加 10 条规则体检证据；`tool_invoke` 审计的 `evidence_id` 取首条成功规则证据。观测 `data` 另含 `timezone`、`checked_resource_count` 与 `granularity_note`：破限比例/越限时长是聚合口径，不能直接推断原始采样窗口（如 1s 规则）的误报频率；`breach_by_hour` / `breach_days` 用于周期性判断，但仍受 period 聚合粒度限制，需要分钟级复核时以 `recent_*` 为准并注明口径。
- provider 支持矩阵与 `alert.rules.list` 一致（huawei `ak_sk` ✅、`none` ✅、`agency` ❌）；数据范围拒绝返回 `status=permission_denied`。

**`rds.backup.query` 参数 schema（native `tool_calls` function arguments）**

| 字段 | 类型 | 必填 | 约束 |
| --- | --- | --- | --- |
| `account_id` / `region` | string | 否 | 缺省依次回退告警标签与资源上下文；最终缺失返回 `status=skipped`、`reason=no_account` / `no_region` |
| `project_id` | string | 否 | 缺省由账号 `extra_config` + region 解析；仍缺失返回 `status=error`、`reason=project_id is required` |
| `instance_id` | string | 否 | ≤128 字符，匹配 `^[A-Za-z0-9-]{1,128}$`；缺省优先取告警/资源标签 `rds_instance_id`，其次 `rds_cluster_id`，再其次 `cloud_resource_id`；仍缺失返回 `status=skipped`、`reason=no_instance_id` |
| `days` | int | 否 | 最近备份记录查询窗口，默认 **7**，最大 **30** |
| `limit` | int | 否 | 最近备份记录条数，默认 **10**，最大 **20** |

- 执行口径：账号解析 + `AccountAccessAuthorizer` 与 `metrics.query` 同口径；仅支持 `ak_sk`，`agency` 返回 `status=unsupported`；调用华为云 RDS `ShowBackupPolicy` 与 `ListBackups`（只读，不修改策略）。
- 观测 `data`：`status` / `reason` / `instance_id` / `timezone` / `window_start` / `window_end` / `policy` / `backups` / `backup_total` / `collection_errors` / `time_note`。`policy` 含 `start_time_utc`（华为云 UTC 时间窗）、`window_local`（按 `timezone` 转换后的本地窗口，跨日追加“(次日)”）、`period`、`keep_days`；`backups` 含 `backup_id` / `name` / `type` / `status` / `begin_time` / `end_time` / `size_kb`，时间均为本地时间文本。
- 部分失败：策略查询成功、备份列表失败时保留 `policy` 并在 `collection_errors` 记录 `backups:*`；两者都失败时 `status` 为 `error`/`permission_denied`。未返回 `policy` 时模型不得臆造备份窗口。
- provider 支持矩阵与 `metrics.query` 一致（huawei `ak_sk` ✅、`agency` ❌）。

**`accounts.list` 参数与观测**

- 无参数；gather 阶段每条消息自动执行一次，Agent Loop 也可再次申请（会话中途新增账号时刷新清单）。
- 只返回启用账号，且逐个过 `AccountAccessAuthorizer`（与 `metrics.query` 同口径）；不可见账号不返回。
- 观测 `data={accounts:[{account_id,name,provider,regions}],total}`；`total` 为真实账号数，`accounts` 最多 10 条。
- 脱敏边界：不返回 `auth_type`、`extra_config`、`project_id` 或任何凭据。

**`resource.analyze` 参数与观测**

- 参数（步骤 8 起可选）：
  | 字段 | 类型 | 必填 | 约束 |
  | --- | --- | --- | --- |
  | `resource_id` | string | 否 | CMDB 资源业务 ID 或云资源 ID（如观测页维度里的 `instance_id`/`cloud_resource_id`）；≤128 字符；缺省读取会话上下文 `resource_id`；服务端经 `AssetReader.GetForAnalysis` 校验对象级数据范围 |
- 读取顺序：显式 `resource_id` > 会话上下文 `resource_id`；资产业务 ID → 未命中再按 `cloud_resource_id` 查询云同步资源；命中多条时按数据范围取第一条（其余仅记 warn）。
- 观测 `data` 含 `resource_id` / `name` / `cloud_resource_type` / `cloud_resource_id` / `account_id` / `region` / `namespace` / `dimensions`。
- 数据范围由 Asset 应用层按账号 `owner_team` + region 校验；拒绝记 `status=denied`、`reason=data_scope_denied`；资源不存在记 `reason=resource_not_found`；手工资源无账号归属，无法参与云参数推导。
- 切换语义：传入 `resource_id` 成功后，本轮后续模型工具调用使用该资源作为当前资源上下文（`data.Resource`），但不覆盖会话持久化的页面上下文 `context_json`。

**`resources.list` 参数 schema（native `tool_calls` function arguments）**

| 字段 | 类型 | 必填 | 约束 |
| --- | --- | --- | --- |
| `account_id` | string | **是**（可回退资源上下文） | ≤128 字符；最终缺失则 `status=skipped`、`reason=no_account` |
| `resource_type` | string | 否 | 小写云类型（rds/ecs/dcs…），匹配 `^[a-z0-9_-]{1,64}$` |
| `region` | string | 否 | ≤128 字符 |
| `keyword` | string | 否 | ≤100 字符，按名称/cloud_resource_id/类型/区域过滤 |
| `limit` | int | 否 | 默认 20，最大 50；超过返回 `status=invalid_argument` |

- 数据源为本地 `asset_resource`（`source=cloud_sync`），不实时调用云 API；账号尚未同步时返回 `status=ok` 且列表为空。
- 观测 `data={account_id,resource_type,region,resource_count,resources:[...]}`；每条资源含 `resource_id` / `name` / `cloud_resource_type` / `cloud_resource_id` / `region` / `account_id` / `namespace` / `dimension_name` / `dimension_value`，不回传原始 labels。
- 数据范围：账号解析 + `AccountAccessAuthorizer` + Asset `owner_team` 过滤三重收口；拒绝时 `status=permission_denied`、`reason=no access to integration account for evidence`。

**`assets.get` 参数 schema（批次 J5a，native `tool_calls` function arguments）**

| 字段 | 类型 | 必填 | 约束 |
| --- | --- | --- | --- |
| `asset_id` | string | 二选一 | CMDB 应用或资源业务 ID；≤128 字符；与 `keyword` 恰好提供一个，否则 `status=invalid_argument` |
| `keyword` | string | 二选一 | 按名称模糊匹配应用与资源；≤100 字符 |
| `limit` | int | 否 | keyword 模式命中上限，默认 **5**，最大 **10**；超过返回 `status=invalid_argument` |

- **定位语义**：`asset_id` 精确读取单个对象（先资源后应用，业务 ID 全库唯一不会双命中）；`keyword` 模糊搜索应用+资源合并结果，应用排前（更粗粒度实体优先），按名称字典序确定性截断。
- **观测 `data`**：`assets` 数组，每项含 `asset_type`（application/resource）/ `asset_id` / `name` / `environment` / `namespace` / `description`（应用）或 `resource_type` / `application_id` / `application_name`（资源成员关系）；资源另含 `source` / `verified` / `verification_source` / `trust_level` / `cloud_resource_type` / `cloud_resource_id` / `region` / `integration_account_id` / `sync_status`。应用另含 `origin` / `observability_service_names`（已验证别名层，帮助模型对齐 service.name）与 `resource_count`。**不返回 labels 原文**（与 resource.analyze 同一脱敏边界）；未验证资源如实标注 `verified=false`，模型引用名称必须保留"自报未验证"口径。
- **数据范围**：与 `resource.analyze` 同一姿势——账号关联资源经集成账号 owner_team+region 对象级校验，拒绝时该对象从结果剔除（keyword 模式）或整体 `status=permission_denied`（asset_id 模式）；手工资源与应用无账号归属，全员可读（与资产管理 UI 口径一致，如实登记不夸大收口）。
- 上下文缺失：`asset_id` 未命中返回 `status=skipped`、`reason=asset_not_found`；keyword 无命中返回 `status=ok` 空数组。
- 审计：每次执行写 `tool_invoke`，payload 口径与既有只读工具一致；不携带证据快照（CMDB 读取非时序证据），`evidence_id` 缺省。

**`changes.list` 参数 schema（批次 J5b，native `tool_calls` function arguments）**

| 字段 | 类型 | 必填 | 约束 |
| --- | --- | --- | --- |
| `application_id` | string | 否 | 限定单个应用业务 ID；≤128 字符；缺省为全局浏览 |
| `keyword` | string | 否 | 标题/描述模糊匹配；≤100 字符 |
| `status` | string | 否 | 枚举过滤：`draft/pending_approval/approved/scheduled/releasing/verifying/done/rolled_back/cancelled`；非法值 `status=invalid_argument` |
| `risk_level` | string | 否 | 枚举过滤：`low/medium/high/critical`；非法值同上 |
| `change_type` | string | 否 | 枚举过滤：`normal/standard/emergency`；非法值同上 |
| `days` | int | 否 | 回看窗口天数，默认 **7**，最大 **30**；与 `from`/`to` 二选一；越界 `status=invalid_argument` |
| `from` / `to` | int64 Unix 秒 | 否 | 必须同时提供或同时省略；与 `days` 同时传返回 `status=invalid_argument`；不传时使用分析窗口且起点提前 24 小时；跨度 ≤ 30 天 |
| `limit` | int | 否 | 默认 **10**，最大 **20**；越界同上 |

- **定位语义**：自由浏览变更单（区别于 `changes.query` 的证据锚点定点补查——后者要求 `anchor_time+evidence_id` 溯源，本工具无溯源约束）。回答"最近/上周有什么变更""某应用的高风险变更"一类问题。发版/变更类问题中给出的应用名/ID 即使未登记在 CMDB（如 `app-e2e`），也不得仅凭资产未命中断言无发版记录：应用名/ID 可直接作为 `application_id` 调用本工具（必要时再试 `keyword`），`subject_resolution` 对这类未命中不注入 `not_found`。
- **窗口语义**：`days` 窗口按活动重叠判定——`created_at` / `scheduled_at` / `finished_at` 任一时间落入 `[now-days, now]` 即命中（创建较早但窗口内执行/完成的变更不会漏判）；不做状态剔除（draft/cancelled 可见，与变更管理 UI 清单口径一致，模型可用 `status` 过滤）。
- **观测 `data`**：`changes` 数组，每项含 `change_id` / `title` / `change_type` / `risk_level` / `status` / `application_id` / `application_name` / `version` / `owner_name` / `scheduled_at` / `scheduled_at_local` / `finished_at` / `finished_at_local` / `created_at` / `created_at_local`；`*_local` 为按 `app.timezone` 输出的可读时间（如 `2026-12-17 11:10:17`），模型不得自行换算 Unix 秒。**步骤 13 起** 另含 `release_events` 数组（`event_id` / `service_name` / `environment` / `cluster_id` / `namespace` / `workload_kind` / `workload_name` / `kind` / `status` / `images_before` / `images_after` / `operator_name` / `commit_id` / `change_id` / `origin` / `started_at` / `started_at_local` / `finished_at` / `finished_at_local`）与 `release_stale` / `release_last_success_at`（发版同步新鲜度；stale 时摘要提示“发版数据可能不完整”）。另含 `from`/`to`/`time_label`/`time_source`/`timezone`。**不返回** `description` / `release_plan` / `rollback_plan` / `verify_checklist` / `change_report` / `ai_risk_analysis` 自由文本（清单语义即摘要；大文本字段的 token 成本与敏感内容风险不成比例，明细深查留 UI / 未来详情工具）。排序 `id DESC`（创建倒序，确定性）。
- **数据范围口径（步骤 13 更新）**：静态 RBAC（工具权限）之外，**逐条按用户数据范围过滤**变更单与发版事件（对象属性取变更 owner_id/env/cluster/business_line 与发版 environment/namespace/cluster；identity 统一授权服务判定）；不可见条目静默过滤，不返回数量、不提示存在。未装配范围校验器时保持放行（仅限测试装配；生产装配 identity 授权服务）。
- 上下文缺失/无命中：`status=ok` 空数组（浏览语义，空结果是正常答案而非降级）。
- 审计：每次执行写 `tool_invoke`，payload 口径与既有只读工具一致；不携带证据快照（变更单读取非时序证据），`evidence_id` 缺省。

**`logs.search` 参数 schema（批次 J5c，native `tool_calls` function arguments）**

| 字段 | 类型 | 必填 | 约束 |
| --- | --- | --- | --- |
| `account_id` | string | 否 | 集成账号业务 ID；缺省回退资源上下文推导（与 `resources.list` 同一回退链）；最终缺失 `status=skipped`、`reason=no_account` |
| `service` | string | 否 | 日志服务/流名称过滤（provider 语义，华为云 LTS 为流所属服务名）；≤100 字符 |
| `keyword` | string | 否 | 日志内容模糊匹配；≤100 字符 |
| `trace_id` | string | 否 | 按链路 ID 检索关联日志；≤128 字符 |
| `min_severity` | string | 否 | 最低级别 `TRACE/DEBUG/INFO/WARN/ERROR/FATAL`（大小写不敏感）；非法值 `status=invalid_argument`；缺省不过滤 |
| `minutes` | int | 否 | 回看窗口分钟数，默认 **60**，最大 **1440**（24h）；与 `from`/`to` 二选一；越界 `status=invalid_argument` |
| `from` / `to` | int64 Unix 秒 | 否 | 必须同时提供或同时省略；与 `minutes` 同时传返回 `status=invalid_argument`；不传时使用会话分析窗口；跨度 ≤ 30 天 |
| `limit` | int | 否 | 返回条数上限，默认 **10**，最大 **20**；越界 `status=invalid_argument` |

- **定位语义**：自由日志检索（区别于 `logs.query` 的工作负载+证据锚点定点补查——后者要求 anchor/evidence 溯源且关键字限场景白名单，本工具无溯源约束）。回答"某服务最近有没有 ERROR 日志""这个 trace_id 的日志"一类问题。
- **执行路径**：经 Observability `QueryService.SearchLogs`（与日志搜索 UI 同一取数路径）——按账号 capability 路由到真实 provider（华为云 LTS / signoz）；provider 无日志能力返回 `status=unsupported`；agency 委托认证不支持日志检索（与 metrics.query 同一口径）。
- **数据范围**：与 `metrics.query` 同一姿势——账号解析 + owner_team/region 对象级授权（`AccountAccessAuthorizer`），拒绝返回 `status=permission_denied`；账号解析/授权链路未配置时 fail-closed。
- **观测 `data`**：`entries` 数组，每项含 `timestamp` / `level` / `service` / `message` / `trace_id`（如有）；另含实际查询时段 `from`/`to`/`time_label`/`time_source`/`timezone`（传 `minutes` 时保留 `minutes`）。**脱敏与体积边界**：`message` 单条截断至 200 字符（超出以 `…` 结尾），**不返回 labels/labels 原文**（基础设施细节与 token 成本）；limit 上限 20 即体积硬顶。日志内容本身是用户数据——模型引用时必须保持原文口径，不得臆造未出现的错误信息。
- 上下文缺失/无命中：`status=ok` 空数组（检索语义，空结果是正常答案）。
- 审计：每次执行写 `tool_invoke`；观测取数经 QueryService 落证据快照（与日志 UI 同一证据链），`evidence_id` 随观测返回。

**`traces.search` 参数 schema（批次 J5d，native `tool_calls` function arguments）**

| 字段 | 类型 | 必填 | 约束 |
| --- | --- | --- | --- |
| `account_id` | string | 否 | 集成账号业务 ID；缺省回退资源上下文；最终缺失 `status=skipped`、`reason=no_account` |
| `service` | string | 否 | 服务名过滤；≤100 字符 |
| `operation` | string | 否 | 操作/接口名过滤；≤100 字符 |
| `trace_id` | string | 否 | 按链路 ID 精确检索；≤128 字符 |
| `error_only` | bool | 否 | 仅错误链路；缺省 false |
| `min_latency_ms` | int | 否 | 最低时延毫秒过滤；<0 `status=invalid_argument` |
| `minutes` | int | 否 | 回看窗口分钟数，默认 **60**，最大 **1440**；与 `from`/`to` 二选一；越界 `status=invalid_argument` |
| `from` / `to` | int64 Unix 秒 | 否 | 必须同时提供或同时省略；与 `minutes` 同时传返回 `status=invalid_argument`；不传时使用会话分析窗口；跨度 ≤ 30 天 |
| `limit` | int | 否 | 默认 **10**，最大 **20**；越界同上 |

- **定位语义**：自由链路检索（区别于 `trace.query` 的工作负载+证据锚点定点补查）。回答"某服务最近有没有慢调用/错误链路""这个 trace_id 经过哪些服务"一类问题。
- **观测 `data`**：`spans` 数组，每项含 `trace_id` / `span_id` / `parent_span_id` / `service` / `operation` / `start_time` / `duration_ms` / `status` / `error` / `error_summary`；另含 `from`/`to`/`time_label`/`time_source`/`timezone`。**不返回 span attributes**——`server.address` 等 IP 不得进入 Prompt/日志/审计明文（adr 决策 4 同口径，结构上排除）。

**`topology.get` 参数 schema（批次 J5d）**

| 字段 | 类型 | 必填 | 约束 |
| --- | --- | --- | --- |
| `account_id` | string | 否 | 同 `traces.search` 回退口径 |
| `application_id` | string | 否 | 限定单应用拓扑；≤128 字符 |
| `minutes` | int | 否 | 回看窗口分钟数，默认 **60**，最大 **1440**；与 `from`/`to` 二选一；越界 `status=invalid_argument` |
| `from` / `to` | int64 Unix 秒 | 否 | 必须同时提供或同时省略；与 `minutes` 同时传返回 `status=invalid_argument`；不传时使用会话分析窗口；跨度 ≤ 30 天 |

- **定位语义**：服务依赖拓扑快照读取。回答"某服务依赖哪些下游""谁调用了 X"一类问题。
- **观测 `data`**：`nodes`（`node_id` / `name` / `type` / `error_rate` / `p95_ms`）与 `edges`（`from` / `to` / `call_count` / `error_rate`）；另含 `from`/`to`/`time_label`/`time_source`/`timezone`；**不返回 node labels**。体积硬顶：节点超过 **50** 或边超过 **100** 时截断并置 `truncated=true`（拓扑是导航语义不是全量导出）。

**`cmdb.topology.get` 参数 schema（2026-12-23）**

| 字段 | 类型 | 必填 | 约束 |
| --- | --- | --- | --- |
| `resource_id` | string | 否 | CMDB 资源业务 ID；缺省回退当前资源上下文 `resource_id` |
| `cloud_resource_id` | string | 否 | 云资源 ID；缺省回退资源上下文；与 `account_id` 或 `application_id` 组合锚定 |
| `account_id` | string | 否 | 集成账号 ID；缺省回退资源上下文 |
| `region` | string | 否 | 区域；缺省回退资源上下文 |
| `cloud_resource_type` | string | 否 | 云资源类型（小写）；缺省回退资源上下文 |
| `application_id` | string | 否 | 业务应用锚点（`cloud-*` 容器应用忽略）；缺省回退资源上下文 |
| `max_nodes` | int | 否 | 默认 20，最大 50；越界封顶 |
| `max_edges` | int | 否 | 默认 30，最大 100；越界封顶 |

- **定位语义**：CMDB 资源关系拓扑自由查询（与 `topology.get` 的服务调用拓扑区分）。无任何锚点时 `status=skipped`、`reason=no_resource_anchor`。
- **观测 `data`**：`nodes/edges/anchor_resource_id/anchor_application_id/truncated/limitations/excluded_hypothesis_edges` 等，来自继续沿用 CMDB 拓扑证据快照（`ai.cmdb_topology.v1`，`evidence_type=cmdb_topology`）；T0 hypothesis 边排除，T1/T2 边引用时必须标注“未验证/待确认”。

**`alert.cluster.analyze` 参数 schema（2026-12-23）**

| 字段 | 类型 | 必填 | 约束 |
| --- | --- | --- | --- |
| `alert_id` | string | 否 | 锚定告警业务 ID；缺省回退当前告警上下文；≤128 字符 |
| `window_minutes` | int | 否 | 聚合窗口分钟数，默认 60，范围 1-1440；越界 `status=invalid_argument` |
| `max_alerts` | int | 否 | 聚合告警上限，默认 50，范围 1-200；越界 `status=invalid_argument` |

- **定位语义**：复用 `POST /api/ai/alert-cluster-analysis` 同一 `AlertClusterService`（§9.5），确定性聚合不调用模型；无告警锚点时 `status=skipped`、`reason=no_alert_anchor`。
- **观测 `data`**：`anchor_alert_id/window_minutes/window_start/window_end/summary/alerts/groups/root_cause_candidates/blast_radius/timeline/limitations`；`root_cause_candidates` 是确定性候选而非已确认根因，`blast_radius` 的 `skipped/error` 与 `limitations` 必须如实说明，不得解释为无影响面。

**`traces.search` / `topology.get` 共通语义**：执行路径经 Observability `QueryService.QueryTraces` / `QueryTopology`（与观测 UI 同一取数路径），按账号 capability 路由真实 provider（signoz 等）；provider 无对应能力返回 `status=unsupported`；agency 委托认证不支持（与 metrics.query 同一口径）。数据范围与 `metrics.query` 同一姿势——账号解析 + owner_team/region 对象级授权，拒绝返回 `status=permission_denied`，授权链路未配置 fail-closed。审计写 `tool_invoke` 且观测取数经 QueryService 落证据快照；无命中返回 `status=ok` 空结果。

**通用语义**

- 参数非法：`allowed=true`、`status=invalid_argument`、`reason` 说明字段约束，不执行取数；模型可在后续轮次修正。
- 参数 JSON 不是合法对象：`allowed=true`、`status=invalid_argument`、`reason=invalid tool arguments JSON`，不执行取数；模型可在后续轮次修正。
- 上下文缺失：`allowed=true`、`status=skipped`；常见 reason：`no_alert` / `no_account` / `no_region` / `no_namespace` / `no_metric` / `no_dimensions`。
- 资源上下文缺失/不可用：`resource_not_found` / `resource_not_cloud_linked` / `resource_load_failed` / `data_scope_denied`。
- 审计：每次执行写 `tool_invoke`，payload 含 `tool_code/allowed/mode/status/reason/evidence_id/result`；`evidence_id` 仅在成功取数时出现；`metrics.query` 另含 `query`（`metric/dimensions/from/to/period/point_count`，不含凭据）供排查空调数。`chat_message` 仍含 `tool_codes` / `tool_denied` / `loop_rounds`。
- Agent Loop 白名单为 `alarm.analyze` / `metrics.query` / `postgres.activity.query` / `alert.rules.list` / `alert.rules.health` / `rds.backup.query` / `accounts.list` / `resource.analyze` / `resources.list` / `assets.get` / `changes.list` / `logs.search` / `traces.search` / `topology.get` / `cmdb.topology.get` / `alert.cluster.analyze` 与 P1-5/P1-6 补查工具（§10.28/§10.29）；其余约束（≤4 轮、80000 token、单轮≤4 个申请、轮内按 tool_code+params 去重、跨轮不去重、每轮 RBAC、执行类拒绝）不变（§10.16）。

#### 10.12.2 云厂商只读观测工具（cloud.* 系列）— 已于批次 J5d 关闭

- **重启前提核对（2026-12-14）**：两个重启条件均已满足——真实 logs/traces provider 已落地（signoz 日志/链路/拓扑、loki/elasticsearch 日志、prometheus 指标、华为云 LTS/CES，见 `ops/observability-contract.md`；原"traces/topology 仍为 fake"的登记已过时）；Integration 账号数据范围联动已落地（`AccountAccessAuthorizer` 对象级授权，与 metrics.query 同链路）。
- **关闭方式（既定方向"泛化/别名路由，不另起炉灶"的裁决）**：cloud.* 的五个规划命名**不注册为独立工具、也不建别名路由**——别名会让同一能力以两个名字进入 Agent Loop 白名单，轮内去重按 tool_code+params 计算会被绕过、浪费取数预算，且模型实际只见提示词教授的专门命名，别名零增量价值。裁决为**泛化已实现 + 命名映射登记**：
  - `cloud.resources.list` → 已由 `resources.list` 实现（云同步资源发现）；
  - `cloud.metrics.query` → 已由 `metrics.query` 实现（自由参数指标证据）；
  - `cloud.logs.search` → 已由 `logs.search` 实现（批次 J5c）；
  - `cloud.traces.query` → 由本批次新工具 `traces.search` 实现（自由链路检索，见 §10.12.1 参数节）；
  - `cloud.topology.get` → 由本批次新工具 `topology.get` 实现（服务依赖拓扑快照，见 §10.12.1 参数节）。
- §6 表格的 cloud.* 行保留为规划命名出处；平台内置工具命名空间统一为专门命名（与 logs.query/logs.search、trace.query/traces.search 的定点/自由配对一致）。

#### 10.12.3 `execution.tasks.propose` 提议工具与 `runbooks.list` 目录工具 — 已开放（批次 L5h）

> 决策史：本节原为"推迟"——当时现有 `execution.propose` action 出口已满足闭环，工具化不解决现存缺口，且需先解决字段白名单、幂等键与 Loop 边界三个问题。2026-12-15 用户评审（`docs/long-tail-gaps-review.md` #5）决策**开放**，三个前置问题按下述方式解决。`execution.tasks.dispatch` / `execution.command.run` **仍永远不可达**。

**边界总则**：模型只能**提议**。任务由 Execution `TaskService` 以**当前用户身份**经与人工创建相同的链路创建（校验 → 风险派生 → 审批门禁 → 审计），差异只有下列固定约束；任何绕过都需先改本契约。

| 约束 | 实现 |
| --- | --- |
| 只能提议、不能执行 | 任务 `source_type=ai_conversation`；准入门保证该来源**即使低风险也落 `pending_confirm`**（`execution-contract.md` §3.1），high/critical 落 `pending_approval`（四眼守卫不变）；真实执行仍须人在执行页输入 `CONFIRM` |
| 字段白名单（闭集 Schema） | 仅 `runbook_template_id`（必填）/ `reason`（必填，≤500 字，说明理由并引用 evidence_id）/ `parameters`（`step_id → 参数覆盖对象`）/ `medium_id` / `dry_run` / `name`；**未知键一律拒绝**（`invalid_argument`），含 `risk_level` / `environment` / `execution_mode` / `source_type` / `command_spec_id` / `arguments`——模型不能影响风险派生与准入；`parameters` 键必须是模板的 `step_id`、禁止下划线前缀保留键、体积 ≤8KB；`reason`/`name` 折叠为单行（去控制字符） |
| 仅受控计划 | 只接受 Runbook 模板 + agent 执行族；不接受自由命令。模板须 enabled 且全部步骤为 `command` + `command_spec_id`（否则 `runbooks.list` 不列出、提议被拒）；参数覆盖再经命令规格 `argument_schema` 与 shell 元字符闭集校验（Execution 展开期，同人工创建） |
| 继承用户身份与权限 | 双重授权：AI 工具权限 `execution.tasks.propose`（`require_confirm`，`allow_confirm=true`）+ 业务 RBAC `app:executions:create`（工具内对网关 `RequiredPermission` 二次校验——用户本无创建权限，模型同样没有）；`runbooks.list` 需 `app:runbooks:read`；无系统身份路径 |
| 幂等与配额 | 每回合最多成功提议 **2** 个（复用不计）；同会话同模板存在**未终态**提议任务时**复用**而非新建（`data.duplicate=true`）；同会话未终态 AI 提议任务总数上限 **5**（`quota_exceeded`）；去重/配额由适配器按 `source_id=session_id` 扫描（≤250 条，超限保守拒绝）；同会话回合由会话级回合锁串行，检查与创建之间无同会话并发 |
| 不在闲聊使用 | `conversation_mode=casual` 一律拒绝（`rejected`） |
| 可观测与审计 | 每次调用经 `appendToolResult` 落 `tool_invoke` 审计；成功提议另写 `execution_propose`（resource=ai 会话；payload：`session_id/task_id/template_id/risk_level/status/approval_id/duplicate/dry_run/reason`，**不含参数值**）；Execution 侧照常写 `create_from_runbook` 审计（actor=当前用户，来源 `ai_conversation`）；任务 `parameters._ai_proposal={proposed_by:"ai",session_id,reason}` 随任务保留，确认页参数列可见；任务名带 `[AI 建议]` 前缀；回答自动追加 `view.execution` 动作直达确认页 |
| 紧急停用 | 配置 `ai.execution_propose_enabled`（默认 true，显式 false 停用）：关闭后提议端口不装配——工具对模型**不可见**（不下发 tools、不追加提示词段）且桥接层**不可达**（按 `tool is not allowed in agent loop` 拒绝）；`runbooks.list` 只读目录不受影响 |
| 结构隔离 | 只读注册表（`buildChatToolRegistry`，23 个只读工具）**永不**含执行类工具；提议工具位于独立的 `buildChatProposalRegistry`，且由测试钉扎"恰好 1 个条目、`dispatch`/`command.run` 在任何注册表不存在" |

**`runbooks.list`**（只读，T1 inventory，rank 12）：params `keyword` / `limit`（默认 10，最大 20）；告警会话自动用**会话告警上下文**（模型不可指定 alert_id；告警被数据范围拒绝时不带）取匹配推荐，推荐项排前并带 `recommended` / `matched_reason`，关键词同样约束推荐项。返回启用且可展开为 Agent 执行的模板：`template_id` / 风险 / `max_parallel` / 步骤（`step_id`、`order`、`depends_on`、`continue_on_fail`、`has_condition`、`dry_run_supported`、压缩后的 `parameter_schema`、`default_parameter_keys`——**只给默认参数键名不给值**、`medium_requirement`（2026-12-17 补充：该步介体选择器摘要 `medium_type`/`environment`/`region`/`network_zone`/`capabilities`，空 selector 缺省；供模型提议前自判环境内是否可能存在兼容介体））；`excluded_not_agent_ready` 披露被排除的模板数；最多展开 50 个模板详情，超出 `truncated=true`。

**提议结果回填模型**：`status=ok` 时 `data` 含 `task_id` / `task_status`（`pending_confirm` 或 `pending_approval`）/ `risk_level` / `requires_approval` / `approval_id?` / `duplicate` / `executed=false` / `next_step`；非 ok（`invalid_argument` / `rejected` / `quota_exceeded` / `denied` / `skipped` / `error`）时工具结果除 `reason` 外携带 `status`（批次 L5h 起桥接对**所有**工具在非 ok 时下发 `status`，此前 `allowed=true` 的业务失败模型无法区分）。`rejected`/`invalid_argument` 的 reason 取自 Execution 创建期业务拒绝（参数非法、无匹配介体、规格禁用等，不含内部错误细节）；2026-12-17 起介体不兼容类拒绝携带**具体原因**（介体类型不匹配及允许清单、缺失的 capabilities 清单、`allowed_command_ids` 白名单、介体禁用），自动介体选择的 `no compatible enabled medium` 同样带逐介体排除原因——模型/用户可据此纠正而不是换参数盲试；系统错误统一降级为 `execution proposal failed`。

**提示词**：基础 system prompt 不描述 propose；仅在提议端口装配且非闲聊时追加「执行计划提议」段——明确**仅当用户明确要求生成/创建执行计划（或明确同意此前方案）才调用**、不得为"完成任务"自行提议、成功后只陈述事实（任务名/风险/状态/尚未执行）、非 ok 如实说明、不得声称已执行。该段是软约束；**硬约束是上表的 Schema/配额/权限/准入门**，提示词注入（日志/告警正文诱导调用）的残余风险被限定为"产生至多 2 个/回合、5 个/会话、仍需人确认（高风险先审批）的待办任务"，并全程可审计。

**遗留边界（如实登记）**：
- 提议理由 `reason` 是模型自述，不是证据；确认人应以任务详情与证据为准，不得把 `[AI 建议]` 视为已核验；
- 同模板去重按"模板 ID"粒度，不比较参数——同会话想以不同参数再次提议同模板，须先确认或取消既有未终态任务；
- 用户直接点击回答里的 `execution.propose` 动作（旧出口，前端调 `POST /api/executions/tasks`）仍保留，两条路径同源 `source_type=ai_conversation` 同受准入门约束；
- 需要 `app:executions:create` 的非 admin 角色须由管理员在角色管理里显式授予，并另绑 `execution.tasks.propose` / `runbooks.list` 工具权限（迁移 0116 与既有 0022 种子仅绑 admin）。

#### 10.12.4 其他未实现项

- **会话分享匿名/对外公开链接**：未实现；若后续需要必须另行评审，不得绕过登录与 `app:ai:chat`。
- **已知问题与计划变更（2026-12-25 登记，均未实现）**：实施做法见 `docs/ai-diagnosis-landing-roadmap.md`。落地时修改对应章节，并删除本表中的行。

| 位置 | 当前行为 | 计划 | 路线图步骤 |
| --- | --- | --- | --- |
| §10.26 变更证据 | 只按告警的 `application_id` 查询，无关联即跳过 | 支持资源、上下游和仅时间接近的分级关联，并逐条过滤数据范围 | 13 |
| §10.6.3 资源告警历史 | 先取该资源最新 100 条再按时段过滤，时段内告警可能漏报或变成 0 条；`truncated` 只反映展示条数 | 时段条件下推到数据库查询，达到上限时标明结果不完整 | 11 遗留 |
| `alert.rules.list` | 达到条数上限时没有截断标记 | 返回截断标记，截断时不得推断规则未覆盖 | 11 遗留 |
| 华为云错误映射 | 所有 403 都报"权限被拒"，包括引擎不支持（`DBS.280343`） | 按错误码区分 | 15 |
| §10.21 RDS 证据 | `SYS.RDS` 告警不区分引擎，MySQL 也走 PostgreSQL 取证 | 按引擎分流，新增 MySQL 慢 SQL 证据 | 15～18 |
| K8s 工作负载事件证据 | 只在 PostgreSQL 链路内触发 | 作为独立证据和只读工具 | 23 |
| §10.25.0 根因确认 | 必须绑定告警，不进入记忆或知识库 | 支持会话级确认，转为团队案例 | 26、27 |
| §10.15 知识注入 | 告警分析不读知识库；AI 助手带告警时只用告警名检索 | 按应用、服务、资源检索，两个入口一致 | 28 |
- **pgvector 向量检索**：批次 14A 已落地为**可选增强**（`ai.embedding_model` 空串默认关闭），fail-soft 降级关键词——见 §10.27。知识库 v1 仍维持关键词非目标语义不变。

### 10.13 会话归档 / 恢复 / 删除

会话生命周期：`active` ⇄ `archived`，任一状态均可删除。归档后会话只读（可查看历史、不可发消息），用于收口历史而不丢证据。

#### 10.13.1 归档会话

- Method: `POST`
- Path: `/api/ai/chat/sessions/:session_id/archive`
- 鉴权: 是（`app:ai:chat`）

响应 `data`：更新后的会话对象（`status=archived`）。

- 已归档时幂等：返回当前视图，不报错、不推进 `updated_at`。
- 归档只改状态，历史消息与工具调用记录保持原样。
- 审计：`action=chat_session_status`，payload 含 `session_id/status/previous_status/result`。

#### 10.13.2 恢复会话

- Method: `POST`
- Path: `/api/ai/chat/sessions/:session_id/unarchive`
- 鉴权: 是（`app:ai:chat`）

响应 `data`：更新后的会话对象（`status=active`）。未归档时幂等返回当前视图；恢复后可继续发送消息。审计同 §10.13.1。

#### 10.13.3 删除会话

- Method: `DELETE`
- Path: `/api/ai/chat/sessions/:session_id`
- 鉴权: 是（`app:ai:chat`）

响应 `data`：`{ "deleted": true }`。

- 删除会话及其全部消息，不可恢复；重复删除返回 404 `NOT_FOUND`。
- 审计：`action=chat_session_delete`，payload 含 `session_id/status/result`。
- 删除的是当前会话时，前端自动切到列表中的下一个会话；无剩余会话则回到空态。

#### 10.13.4 权限与错误

- 三个接口复用 `app:ai:chat`：会话是用户私有资源，真正的边界是 application 层的归属校验（跨用户 403），不引入新权限码，避免新增迁移与记忆路线图的版本编号冲突。
- 会话不存在或已删除 → 404 `NOT_FOUND`；不属于当前用户 → 403 `PERMISSION_DENIED`；归档会话发消息 → 409 `FAILED_PRECONDITION`（既有语义）。
- 前端在归档会话上发送时在清空输入框前拦截并提示先恢复（2026-12-03 修复），输入框与附图内容保留不丢失；发送按钮在归档态直接禁用。重复归档/恢复不推进 updated_at，但仍写 chat_session_status 审计。

### 10.14 相似案例记忆（阶段 1，RAG-lite）

从「有效反馈」沉淀历史案例，并在后续对话/告警分析中检索注入。设计背景见 `docs/ai-assistant-memory-roadmap.md` §4。

#### 10.14.1 沉淀规则

当前唯一实际写入来源是 AI 助手回答的 `valid` 反馈；`source_type` 常量还包括 `alert_analysis` / `knowledge_item`，但没有对应实现写入方，不能据枚举宣称两类案例已存在。

- 触发：`POST .../feedback` 提交 `valid`。
- 条件：对应 assistant 消息的结构化回答可解析、`degraded=false`、`summary` 非空；降级回答不入记忆。
- 幂等：迁移 `0051` 的部分唯一索引 `(user_id, source_message_id)` 保证同一条消息只沉淀一条案例；重复反馈不重复写入。
- 字段：归属 `user_id`、`session_id`、`source_message_id`、`application_id`/`resource_id`/`resource_type`、`alert_signature`、`keywords`、`summary`（≤500 runes）、`recommendations`（≤3 条）、`risk_level`、`quality_score`（有效初始 +1）。
- 无效反馈：对已有案例 `quality_score -2`；降到 `≤ -2` 时置 `retired`，之后不再被检索。案例尚未沉淀时无效反馈是 no-op；`retired` 后再次 invalid 继续降分，但不会自动变回 active。
- 失败降级：沉淀/降分失败只记 Warn，不影响反馈接口响应；不写案例原文到日志。
- 审计：自动 valid/invalid 引起的记忆变化自 2026-12-06（W3b）起写 `memory_review` 审计——payload `action` 为 `auto_create`（valid 沉淀建案，幂等重放不重复写）或 `auto_invalid_feedback`（invalid 降质/退休），actor 为反馈用户，另含 `alert_signature`/`quality_score`/`status`/`session_id`/`message_id`；管理端手动启停仍写 `memory_review`（无 action 字段，以前后 status 区分）。事实同步反映在 `chat_feedback` 与 `chat_message.memory_used/memory_status`。

#### 10.14.2 检索与注入

- 触发：`POST .../messages` 在调用模型前检索；`POST /api/ai/analyze-alert` 在组装 payload 时检索。
- 匹配优先级（`match_rank`）：`alert_signature` 精确命中 3 → `application_id` 或 `resource_id` 命中 2 → 关键词全文命中 1；同分按 `quality_score`、`updated_at` 倒序。
- `alert_signature` = `alert_name + metric + 维度哈希`（名称/指标小写，维度按 key 排序后取 sha1 前 8 字节）。参与签名的告警/指标维度键固定为 `instance_id`、`cloud_resource_id`、`pod`、`node`；其他标签不进入指纹。
- 关键词由摘要、建议、告警名、资源类型和用户问题切词去重生成（PostgreSQL `simple` 分词，`to_tsvector(...) @@ plainto_tsquery(...)`）。
- 上限：单次最多注入 `3` 条；每条摘要 ≤500 runes；建议 ≤3 条。
- 跨用户隔离：检索条件强制 `user_id = 当前用户` 且 `status = active`，A 用户案例不会出现在 B 用户回答中。

#### 10.14.3 回答侧表现

- 对话 prompt 追加 `memory_cases`：`[{case_id, summary, recommendations, risk_level}]`；system prompt 增加约束「记忆仅作参考证据、引用需标注 `case_id`、不得照搬结论」。
- `answer.references` 新增 `{ "type": "memory_case", "id": "<case_id>", "label": "历史案例：<摘要>" }`；label 中的摘要最多 80 runes，条目没有 `url`。
- 分析接口 provider payload 新增 `similar_cases`（与 `evidence` 平级），`include_metrics` 与否无关。
- 审计：`chat_message` 与 `analyze_alert` 的 payload 新增 `memory_used`（注入条数）与 `memory_status`；
  - `ok`：命中并注入；`empty`：无匹配；`error`：检索失败已降级；`skipped`：记忆能力未装配。
  - 审计不含案例摘要或任何原文。

#### 10.14.4 降级与边界

| 场景 | 行为 |
| --- | --- |
| 记忆表为空 / 无匹配 | 正常回答，`references` 不含 `memory_case`，`memory_status=empty` |
| 检索失败 | 跳过注入，回答主链路不变，`memory_status=error` |
| 记忆能力未装配 | 行为与接入前一致，`memory_status=skipped` |
| 告警指纹读取失败（越权/已删除） | 案例仍可沉淀，只是不带 `alert_signature` |
| 记忆条目 retired | 不参与检索 |

- 存储：`ai_memory_case`（migration `0051`），业务 ID 为 `case_id`，不暴露自增 `id`；时间戳由 Go 维护，无外键。管理员可通过 §10.19 手动检索与停用/启用条目。
- 记忆只影响证据与建议质量，不改变权限判断，也不会产生执行动作。

### 10.15 知识沉淀（阶段 2）

把「反馈有效」的经验沉淀为经人工审核的知识条目，生效后按 scope 注入回答的 system prompt 附加段。设计背景见 `docs/ai-assistant-memory-roadmap.md` §5。

#### 10.15.1 条目模型

| 字段 | 说明 |
| --- | --- |
| `item_id` | 业务 ID，对外使用（references 与审计引用它） |
| `scope` | `global` / `application` / `resource_type` |
| `scope_ref` | 范围值；`global` 必须为空，其它范围必填 |
| `title` / `content` | 标题（≤120 runes）/ 内容（≤2000 runes）；不含凭据与告警正文 |
| `origin` | `manual`（人工录入）/ `feedback_aggregate`（反馈聚合生成） |
| `status` | `draft` / `active` / `disabled`；**只有 active 会注入** |
| `hit_count` | 注入次数 |
| `useful_count` | 注入后获得 `valid` 反馈的次数 |
| `reviewed_by` / `reviewed_at` | 最近审核人与时间 |

存储：`ai_knowledge_item`（migration `0052`），业务 ID 唯一、时间戳由 Go 维护、无外键。

#### 10.15.2 管理接口（鉴权 `app:ai:knowledge:manage`，仅 admin 种子绑定）

| Method | Path | 说明 |
| --- | --- | --- |
| `GET` | `/api/ai/knowledge/items?status=&scope=&limit=&offset=` | 列表，返回 `{ items: [...] }`；`limit` 1–100，默认 20 |
| `POST` | `/api/ai/knowledge/items` | 新建（总是 `draft`，`origin=manual`） |
| `PUT` | `/api/ai/knowledge/items/:item_id` | 全量替换 scope/scope_ref/title/content；**编辑 active 条目会回到 draft 并清空审核人，但保留 origin、hit_count/useful_count** |
| `POST` | `/api/ai/knowledge/items/:item_id/review` | `{ "action": "activate" \| "disable" }` |
| `DELETE` | `/api/ai/knowledge/items/:item_id` | 删除；重复删除 404 |
| `POST` | `/api/ai/knowledge/aggregate` | 反馈聚合：`{ application_id, min_cases? }` → 生成/更新 draft，不覆盖 active |

- 审计：新建/编辑 `action=knowledge_edit`；审核/停用/删除/自动停用 `action=knowledge_review`（payload 含 `action` 与 `status`）。
- 校验失败返回 400，条目不存在返回 404；`app:ai:knowledge` 权限缺失返回 403。
- 未注入授权适配器（无 RBAC）的环境**不注册**知识管理路由，避免审核动作失去鉴权。

#### 10.15.3 注入规则

- 取数：`status=active` 且 `scope` 命中当前会话上下文（`global` 恒命中；`application` 比对 `context.application_id`；`resource_type` 比对 `context.resource_type`，上下文缺失时回落到告警快照字段）。
- 排序与上限：按 `hit_count` 倒序、`updated_at` 倒序；最多 **5** 条，标题+内容累计 ≤ **3000 runes**（超长条目跳过，不截断内容）。
- 注入形态：追加到 system prompt 末尾的「知识沉淀」段落，**固定安全约束段落保持在前**；同时写入 `answer.references`：`{ "type": "knowledge_item", "id": "<item_id>", "label": "<title>" }`（无 `url`）。
- 命中统计：回答落库后 `hit_count + 1`；用户对含该条目的回答提交 `valid` → `useful_count + 1`。
- `invalid` 反馈不减 useful_count，只触发低效评估；激活/停用动作本身不改计数。
- 自动停用：`hit_count ≥ 5` 且 `useful_count == 0` 的 active 条目自动转 `disabled`，清空 reviewer，写 `knowledge_review` 审计（`action=auto_disable`，actor 为空），立即停止注入。该动作 best-effort，失败只记日志。
- 审计：`chat_message` payload 新增 `knowledge_used`（条数）与 `knowledge_status`（`ok/empty/error/skipped`），不含条目正文。

#### 10.15.4 降级与边界

| 场景 | 行为 |
| --- | --- |
| 无生效条目 / 范围不匹配 | 不注入，`knowledge_status=empty` |
| 取数失败 | 跳过注入，回答主链路不变，`knowledge_status=error` |
| 未装配知识能力 | 行为与接入前一致，`knowledge_status=skipped` |
| draft / disabled 条目 | 永不注入，也不产生 references |
| 条目内容含敏感信息 | 由录入/审核人负责；服务端只做长度与空白裁剪，注入前不做二次改写 |

- 知识只影响建议质量，不改变权限判断、`actions` 生成或执行链路。
- ~~当前 KnowledgeManager 页面只展示标题、范围、来源、状态、hit/useful 和操作，未展示 reviewed_by/reviewed_at/created_by/created_at/updated_at，也没有详情弹窗。列表固定 limit=100，不使用 offset；scope_ref 输入不限制 128 字符、非 global 未提前校验非空，非法值依赖后端 400。激活/停用没有二次确认（删除有）；聚合界面固定默认 `min_cases=3`~~ **已于 2026-12-04 修复**：新增详情弹窗展示 reviewed_by/reviewed_at/created_by/created_at/updated_at 与完整内容；列表接入 offset 分页（20/50/100 条每页，接口无 total 字段，以返回条数推断下一页）；scope_ref 限制 128 字符且非 global 提前校验非空；激活/停用均需二次确认；聚合暴露 min_cases 输入（默认 3）。
- 反馈聚合（`POST /api/ai/knowledge/aggregate`）：
  - 来源是当前操作者在该应用下 `status=active` 的记忆案例（§10.14）；不跨用户聚合。
  - `min_cases<=0` 使用 3。它是“至少需要多少案例”的阈值，不是入参上限；服务端没有把该参数钳制为最大值。聚合取数最多 20 条，传入更大阈值通常只会得到 `insufficient_cases`。
  - 生成条目 `scope=application`、`scope_ref=application_id`、`origin=feedback_aggregate`、`status=draft`、`item_id=agg-<application_id>`（固定，保证同应用重复聚合同一条目）。内容按案例摘要和最多 2 条建议拼装，单条摘要 ≤300 runes。
  - 幂等与保护：草稿/停用条目被**更新**（`action=updated`）；已 `active` 的条目**不被机器覆盖**（`action=skipped_active`），需人工先停用再聚合。
  - 聚合只读记忆案例、只写草稿条目，不改变回答链路；管理页签见「系统设置 → AI 配置 → 知识沉淀」，页面可输入 min_cases（默认 3，2026-12-04 起）。

### 10.16 受限 Agent Loop（阶段 3）

模型在单次回答内可申请追加**只读**工具取数，服务端在预算内多轮执行后收敛。设计背景见 `docs/ai-assistant-memory-roadmap.md` §6。

#### 10.16.1 编排形态

```text
第 0 轮：服务端常规取数（与 §10.6.3 一致：accounts.list、告警快照、指标证据；告警所选场景 `EvidencePlan` 声明时另含伴随资源指标、14 天指标周期画像、config-gated ECS 进程级指标与 PG 历史会话，当前覆盖 `pglongtx`/`rdsconn`/`hostsat`/`elb`/`evs`/`dms`/`dcs` 的已接入证据族。仅 refresh 首轮或诊断对象变化时执行完整预取；reuse 追问按 §10.6.3 读回会话内已落库证据，模型需要新数据时进入下方工具循环）
  -> 模型发起原生工具调用（native tool_calls）申请追加只读数据，或输出自由文本最终回答
  -> 服务端逐个校验 RBAC + 工具权限并执行，结果经 tool-role 结果消息回传模型（user prompt 不重渲染）
  -> 下一轮模型调用（原生消息序列携带全部历史工具调用与结果）
  -> 4 轮模型调用（maxRounds，默认 4）全部用于取数且仍未产出最终文本：追加一次无工具收尾调用（附收尾指令）；收尾成功则基于已有证据输出结论，收尾仍返回工具调用或空文本则 degraded(agent_loop_exhausted)，保留已获取的 observations 作为证据
```

**批次 4.2（2026-12 起）引擎内核说明**：v2 是唯一内核（旧文本协议循环已删除）。与旧循环的行为差异：

- 强制收尾调用（2026-12-26，路线图步骤 6 恢复）：4 轮取数预算耗尽仍未产出最终文本时，追加一次**不下发任何工具**（tools 为空）的收尾调用，并在消息尾部追加收尾指令：「取数已结束。只基于已有证据回答：确认了什么、怀疑什么、缺什么数据、下一步查什么。没有证据的内容不得写成事实。」收尾调用前同样经 `trimNativeMessagesToBudget` 按 §10.22 预算裁剪；收尾调用仍受整轮时间预算约束，超时按 `turn_budget_exceeded`；收尾成功返回正常回答，收尾返回工具调用或空文本按 `agent_loop_exhausted` 降级且不再重试。`LoopOutput.ForcedFinal` 写入校验元数据 `forced_final=true` 与 `chat_message` 审计 payload；旧 `forced_convergence` 审计键继续退役；
- 无跨轮去重：重复申请同参数查询会再次执行，不做 denied 记账也不压缩轮数（死循环防护由 maxRounds 硬顶保证，模型调用次数恒有上界）；
- 拒绝反馈不消耗额外纠正轮：未注册/执行类工具按拒绝观测落账（`allowed=false`、`reason=tool is not allowed in agent loop`），原因经工具结果消息如实反馈模型；
- `loop_rounds` 审计口径：实际执行过工具调用的轮数（纯文本最终回合不计），单发回答为 0——与旧循环「实际追加轮数」口径连续可比。

#### 10.16.2 硬约束

| 控制点 | 要求 |
| --- | --- |
| 工具白名单 | 仅 `alarm.analyze`、`metrics.query`、`postgres.activity.query`、`alert.rules.list`、`alert.rules.health`、`rds.backup.query`、`accounts.list`、`resource.analyze`、`resources.list`、P1-5 定点补查工具 `postgres.session.lifecycle`、`postgres.db_log.query`、`workload.resolve`、`trace.query`、`logs.query`、`changes.query`（§10.28）与 P1-6 工具 `app.metrics.query`、`rds.parameters.query`（§10.29）、J5 泛化观测工具 `assets.get`、`changes.list`、`logs.search`、`traces.search`、`topology.get`、`cmdb.topology.get`、`alert.cluster.analyze`（§10.12.1）可被申请；批次 L5h 增 `runbooks.list`（只读）；`execution.tasks.propose` 仅在提议端口装配（`ai.execution_propose_enabled`，默认 true）时可达（§10.12.3）；其它工具（含 `dispatch` / `command.run`，以及关闭开关时的 `propose`）一律拒绝并记 `allowed=false`、`reason=tool is not allowed in agent loop` |
| 参数透传 | native `tool_calls` 的 function arguments 按 §10.12.1 校验；非法参数记 `status=invalid_argument` 并反馈给模型，不执行取数 |
| 权限 | 每轮每个工具独立过 RBAC + 工具权限（与首轮同一套校验），`allowed=false` 时把原因反馈给模型而不中断 |
| 预算 | 取数轮模型调用 ≤ **4**（引擎 maxRounds 硬顶，含无进展轮），耗尽后最多追加 **1** 次无工具收尾调用（总模型调用 ≤5）；单轮最多受理 **4** 个不同 `tool_code+params` 申请（同工具不同参数可分别执行）；单次对话总时间预算 `ai.turn_budget_s`（默认 600s），收尾调用同样受该预算约束，超时立即返回 `turn_budget_exceeded`；单次 prompt 另受 §10.22 token 预算约束，每轮与收尾调用前重新估算并裁剪 |
| 去重 | 轮内相同 `tool_code + params` 只执行一次，不同参数各自执行；跨轮不去重（批次 4.2 行为差异：重复申请再次执行，防护上限由 maxRounds 保证） |
| 收敛 | 模型停止发起工具调用即收敛输出最终文本；4 轮取数耗尽后追加一次无工具收尾调用；收尾调用仍要求工具或返回空文本则按 maxRounds 耗尽降级 |
| 审计 | 每轮工具调用写 `tool_invoke`（与现状同结构）；`chat_message` 新增 `loop_rounds`（实际追加轮数） |
| 契约 | 接口仍同步返回；`tool_calls` 数组容纳多轮调用记录；流式与取消见 §10.17 |
| 执行边界 | 循环内不存在任何执行类工具调用；`actions` 仍只由服务端按权限生成 |

#### 10.16.3 降级语义

| 场景 | 行为 |
| --- | --- |
| 轮数耗尽 | 模型调用轮数达 maxRounds 仍未产出最终文本：追加一次无工具收尾调用；收尾返回有效文本则正常回答并记 `forced_final=true`；收尾返回工具调用或空文本则不执行工具、不重试，`status=degraded`、`degraded_reason=agent_loop_exhausted`，保留已获取的 observations 作为证据（`forced_convergence` 审计键继续退役，改记 `forced_final`） |
| 回合总时间预算耗尽 | `status=degraded`、`degraded_reason=turn_budget_exceeded`，停止后续模型/工具调用并保留已获取的 observations |
| prompt 预算不足 | 裁剪到最小仍超预算时 `status=degraded`、`degraded_reason=prompt_budget_exceeded`，不调用模型并保留已获取的 observations（详见 §10.22） |
| 流式客户端断开 | 模型调用随 ctx 取消而中止；不落 assistant 消息，记 `chat_canceled` |
| 模型主动返回空文本（非轮数耗尽） | `degraded_reason=model_output_invalid`（与 §10.6.1 一致） |
| 工具被拒绝 | 回答仍正常返回；拒绝原因在 `tool_calls[].reason` 与审计中可见 |
| 未装配知识/记忆 | 循环本身不受影响 |

- 提示词约束：system prompt 明确「只在现有只读观测不足时申请；可申请 `alarm.analyze` / `metrics.query` / `postgres.activity.query` / `alert.rules.list` / `alert.rules.health` / `rds.backup.query` / `accounts.list` / `resource.analyze` / `resources.list` 与 P1-5/P1-6 补查工具、J5 泛化观测工具（`assets.get`/`changes.list`/`logs.search`/`traces.search`/`topology.get`/`cmdb.topology.get`）、`alert.cluster.analyze`（多告警聚合/爆炸半径）；`account_id` 优先来自 `accounts.list` 清单（不可用时回退告警/资源上下文），不得臆造；参数边界见 §10.12.1；最多 4 轮且单轮最多 4 个申请，同轮可并列申请多个不同参数的 metrics.query；现有观测足以作答时必须立即输出最终正文回答；同一轮内相同工具与参数的申请只执行一次（重复部分被拒绝），跨轮重复申请不会获得新证据只消耗轮次；不得申请 `dispatch` / `command.run` 等执行类工具（提议类工具仅在追加「执行计划提议」段时可用，§10.12.3）；4 轮取数预算用尽后平台会自动追加无工具收尾调用，模型只能基于已有证据作答，缺数据必须如实说明；系统提示词不固化具体领域成因或平台能力声明，无证据不定根因，缺失环境证据必须在正文中明确说明」。
- 前端按 §10.9 映射 `status`；多轮调用按发起顺序累积进 `tool_calls`（服务端 data.ToolCalls 跨轮 append）；`loop_rounds` 统计实际执行过工具调用的轮数（不含无工具收尾调用），仅用于审计与排查。**轮次元数据（2026-12-07 起）**：循环内执行的工具调用带 `round` 字段（1 起，经 context 贯穿 engine→观测转换点）；`round=0`/缺省表示非循环路径（预取、执行提议权限校验与历史数据）。AnswerCard 按轮渲染"第 N 轮"分隔、保持发起顺序的完整时间线；ContextPanel 实时面板只保留每个工具最后一次状态（紧凑状态视图，非时间线语义，属设计意图）。
- 循环只影响取数与证据丰富度，不改变权限判断、`actions` 生成或执行链路。

### 10.17 流式对话（SSE）与取消语义

同步接口 §10.6 保留不变；另提供流式接口。回答是结构化 JSON（summary/actions/references），最终答案仍整体下发；模型调用期间额外推送 `delta` 增量（思考链/回答片段）用于进度反馈，阶段、工具观测、最终回答与错误按**事件级**推送。

#### 10.17.1 接口

- Method: `POST`
- Path: `/api/ai/chat/sessions/:session_id/messages/stream`
- 鉴权：是（`app:ai:chat`），会话归属与归档校验与同步接口一致
- 请求体：与 §10.6 完全一致（`content` / `context` / `provider_id` / `client_message_id` / `images`）
- 响应头：
  - `Content-Type: text/event-stream; charset=utf-8`
  - `Cache-Control: no-cache`
  - `Connection: keep-alive`
  - `X-Accel-Buffering: no`（禁用反向代理缓冲）
- 事件格式：每条 `data: <json>\n\n`，写入后立即 `Flush()`。

#### 10.17.2 事件类型

| `type` | 字段 | 说明 |
| --- | --- | --- |
| `stage` | `stage`: `gathering` / `thinking` / `answering` | 编排阶段：取数与权限校验 → 模型调用 → 组装回答 |
| `tool` | `tool`: `{tool_code, allowed, status, reason?, summary?}` | gather/Loop 工具校验与执行摘要，与 `tool_calls` 同源；不含 prompt、凭据与告警正文。finalize 的 execution.tasks.propose 权限校验直接追加到最终 tool_calls，不保证另有独立 SSE tool 事件 |
| `delta` | `phase`: `thinking` / `answer`；`text`: string | 模型增量：`thinking` 来自 `reasoning_content`，`answer` 来自 `content`。`answer` 增量只用于“已生成 N 字”进度，不改变最终 JSON 解析 |
| `answer` | `result`: 与 §10.6 响应 `data` 同构 | 最终结构化回答；收到即表示本轮结束 |
| `error` | `code` / `message` | 业务错误；此时 HTTP 状态已是 200 |

正常顺序：`gathering` → `tool`* → `thinking` → `delta(thinking)`* → `delta(answer)`* → `tool`*（Agent Loop 追加轮）→ `answering` → `answer`。任一事件都可能因取消或错误提前结束。

- 心跳：服务端每 **15s** 写入一条 `: ping\n\n` SSE 注释（不属于 `data` 事件），防止代理/网关把长时间思考误判为空闲连接；客户端解析器必须忽略 `:` 注释行。
- 模型增量不落库：`delta` 只存在于本次流；最终回答仍以完整 JSON 的 `answer` 事件为准。

#### 10.17.3 状态码与错误

- 请求体非法（缺 `content`、JSON 解析失败）：在写 SSE 头之前返回 400，不产生任何事件。
- 401（未认证）与 403（RBAC/数据权限）发生在中间件或鉴权阶段，仍返回普通 JSON 错误，不进入 SSE。
- 一旦开始写 SSE（HTTP 200），后续业务错误（会话不存在、归档、幂等冲突、内部错误）统一转 `error` 事件，`code` 为业务错误码（如 `FAILED_PRECONDITION` / `NOT_FOUND` / `INTERNAL`）。
- 客户端应把「流结束但既无 `answer` 也无 `error`」视为连接中断。

#### 10.17.4 取消语义

- 触发：客户端断开（HTTP ctx 取消）或事件写入失败。
- 服务端在四个检查点响应取消：`before_gather`（取数前）、`before_model`（模型调用前）、`before_persist`（模型返回后、落库前）、`before_answer`（推送 `answering` 前）。
- 在上述检查点取消后**不写 assistant 消息**；已落库的用户消息保留，不回滚、不删除。
- 取消写审计：`action=chat_canceled`，payload 含 `session_id` / `user_message_id` / `phase` / `result=canceled`。
- 取消不是业务失败：不生成 `degraded` 回答，也不触发模型降级重试。
- 客户端取消后不要用同一 `client_message_id` 立即重试并期待重放：用户消息已存在但无回答，服务端按 §10.6.5 返回 409。
- **最终 answer 推送是另一个边界**：assistant 已落库后才发送最终事件，该次写失败会被忽略，不回滚 assistant，也不补写 chat_canceled。不能将“任何客户端断开都不落回答”作为绝对保证；发生时间竞争时应重新获取会话详情确认。

#### 10.17.5 幂等与重放

- 与同步接口共享同一 `client_message_id` 幂等键。
- 命中已有回答：先推 `gathering`，再直接推一条 `answer` 事件（内容与同步接口首次结果一致），不再调用模型、不再落消息；审计 `chat_message` 带 `replayed=true`。
- 命中「用户消息已落库、回答缺失」：推 `error` 事件（`FAILED_PRECONDITION`），与同步接口的 409 语义一致。

#### 10.17.6 前端接入约定

- 使用 `fetch` + `ReadableStream` 读取，不用 `EventSource`（需要 POST 与 Bearer 头）；实现见 `web/src/api/sse.ts` 与 `web/src/api/ai.ts` 的 `streamChatMessage`。
- `stage` 驱动阶段提示，`tool` 即时展示工具校验；`delta(thinking)` 的过程文本会在过程面板展示且不落库，`delta(answer)` 只用于“已生成 N 字”，不渲染半成品 JSON；`answer.result` 与同步接口同构。`:` 注释心跳必须忽略，未知事件类型优雅忽略。
- 发送中允许「停止生成」：`AbortController.abort()` 中断读取，随后回读会话以清理本地乐观消息。是否落 assistant 取决于取消发生在哪个检查点；最终 answer 已落库后的断开按 §10.17.4 的竞态边界处理。
- `status=incomplete` 时展示橙色“生成中断”提示与具体 incomplete_reason，按普通回答卡保留内容，不展示为红色失败卡。当前重试仍复用原 key，已落库时只会重放；历史详情加载还可能使重试按钮不可用，不能把入口存在视为已支持真正重新生成。
- 当前刷新按钮只刷新会话列表；已加载会话没有通用的手动重新获取详情入口。409 后需要导航回会话或重新加载页面，文档所称“刷新会话”不代表已有专用刷新按钮。

#### 10.17.7 模型超时、重试与部分保留

- **超时语义**：流式调用不再用单个总超时罩住整个 SSE。首块超时 **60s**、空闲超时默认 **180s**（`ai.stream_idle_timeout_s` 可配，低于 30s 按 30s 处理，建议 180–300s），总时长只受 `ai.turn_budget_s`（默认 600s）约束，并与 nginx/server 660s 对齐；provider `timeout_ms` 仅约束非流式请求总时长（默认 300000ms）。**任意非空 SSE 行（包括 provider 的注释/心跳）都会重置空闲计时**，只有连接真正无字节时才按空闲超时处理。
- **重试条件**（仅在尚未向客户端输出任何 `delta` 时）：429（解析 `Retry-After`）/5xx/网络错误/首块超时/空响应；指数退避 1s、2s 加抖动，单次回合最多 **2 次**重试，且必须落在回合预算内。流式调用优先按 Retry-After 退避；非流式调用使用固定指数退避，429/5xx/网络/空响应和结构解析失败可重试，但 context deadline 不重试。
- **不重试**：3xx/400/401/403 等配置与鉴权错误；客户端断开（`ABORTED`）；已产生任何 `thinking`/`answer` 增量后的中断（避免前端文本重复）。
- **429 配额提示**：退避优先使用 `Retry-After`；缺失时从响应体解析 `resets in 5h` / `quotaResetDelay: 1h` / `try again in 30m` 等文本，只保留时长、不记录响应体。重试耗尽后返回 `degraded_reason=provider_rate_limited`，答案 `uncertainties` 直接给出“预计约 X 后恢复”，前端失败提示同步展示该文案。
- **部分保留**：已输出增量后中断时，返回 `Partial=true` 的部分结果；application 层优先解析部分 JSON，失败则返回带已获取观测的保守回答，`status=incomplete`、`answer.incomplete=true`、`answer.incomplete_reason=stream_idle_timeout|stream_first_chunk_timeout|stream_read_error|empty_model_response|output_truncated`。不完整回答仍会落库，重放时保留 `incomplete` 标记。
- **输出超限**：provider 返回 `finish_reason=length`（或 `max_tokens` / `max_output_tokens`）且正文不是完整 JSON 时，按 `incomplete_reason=output_truncated` 保留部分结果；前端显示“达到模型输出长度上限”，并提示减少规则条数/缩短时间窗口，不再笼统归因于超时。
- **native 协议（引擎 v2）流式（2026-12-06 起落地）**：native 路径与文本路径同一超时/重试/增量语义，`delta` 事件两引擎一致；两处按回合性质分流的差异如实登记——
  - 工具调用回合中断：流式 `tool_calls` 分片未重组完整时半截 arguments **不可执行**，不能用部分结果冒充回答；已输出任何 `delta` 后按不可重试错误处理（该轮按模型不可用如实降级，`degraded_reason=model_unavailable`），未输出任何 `delta` 前仍可重试。这不会错误产出 `incomplete` 回答——`incomplete` 只出现在文本回答回合（自由文本可安全保留半截）。
  - `finish_reason=length` 截断的**工具调用回合**同样不可执行（参数可能不完整），按失败处理而非部分保留；`length` 截断的最终文本回合仍按 `output_truncated` 部分保留（自由文本无 JSON 完整性约束）。
  - 部分模型在工具调用回合携带间插文本（interstitial content）：该文本作为 assistant 消息内容回填模型上下文，不作为最终回答；流式期间仍会作为 `delta(answer)` 增量推出。
- 审计：`chat_message.status=incomplete`、`degraded_reason=stream_interrupted|output_truncated`（保守回答场景）、`incomplete_reason=<具体原因>`、`result=partial`；前端中断横幅展示 `incomplete_reason` 的中文原因，不再使用“模型或编排服务不可用”的通用文案。

### 10.18 会话只读分享

会话默认按 `user_id` 隔离（§10.10）。分享提供**对内只读**链接：仅平台内已登录且具备 `app:ai:chat` 的用户可打开；**不提供匿名/对外公开访问**。

#### 10.18.1 设计约束

- token：32 字节随机（base64url），服务端只存 SHA-256；明文只在创建响应返回一次，之后无法再取回。
- 有效期：允许 1–720 小时；缺省 168（7 天）；过期后访问按不可用处理。
- 单会话最多 **10** 条同时有效（未撤销、未过期）的链接，超出返回 409。
- owner 可随时撤销；撤销幂等；会话删除后其分享链接一并失效（0053 无外键，分享记录不级联删除，失效由访问时会话不存在统一 404 保证）。
- 分享视图**只读**：不提供发消息、反馈、归档/删除、生成执行计划；共享页会禁用反馈与动作按钮。
- 审计：`chat_share_create` / `chat_share_revoke` / `chat_share_view`，payload 只含 `session_id` / `share_id` / `result`，**不含 token、消息正文或回答内容**。
- 日志：访问日志与内部错误日志把 `/api/ai/chat/shares/<token>` 脱敏为 `/api/ai/chat/shares/<redacted>`（`pkg/transport/http.RedactSensitivePath`），token 不进入任何日志。
- 分享不改变数据范围与权限判断：能打开链接的充要条件是「已登录 + `app:ai:chat`」，不额外做对象级数据范围过滤（会话不是告警类资源）。

#### 10.18.2 创建分享

- Method: `POST`
- Path: `/api/ai/chat/sessions/:session_id/shares`
- 鉴权: 是（`app:ai:chat`，且必须是会话 owner）

请求体（可选）：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `expires_in_hours` | int | 否 | 1–720；缺省 168（7 天） |

响应 `data`：

```json
{
  "share_id": "sh-...",
  "session_id": "9b0f...",
  "status": "active",
  "expires_at": "2026-01-09T03:04:05Z",
  "created_at": "2026-01-02T03:04:05Z",
  "token": "<一次性明文 token>",
  "share_url": "/ai-assistant/shared/<token>"
}
```

错误：非 owner → 403 `PERMISSION_DENIED`；`expires_in_hours` 越界 → 400；有效链接已达上限 → 409 `FAILED_PRECONDITION`；未装配分享能力 → 503 `UNAVAILABLE`。

#### 10.18.3 分享列表

- Method: `GET`
- Path: `/api/ai/chat/sessions/:session_id/shares`
- 鉴权: 是（`app:ai:chat`，owner）

响应 `data`：`{ "shares": [ { share_id, session_id, status, expires_at, created_at } ] }`，含已撤销/已过期记录，按创建时间倒序；不返回 token 或哈希。

#### 10.18.4 撤销分享

- Method: `DELETE`
- Path: `/api/ai/chat/sessions/:session_id/shares/:share_id`
- 鉴权: 是（`app:ai:chat`，owner）

响应 `data`：更新后的分享视图（`status=revoked`）。已撤销时幂等返回当前视图且不再更新数据，但每次调用仍会写一条 `chat_share_revoke` 审计；分享不属于该会话或不存在 → 404 `NOT_FOUND`。

#### 10.18.5 访问分享（只读）

- Method: `GET`
- Path: `/api/ai/chat/shares/:token`
- 鉴权: 是（`app:ai:chat`，任意具备该权限的登录用户）

响应 `data`：与 §10.5 相同的 `{ session, messages[] }` 结构（同样只含**最近 200 条**消息窗口）；消息中的结构化 `answer` 正常解析，已归档会话的分享仍可访问。

- 过期、已撤销、token 不存在、会话已删除：**统一返回 404 `NOT_FOUND`**，避免探测链接是否存在过；分享记录不随会话删除级联清理，`ai_session_share` 中可能残留记录。
- 每次成功访问写 `chat_share_view` 审计（按访问者 `user_id` 记录）。

#### 10.18.6 前端接入

- 会话列表的「分享」打开弹窗：选择 1 / 7 / 30 天，生成后展示完整链接并支持复制；历史分享可撤销。
- 共享页路由 `/ai-assistant/shared/:token`：只读渲染，顶部提示不可提问/反馈/执行；加载失败展示「链接不可用」。
- 前端不持久化 token；链接只在弹窗内展示，关闭后需重新生成。
### 10.19 记忆手动管理（migration 0054）

回答注入仍严格按归属用户过滤（§10.14.2）；本节接口只面向管理员做人工检索与启停，不改变注入范围。

#### 10.19.1 权限与审计

- 权限码：`app:ai:memory:manage`（migration `0054`，仅绑定内置 `admin`）；未注入授权适配器的环境**不注册**路由。
- 审计：手动启停写 `memory_review`，`resource_type=ai`、`resource_id=case_id`，payload 含 `previous_status` / `status` / `result=success`。
- 不返回会话消息、Prompt、告警正文或凭据；列表只含脱敏摘要与建议。

#### 10.19.2 列表与检索

- Method: `GET`
- Path: `/api/ai/memory/cases`
- 鉴权: 是（`app:ai:memory:manage`）
- Query：`status`（`active` / `retired`）、`user_id`、`application_id`、`resource_id`、`keyword`（摘要/关键词/应用/资源模糊匹配）、`limit`（1–100，默认 20）、`offset`（≥0）。
- 响应 `data`：`{ "items": [ { case_id, source_type, session_id?, user_id, application_id, resource_id, resource_type, alert_signature?, keywords?, summary, recommendations, risk_level, quality_score, status, created_at, updated_at } ] }`，按 `updated_at` 倒序；`session_id`/`alert_signature`/`keywords` 为空时字段省略。
- 非法 `status`、`limit`、`offset` 返回 400 `INVALID_ARGUMENT`。管理端是静态 RBAC：具备权限的管理者可按 `user_id` 查询他人案例，没有对象级数据范围过滤。

#### 10.19.3 手动停用 / 启用

- Method: `POST`
- Path: `/api/ai/memory/cases/:case_id/status`
- 鉴权: 是（`app:ai:memory:manage`）
- Body：`{ "status": "active" | "retired" }`
- 行为：
  - `retired`：后续对话/分析检索不再命中；案例内容、质量分与来源关系不变。
  - `active`：重新参与检索；质量分保持原值，后续 invalid 反馈仍可按 §10.14.1 规则再次转 retired。
  - 目标状态与当前一致时幂等返回当前案例，不写审计。
  - `case_id` 不存在返回 404 `NOT_FOUND`；非法状态返回 400 `INVALID_ARGUMENT`。
- 响应 `data`：更新后的案例视图（字段同 10.19.2 的单项）。

#### 10.19.4 前端接入

- 管理入口：「系统设置 → AI 配置 → 记忆管理」页签（`web/src/views/system/ai-config/components/MemoryManager.vue`）。
- ~~当前页面只传 status、keyword、user_id，limit 固定 100；后端支持的 application_id/resource_id/offset 没有页面输入，也没有分页控件，超过 100 条会被截断。详情弹窗不展示后端返回的 session_id~~ **已于 2026-12-04 修复**：补齐 application_id/resource_id 筛选输入、offset 分页（20/50/100 条每页，接口无 total 字段，以返回条数推断下一页），详情弹窗展示来源 session_id。
- 支持按状态、摘要/关键词、归属用户筛选；停用需二次确认，启用没有二次确认。
- 无权限时由全局请求拦截器提示权限不足，页面保留空态结构；不会注入模块内联 403 提示。

#### 10.19.5 E2E

- `scripts/e2e-ai-memory.ps1`：自动覆盖「有效反馈沉淀 → 检索引用 → invalid 淘汰」。
- `scripts/e2e-ai-knowledge.ps1`：额外覆盖记忆列表检索与手动 retire 清理。

### 10.20 图片输入（多模态，migration 0059）

AI 助手支持用户随消息携带图片（截图提问）。仅类型 b 且开启 `vision_enabled` 的模型接受图片；其余链路（文本对话、Agent Loop、降级、幂等、分享）语义不变。

#### 10.20.1 Provider 视觉开关与模型目录

- `ai_provider.vision_enabled`（BOOLEAN，默认 `false`）：provider 管理接口 `POST /api/ai/providers` 与列表 `GET /api/ai/providers` 增加 `vision_enabled` 字段；前端「系统设置 → AI 配置 → Provider 管理」以「视觉能力」开关维护，保存即生效。
- `GET /api/ai/chat/models` 返回项新增 `vision_enabled`；前端据此开放/禁用图片按钮与粘贴入口。
- YAML `ai.providers` 种子不含该字段，默认 false；需要图片输入时在页面开启。

#### 10.20.2 发送带图消息

- Method: `POST`
- Path: `/api/ai/chat/sessions/:session_id/messages` 与 `/messages/stream`
- Body 在 §10.6 基础上新增：
  - `images`: string[]，可选；元素为 `data:image/(png|jpeg|webp);base64,...` 形式的 data URL。
  - 规则：最多 3 张；单张 base64 解码后 ≤ 2MB（2 * 1024 * 1024 字节）；空 payload、非法 base64、非白名单 MIME、远程 URL 均返回 400 `INVALID_ARGUMENT`。
- `content` 允许为空字符串（仅当 `images` 非空）；纯图片消息由服务端补默认提问 `请分析这张图片。`。文本与图片均为空仍在写 SSE/业务编排之前返回 400。
- 视觉校验：本轮实际模型（请求 `provider_id` > 会话 `provider_id` > 默认模型，回退语义同 §10.6.7）未开启 `vision_enabled` 时返回 400 `INVALID_ARGUMENT`，**不落用户消息、不调用模型**；前端按提示更换模型或开启开关。
- 幂等：`client_message_id` 语义不变；重放返回首次结果，不重复把图片发给模型。

#### 10.20.3 模型调用与持久化

- 类型 b 执行器把 user 消息构造为 OpenAI 兼容多模态 content：`[{"type":"text","text":...},{"type":"image_url","image_url":{"url":"data:..."}}]`；无图消息仍为纯字符串 content，既有文本报文不变。
- 图片只在当前回合的模型调用（含 Agent Loop 各轮）中携带；送入模型的会话历史（`chatHistoryLimit`）只保留文本，不回放历史图片。
- `ai_session_message.images_json`（JSONB，可空）保存用户消息附图 data URL 数组；assistant 消息不写该列。
- 会话详情（§10.5）与只读分享（§10.18.5）的消息视图新增 `images`（omitempty，仅 user 消息非空时返回）。
- 审计 `chat_message` payload 新增 `image_count`；图片 base64 不进入日志、审计 payload 或 Prompt 文本字段。
- 记忆/知识沉淀不读取图片内容（仍只使用文本摘要）。

#### 10.20.4 前端接入

- 输入区支持点击上传与直接粘贴截图；前端压缩（>300KB 缩放至最长边 1280、JPEG 0.85）并预览/删除，最多 3 张。
- 用户消息气泡展示附图缩略图（可点击预览）；独立工作台与全局浮层共用同一图片通道。
- 重试复用同一幂等键与附图；停止生成、归档、数据范围等语义不变。
- 共享页 `SharedSession.vue` 复用 `ChatMessageImages` 渲染用户消息附图（2026-12-03 已修复）；图片链路仍无 AI E2E，ShareDialog/SharedSession/useChat 图片路径无专项前端测试（已登记边界）。

#### 10.20.5 验证

- 单测：`internal/ai/application/chat_images_test.go`（校验规则、视觉通道、非视觉 400 不落库、纯图片默认提问）；`internal/ai/toolgateway/chat_vision_test.go`（多模态 payload 同步/流式、无图报文不变、models 视觉标志）。
- 前端：`web/src/views/ai-assistant/composables/imageInput.spec.ts`。

### 10.21 RDS for PostgreSQL 历史会话证据（migration 0061）

`postgres.activity.query` 复用现有 Integration 华为 AK/SK 账号，调用 RDS for PostgreSQL 历史会话分析接口，不要求数据库直连账号，也不执行自由 SQL：

| 能力 | RDS API / IAM 授权项 | 用途 |
| --- | --- | --- |
| 历史会话 | `ListHistorySessions` / `rds:instance:getHistorySession` | 会话状态、事务时间、等待事件、阻塞进程、Query ID |
| 历史等待事件 | `ListHistoryWaitEvents` / `rds:instance:getWaitEvent` | 按采样时间聚合的等待事件 |
| 历史 Top SQL | `ListHistoryTopSqls` / `rds:instance:getTopSql` | SQL 并发记录、Query ID、操作类型与脱敏摘要 |
| 实例元数据（可选） | `ListInstances` / `rds:instance:list` | 读取实例 `time_zone`，用于把无时区采样时间规范化为绝对时间；缺失时降级并记录 limitation |

自动采集与显式补采由诊断场景 `EvidencePlan` 门控：当前 `pglongtx` 匹配 `SYS.RDS + oldest_transaction_duration`，`rdsconn` 匹配 `SYS.RDS + rds083_conn_usage`（含采集层别名 `conn_usage`/`connections`/`connection_usage`）；其他告警不进入 PostgreSQL 会话自动采集。DAS MySQL 会话接口、kill 会话、SQL 限流等变更能力一律不开放。查询使用告警/资源解析出的 `account_id`、`region`、`project_id`、RDS `instance_id` 和时间窗口，窗口最长 7 天，模型不能指定连接地址或任意实例。`limit` 是调用方期望的每类分页行数上限；平台按 `ai.postgres_evidence_row_limit`（默认 2000）封顶，缺省、`0` 或超过配置值时使用该配置值，显式更小值优先。RDS 分页每页最多 1000 行，分页总数和截断状态保留；上游省略 `total_count` 时以 `-1` 表示 unknown，达到该预算仍按 `truncated=true` 处理。总预算由 `ai.postgres_evidence_timeout_ms` 控制（默认 15000ms；覆盖 PostgreSQL 现场与数据库日志）。应用日志证据使用独立 `ai.application_log_evidence_timeout_ms`（默认 60000ms；SigNoz 1h 日志窗口实测单服务查询约 14-20s），不被 RDS 查询剩余预算挤占，超时和 SDK 空响应按采集异常处理，不能解释成正常空窗口。调用链证据使用独立 `ai.trace_evidence_timeout_ms`（默认 60000ms；含实例坐标解析、锚点窗口×候选的查询放大与 trace 扩展），同样独立成预算。

- 工具权限：`postgres.activity.query`（read_only，migration `0061` 绑定 admin）；调用前继续校验当前用户的 Integration 账号数据范围。Chat 侧模型补采的 params 支持 `from`/`to`（必须成对提供，缺省取告警证据窗口）与 `limit`（正数表示期望行数上限；缺省/`0`/超过配置时按 `ai.postgres_evidence_row_limit` 生效）。
- 凭据：沿用 Integration 凭据引用和 Vault；AK/SK 不进入 Prompt、证据、日志或审计。账号非 `ak_sk` 返回 `unsupported`；project_id 无法解析返回 `error`。
- 脱敏：用户名只保留 `user_hash`；客户端地址保留 IPv4 `/24` 或 IPv6 `/64` 网段，非 IP 客户端标识哈希化。`sql_statement` 原文不保存、不进入 Prompt；保留 `query_id`、规范化空白后的 `sql_hash`，以及从原文生成的 `sql_operation` 和最长 300 字的 `sql_summary`。摘要保留操作、表名和字段等结构信息，字符串/数字字面量统一替换为 `?`，行注释、嵌套块注释、dollar-quoted 内容全部移除；未闭合字符串或标识符从起点截断，避免异常 SQL 泄露。
- 快照：`obs_evidence_ref.evidence_type=postgres_activity`、`schema_version=ai.postgres_activity.v2`。v2 payload 按 pid 聚合为 `session_lifecycles`（首末采样、事务/查询/状态时间序列、最大事务时长、状态迁移、去重 Query ID 与脱敏 SQL 摘要、轮次归属）并携带 `session_rounds`（指标全量点降采样前生成的 `breach_episode_windows` 推导；无指标证据时为 `evidence_window_fallback`）、`source_session_sample_count`、`pull_limit`、`covered_window_start/end`、`sample_time_timezone`、上游 `total_count`、`missing_evidence/collection_errors/limitations`；原始 `sessions/wait_events/top_sql` 数组不再嵌入 activity。Top SQL 与等待事件分别落独立 `evidence_type=postgres_top_sql`（`ai.postgres_top_sql.v1`）和 `postgres_wait_events`（`ai.postgres_wait_events.v1`）快照，各有 evidence_id、`source_evidence_id`、独立字节预算与截断计数；Top SQL 先按 SQL hash/Query ID 聚合。**先落库再进入模型**；activity payload 超限时先压缩生命周期明细序列（完整首末采样始终保留；每个保留下来的 pid 至少保留诊断优先级最高的一条状态转移，未留证锁信号不得挤掉有直接证据的 idle/active 状态），再按轮次均衡淘汰低优先级 pid，不能让单一轮次占满预算。activity 快照存储未装配或写库失败时，原本 `ok` 的结果 fail-closed 转为 `error`（`postgres_snapshot_store_disabled`/`postgres_snapshot_persist_failed`）并清空 evidence_id；维度快照编码/落库失败只使该维度 fail-closed 并进入 activity `missing_evidence`，不让已持久化会话现场整体失败。v1 历史快照仍按 v1 payload 解码用于证据详情、会话复用与回放。
- 锁阻塞快照：当会话中存在 `wait_event_type=Lock` 或非哨兵 `blocked_process_id`（有效值或需留证的畸形值）时，服务端从已脱敏历史会话派生独立的 `evidence_type=postgres_lock`、`schema_version=ai.postgres_lock.v1` 快照；它有自己的 `ev-<uuid>`，`source_evidence_id` 指向源 activity 快照。`blocked_process_id` 按“阻塞当前会话的会话 ID 数组”解析，兼容 JSON 数组、PostgreSQL 数组、逗号串和单值；`0/-1/空` 表示无阻塞者，畸形值只记录 `collection_errors=lock_edges:invalid_blocked_process_id`，绝不猜成 PID。每条 edge 规范化表达 `blocked -> blocking`，包含采样时间、数据库名、两侧 PID、`captured`、会话状态、等待事件、应用名和 Query ID；阻塞者未落在同一采样页时 `captured=false`。部分锁等待会话有有效 edge、另一部分未返回阻塞者时，记录 `limitations=partial_blocking_chain` 而不是把 `postgres_lock` 整体标记缺失；只有完全无有效 edge 时才把 `postgres_lock` 作为缺失证据。不保存用户名、客户端地址、SQL 摘要或 SQL 原文。RDS 历史会话 API 当前不返回 `pg_locks` 锁模式/对象，`limitations` 固定记录 `lock_mode_object_not_returned_by_rds_history_api`；`lock_mode/object_type/object_name` 仅为模板预留空字段，平台和模型都不得臆造。源 activity 被分页/平台限额截断时记录 `source_activity_truncated` limitation；lock payload 自身超限才设置 lock 的 `truncated/reason=truncated`，裁剪时从尾部逐条丢 edge 并保留 original/retained 计数。无锁信号的窗口不额外生成空 lock 快照；lock 编码或落库失败时整个 postgres 证据 fail-closed 为 `error`（`postgres_lock_snapshot_encode_failed`/`postgres_lock_snapshot_persist_failed`），不得引用未持久化锁关系。
- 慢日志/错误日志快照（P2 提前切片，2026-11-30 起）：同次采集还会通过 RDS `ListSlowLogsNew`/`ListErrorLogsNew` 只读 API 抓取同窗同实例的慢日志统计与错误日志，形成独立的 `evidence_type=postgres_db_log`、`schema_version=ai.postgres_db_log.v1` 快照（常规 `collection_source=rds_slow_error_log_api`；任一侧使用 LTS 回退成功时为 `rds_slow_error_log_api+lts_rds_logs`）。IAM 授权项 `rds:log:getSlowLogs`/`rds:log:getErrorLogs`；仅支持查询当前时间前一个月内的日志，慢日志服务端上限 2000 条。平台每侧最多拉取 `ai.postgres_db_log_row_limit` 条（默认 1000，RDS 单页最多 100 行；分页中途失败/超时保留已拉分页并标记 `truncated`+`collection_errors`，不会把半份日志整侧丢弃；快照记录 `pull_limit` 与已拉错误日志实际覆盖的 `error_log_covered_start/end`），上游 `slow_log_total_count/error_log_total_count` 保留云上真实总量，平台截断只标记 `truncated`；payload 超限时两侧轮流裁剪（每轮丢条目较多侧；错误日志先丢未分类（other）且无 pid 的噪声条目，再丢其它条目，同价值从时间尾部丢），保证限额内慢日志/错误日志都有代表而不是单侧整段归零，计数始终保留。慢日志条目保留云上原始字符串口径的 `count/time/lock_time/rows_sent/rows_examined`（不做单位换算）、`type/database/start_time`，用户只留 `user_hash`，客户端 IP 按网段/哈希掩码，`query_sample` 原文不落库，只保留 `sql_hash/sql_operation` 和最长 300 字脱敏 `sql_summary`（与历史会话同一脱敏规则）。错误日志条目保留 `time/level`、平台确定性分类 `error_class`（deadlock_detected/lock_timeout/statement_timeout/auth_failure/connection_issue/out_of_memory/checkpoint_activity/autovacuum/instance_lifecycle/severe_other/other，固定规则命中，未命中为 other，不是模型推断）、最长 300 字脱敏 `content_summary`（首行）；`DETAIL/CONTEXT` 续行脱敏后合并进最长 500 字 `detail_summary`（死锁锁链只在这里），`STATEMENT/HINT` 内容一律不落库，只以 `has_statement` 标记存在性——RDS 把多行事件续行拆为独立条目返回，`level=STATEMENT/HINT` 的条目整条跳过（其 content 即未脱敏 SQL 原文）并以 `limitations` 记录 `statement_hint_entries_skipped=N`，多行形态内嵌 ` STATEMENT: ` 时主行从该处截断；DETAIL 摘要内 `(col)=(value)` 键值形态统一掩码为 `=(?)`（业务参数不落地，死锁 PID/事务号/锁类型不含该形态不受影响）；错误文本内联脱敏 IPv4 与 `user "x"`/`user=x` 引用，但不剥离单引号对象名（约束/索引/关系名是诊断关键，业务参数只出现在已丢弃的 STATEMENT 中）。慢日志与错误日志相互独立：单侧失败只记入该快照自身 `missing_evidence`（`postgres_slow_log`/`postgres_error_log`）与 `collection_errors`，不回写 activity 主证据；两侧都失败时该快照整体 `error`。db log 是**可选证据**：编码/落库失败只把该快照 fail-closed 为 `error`（`postgres_db_log_snapshot_encode_failed`/`postgres_db_log_snapshot_persist_failed`/`postgres_db_log_snapshot_store_disabled`）并清空条目与 evidence_id，**不**像 lock 那样让整个 postgres 证据失败；无日志信号的窗口照样生成空快照（与 lock 不同），因为“窗口内无慢日志/无错误日志”本身是诊断事实。
- LTS PaaS 慢日志/错误日志回退（2026-12-23 起）：针对直连 LTS 的 RDS PaaS 日志流，当某侧 RDS OpenAPI 返回空或失败（且该侧无已拉取分页）且账号 `lts_auto_discover` 未显式关闭（默认启用）时，经 LTS IAM 发现（`ListLogGroups`/`ListLogStreams`，5 分钟缓存）筛选 slow/error 命名候选流（排除 k8s/containerfile，优先 RDS/SQL 命名，最多 25 条），以 `instance_id` 作为服务端精确关键词检索，行级校验 labels/content 的 `instance_id` 与 `log_type` 后解析为慢/错误日志条目；继续复用同一脱敏、分类与 `STATEMENT/HINT` 跳过 mapper 写入证据。LTS 截断记 `lts_slow_log_truncated`/`lts_error_log_truncated` 并置 `truncated`；RDS API 失败但被 LTS 成功接管记 `slow_log_rds_api_error_fallback_lts`/`error_log_rds_api_error_fallback_lts` 且不再写 `collection_errors`；RDS 与 LTS 均失败时按既有单侧/双侧失败口径写入 `missing_evidence`/`collection_errors`（LTS 错误前缀 `slow_log_lts:`/`error_log_lts:`）并保持 fail-closed。RDS OpenAPI 非空结果始终优先，不被 LTS 覆盖；账号 `lts_auto_discover=false` 或未注入 LTS reader 时保持原 RDS-only 语义。
- 会话结束方式（证据完备性 P0-3，2026-12-11）：错误日志条目新增可选 `pid`——从原始首行 log_line_prefix 宽容解析（`[pid]`、`:[pid]:`、`pid=`，其次首行 `process N`），只保留数字，前缀文本（时间、客户端地址、`user@db`）在 `content_summary` 中被剥离，解析不到记 0，不臆造关联。定稿阶段按本次生命周期 Top 10 pid 与已解析 pid 的日志平台确定性派生 `session_end_events`（`pid/end_class/time/level/session_duration_seconds/summary/matched_entries/source=error_log_pid`）：`end_class` 取 `client_eof_open_tx`（unexpected EOF with an open transaction）、`connection_reset`、`idle_in_tx_timeout`、`idle_session_timeout`、`admin_terminate`、`disconnection`（`log_disconnections` 的 session time 提供会话时长）、`unknown`（该 pid 仅出现 FATAL/PANIC 级无法归类的日志）；日志早于该 pid 首次出现（事务开始/首个采样）时视为 pid 复用，不归属。快照另含 `error_log_pid_parsed/error_log_pid_unparsed` 计数，全部条目都无法解析 pid 时写 limitation `error_log_pid_unparsed`，以区分“日志格式不可解析”与“窗口内没有结束日志”。schema 保持 `ai.postgres_db_log.v1`，新增字段均 omitempty 向后兼容。诊断事实 `kind=postgres_session_end`（pointer `/session_end_events/{i}`，最多 3 条，只陈述结束方式、不确认应用侧原因）；错误日志事实改为优先取平台已分类（非 other）条目。**未经真实 RDS 日志样本校准**：pid 解析与结束分类依据 PostgreSQL 标准日志文案与常见 `log_line_prefix`，真实 `log_line_prefix`/`log_disconnections` 取值（前置 E2/E10）到位后回写。
- 部分失败：历史会话是主证据；等待事件或 Top SQL 失败时保留已有会话事实，并在 `missing_evidence/collection_errors` 标明，不能改写成“没有等待/没有 SQL”。
- 时间语义：查询的是华为已采样的历史窗口，不等同于数据库实时状态；告警触发后的平台主动采集见 §10.23，交互式补采不能冒充“告警时状态”。RDS 返回的 `sample_time` 等文本不带时区且接口文档未承诺固定时区；采集器会在总预算内用独立短预算（不超过 RDS 总预算 20% 或 2s）best-effort 调用 `ListInstances` 读取实例 `time_zone`。成功时无时区时间统一规范化为带 offset 的 RFC3339（payload 写 `sample_time_timezone`）；失败时保留上游原文，内部仅按 UTC 解释以计算轮次/覆盖范围，并记录 `limitations=sample_time_timezone_unresolved_assume_utc`。PostgreSQL 实例默认 UTC，但创建时也可显式选择 `UTC+08:00` 等偏移，因此需要精确时间语义时应授予 `rds:instance:list`；该权限缺失只降级记录，不阻断主证据。

场景 `EvidencePlan` 声明 `postgres_activity` 时，`POST /api/ai/analyze-alert` 的 provider payload 新增 `postgres_activity`；对应独立快照存在时平级新增 `postgres_lock`、`postgres_top_sql`、`postgres_wait_events`、`postgres_db_log`、`workload_resolution`、`application_log`、`trace`、`k8s_workload_events`；`recent_changes` 在请求启用变更证据且采集成功时平级出现（同一证据对象也出现在 user prompt 中；toolgateway 对类型 b/内部编排服务的 user 消息同样平级转发这些键）。Chat observations 使用 `tool_code=postgres.activity.query`，其 `data.lock_evidence`/`data.top_sql_evidence`/`data.wait_event_evidence`/`data.db_log_evidence`/`data.application_log_evidence`/`data.trace_evidence` 携带同一组独立快照。两条路径都在 `data.diagnosis` 返回平台确定性生成的结构；analyze-alert 的 `references` 对 `status=ok` 的指标证据、activity 与子证据统一暴露 `observability evidence ev-...` 锚点。

**通用 Fact Builder（P0-3，2026-11-29 起）**：`diagnosis` 不再仅限长事务场景。只要本轮存在可用证据或告警上下文，平台即按证据类型模板生成 `facts` 并返回 `root_cause=undetermined` 占位诊断；事实生成不依赖模型，同一证据快照重复分析产出相同事实（确定性）。事实按固定顺序组成：告警快照事实（**2026-12-08 起已证据化，批次 W1f**：`ai.alert_snapshot.v1`——读取即定稿落库（含 evidence_id 注入快照），facts 携带 evidence_id + pointer `/alert`；落库失败 best-effort 降级为无锚点事实，与指标 fail-closed 语义差异如实登记：告警本体是主数据非衍生证据）→ 指标事实 → postgres 会话/锁阻塞/Top SQL 事实。指标事实在带阈值/操作符时按 operator 方向输出确定性比较（design §5.3 canonical 形式）：`>`/`>=` 高水位规则使用"时间 + 峰值 + 超过/达到或超过/未超过规则阈值 + 越限规模"；`<`/`<=`/`=`/`!=` 规则只陈述窗口内是否出现满足阈值条件的点及证据化首个越限/规模，不把峰值误写成破限极值。操作符不在平台确定性比较集合内时，事实明确标记“未纳入平台确定性比较”，不得把派生统计恒为零误报成阴性证据。无阈值时退化为 first/peak/last 统计摘要；pointer `/metrics/{i}` 指向证据 payload 内真实字段。通用场景只注入 facts：summary/recommendations 仍由模型产出（经证据过滤），不强制 `insufficient_context`；专项场景由场景包输出确定性事实、根因分类与平台建议，`pglongtx` 长事务、`hostsat` 主机饱和、`rdsconn` RDS 连接使用率、`elb`、`evs`、`dms`、`dcs` 均已接入，generic 或无规则场景的根因保持 `undetermined`。postgres 长事务场景继续保留 summary/recommendations 事实锚点兜底；hostsat/rdsconn/elb/evs/dms/dcs 在模型失败、未产出或只剩本地通用摘要时，用场景分类与平台建议兜底。

postgres 长事务诊断同时返回 `diagnosis.evidence_coverage`（profile=`postgres.long_transaction.v2`；v1 是 2026-12-11 前历史答案保存的名称，评估器不再产出）：逐项标记 `alert_rule_snapshot`、`ces_metric_points`、`unique_resource_resolution`、`postgres_activity`、`postgres_lock`、可选 `postgres_db_logs`（慢日志/错误日志）、可选 `session_end`（Top pid 结束方式；缺失原因区分日志不可用、`error_log_pid_unparsed`、窗口内无 Top pid 结束日志）、可选资源瓶颈指标和应用日志/变更证据的 `ok/partial/missing/failed/context_only/optional_missing/not_applicable` 状态。`root_classification_required` 缺失时根因仍必须保持 undetermined；可选缺失只用于透明度，不阻断分类——`postgres_db_logs` 采集缺失或失败只降级该条目为 `optional_missing`，永不进入 required 判定。`postgres_lock` 在窗口内没有 Lock 等待信号时为 `not_applicable`（不适用），只有出现锁等待却缺少 blocked/blocking 边时才计为 missing。

**覆盖度 v2 与缺口码（证据完备性 P0-4，2026-12-11）**：
- 新增证据级别 `application_cause_required`（“应用原因必需”组）：`session_end`（事务结束方式）、`client_workload_resolution`（客户端→工作负载身份链）、`call_chain_trace`（事务开启时刻调用链）与 `application_logs`（原为 optional）。该组只透明展示，不影响根因分类（分类仍只由 `root_classification_required` 决定）；`coverage.application_cause={satisfied,missing[]}` 汇总是否满足（`session_end` 且 `client_workload_resolution` 且 `call_chain_trace`/`application_logs` 至少一项为 ok）。只有 `satisfied=true` 时，应用侧原因才允许由“假设”进入“推断（suspected）”。`client_workload_resolution` 已于 P1-2 接入、`call_chain_trace` 已于 P1-4b 接入（2026-12-13）；接入前如实标 `missing` 的历史口径随切片废止。
- 每个非 ok（且非 `context_only`/`not_applicable`）覆盖项带 `gap_code`（结构化缺口码，闭集见 `internal/ai/evidence/gap_codes.go`）：平台类 `evidence_truncated/collector_timeout/collector_failed/evidence_not_collected`，数据源类 `lock_edge_missing/error_log_pid_unparsed/session_end_log_absent/application_log_no_entries/no_service_candidates/metric_evidence_unavailable/resource_metrics_partial/resource_metrics_unavailable/postgres_activity_unavailable/no_rds_instance/alert_context_unavailable/workload_resolution_unavailable/call_chain_trace_unavailable`，配置类 `lts_not_configured/sync_mode_ces_no_private_ip/cce_rbac_denied/cce_network_metadata_missing/signoz_k8s_attributes_missing/cicd_not_configured`，数据源/拓扑类 `service_without_otel/rds_log_disconnections_off/db_account_shared/overlay_snat_node_only/proxy_in_path/pod_inventory_gap/pod_ip_ambiguous/client_ip_unclassified`。完整闭集以 `internal/ai/evidence/gap_codes.go` 为准。缺口码随 coverage JSON 随回答/分析输出持久化；跨告警聚合视图属 P2-1。
- 确定性派生事实与推断（场景包 `pglongtx`，只读已落库 v2 生命周期）：事实 `postgres_transaction_timeline`——事务内首条语句判断（最早事务内采样的 `query_start - xact_start`，≤1 秒为只出现过当前一条语句，否则事务内此前已有其他语句；采样口径）、进入 `idle in transaction` 的起点（`state_change`）、≥2 轮越限的轮次摘要（pointer `/session_rounds/0`）；平台推断（仅在已形成分类、非 undetermined 时追加）——同时开启簇（≥2 个会话在 5 秒内开启事务；2 个为 low、≥3 个为 medium，只陈述时间关联）、时长上限（≥2 个已结束且最长持续 ≥60 秒的长事务，时长相对容差 ±10% 内趋同；两个须跨轮次，≥3 个为 medium；上限来源待验证，时长为采样口径下界）。锚点均指向生命周期 `transaction_start_times/0`、`max_transaction_execution_time`、`state_transitions/{j}/*`，经现有 evidence pointer 校验。

> **实施状态（2026-12-13 复核更新）**：P0-1 已修复 `blocked_process_id="[]"`/`{}`/`0`/`-1` 的锁信号误判，场景包与锁证据派生共用 `internal/ai/evidence` 解析语义；P0-2 已落地 `ai.postgres_activity.v2` 生命周期、轮次均衡裁剪、Top SQL/等待事件独立快照与可配置拉取上限。~~剩余偏离~~ **P0-3/P0-4 已关闭**：数据库日志拉取上限已提升为可配置 `ai.postgres_db_log_row_limit`（示例默认 1000，不再每侧 50 条），`internal/ai/evidence/postgres_session_end.go` 按 pid 关联事务结束事件并经 `facts_session_end.go` 产出确定性事实；`query_start - xact_start` 事务内首条语句判断、同时开启簇、时长上限等派生事实已进入诊断（`pglongtx/derived_facts.go`，锚点经 pointer 校验）。工作负载身份链已经 P1-2 接入（`workload_resolution_evidence.go`：重拉会话内存提取完整客户端 IP，经 CMDB 集群网络 + Pod IP 时间版本清单解析，`pglongtx/facts_workload.go` 产出连接来源事实）；采集内存阶段的 IP 精确匹配结果（`session_resource_matches`）仍只用于网络依赖候选观测上报（adr 决策 4/6），不作为诊断归属输入——该口径有意保留：诊断归属走时间版本化清单而非采集时刻单点匹配。处理方案与历史背景见 `docs/ai-diagnosis-evidence-completeness.md` §3、§5、§6。

**伴随资源证据自动采集（design §5.5，2026-11 起；当前场景拆分口径以批次 3.7b 修订为准）**：首版命中 `postgres.long_transaction.v1` 时，analyze-alert 与 Chat 首轮会在对应分析/指标工具授权与账号级数据范围通过后，按需采集 4 个可选 RDS for PostgreSQL 指标：`rds001_cpu_util`（CPU 使用率）、`rds002_mem_util`（内存使用率）、`rds083_conn_usage`（连接数使用率）、`disk_io_usage`（磁盘 I/O 使用率）。查询复用长事务告警推导出的 account/region/project/namespace/dimensions/事件窗口/period/aggregator，清空长事务 threshold/operator；交互链路继承当前用户身份，不使用系统超级权限。四个指标分别独立走 `metrics.query` 取数、定稿和落库，快照仍是 `ai.metric_evidence.v1` 并产生独立 evidence_id；送入模型的 `resource_saturation` 只是本轮聚合视图（`ai.resource_saturation_view.v1`），不是额外伪造的第五份快照；聚合视图同样按 `evidence_payload_max_bytes` 限额，超限先丢弃 points 保留统计，持久化快照不受该视图裁剪影响。`resource_saturation_collection` 以 aspect/status/reason/evidence_id/point_count 表达逐维度采集状态；零数据点序列不进入 `resource_saturation` 聚合视图、不生成资源瓶颈事实，只作为覆盖缺口表达。全部可用时 coverage 为 `ok`，部分可用为 `partial` 并列出缺口；查询成功但全部无数据点、必需维度缺失导致跳过或规格未覆盖时为 `missing`，采集/权限失败导致完全不可用为 `failed`，collector 未运行为 `optional_missing`；这些可选状态不阻断根因分类。首版不做告警触发后台批量预采，因为 CES 历史指标在恢复后仍可查询，按需采集已能满足诊断证据语义。

**批次 3.7b 修订（EvidencePlan 驱动采集编排，2026-12）**：伴随资源指标采集由场景 `EvidencePlan` 声明驱动，替代原先长事务硬编码门——场景计划声明 `resource_saturation` 且场景包导出伴随规格时才采集。RDS 伴随规格按场景拆分：`pglongtx` 导出 4 指标（`rds001_cpu_util`/`rds002_mem_util`/`rds083_conn_usage`/`disk_io_usage`）；`rdsconn` 导出 5 指标（`rds001_cpu_util`/`rds002_mem_util`/`disk_io_usage`/`rds042_database_connections`/`active_connections`，告警主指标 `rds083_conn_usage` 不重复采集）。**ECS 主机饱和伴随采集（2026-12 ECS 切片修订）**：`hostsat` 场景包导出跨 namespace 伴随规格——`cpu_util`、`disk_read_bytes_rate`、`disk_write_bytes_rate`、`network_vm_bandwidth_in/out`、`network_vm_connections` 属 `SYS.ECS`（偏好 300s 粒度），`mem_usedPercent`、`cpu_usage_iowait` 属 `AGT.ECS`（偏好 60s 粒度）；告警主指标按采集层归一化后的指标身份排除避免重复采集（SYS 原生 `mem_util` 仍保留 AGT `mem_usedPercent` 作为跨层互证；AGT `mem_util` 已映射为 `mem_usedPercent` 时不再重复采集）。所有 ECS 伴随维度只保留 `instance_id` 维度，避免 `disk_usedPercent` 告警的 `mount_point` 泄漏到实例级查询；`instance_id` 不可定位时不发起必然失败的 provider 查询；编排层保留逐指标 `skipped` 观测，coverage/缺口以 `missing` 与具体原因如实表达未采集。SYS/AGT 指标别名与大小写由采集层保守归一化。ECS 与 RDS 共用同一采集执行机械（查询推导、并发取数、逐维度观测、聚合视图、快照持久化、字节限额裁剪语义不变）；观测携带 `resource_saturation`/`resource_aspect` 元数据，`tool_invoke` 审计逐条计数与预取同构。generic 场景虽在计划声明 `resource_saturation`，但无资源类型规格知识故不采集——规格缺失即不采集，与「场景知识归场景包」一致。**DMS/DCS 伴随采集（2026-12 切片修订）**：`dms` 导出 `current_partitions`/`group_msgs`/`topic_messages_remained`/`consumer_messages_remained`/`messages_remained`/`network_bandwidth_usage`（仅保留 `kafka_instance_id` 维度、偏好 300s，告警主指标按名称剔除）；`dcs` 导出 `memory_usage`/`cpu_usage`（沿用告警标签中的实例/节点维度、偏好 300s，告警主指标按名称剔除），两者与 RDS/ECS/ELB 共用同一采集执行机械。ECS 进程级指标由 §10.25.1 的 config-gated 链路接入；开关关闭、agent 未配置进程监控或发现失败时，`process_metrics` 仍按缺失证据如实报告。应用日志/trace/拓扑尚未纳入 `hostsat` 自动证据计划，不得伪造。

**PostgreSQL 会话采集 EvidencePlan 门控修订**：Chat 首轮、analyze-alert、告警触发主动采集入队、回答页手动补采与只读直连证据回读，统一按告警所选场景是否声明 `postgres_activity` 判定，不再按 `oldest_transaction_duration` 硬编码。当前声明该需求的场景为 `pglongtx` 与 `rdsconn`；两者的应用日志检索提示分别由各自场景包导出（长事务关键字与连接池/超时/重试关键字不得混用）。

以下结构示例与根因边界专指 `pglongtx` 长事务场景；其触发条件是长事务告警，或本轮指标证据已取到 `oldest_transaction_duration` 数据：

```json
{
  "facts": [
    {"statement":"会话 42 状态 idle in transaction；事务持续 900 秒；Query ID query-42；等待 Client/ClientRead（数据库等待客户端下一命令，不是锁等待）；SQL 操作 UPDATE；脱敏 SQL 摘要 UPDATE orders SET status = ? WHERE id = ?","evidence_id":"ev-...","pointer":"/session_lifecycles/0/last_sample"},
    {"statement":"关联 Top SQL；Query ID query-42；SQL 操作 UPDATE；脱敏 SQL 摘要 UPDATE orders SET status = ? WHERE id = ?","evidence_id":"ev-...","pointer":"/top_sql/0"}
  ],
  "root_cause": {"status":"confirmed","code":"idle_in_transaction","statement":"已确认历史会话存在空闲长事务；应用为何未结束事务仍未定，需结合脱敏 SQL 摘要与应用日志确认","evidence_ids":["ev-..."]},
  "hypotheses": [],
  "missing_evidence": ["application_logs"]
}
```

根因边界：

| code | 判定 | 输出约束 |
| --- | --- | --- |
| `undetermined` | 无现场、采集失败或无法分类 | 必须显示缺失证据与待验证假设，不能输出确定根因 |
| `idle_in_transaction` | 有 `idle in transaction` 且事务时长 >0 | `status=confirmed` 只确认“空闲长事务”分类；应用为何未结束事务仍为未定。应用日志证据未成功留证时必须加入 `missing_evidence=application_logs`；证据 ok 且至少包含 1 条日志后不再列为缺失；调用链证据 ok 且至少命中 1 条本实例 db span 时同样不再列为缺失（二选一组，P1-4b）；两者均无命中仍列为缺失，并在 coverage 中按 optional_missing 展示查询候选 |
| `active_long_query` | 有 `active` 且事务时长 >0 | `status=suspected`；只能说存在活跃长 SQL，不能臆造慢因 |
| `lock_wait` | 存在锁等待信号，且独立 `postgres_lock` 快照已落库并含至少一条 blocked/blocking edge | `status=suspected`；`evidence_ids` 同时引用 activity 与 lock 证据，只能陈述锁等待/直接阻塞者，不能断言阻塞者根因或是否应终止会话。只有 `wait_event_type=Lock`、空/畸形 `blocked_process_id` 或未成功留证时保持 `undetermined` 并列出 `postgres_lock` 缺失 |

**RDS 连接使用率诊断（`rdsconn`）**：匹配 `SYS.RDS + rds083_conn_usage`（含采集层别名 `conn_usage`/`connections`/`connection_usage`），`resource_type=rds` 只提高匹配置信度，不改变证据语义。证据计划中 `metrics` 与 `postgres_activity` 为必需；`postgres_lock`/`postgres_wait_events`/`postgres_top_sql`/`postgres_db_log`/`workload_resolution`/`application_log`/`trace`/`resource_saturation`/`recent_changes`/`k8s_workload_events`/`rds_parameters`/`application_metrics`/`metric_periodicity` 为可选，缺失必须进入 `diagnosis.missing_evidence`，不得伪造。分类 `rds_connection_saturation` 的阈值判定按告警规则 operator 解释，仅 `>`/`>=` 高水位方向可确认连接饱和；`<`/`<=`/`=`/`!=` 或 operator 缺失不会仅凭峰值数值误判。`rds_parameters` 与 `application_metrics` 为可选证据，场景计划声明时由 analyze-alert 一次性链路与 Chat 首轮自动预采：`rds_parameters` 按白名单查询并独立快照；`application_metrics` 仅在 `workload_resolution` 存在无歧义工作负载级解析时自动查询核心连接池/JVM 指标，无工作负载范围保持缺失；`status=ok` 前不进入 ok 证据信封。未取到时平台只能给出缺口，不能推断 max_connections 或连接池配置。

`rdsconn` 的确定性事实包括：连接使用率阈值越限/未越限观测（`/metrics/{i}`）、越限持续型/阵发型模式、14 天逐小时 `metric_periodicity_profile` 周期画像、伴随 CPU/内存/IO/总连接数/活跃连接数上下文、历史会话最新状态分布、idle in transaction 连接持有事实、最多 3 条锁阻塞边、连接来源工作负载解析与 `max_connections` 参数事实。周期画像只回答是否跨日重复/集中在哪些时段，不得重述成告警窗口内的连接饱和越限；hourly 聚合无越限也不能否定短窗峰值。会话分布只代表已保留样本，不外推全实例并发分布；`application_name` 只是客户端自报线索。

| code | 判定 | status | 输出约束 |
| --- | --- | --- | --- |
| `rds_connection_saturation` | 连接使用率指标在窗口内越过告警阈值 | `confirmed` | 只确认“连接使用率已越限”这个状态；连接泄漏、业务流量增长、连接池配置或 `max_connections` 不匹配等驱动因必须保持未定，直到会话、参数、连接池指标、日志或变更证据支撑 |

平台建议不得建议直接终止会话或重启数据库；持续型越限只可在证据确认业务持续增长后讨论容量/参数/连接池调整，阵发型优先关联定时任务、批处理、发布和重试风暴。任何连接池、参数或容量变更只能生成待人工确认的处置计划。analyze-alert 在模型失败、未产出或只剩本地通用摘要时以该分类和平台建议兜底，`recommendation_items.source_id=rdsconn.v1`。

**ECS 主机饱和诊断（`hostsat`，2026-12 ECS 切片）**：匹配 `SYS.ECS`/`AGT.ECS` 下的 `cpu_util`、`cpu_usage`、`mem_util`、`mem_usedPercent`、`disk_util`、`disk_util_inband`、`disk_usedPercent` 告警；指标匹配大小写不敏感，采集层再按 CES 官方混合大小写与 SYS/AGT 归属保守归一化。证据计划中 `metrics` 为必需；`resource_saturation`、`process_metrics`、`metric_periodicity`、`recent_changes` 为可选，未覆盖必须进入 `diagnosis.missing_evidence`。确定性事实包括：告警主指标阈值越限与持续型/阵发型模式、最多 8 条伴随资源测量事实、14 天逐小时周期画像事实，以及按进程合并的最多 5 条进程 CPU/内存峰值事实。伴随带宽/速率/连接数没有跨实例通用容量阈值，平台只陈述测量峰值/最新值与时刻，不得臆造“高/低”；百分比与 IO wait 只使用明确标注的参考水位。分类 `cpu_saturation`/`memory_saturation`/`disk_saturation` 的 `confirmed` 只确认对应资源越限状态及已有统计支持的模式；越限片段统计缺失或不完整时模式必须标为未知，不得默认成持续型或阵发型。负载驱动因（进程/流量/定时任务）必须保持未定；阈值判定按告警规则 operator 解释，只有 `>`/`>=` 高水位方向能触发饱和分类，`<`/`<=`/`=`/`!=` 或 operator 缺失不会仅凭峰值数值被误判为高负载饱和；伴随、进程与周期画像证据不得替代告警主指标参与分类。analyze-alert 在模型失败、未产出或只剩本地通用摘要时以该分类和平台建议兜底，`recommendation_items.source_id=hostsat.v1`；平台建议不得把重启实例作为处置，持续型才可在业务增长确认后讨论容量评估；模式未知时先核对原始采样点与越限片段统计，不得按阵发型或容量不足处理。任何变更只能生成待人工确认的处置计划。

**ELB 告警诊断（`elb`，2026-12 ELB 切片）**：匹配 `SYS.ELB` 命名空间下的 `healthCheckUnhealthy`、`healthCheckRecovery`、`m9_abnormal_servers`、`ma_normal_servers`、`l4_in_bps_usage`、`l4_out_bps_usage`、`l4_con_usage`、`l4_new_con_usage`、`l4_in_pps_usage`、`l4_out_pps_usage`、`l7_qps_usage`、`l7_con_usage` 告警（大小写不敏感，`resource_type=elb` 提高匹配分）。证据计划中 `metrics` 为必需；`resource_saturation`、`metric_periodicity`、`recent_changes`、`application_log`、`trace`、`topology`、`cmdb_topology`、`elb_backend_health` 为可选，未覆盖必须进入 `diagnosis.missing_evidence`，不得伪造（`cmdb_topology` 采集成功时 ELB 的 `topology` 项不再重复计缺失）。**ELB 后端健康明细证据（`elb_backend_health`，2026-12-23）**：按告警标签 `cloud_resource_id/lbaas_instance_id + lbaas_pool_id + account_id/region/project_id` 只读调用华为 ELB v3 `ListListeners/ListPools/ListMembers`，返回命中主机组的 listener/pool、成员 `operating_status`/`reason_code`/地址与端口/实例 ID，并由 CMDB 补齐 `resource_name/resource_status(active|stale|missing)/private_ip/resource_group_name/cluster_name`；确定性事实与根因摘要必须点名异常后端资源、说明资源是否仍存在及用途；`reason_code=CONNECT_FAILED` 仅表示健康检查连接后端失败，不得臆造进程/配置根因。该证据以 `ai.elb_backend_health.v1` 快照落库，支持会话复用与证据详情回放；采集失败按 `missing_evidence` 如实呈现。伴随指标固定为 `m9_abnormal_servers`、`ma_normal_servers`、`l4_in_bps_usage`、`l4_out_bps_usage`、`l4_con_usage`、`l7_qps_usage`、`l7_con_usage` 7 项，全部走 `SYS.ELB`、只保留 `lbaas_instance_id` 维度、偏好 300s，告警主指标按名称剔除不重复采集；L4 实例上 L7 指标无数据点时按覆盖缺口如实表达。事件型指标 `healthCheckUnhealthy`/`healthCheckRecovery` 在 CES 窗口内可能无样本点，事实层只确认告警事件与规则条件存在，不臆造峰值、持续时长或后端数量；数值主指标 `m9_abnormal_servers` 仅在 `>`/`>=` 高水位方向命中阈值时确认异常后端，`ma_normal_servers` 仅在 `<`/`<=` 低水位方向命中时确认无正常后端，其他 operator 或缺失时不误判。确定性分类码：`elb_backend_health_abnormal`（healthCheckUnhealthy / m9_abnormal_servers>0 / ma_normal_servers<=0）、`elb_backend_health_recovered`（healthCheckRecovery）、`elb_bandwidth_saturation`、`elb_connection_saturation`、`elb_qps_saturation`、`elb_packet_rate_saturation`。`confirmed` 只确认告警状态，不确认后端进程/端口、安全组/网络、健康检查配置、节点故障或流量增长等驱动因；伴随指标只陈述测量峰值/最新值与时刻，不得臆造容量阈值或把缺失维度当成正常。平台建议不得直接重启实例或修改负载均衡配置；analyze-alert 在模型失败、未产出或只剩本地通用摘要时以场景分类与平台建议兜底，`recommendation_items.source_id=elb.v1`。应用日志/trace/拓扑按 `EvidencePlan` 声明自动预采（共用场景化观测预采链：无服务候选/工作负载范围、权限拒绝或采集失败时如实进入 `missing_evidence`，不得伪造）。

**通用资源健康事实框架（`ResourceHealthSource`，2026-12-23）**：所有告警分析与 Chat 首轮都必须先回答“被诊断资源是什么（名称/类型/云资源 ID/区域/应用/资源组）、是否仍存在（CMDB active/stale/missing）、是否健康及证据/原因、用途是什么”，不再允许用“原因仍需排查”的泛化套话替代。实现分两层：①通用 CMDB 层对任意场景自动从 `cmdb_topology` 生成告警锚点资源事实（身份/应用/同步状态 active|stale、CMDB 一跳关联资源、stale 关联资源提示）；②任何资源健康证据 payload 只需实现 `evidence.ResourceHealthSource`（返回 `ResourceHealthFinding`：资源标识、存在性、健康状态、原因、用途、Summary、Pointer），通用事实层通过统一类型断言自动拾取并注入所有场景的 `diagnosis.facts`，无需在各场景 facts/装配重复写分支。现有实现为 ELB 的 `elb_backend_health`（云侧 ListListeners/ListPools/ListMembers + CMDB 补齐）；ECS/RDS/CCE/DCS/DMS/EVS/OBS 等后续探针按同一接口接入即可同时获得告警分析与 Chat/巡检复用的资源事实，新增资源类型不再修改通用事实层与各场景装配。

**EVS 告警诊断（`evs`，2026-12 EVS 切片）**：匹配 `SYS.EVS` 命名空间下的事件型指标 `deleteVolume`、`extendVolume`、`resizeVolume`、`attachVolume`、`detachVolume`、`retypeVolume` 与性能指标 `disk_device_write_await`、`disk_device_read_await`（大小写不敏感，`resource_type=evs` 提高匹配分）。证据计划中 `metrics` 为必需；`metric_periodicity`、`recent_changes`、`topology`、`application_log` 为可选并登记对应 gap tool，未覆盖必须进入 `diagnosis.missing_evidence`，不得伪造。事件型指标在 CES 窗口内可能无样本点，事实层只确认告警事件与规则条件存在，不臆造事件次数、持续时长、操作发起人或影响范围；性能指标仅在 `>`/`>=` 高水位方向命中阈值时确认 `evs_disk_io_latency_high`。事件确定性分类码：`evs_volume_delete_event`、`evs_volume_extend_event`、`evs_volume_resize_event`、`evs_volume_attach_event`、`evs_volume_detach_event`、`evs_volume_retype_event`；`confirmed` 只确认事件被规则触发，不确认操作是否符合预期或业务影响。平台建议不得直接删除、卸载或扩容云硬盘；analyze-alert 在模型失败、未产出或只剩本地通用摘要时以场景分类与平台建议兜底，`recommendation_items.source_id=evs.v1`。EVS 事件告警的历史资源关联兜底见 `ops/alert-contract.md` §9.1（`labels.volume_id` 精确匹配 active 资产）。

**DMS 告警诊断（`dms`，2026-12 DMS 切片）**：匹配 `SYS.DMS` 命名空间下的 `current_partitions`、`group_msgs`、`messages_remained`、`topic_messages_remained`、`consumer_messages_remained`、`network_bandwidth_usage` 告警（大小写不敏感，`resource_type=dms` 提高匹配分）。证据计划中 `metrics` 为必需；`resource_saturation`、`metric_periodicity`、`recent_changes`、`application_log`、`trace` 为可选，未覆盖必须进入 `diagnosis.missing_evidence`。伴随指标为上述 6 项（按名称剔除告警主指标），全部走 `SYS.DMS`、只保留 `kafka_instance_id` 维度、偏好 300s；零数据点维度不生成事实也不进入聚合视图，按覆盖缺口如实呈现。确定性事实包括阈值越限/未越限观测、持续型/阵发型模式、伴随测量与 14 天逐小时周期画像；伴随/周期证据不得替代告警主指标分类。高水位方向命中阈值时分类为 `dms_partition_count_high`（current_partitions）、`dms_message_backlog_high`（`group_msgs`/`*_remained`）或 `dms_bandwidth_saturation`（network_bandwidth_usage）；`confirmed` 只确认分区数/消息积压/带宽越限状态，生产突增、消费者故障/变慢、分区倾斜或规格不足等驱动因保持未定。平台建议不得直接删除 Topic、重置消费偏移或重启实例；`recommendation_items.source_id=dms.v1`。

**DCS 告警诊断（`dcs`，2026-12 DCS 切片）**：匹配 `SYS.DCS` 命名空间下的 `memory_usage`、`cpu_usage` 告警（大小写不敏感，`resource_type=dcs` 提高匹配分）。证据计划中 `metrics` 为必需；`resource_saturation`、`metric_periodicity`、`recent_changes`、`application_log`、`trace` 为可选，未覆盖必须进入 `diagnosis.missing_evidence`。伴随指标为 `memory_usage`/`cpu_usage` 中除告警主指标外的另一项，走 `SYS.DCS`、沿用告警标签中的实例/节点维度、偏好 300s；零数据点维度按覆盖缺口如实呈现。高水位方向命中阈值时分类为 `dcs_memory_saturation` 或 `dcs_cpu_saturation`；`confirmed` 只确认内存/CPU 使用率越限状态，key 增长/大 key、TTL/淘汰策略、内存碎片、热点访问、慢命令、连接并发或规格不足等驱动因保持未定。平台建议不得直接清空数据、执行 `FLUSHALL`/`FLUSHDB` 或重启实例；`recommendation_items.source_id=dcs.v1`。

**RDS 实例通用诊断（`rdsinst`，2026-12）**：作为 `SYS.RDS` 兜底场景匹配非长事务/非连接使用率告警（评分低于 `pglongtx`/`rdsconn`，二者优先）。覆盖 `rds039_disk_util`（`rds_disk_saturation`）、`rds001_cpu_util`（`rds_cpu_saturation`）、`rds002_mem_util`（`rds_memory_saturation`）、`rds074_slow_queries`/`slow_sql_five_second`（`rds_slow_query_high`）、`rds073_replication_delay`/`rds046_replication_lag`/`rds046_replication_delay`（`rds_replication_lag_high`）、`rds076_avg_disk_ms_per_write`（`rds_disk_latency_high`）、`rds_mdl_lock_count`（`rds_lock_count_high`）及事件 `DatabaseProcessRestarted`/`instanceDiskFull`/`instanceDiskFullRecovered`/`DBInstanceRecovered`/`faultyDBInstance`/`failover`/`switchover`（事件型指标零样本只确认事件与规则条件，不臆造重启原因/持续时长/影响范围）。证据计划声明 `metrics` 必需，`postgres_activity`/锁/等待事件/Top SQL/`postgres_db_log`/`workload_resolution`/`resource_saturation`/`metric_periodicity`/`recent_changes`/`application_log`/`trace`/`k8s_workload_events`/`rds_parameters`/`application_metrics` 可选并登记 gap tool；伴随指标为 CPU/内存/磁盘/IO/连接使用率/连接数（按名称剔除告警主指标）；`recommendation_items.source_id=rdsinst.v1`，建议禁止直接重启实例、删除数据或改参数。

**ECS 进程异常诊断（`ecsproc`，2026-12）**：匹配 `SYS.ECS`/`AGT.ECS` 的 `proc_zombie_count` 告警；`metrics` 必需，`resource_saturation`/`process_metrics`/`metric_periodicity`/`recent_changes`/`application_log`/`trace` 可选；伴随指标为 SYS CPU/磁盘速率与 AGT 内存/IO wait（只保留 `instance_id` 维度、300s/60s），主指标按名称剔除。高水位命中阈值时分类 `ecs_proc_zombie_high`，只确认存在未回收僵尸进程，父进程/应用进程管理/PID 1 回收异常等驱动因保持未定；`source_id=ecsproc.v1`，建议不得直接 kill 进程或重启实例。

**OBS 告警诊断（`obs`，2026-12）**：匹配 `SYS.OBS` 告警作为兜底；事件型指标 `setBucketPolicy`/`setBucketACL`/`deleteBucket`/`createBucket` 零样本只确认事件存在（`obs_bucket_policy_event`/`obs_bucket_acl_event`/`obs_bucket_delete_event`/`obs_bucket_create_event`），`request_put_size_le_1MB_latency` 高水位命中分类 `obs_put_latency_high`；`metrics` 必需，`metric_periodicity`/`recent_changes`/`application_log` 可选；`source_id=obs.v1`，建议不得直接删除桶或修改桶策略/ACL。

**跨场景自动预采（2026-12 补齐）**：analyze-alert 与 Chat 首轮统一按场景 `EvidencePlan` 声明自动预采 `application_log`/`trace`/`topology`（场景计划声明且端口已配置时；服务候选来自 CMDB 依赖/别名解析——支持云资源锚点与已关联应用锚点 `observability_service_names`/应用名+告警应用名兜底；无候选或权限拒绝/采集失败返回 skipped/denied 且不进 ok 信封，保持 `missing_evidence`）。非 RDS 场景调用链使用 `ServiceScope` 服务/工作负载级检索（`server_address_match=service_scope`，不依赖实例私网 IP）；工作负载锚定零命中时日志/调用链尝试 `k8s.pod.name` Pod 级属性回退检索，条目/span 分别标记 `matched_pod`/`source_pod`。`rds_parameters` 在场景计划声明时由 analyze-alert 一次性自动查询（白名单参数全量，实例坐标由告警/资源推导），`application_metrics` 在有 `workload_resolution` 无歧义工作负载级证据时自动查询核心白名单指标（hikaricp active/pending/max、druid active、jvm live threads；无工作负载范围保持缺失）；两类证据独立快照、进入 payload/user prompt 与证据引用；`rds_parameters`/`application_metrics` 仅 `status=ok` 时才从 `missing_evidence` 消除。拓扑证据复用 `topology.get` 查询结果节点/边白名单；自动预采工具同样经过工具权限校验（analyze 用 `app:ai.analysis:analyze`，Chat 用工具权限校验）。

**CMDB 资源关系证据注入（`cmdb_topology`，2026-12 第三段）**：与 observability 服务调用拓扑 `topology` 区分，所有场景（generic 及既有场景包）在 `EvidencePlan` 中声明可选证据类型 `cmdb_topology`，analyze-alert 与 Chat 首轮自动采集。资产侧读取面以告警 CMDB `resource_id` 或 `cloud_resource_id + account_id (+region/cloud_resource_type)` 解析锚点资源，资源未登记/歧义时可在存在非 `cloud-*` 业务应用时回退应用锚点；返回一跳 CMDB 关系（持久化 `manual`/`cloud_sync`/`ai_auto`/`inferred`/`ai_weave` 边与云同步字段派生边，权威去重与拓扑页同源），并逐资源执行对象级数据范围校验。消费门禁沿用信任分级：`trust_level=T0`（hypothesis）边排除并计入 `excluded_hypothesis_edges` 与 limitation `cmdb_topology_hypothesis_excluded`；`T1+` 边进入证据，每条边携带 `source_resource_id/source_name/target_resource_id/target_name/relation_type/origin/trust_level/evidence_refs/ai_run_id/confidence/reasoning_summary`；节点携带资源业务 ID、名称、应用、云类型/云 ID/区域、`sync_status`、`source`、`trust_level` 与锚点标记。图上限默认 20 节点/30 边（硬顶 50/100），超限置 `truncated=true` 并写 limitation；无关系时仍为 ok 并写 `cmdb_relation_missing`（不得解释为“已确认无依赖”）；stale 节点保留并标注 `cmdb_topology_stale_resources_present`。证据以独立快照 `ai.cmdb_topology.v1` 落库（`evidence_type=cmdb_topology`，payload 含节点/边溯源字段），落库失败 fail-closed 清空证据；观察观测工具码为 `evidence.cmdb_topology`，Prompt 要求 T3/T4 才可按已验证事实表述，T1/T2 必须标注“未验证/待确认”，且 `evidence_refs/ai_run_id` 是关系溯源字段、不得改写成 `(ev-...)` 本轮证据引用。

**结构化推断与 pointer 校验（首版）**：`diagnosis.inferences` 是独立于事实/假设的分析推断数组，元素为 `statement/confidence/evidence[]`；`confidence` 只使用 `low/medium/high` 校准标签，不是概率。每个证据锚点为 `{evidence_id,pointer}`，pointer 是 JSON Pointer 子集（对象字段与数组数字下标，支持 `~0/~1` 转义，不支持通配符/表达式/根路径）。服务端按本轮定稿内存 payload 校验 facts/inferences 的 evidence_id、`status=ok` 与 pointer 结构真实性；结构化对象任一必需锚点无效时整条剔除并计入 `answer_validation`，不做半句清洗。该校验只证明引用位置真实存在，不证明自然语言语义已经被完全验证。平台为 postgres 长事务分类生成确定性 inference；模型也可在顶层输出 `inferences`，服务端校验/重试后合并进 `diagnosis.inferences`，模型不能直接输出或伪造 diagnosis。前端固定展示“分析推断与置信度”分区。

`confirmed` 仅表示 RDS 历史会话直接支持的诊断分类，不表示已经人工确认应用代码级最终根因；空闲长事务仍须明确“应用原因未定”。`Client/ClientRead` 只表示数据库等待客户端下一命令，不得解释为锁等待。postgres 场景事实由六部分组成：告警快照事实、指标事实（阈值比较或 first/peak/last 统计）、**最多 6 条**会话事实（v2 优先锚定与该 pid 分类优先级一致的代表状态转移；只有代表状态就是最后采样时才指 `last_sample`）、**最多 3 条**锁阻塞 edge 事实（`evidence_id` 为独立 lock 快照、pointer 为 `/edges/{i}`）、**最多 3 条**与这些会话 Query ID 匹配的 Top SQL 脱敏摘要（不匹配的 Top SQL 不进入诊断事实），以及慢日志/错误日志事实（`evidence_id` 为独立 db log 快照；慢日志最多 3 条、pointer `/slow_logs/{i}`，错误日志最多 3 条、pointer `/error_logs/{i}`；错误日志事实引用确定性 `error_class` 与脱敏摘要，不引用原文）和应用日志事实（`evidence_id` 为独立 application log 快照，pointer `/entries/{i}`，ERROR/WARN/FATAL 优先，最多 3 条）。分类按 `lock_wait` → `idle_in_transaction` → `active_long_query` → `undetermined` 优先级判定，命中即停止；未达到 `lock_wait` 留证门槛的锁信号只列为缺失证据/假设，不覆盖其他有直接证据的分类。`diagnosis` 的分类、事实、假设和缺失项由服务端生成；模型输出里的 `diagnosis` 字段在解析时被忽略重建，重放时保留首次结构。summary/recommendations 优先使用模型叙述，但 PostgreSQL 长事务场景必须显式引用本轮快照中的具体事实（会话数量/时长、application_name、Query ID 或脱敏 SQL）；无事实锚点、字段缺失或模型失败时由平台模板兜底，模板版本为 `postgres-long-transaction.v2`。兜底模板必须带上会话数量、最长事务时长、样本 application/database/最后脱敏 SQL/Query ID/client 等已留证事实；空闲事务建议必须是可检查项（连接池 autoCommit、事务提交/回滚、连接归还路径、statement_timeout 设置位置），不能只写空泛的“去核对”。

**服务端回答引用校验（P0-3，2026-11-29 起）**：模型输出文本字段中的 `ev-<uuid>` 引用必须属于本次运行且 `status=ok`。校验失败写审计 `action=answer_validation`（payload 只含 `violation_count/fields/unknown_ids/failed_ids/strategy` 等与业务 ID，不含原文或完整 Prompt）。已知边界：非 UUID 格式的 `ev-` 文本不视为证据引用；pointer 校验覆盖模型顶层 inferences 与最终 diagnosis 中的 facts/inferences 结构化锚点。违规处理按通道分治：

- **analyze-alert（结构化 JSON 信封，语义不变）**：服务端先把无效/失败证据 ID 与本次可用 ok 证据 ID 作为 `validation_feedback` 追加到同一份输入，要求模型重新输出完整最终 answer JSON；**只重试一次**。重试输出通过同一校验则采用重试结果；重试失败、输出非法或仍违规时回退到首次输出的服务端清洗版：证据分区行整行剔除，其余文本原位替换为 `〈无效证据引用已移除〉`，并在 uncertainties 追加"模型部分证据引用未通过服务端校验"说明。审计 payload 含 `retry_outcome`（`passed/failed/skipped_budget`）。该重试与 provider 传输层 429/5xx 重试相互独立。
- **chat（v2 自由文本，批次 4.2 起）**：无重答机制——模型重试依赖 JSON 信封的完整性约束，自由文本重答无法保证不丢正文，故 chat 通道只执行服务端清洗（同一清洗规则：证据分区行整行剔除，其余文本原位替换），`validation_retried` / `validation_retry` / `retry_outcome` 审计键在 chat 通道退役。正文中的低可信归属措辞护栏（trust wording）在共享收尾链路对全部 chat 回答生效，随校验结果一同写入审计 payload 的 `trust_wording_violations` / `trust_wording_names`。

真实账号验收：`scripts/e2e-postgres-history.ps1 -AlertId <long-transaction-alert-id>`，使用告警现有云账号和 mock 模型，验证 `postgres.activity.query` 返回状态、证据 ID、根因状态和事实；若真实窗口命中 `lock_wait`，脚本同时校验独立 `postgres_lock` 证据引用与 `/edges/{i}` 事实，且缺失 `postgres_lock` 时不得输出 `lock_wait`。权限不足必须显式失败，不伪造成功。

### 10.22 Prompt 输入/输出预算与自动裁剪（migration 0064/0065）

多轮对话的历史、工具观测、记忆/知识与图片都会进入单次模型请求；本能力在**请求发出前**按 token 预算估算并自动裁剪输入，同时为每次 `chat/completions` 请求下发输出上限 `max_tokens`。

- 配置：
  - `ai_provider.context_window_tokens`（INTEGER，默认 `0`）：类型 b 模型的上下文窗口；`0` 表示未配置。写接口允许 `0` 或 `≥1024`，负值/过小值返回 `INVALID_ARGUMENT`。
  - `ai_provider.max_output_tokens`（INTEGER，默认 `0`）：单次输出上限；`0` 表示未配置。写接口允许 `0` 或 `≥256`，且配置窗口时必须小于窗口。
  - `ai.chat_prompt_token_budget`（默认 `32768`）：全局输入预算，环境变量 `AIOPS_AI__CHAT_PROMPT_TOKEN_BUDGET` 可覆盖；仅在 provider 未配置窗口时生效。
  - `ai.chat_max_output_tokens`（默认 `4096`）：全局输出上限，环境变量 `AIOPS_AI__CHAT_MAX_OUTPUT_TOKENS` 可覆盖；provider 未配置 `max_output_tokens` 时使用。
- 预算规则：
  - 输出上限 = provider `max_output_tokens`，未配置时用全局默认；配置了窗口时再按 `窗口/2` 封顶，保证输入至少保留一半窗口。
  - 输入预算：provider 配置了窗口时 = `模型窗口 - 输出上限`（覆盖全局）；未配置窗口时 = 全局输入预算。
  - 输出上限通过请求体 `max_tokens` 下发，作用于对话（同步/流式/Agent Loop 各轮）与 `/api/ai/analyze-alert` 的模型调用；输入裁剪只作用于 AI 助手对话。
- 估算口径：保守按 UTF-8 **3 字节 ≈ 1 token** 估算 system + user prompt；每张图片额外按 **1600 token** 计入，防止图片消息绕过文本预算。估算不追求精确，宁多勿少。
- 裁剪顺序（只在超预算时触发，每轮 Agent Loop 调用前重新估算）：
  1. 从**最旧**开始逐条丢弃历史消息；
  2. 指标证据丢弃逐点 `points`，仅保留统计，并标记 `points_stripped=true`；
  3. 按工具优先级逐条丢弃观测（数值越小越先丢，未登记工具视为 priority 0 最先丢；批次 L1 起内置只读工具全部入表（批次 L5h 起 25 个），与 `chatObservationKeepRank` 一一对应；提议工具 `execution.tasks.propose` 的结果观测另登记 rank 85——低于告警本体 90、高于一般取数证据）：
     - T1 上下文/inventory 类（可再派生的方位信息，诊断内容最低，最先裁剪）：`accounts.list` → `runbooks.list` → `assets.get` → `resource.analyze` → `workload.resolve` → `resources.list` → `topology.get` → `cmdb.topology.get`；
     - T2 配置/规则证据类：`rds.backup.query` → `rds.parameters.query` → `alert.rules.list`；
     - T3 关联与泛化搜索证据类：`changes.list` → `changes.query` → `traces.search` → `logs.search`；
     - T4 定点诊断证据类（遥测/取证，与证据完备性目标直接相关，最后裁剪）：`alert.rules.health` → `trace.query` → `app.metrics.query` → `postgres.db_log.query` → `logs.query` → `alert.cluster.analyze` → `postgres.activity.query` → `postgres.session.lifecycle` → `metrics.query` → `alarm.analyze`（告警本体，最末）。
     定级原则：直接诊断证据（遥测/取证）> 关联证据（变更/泛查）> 配置/规则证据 > 上下文 inventory；同类内定点对象级高于泛化搜索。原 9 个工具相对顺序不变。`app.metrics.query` 较初版文档位置上调至 T4——应用级指标是遥测证据而非配置类；P1-5/P1-6/J5 工具是缺口补查工具，出现时通常正在填补真实证据缺口，不得先于上下文类被裁（修复前它们全部落入 priority 0 最先被裁，与证据完备性目标相悖，批次 L1 登记修复）。**后续新增内置只读工具（如 2026-12-23 的 `cmdb.topology.get`、rank 34，`alert.cluster.analyze`、rank 68）必须同批加入本表与代码优先级表**，否则按未登记最先丢处理；
  4. 逐条丢弃历史案例记忆；
  5. 仍超预算：`status=degraded`、`degraded_reason=prompt_budget_exceeded`，**不调用模型**，保留已获取的 observations 作为证据，并在 `uncertainties` 提示缩小范围/缩短窗口/减少附图。
- 裁剪只影响本轮送入模型的 prompt，不回写、不删除已落库证据；审计 `chat_message` payload 新增 `prompt_tokens_est`（裁剪后估算值）、`prompt_token_budget`（本轮输入预算）、`prompt_output_limit`（本轮 `max_tokens`）、`prompt_trims`（如 `dropped_history:2`、`stripped_metric_points`、`dropped_observations:1`）。
- 输出超限仍按既有 `finish_reason=length/max_tokens` 语义处理：`status=incomplete`、`incomplete_reason=output_truncated`，重试不会绕过该上限。
- 数据范围与权限语义不变：被裁剪的观测仍在 `tool_calls` 与工具审计中可见。
- 验证：`internal/ai/application/chat_prompt_budget_test.go` 覆盖估算、历史裁剪、points 裁剪、观测/记忆裁剪、输入/输出预算、预算不足降级与 provider 窗口覆盖；`internal/ai/toolgateway/chat_client_test.go`/`chat_completion_test.go` 覆盖同步/流式/分析请求的 `max_tokens` 下发与窗口封顶；`provider_service_test.go` 覆盖两个字段的写库与运行时透传；`pkg/config/config_test.go` 覆盖默认预算。

### 10.23 告警触发主动证据采集（migration 0066/0067，P1-2）

**触发模型**：告警接入（Alertmanager webhook）创建 firing 告警或恢复后再次触发（occurrence 递增）时，经 `IngestService` 触发钩子异步入队证据采集作业；接入路径本身同步返回，采集失败不影响告警入库。

**适用范围**：由告警所选场景的 `EvidencePlan` 是否声明 `postgres_activity` 判定。当前支持 RDS for PostgreSQL 长事务告警（`pglongtx`：`SYS.RDS + oldest_transaction_duration`）与 RDS 连接使用率告警（`rdsconn`：`SYS.RDS + rds083_conn_usage` 及采集层别名）；采集器 `postgres_activity.v2` 抓取数据库活动会话现场，定稿为 `ai.postgres_activity.v2` 生命周期快照；同时 best-effort 冻结并采集同一告警指标快照，用真实破限片段划分会话轮次（取全量点降采样前生成的 `breach_episode_windows`；指标采集失败只退回 `evidence_window_fallback`）。Top SQL、等待事件与锁信号分别派生 `postgres_top_sql`、`postgres_wait_events`、`postgres_lock` 独立快照。其他告警类型不入队。

**作业语义（`ai_evidence_collect_job`，migration 0067）**：

| 语义 | 行为 |
|------|------|
| 幂等键 | `alert_id:lifecycle_seq:occurrence_count:collector_version:timing`，唯一约束防重复通知重复入队 |
| 频率限制 | 存在同告警同采集器 active 作业，或冷却期（默认 15min）内已完成，新批次直接落 `skipped` 终态行，不消耗数据库连接 |
| 查询冻结 | enqueue 时把账号/区域/平台资源 ID/云实例/时间窗冻结进 `query_params`；postgres v2 作业同时冻结同窗指标查询（用于轮次推导），告警后续变更不污染现场语义。旧的裸 PostgreSQL 查询作业仍可按兼容格式解码执行，但历史行可能缺少资源 ID |
| 平台身份 | 采集以空 userID 调用（跳过用户数据范围校验），目标完全由冻结查询限定 |
| 失败语义 | 采集错误落证据快照 `status=error`（可追踪），作业管道仍转 `done`；作业级基础设施失败转 `failed` |
| 崩溃自愈 | worker 启动时把超时 `running` 作业收割为 `failed`（worker_restart） |

**证据关联**：采集产出的 activity 证据以 `relation=context` 关联到告警（migration 0066 `obs_evidence_link`）；同次采集落库的指标快照，以及派生的独立 `postgres_lock`/`postgres_top_sql`/`postgres_wait_events`/`postgres_db_log`/`workload_resolution`/`application_log`/`trace`/`k8s_workload_events` 快照，也以同一 `context` 语义关联告警。区别于对话诊断的 `supporting` 语义。

**恢复补记**：外部 resolved 或人工 recover 使告警进入 recovered 后，同一作业表以 `collector=metrics_recovery.v1`、`timing=recovery` 幂等入队指标补记；worker 只采集该告警指标快照并以 `context` 关联告警，不采集 PostgreSQL 现场，避免把恢复后的数据库状态伪装成告警时状态。补记查询窗口以业务 `recovered_at` 为结束基准（最多延伸到恢复后 10 分钟且不超过入队当前时间），因此人工 recover 不会因未更新 `last_seen_at` 而错误沿用旧的 firing 窗口。人工 recover 与外部 resolved 共用同一幂等键和频率限制；补记入队是 best-effort，失败或 panic 不影响告警恢复状态流转。人工 recover 只代表用户在平台确认恢复，不额外证明外部系统真实恢复。

**与交互式诊断的关系**：告警触发采集是"现场快照"，先于任何人工打开对话；用户之后在会话中诊断同一告警时，对话链路的按需采集独立进行（互不替代）。

#### 10.23.1 回答页手动补充采集（design §5.6）

`POST /api/ai/chat/sessions/:session_id/evidence/recollect` 是回答页“补充采集”入口。路由要求 `app:ai:chat` 且会话归属当前用户；application 层再校验 `postgres.activity.query` 工具权限、会话未归档、告警对象数据范围和场景适用性。请求体只允许：

```json
{"collector":"postgres_activity","message_id":"assistant-message-id"}
```

`collector` 缺省为 `postgres_activity`；v1 不接受 SQL、命令、连接地址、任意实例或其他 collector。场景适用性按 `EvidencePlan` 判定（当前 `pglongtx`/`rdsconn`），非长事务但声明该证据需求的 RDS 连接使用率告警同样可以补采。`message_id` 可选，必须属于同一会话的 assistant 回答，仅用于证据关联/审计锚点。成功或采集业务状态返回：

```json
{
  "collector":"postgres_activity",
  "status":"ok|error|skipped|permission_denied|unsupported",
  "evidence_ids":["ev-..."],
  "activity_evidence_id":"ev-...",
  "lock_evidence_id":"ev-...",
  "top_sql_evidence_id":"ev-...",
  "wait_events_evidence_id":"ev-...",
  "db_log_evidence_id":"ev-...",
  "application_log_evidence_id":"ev-...",
  "workload_resolution_evidence_id":"ev-...",
  "trace_evidence_id":"ev-...",
  "k8s_workload_events_evidence_id":"ev-...",
  "collected_at":1767225600,
  "trace_id":"...",
  "collection_timing":"ai_query",
  "current_state_warning":"本次为 AI 查询补采，代表补采执行时刻附近的历史窗口，不能冒充告警发生时现场。"
}
```

工具权限不足返回 403；采集器自身失败仍返回业务 `status/error/reason`。手动补采 v1 只执行 PostgreSQL 现场采集，不额外调用 `metrics.query` 或自动复用会话旧指标；因此这次 activity 的 `session_rounds` 通常显式退化为 `evidence_window_fallback`，不得解释为真实指标破限轮次。每次调用写 `tool_invoke` 审计，payload 含 `manual_recollect=true`、`timing=ai_query`、状态与证据 ID，不含凭据或 SQL。已落库证据以 `relation=context` 关联告警、会话和可选 assistant 消息；下一轮诊断重新采集/引用证据时才按实际支撑关系产生 `supporting` 关联。

**已登记边界**：频率检查与入队间存在并发窗口，极端下可能多采一次（dedup 幂等兜底，多采无害）；~~直连数据库采集（非 RDS API）仍待后续切片~~ **已落地（P2-2，migration 0105）**：告警触发链固定模板只读直连采集，默认关闭、安全模型见 §10.31。覆盖度 profile 已在交互式诊断落地；告警触发后台采集覆盖 PostgreSQL 现场、Top SQL/等待事件/锁独立快照和同一告警指标快照，恢复后另做指标补记，但不批量预采伴随资源指标。慢日志/错误日志采集位于历史会话成功之后：会话查询失败（权限/超时）时本轮不再尝试日志采集，日志证据随之缺失——RDS 只读权限通常整组授予，该顺序对真实覆盖率影响有限；日志采集在会话/等待事件/Top SQL 之后执行，共享同一超时预算，前置查询耗尽 deadline 时日志查询会以 timeout 失败并记入 `collection_errors`。

### 10.24 建议来源标注与回放审计锚点（P0-3 切片 5，design §5.3/§5.4/§5.7）

**recommendation_items**：回答与 analyze-alert 响应在既有 `recommendations` 字符串数组之外，新增可选结构化数组：

```json
"recommendation_items": [
  {"statement": "按会话 Query ID……", "source_type": "platform_rule", "source_id": "postgres-long-transaction.v2"}
]
```

- `recommendation_items` 与 `recommendations` **逐条同序对应**；`statement` 必须等于同下标建议文本。
- `source_type` 当前取值：
  - `platform_rule`：平台诊断模板生成，`source_id` 为模板版本（如 `postgres-long-transaction.v2`、`rdsconn.v1`、`hostsat.v1`、`elb.v1`、`evs.v1`、`dms.v1`、`dcs.v1`）；
  - `evidence`：建议显式引用本次运行 `status=ok` 的 `ev-<uuid>`，`source_id` 为第一个有效证据 ID；
  - `knowledge_item`：建议显式引用本轮注入知识条目的 item_id，`source_id` 为该条目 ID；
  - `general_practice`：建议没有可核验的证据或知识锚点，只能按通用运维实践理解，`source_id` 为空。
- 服务端不做语义相似度猜测：仅因文字与知识内容相似不会标注 `knowledge_item`，避免伪造归因；模型若使用知识，必须在建议文本中显式携带注入附录提供的 item_id。
- 当一条建议同时含证据和知识条目时，v1 优先标注第一个有效证据；`RecommendationItem` 当前只有单一来源字段，不能表达多来源组合。
- `recommendations` 扁平数组契约不变，前端继续按字符串渲染；items 是平级增补视图。
- 持久化 Chat 回答重放时必须保留合法 items 与 `analysis` 元数据；若历史数据 items 数量/语句与 `recommendations` 错位或 source_type 未知，服务端重放时丢弃 items，而不是尝试重新推断。模型生成路径始终忽略模型自带的 `recommendation_items/analysis` 字段，来源标注只能由服务端生成。

**回放审计锚点**：`ai_chat_message` 与 analyze 审计 payload 新增 `evidence` 字段——本轮全部证据的 `[{evidence_id, status}]` 清单（含 ok 与失败证据）。回放时按 evidence_id 反查快照并校验 `payload_hash`；hash 留存于证据行（0060），审计不复制 payload（design §5.7 "不要求在审计表复制完整 Prompt/证据"）。


### 10.25 历史消息向前翻页（2026-12-07，第二波 slice 4）

`GET /api/ai/chat/sessions/:session_id/messages?before=<message_id>&limit=<n>` — 会话详情 200 条窗口之外的更早历史分页读取。

- 权限：复用 `app:ai:chat`；归属校验与详情一致（跨用户 403，不存在 404）。
- 游标：`before` 为本页最早一条的 `message_id`；缺省为尾页（等价最近 n 条）。游标不存在/不属于该会话时按空集处理（返回空页、`has_more=false`），不报错——历史可能已被删除会话之外的运维操作清理，翻页不应硬失败。
- `limit` 默认 50、上限 100（窗口保持小页以控制 data URL 附图体积）；超出范围回落 50。
- 响应 `{ messages[], has_more }`：消息按时间升序；`has_more=true` 时可继续以本页最早一条为游标翻取。服务端取 `limit+1` 条探测余量后裁剪，不多暴露总数。
- 前端语义：生成中禁止翻页（避免与流式收尾回读交错覆盖）；本地乐观消息（`local-*`）不作游标；返回前插并去重。

### 10.25.0 根因人工确认通道（批次 W10c，P0-3 遗留落地）

- `POST /api/ai/alerts/:alert_id/root-cause-confirmations`：人工确认根因。请求体 `root_cause_code`/`root_cause_statement`（至少其一非空——确认"根因未定"即 `code=undetermined` 也是有效治理结论）、`evidence_refs`（诊断引用的证据 ID 快照）、`note`（≤512 字符）。响应为确认记录。
- `GET /api/ai/alerts/:alert_id/root-cause-confirmations`：按告警列出确认记录，`include_revoked=true` 时含已撤销；默认仅 active。
- `POST /api/ai/root-cause-confirmations/:confirmation_id/revoke`：撤销确认（重复撤销幂等成功）。
- 权限：复用 `app:ai:chat`（确认是 AI 分析治理工作流动作，不引入新权限码）；**数据范围由 application 层经 AlertReader 强制校验**——只能确认/查看自己可见告警的根因确认。
- 语义边界（防混淆，必须遵守）：
  - 诊断结构中的 `root_cause.status` 三态（`undetermined/suspected/confirmed`）**属证据自动分类**，人工确认**不回写**该状态机；两者是独立治理维度。
  - 确认记录是**快照语义**：记录确认时的根因内容；告警再分析产出新诊断不回写既有确认。
  - 审计动作：`rc_confirmation_confirm`/`rc_confirmation_revoke`（ResourceType=`ai`）。
- 落库：migration 0091 `ai_root_cause_confirmation`；表注释与字段命名见迁移文件。
- 前端挂载（已落地）：告警 AI 分析弹窗与 chat 会话级面板两处复用同一 `RootCauseConfirmPanel` 组件。chat 路径会话级挂载（批次 W10c 收官 89ecb3f7）：`session.context.alert_id` 存在时渲染（GET session 详情回传 context，历史会话恢复同样可用）；快照表单预取最新一条带诊断的 assistant 消息 `diagnosis.root_cause`，无诊断时留空由人手填。

### 10.25.1 进程级指标采集评估（批次 W10b 评估结论，2026-12）

计划要求"评估华为云真实可采集面，不可行项如实登记"。评估结论：

**RDS 进程级证据：不可行（登记为永久缺失）**。RDS 是托管服务，用户无法安装监控 Agent，CES `SYS.RDS` 命名空间只提供实例级指标（CPU/内存/连接数/磁盘），无进程粒度。`process_metrics` 对 RDS 主体将恒为缺失证据——这是平台边界而非缺口。

**ECS 进程级证据：理论可采但实施链路复杂，且关键行为无法在 dev 环境实测校准**：

- 可采集面：`AGT.ECS` 命名空间进程监控指标（`proc_pHashId_cpu`/`proc_pHashId_mem`/`proc_pHashId_file`，1 分钟粒度），前提为 ECS 已安装 CES Agent。
- **指标名内嵌哈希**：pHashId 是"进程名+进程 ID"的 md5，直接嵌入指标名（如 `proc_<md5>_cpu`）——不存在固定指标名可查，须先经指标清单接口发现 `proc_*` 指标族，再逐进程查询。
- **哈希反解需第二 API**：hash → 原始进程名须调用 `ListAgentDimensionInfo`（`dim_name=proc`）——新外部端点，其行为（分页/缓存一致性/大小写约束）未经真实实例实测。
- **自定义进程监控 16 进程上限**：Agent 只采集用户最先配置的 16 个进程——负载驱动进程可能根本不在采集集中，证据阴性不等于无高负载进程（语义陷阱，消费侧必须显式告知）。
- 三重外部行为（指标族发现/逐进程序列/哈希反解）均未经实测。按项目"未实测前不臆造"纪律，**实施推迟到可接入真实实例校准时**，与 W9e trace 证据同一前置。

**当前状态（批次 X6 更新）**：`process_metrics` 已实现为 **config-gated 采集链路**（`ai.process_metrics_enabled`，**默认关闭**——未经真实实例实测校准的能力不默认可用）。原"实施推迟"结论以可校准前置保留：下方登记的行为假设仍未实测，启用即视为接受该风险。

#### 10.25.1.1 进程级指标采集链路（批次 X6 实现）

**链路**：hostsat 场景 ECS 告警 → `ListMetrics`（`namespace=AGT.ECS` + `dim.0=instance_id` 过滤）发现 `proc_<md5>_cpu|mem|file` 指标族 → `ListAgentDimensionInfo`（`dim_name=proc`）反解 hash → 按 hash 字典序稳定排序后取 top-5 进程，逐进程复用既有指标证据链采集 cpu/mem 序列（查询只保留 `instance_id` 维度、偏好 60s agent 粒度；证据持久化/审计/账号数据范围预检随既有链路生效）→ 与伴随饱和度聚合并列注入模型输入（共享一份预算，合并后二次裁剪）。

**语义与诚实边界**：

- **16 进程上限陷阱写入证据元数据**：每条进程观测携带 `agent_process_cap=16`——agent 只采集用户最先配置的 16 个进程，**阴性证据不等于无高负载进程**；消费侧（模型 prompt/缺失推导）必须显式保留该语义。
- **origin_value 原样呈现不解析**：其格式官方文档仅约束 1-1024 字符，未文档化结构；未反解的进程降级为 hash 标识（`process_resolved=false`）——agent 维度索引时滞是文档承认的行为，不放大为整体失败。
- **top-5 截断**：进程数可至 16，全量采集会炸开模型输入预算；发现结果按 hash 字典序稳定排序后截断，避免同一实例重复诊断采集不同子集；截断观测携带 `process_topn_truncated=true`。
- **file 方面首版不采集**：打开文件数 Linux-only 且诊断价值次于 cpu/mem；发现仍记录其可用性。
- **hash 反解首版不缓存**：官方建议按 `instance_id+dim_value` 缓存；当前无状态逐 hash 查询，重复诊断会重新反解（top-5 上限控制请求量），后续可单独做缓存优化。
- **RDS 进程级证据维持永久缺失**（托管实例无 agent）——本链路仅 ECS，非 ECS 命名空间/缺 `instance_id` 直接跳过。
- **仅 AKSK 认证**：agency 不支持进程发现（与指标查询边界一致）。

**未经实测校准的行为假设（fixture 钉住文档形状，真实实例校准前不得视为已验证）**：

1. `ListMetrics` 经 dim 过滤后是否逐实例返回有数据的 `proc_*` 指标（文档暗示与资源数据缓存关联，未明示逐实例语义）；
2. `ListAgentDimensionInfo` 的 `origin_value` 实际格式（进程名+PID 布局）；
3. hash 反解与指标族的时滞一致性（agent 上报 vs 维度索引）。

**测试边界**：客户端 fixture 测试钉住文档响应形状（指标名解析/按 hash 聚合/ListMetrics marker 分页/反解原样映射/空清单语义）；编排测试覆盖逐进程序列派生/实例级维度与 60s 粒度/快照独立持久化/16 进程上限元数据/topN 截断/非 ECS 跳过。adapter 发现闭环为薄编排（类型安全编译期保证），未单测——登记为已知测试边界。

### 10.26 变更源证据（recent_changes，批次 W10a；步骤 13 扩展）

诊断 EvidencePlan 中 generic 场景声明的 `recent_changes` 需求自本批次起由采集编排接入，解除"变更源未接入"恒缺失。

**步骤 13 扩展（2026-12-31，ops/ai-contract.md §10.26 先改后码）**：

- **数据来源**：变更单 + 发版事件（`change_release_event`，步骤 12.2）双源；同一发布两边都有时按 `change_id` 合并（保留变更单条目并补发版字段，不重复列出）。
- **关联分级（每条结果标注 `association`，回答措辞按此约束）**：

  | association | 含义 | 回答口径 |
  | --- | --- | --- |
  | `same_application` | 同一应用（变更单 application_id、发版的 application_id 或工作负载归属应用一致） | 可作为直接相关的变更 |
  | `same_resource` | 变更单 `resource_ids` 含告警资源，或发版工作负载资源就是告警资源（服务名/资源名精确命中） | 可作为直接相关的变更 |
  | `dependency` | 变更/发版所属应用在告警应用/资源的上下游应用集合内，或发版服务资源通过 CMDB `depends_on` 指向告警资源 | 必须表述为“依赖它的 X 服务发过版” |
  | `time_only` | 仅时间接近（同环境发版，窗口内） | **必须写“未确认是否相关”** |

- **窗口**：默认告警**首次发生时间**（故障开始）前 24 小时，结束点=首次发生时间（之后的变更不算原因）；分析窗口可放宽至最多 72 小时（硬上限），不会超过故障开始时间。
- **time_only**：最多 10 条，只包含**同环境**（发版 environment 非空且与告警环境一致）的发版；不足时如实空。发版环境未知（空）不纳入 time_only（不猜测同环境）。
- **查询失败 vs 零结果**：变更单或发版事件任一查询失败 → `status=error`（`reason=change query failed` / `release event query failed`）；两侧均成功且无命中才是 `ok` + 空列表（可说“没有变更”）。发版新鲜度 `stale=true` 或最近成功时间超过 10 分钟时，`notes`/`release_stale=true` 提示“发版数据可能不完整”，不得表述为“没有发版”。
- **权限**：按当前用户的数据范围逐条过滤（对象属性取变更 `owner_id`/环境/集群/业务线、发版环境/命名空间/集群；由 identity 统一授权服务判定），看不到的条目静默过滤，不返回其数量、不提示存在。查询/授权失败返回 error，不伪装为空。
- **字段**：每条含 `source`（`change_order`/`release_event`/`change_order+release_event`）、`association`、`related_application_id/name`（dependency 时给出应用）、`service_name`、`environment`、`images_before/images_after`（发版）、`operator_name`、`change_id`；发版条目 `title` 为“服务名 发版类型”。`version` 变更单沿用原字段，发版条目由镜像列表末段提供。
- `changes.list` 工具同样返回 `release_events` 数组（字段同发版条目 + `*_local` 时间）并应用同一数据范围逐条过滤与新鲜度提示；`changes` 数组保持原字段并新增 `release_events` / `release_stale` / `release_last_success_at`。
- **发版观测快照（2026-12-31，ops/change-contract.md §7.2）**：发版事件条目新增可选 `observation`（裁剪后）：`health_status`、`observed_at`、副本 `desired/ready/unavailable`、`failed_reason`、异常优先的 `pods`（phase/ready/restart_count/containers 的 waiting/exitCode/reason/message）、`events`（Warning 优先截断）、`logs`（脱敏日志尾部，最多 3 条，单条 ≤1200 字节）、`images`（SWR tag digest/size/updated/`tag_overwritten`）。观测读取失败不影响变更证据本身（字段缺省即可）；诊断事实层由 `buildReleaseHealthFacts` 确定性产出“发版时间 → 工作负载/Pod 健康与 exitCode → 日志末行 → K8s Warning 事件 → SWR tag 时间”事实与“时间相关线索”（必须表述为相关线索，不得当成已证实因果），并同时消费 `k8s_workload_events` 中的 Pod 健康。

**采集语义**：

- **两条路径门控不同**：analyze 路径由既有 `include_changes` 输入标志显式门控（前端告警分析弹窗默认勾选；步骤 9 同时激活 `include_logs` 日志/链路门控，两者相互独立）；chat 诊断路径由场景 EvidencePlan 声明驱动（与伴随饱和度同一机械）。
- **窗口**：告警 `last_seen_at` 向前 24h 为右端点闭窗。告警之后发生的变更不可能是因，不纳入。
- **重叠判定**：`draft/cancelled` 恒排除（未发生/未执行不构成证据）；`finished_at/scheduled_at/created_at` 任一落入窗口即命中；**进行中活跃变更**（approved/scheduled/releasing/verifying）只要创建不晚于窗口末端即命中——窗口前启动、告警时仍在执行的变更是强嫌疑对象。
- **零变更是有意义的阴性发现**：证据通道 ok 即视为覆盖（缺失推导不再报 recent_changes 缺失），"窗口内无变更"本身排除变更引入假设。
- 单证据上限 20 条，超出 `truncated=true`；适配器宽查（单应用最近 200 条）后内存过滤——不为诊断专用查询扩散变更模块持久化接口，量级变化时再下沉。
- 观测 ToolCode `evidence.recent_changes` 仅作预取标签，不在模型可调用工具注册表。

**诚实边界**：

- **不做快照持久化**：变更记录本身是 CMDB 持久事实，采集只是按诊断窗口读取，不存在"当时现场丢失"问题，与指标/会话类瞬态证据性质不同；因此信封无 evidence_id，模型输出校验不会因变更证据产生悬空引用（payload 直接进 prompt）。
- 证据项只携带诊断只读视图（change_id/title/type/risk_level/status/version/scheduled_at/finished_at），不含发布计划/报告正文（prompt 体积控制）。
- 权限口径（步骤 13 更新）：告警上下文读取已做数据范围校验；扩展为上下游应用 + time_only 后，对每条变更/发版按用户数据范围逐条过滤（不可见条目不返回、不泄露数量），不叠加独立工具权限。
- **无应用关联不再直接 skipped（步骤 13 更新）**：告警无 application_id 时仍可按同环境发版返回 `time_only`（标注“未确认是否相关”）；应用与资源上下文均缺失且无环境可比时才 skipped（reason 给出）。

### 10.27 pgvector 记忆向量检索（批次 14A，可选增强）

**定位**：契约原判"数据规模或召回质量证明必要时评估"——用户决策直接落地完整实现，
但**默认关闭**保持触发语义：`ai.embedding_model` 空串时全链路纯关键词路径，零行为变化。

**供应链**：嵌入复用类型 b provider（OpenAI 兼容 `/embeddings`——同一 base_url/api_key，
不引入第二套凭据管理）；嵌入模型独立于对话模型配置（`ai.embedding_model`），
维度经 `ai.embedding_dimension` 声明（默认 1536，须与模型实输一致，错配嵌入写失败降级）。

**fail-soft 三重门**（任一不满足即纯关键词路径，记忆主链路不受影响）：
1. 配置门：`embedding_model` 空串；
2. 列探测门：迁移 0098 条件化建列（pgvector 扩展缺失时 `CREATE EXTENSION` 异常吞噬、
   列跳过、迁移不阻塞——DO 块语义）；运行期启动探测 `information_schema` 缓存判定；
3. 写/查执行门：嵌入供应商故障、维度错配、向量查询错误全部降级记 Warn，
   检索回落结构化关键词结果。

**混合检索语义**（`MemoryService.SearchSimilar`）：
- 结构化召回（指纹/应用/资源/关键词 rank）**优先保序**；
- 向量召回仅在结构化命中不足上限（3 条）时触发——向量价值在召回扩展非重排，
  结构化满额跳过嵌入调用节约配额；
- 合并按 case_id 去重，纯向量命中（关键词未召回但语义相近）按余弦距离升序补足——
  这是向量增强的核心价值场景；
- 嵌入文本：`summary + keywords + recommendations` 拼接；查询文本：用户问题+告警名+资源类型。

**写路径与回填**：
- `RecordValidFeedback` 沉淀成功后同步嵌入（best-effort——失败仅降级，
  案例本体已沉淀即主链路成功）；
- 后台回填循环（10 分钟周期）扫描 `embedding IS NULL` 的 active 案例补嵌——
  NULL 即幂等游标无额外状态列；嵌入供应商故障时整批中断节约配额；
- 嵌入调用**不重试**（旁路语义与对话主链路的重试纪律刻意不同——放大成本无收益）。

**存储语义**：`ai_memory_case.embedding` 为**无量纲 vector 列**（pgvector 0.5+）——
记忆量级（百~千行/用户）暴力余弦扫描代价可忽略，无需 ivfflat/hnsw 索引（索引才要求定维列）；
换嵌入模型/调维度免重建列，仅存量嵌入失效待回填自然轮换。

**诚实边界**：
- 未经真实 pgvector 实例+真实嵌入供应商端到端联调——首次启用前核验项；
- 嵌入供应商 token 计费未接 metrics 计量面（`usage.total_tokens` 已解析未上报）；
- 知识库（knowledge 模块文档）不在向量覆盖内——契约非目标语义维持；
- 向量距离仅内部排序使用，不进审计/对外 API。

### 10.28 证据完备性定点补查工具（migration 0101，P1-5）

证据完备性 design §7.2 的 Agent 循环内补查面：**6 个新增只读工具**，全部 `read_only`、无需确认、仅绑定内置 admin（migration 0101）。

| tool_code | 参数溯源约束 |
| --- | --- |
| `postgres.session.lifecycle` | `pids[]` 必须出现在 `evidence_id` 引用的 postgres_activity 证据中；窗口沿用告警推导坐标 |
| `postgres.db_log.query` | `anchor_time` 必须取自本会话证据时间字段（±90s 容差）；`window_seconds` 单侧窗口 ≤600（±10 分钟） |
| `workload.resolve` | `pids[]` 同上；服务端重拉会话并在内存完成完整 IP 匹配（IP 绝不落库），产出新 `workload_resolution` 证据 |
| `trace.query` | `workload`（cluster/namespace/name）必须来自本会话 workload_resolution 证据；目标实例坐标取自告警资源 |
| `logs.query` | `workload` 同上；`keywords` 仅可取场景白名单值（pglongtx 关键字表），自由文本关键字一律拒绝 |
| `changes.query` | `anchor_time` 同上；窗口恒为锚点前 24h；按应用维度查询——工作负载维度受变更数据模型限界（Change/ReleaseStep target 元数据不足）暂不提供；K8s 事件/rollout/CI-CD 发布当前无采集能力，属如实登记的能力边界 |

**参数溯源校验（硬约束，验收 9.30.8）**：

- 所有约束参数在桥接层先于执行校验：`evidence_id` 必须指向本会话已采集证据且类型匹配；
  编造的 evidence_id、错误证据类型、证据外 pid/工作负载、证据时间场 ±90s 之外的锚点、
  白名单外关键字一律 `allowed=false` 拒绝并写审计，**不执行任何数据面调用**。
- 无约束参数（如 `window_seconds` 数值边界、非白名单可选过滤项）按工具 schema 常规校验。
- 设计意图：循环内补查只能重新审视已采集证据确定的事实范围，模型不得凭自由参数扩大数据面。

**执行与证据语义**：

- 与全量确定性链同一账号解析、数据范围授权、凭据解析与降级语义；但只执行工具语义所需的
  最小数据面拉取（`postgres.session.lifecycle` 不触发日志/调用链子链）。
- 每次工具结果独立定稿落库为证据（`ev-<uuid>`，fail-closed），写关联（alert/session/message）
  与 `tool_invoke` 审计沿用既有收尾链路；覆盖度随证据信封在次轮自然重估。
- 未装配对应端口（如 trace/logs 采集器或 RDS 定点端口缺失）时如实 `status=skipped` + reason，
  不伪造数据。

**确定性取证链独立预算**：

- `ai.evidence_chain_timeout_s`（默认 90s）约束第 0 轮确定性取证链（指标→资源→postgres 链→变更）
  的总耗时；超时由各采集器按既有 ctx 取消语义如实降级为 limitation（如 `*_timeout`），
  不阻塞回答、不侵蚀 Agent Loop 的 `ai.turn_budget_s`。
- 审计与观测追加在父 ctx 上执行——链超时不丢审计。

~~**显式推迟**~~（已实施，2026-12-13）：`app.metrics.query` / `rds.parameters.query` 已于 P1-6 全链路落地
（采集/白名单/溯源/落库/信封/覆盖度，migration 0102 权限种子），参数与语义见 §10.29。

#### 10.29 P1-6 证据补全工具（app.metrics.query / rds.parameters.query）

证据完备性 design §7.2 的两个循环内补查工具（2026-12-13 落地）：全部 `read_only`、无需确认、
仅绑定内置 admin（migration 0102）。与 §10.28 同一执行/审计/覆盖度语义：独立定稿落库（fail-closed）、
`tool_invoke` 审计、覆盖度随证据信封次轮重估。

**`app.metrics.query` 参数 schema（native `tool_calls` function arguments）**

| 字段 | 类型 | 必填 | 约束 |
| --- | --- | --- | --- |
| `metric` | string | **是** | 必须命中应用指标白名单；非白名单名 `invalid_argument` |
| `workload` | object | **是** | `{cluster, namespace, kind, name}` 必须可溯源到本会话 `workload_resolution` 证据（无歧义工作负载级解析）；编造/证据外工作负载 `allowed=false` 拒绝，不执行数据面调用 |
| `anchor_time` | int64 Unix 秒 | 否 | 缺省回退告警 `last_seen_at`；最终无锚点 `status=skipped`、`reason=no usable time anchor in session evidence` |
| `window_seconds` | int | 否 | 默认 3600（锚点前后各半），上限 21600（6h） |

- 指标白名单（大小写不敏感）：HikariCP `hikaricp_connections_active/idle/pending/max/min/timeout_total/acquire_seconds_count/acquire_seconds_sum`；
  Druid `druid_connections_active/pooling/wait_count`；JVM 线程 `jvm_threads_live_threads/daemon_threads/peak_threads/states_threads`。
- 执行口径：按 k8s 资源属性过滤查询 signoz/prometheus 后端（经 observability QueryService 路由，
  账号发现按 metrics 能力 + `AccountAccessAuthorizer` 逐账号校验）；云厂商后端（CES）按 provider 显式排除——
  应用指标不在云监控面。**区别于** `metrics.query`（CES 云指标，自由参数）：两者数据面不同，不得互替。
- 空序列语义：查询成功但无序列时以 limitation `no_series_for_workload_scope` 如实呈现——
  OTel 命名形态在真实实例上未经校准（E13 同类实测债务），**不得据此断言连接池/线程无压力**，也不得臆造数值。
- 观测 `data`：`status/reason/metric/matched_workload/series/truncated/time_note`；series 携带
  first/last/peak/peak_at/avg/point_count 窗口统计。
- 覆盖度条目 `application_metrics`（optional）：证据 ok 且有序列时不再列入缺口，缺口附 `gap_tool=app.metrics.query`。

**`rds.parameters.query` 参数 schema（native `tool_calls` function arguments）**

| 字段 | 类型 | 必填 | 约束 |
| --- | --- | --- | --- |
| `instance_id` | string | 否 | 缺省优先取告警/资源标签 `rds_instance_id`，其次 `rds_cluster_id`，再其次 `cloud_resource_id`；仍缺失 `status=skipped`、`reason=no_instance_id` |
| `names` | []string | **是** | 逐项白名单校验——任一非白名单名整体 `invalid_argument` 拒绝（防模型编造参数名） |
| `account_id` / `region` | string | 否 | 缺省回退告警标签与资源上下文；最终缺失 `status=skipped` |
| `project_id` | string | 否 | 缺省由账号 `extra_config` + region 解析 |

- 参数白名单：`log_connections` / `log_disconnections` / `log_min_messages` / `log_min_duration_statement` /
  `log_line_prefix` / `idle_in_transaction_session_timeout` / `idle_session_timeout` / `statement_timeout` /
  `lock_timeout` / `max_connections`。
- 执行口径：华为 RDS `ShowInstanceConfiguration`（只读）；账号解析 + `AccountAccessAuthorizer` 与
  `metrics.query` 同口径；仅支持 `ak_sk`。证据 `ai.rds_parameters.v1`：携带请求参数名、命中值、
  **缺失参数名（`missing_names`）** 与 collection_errors——部分参数缺失如实表达，不新增证据状态。
- 用途：`log_disconnections` 真实值是判断会话断开记录是否可查的一手证据；`idle_in_transaction_session_timeout` /
  `statement_timeout` 真实值是长事务/超时行为判定的前提（design E10 校准项的代码侧通道）。
- 覆盖度条目 `rds_parameters`（optional）：缺口附 `gap_tool=rds.parameters.query`。

**周期画像长窗查询（metric_periodicity，design §7.2 L10）**

- 非工具、无新权限：诊断确定性取证链对告警同指标自动追加 14 天 hourly 长窗查询（场景 EvidencePlan 驱动，
  主指标证据成功才发起），复用 `metrics.query`/`MetricEvidencePort` 采集与既有峰值/破限派生统计。
- 产出独立证据信封（purpose=`metric_periodicity`）：`breach_by_hour` / `breach_days` / `breach_top_hours`
  回答"是否周期性发生"；与告警现场曲线（短窗）按 purpose 区分，不混为一条曲线。
- 覆盖度条目 `metric_periodicity`（optional）。

### 10.30 证据缺口治理（migration 0104，证据完备性 P2-1，闭环 C）

design §9 闭环 C 的实现：把"看不见"本身变成可治理对象。三个构件——缺口聚合视图、周期探测、整改清单。

**缺口聚合视图（只读 API）**

| 接口 | 鉴权 | 说明 |
| --- | --- | --- |
| `GET /api/ai/evidence-gaps/summary?window_hours=` | `app:ai:evidence-gaps:read` | 窗口内 `ai_analysis_output.coverage` 缺口项按缺口码聚合：`alert_count`（去重告警数）/`occurrence_count`（出现次数，同一行同码计一次）/`evidence_items`（覆盖项分布）/ `sample_alerts`（≤5，时间倒序）/`latest_occurrence`；合并探测最新状态 `probe`（targets_total/gap/error/unknown + latest_probed_at + 样例目标）；附确定性整改映射 `remediation` |
| `GET /api/ai/evidence-gaps/details?gap_code=&window_hours=&limit=&offset=` | 同上 | 明细分页：`items` 为 `ai_analysis_output.coverage` 缺口出现明细（`jsonb_array_elements` DB 侧分页，不经扫描上限，`total` 供分页器）；`probe_targets` 为该缺口码周期探测目标最新状态列表（`target_key/probe_type/status/detail/probed_at`，按 gap/error/unknown/ok、target_key 排序；并附人类可读字段 `display_name/account_name/region/resource_id`，由装配层从 CMDB 资源与集成账号解析，解析失败时前端回退 raw `target_key`）——probe-only 缺口（窗口内无诊断出现次数）由 `probe_targets` 提供明细，避免抽屉空表；闭集外缺口码 `invalid_argument` |

- 窗口 `window_hours` 默认 168（7 天），可配上限 90 天，非法输入回落默认。
- 汇总扫描行数硬顶 2000（`created_at DESC` 取新）：超限响应 `truncated=true` + `scanned_rows`，不做全表无界扫描。
- **探测发现 gap/error/unknown 的码即使窗口内无诊断缺口也进入视图**——闭环 C 的设计意图就是不等告警发生才发现；全部目标 ok 且窗口内无缺口出现的健康码不作为缺口条目展示（2026-12-23 修订）。
- 排序：p1→p3，同级按影响告警数降序、码字典序（确定性）。
- 只读查询不写审计（与 dashboard 读口径一致）。
- 权限 `app:ai:evidence-gaps:read` 仅种子 admin（migration 0104）：聚合是全平台数据源覆盖面语义，
  v1 不做团队数据范围过滤（如实登记边界；如需团队视图须另立设计）。

**周期探测 worker**

- 配置：`ai.gap_probe_enabled`（默认关闭）+ `ai.gap_probe_interval_s`（默认 3600）；
  多实例部署只应单实例启用（与 pod inventory/service binding 口径一致）。
- 探测目标枚举于启用时装配；未启用时 `ai_gap_probe_result` 为空，聚合视图 probe 列缺席（前端显示"未探测"）。
- 四个探测项（全部只读，复用既有数据面）：

| probe_type | target_key 形态 | 数据面 | 判定口径 |
| --- | --- | --- | --- |
| `signoz_k8s_attributes` | `signoz:default` | P1-3 扫描器（请求 1h 窗口；遇 SigNoz 5xx 资源限制逐次减半至 10m，账号+数据源缓存可用窗口；按工作负载类型逐项 groupBy，全类型无观测时退回 `service.name` 基线查询） | bindable>0→ok；observed>0 且 bindable=0 且扫描完整→gap；observed=0→unknown；扫描失败→error（gap_code=`collector_failed`）。**批次 G6 语义细化（2026-12-13）**：扫描器单账号/单数据源降级跳过从"只记日志"升级为随观测返回完整性统计（`ScanServiceWorkloadsWithStats`），探测按统计细分——账号全部解析失败或数据源全部失败→**error**（不再以 unknown 掩饰基础设施故障）；扫描覆盖不全（部分失败）时即使 observed>0 且 bindable=0 也只落 **unknown** 而非 gap（未扫到部分可能持有 bindable，覆盖缺口不外溢为数据源缺口）；detail 携带 `accounts_total/accounts_resolved/sources_total/sources_failed` 计数、`window_seconds`（实际生效窗口）与 `partial_scan` 标记；**2026-12-23 校准**：EE `values` 与开源 `points` 均解析，不再因旧 groupBy 缺失属性返回空 series 误报 unknown |
| `cce_rbac_pods` | `cce:{account}/{cluster_resource_id}` | P1-2 清单数据面轻量入口 `CheckPodsReadonly`（仅请求单页 `GET /api/v1/pods?limit=1`，不拉 replicasets/全量 Pod） | `ErrPodInventoryForbidden`→gap `cce_rbac_denied`；CCE K8s 客户端对 HTTP 429 做有界指数退避重试（最多 4 次，500ms/1s/2s）；重试后仍失败等非 RBAC 失败→error，gap_code=`collector_failed`，detail 记录真实错误（截断 240 runes）；成功→ok |
| `lts_config` | `lts:{account_id}` | 纯配置解析（huawei ak_sk 账号 extra_config） | 显式配置日志组/流（主字段或 `lts_streams`）或 `lts_auto_discover` 未显式 false（默认启用 IAM 自动发现）→ok；既无显式流又显式 `lts_auto_discover=false`→gap `lts_not_configured`（与采集前置跳过口径一致）；账号枚举失败→error `collector_failed`；v1 不验证组/流在 LTS 侧真实存在（登记边界） |
| `rds_parameters` | `rds:{account}/{instance_id}` | P1-6 `rds.parameters.query` 同一数据面（系统上下文空 userID） | 枚举目标仅限 CMDB `labels.engine` 为 PostgreSQL 的 RDS 实例（MySQL/SQLServer 等引擎无 `log_disconnections` 参数不纳入，避免引擎差异变成未知缺口）；`log_disconnections` 命中 off 类值→gap `rds_log_disconnections_off`；on→ok；参数缺席→unknown 如实表达；查询降级/失败→error `collector_failed` |

- 结果写 `ai_gap_probe_result`：`(probe_type, target_key)` 唯一 upsert 保界，**v1 不留探测历史**
  （行数有界优先；probed_at 为最近一次探测时间）；目标枚举成功后清理该 `probe_type` 下不在当前目标集合的陈旧行
  （目标移除/口径收窄时不留幽灵结果）。
- 状态机：ok/gap/unknown/error 四态——探测失败记 error、证据不足记 unknown，**都不伪装成"无缺口"**；
  只有明确观测到反证才报 ok。ok/gap/unknown 行保留语义 gap_code；error 行统一归入 `collector_failed`
  （聚合按码分组、按 status 区分计数；瞬时限流/网络故障不误报为数据源缺口）。
- 目标枚举失败（账号/集群/实例列表读取失败）本身产生一行 error 结果（target_key 为 `<type>:enumeration`，
  gap_code=`collector_failed`），不静默跳过。
- 首轮探测延迟 30s 启动，错开启动即拉取 CCE 的 pod inventory worker（60s 周期），避免并发触发 CCE API 429 限流。
- 探测不写审计（系统周期只读动作，与既有 worker 口径一致）；upsert/陈旧行清理失败计数进 worker 日志。

**整改清单（确定性映射）**

- 缺口码闭集每个码一条整改映射（`internal/ai/evidence/gap_remediation.go`）：action/category
  （config/datasource/topology/platform）/priority（p1/p2/p3）/owner（dba/cloud_ops/platform_ops/app_team）/
  `requires_execution`。**映射是平台事实层，不经模型生成**；闭集外码（防御性）标注"未登记整改映射"。
- 变更类动作（RDS 参数调整等 `requires_execution=true`）不直接执行——必须走 Execution
  模块人工确认；一键转执行见下方"转执行"小节（批次 F5，2026-12-14 落地）。

**一键转执行（批次 F5，验收 9.31）**

| 接口 | 鉴权 | 说明 |
| --- | --- | --- |
| `POST /api/ai/evidence-gaps/remediation-executions` | `app:executions:create` | body `{gap_code, target_keys?}`；仅 `requires_execution=true` 的缺口码可转执行；返回 `{task_id, status, risk_level}` |

- **可转换闭集**：`rds_log_disconnections_off`/`error_log_pid_unparsed`/`session_end_log_absent`
  （与确定性整改映射的 `requires_execution=true` 逐一对齐）；config/datasource 类说明型整改
  （`requires_execution=false`）显式拒绝 `failed_precondition`——说明型整改不是执行对象。
- **诚实边界（如实登记）**：平台当前没有 RDS 参数修改等云管理面写能力（无对应介体/adapter
  通道），创建的是 **simulated 模式 custom 任务**——跟踪人工变更的确认/审计闭环，不自动执行
  真实变更；任务参数明文标注 `manual_execution=true` 与 `verification=gap_probe`，
  **整改真实生效以周期探测结果为准，不以任务终态为准**。
- 风险等级 medium 起步（custom 操作默认风险即 medium）：创建即 `pending_confirm`，
  不跳过 Execution 状态机+人工确认闭环。
- 幂等去重：`source_type=manual` + `source_id=evidence_gap:{gap_code}` 为锚点，
  同一缺口码存在**未终态**整改任务时拒绝 `already_exists`（409，消息含既有 task_id）；
  已终态（成功/失败/取消）不阻断——缺口重现时允许再次发起整改。v1 去重粒度为缺口码
  （聚合粒度），不按 target_keys 细分（登记边界）。
- `target_keys` 纯记录进任务参数供执行人参考（如探测样例 `rds:{account}/{instance}`），
  不参与去重、不做格式校验（执行人按整改动作自行定位目标）。
- 写审计 `resource_type=ai_evidence_gap`、`action=create_remediation_execution`
  （payload 含 gap_code/task_id/risk_level/target_keys）。
- 前端 `/ai-evidence-gaps` 行内"转执行"按钮（仅 requires_execution 行显示）+确认弹窗，
  弹窗明示上述诚实边界；成功后跳转 `/executions?task_id=` 打开任务详情。
**AI 整改叙述增强（批次 G5，2026-12-13 落地）**

| 接口 | 鉴权 | 说明 |
| --- | --- | --- |
| `GET /api/ai/evidence-gaps/narrative?window_hours=` | `app:ai:evidence-gaps:read` | 类型 b 结构化单发叙述：`overview` 整体态势 + `items[]`（gap_code/priority(high/medium/low)/narrative/fact_basis，≤5 条按整改优先级） |

- **事实层与叙述层分离**：确定性整改映射（上表 remediation）始终是事实层；叙述仅是建议性增强，
  响应/前端均明示"非事实证据"。输入仅为聚合视图已产出的事实（缺口码/alert_count/occurrence_count/
  evidence_items 样例/remediation 映射/probe 计数），**不含告警/输出明细标识**（反提示注入边界）。
- **仅在用户请求时生成**（前端按钮触发），不落库不缓存——本页 admin 专用，每次实时单发。
- **反臆造不变量**：输出引用闭集外 gap_code 的条目一律丢弃；事实非空而条目全部臆造按
  `output_parse_failed` 降级；narrative/fact_basis 被要求引用输入具体数字（prompt 约束+校验兜底）。
- **降级语义五类与 ai-focus 对齐**，端点永不因模型不可用而失败（HTTP 200 + 响应字段）：
  `service_disabled`/`no_enabled_chat_model`/`input_collection_failed`/`model_call_failed`/`output_parse_failed`；
  降级时 `items` 为空的语义是"不可用"而非"无缺口"。
- 窗口内无缺口是有效事实状态：**跳过模型调用**直接返回非降级空叙述（无对象可叙述，不浪费 token）。
- 不继承用户数据范围语义（与聚合视图一致：admin 全平台治理视图）；不写审计（只读单发）。
  与 ai-focus/变更风险分析同一先例：平台侧结构化单发走 `ProviderRegistry.Complete` 裸通道，
  **不经用户工具权限网关、也不计入 ai_tokens_total 用户会话指标链**（如实登记边界）。

### 10.31 数据库只读直连证据（migration 0105，证据完备性 P2-2，design §6.4/§11）

design §6.4 的实现：告警触发时刻经**固定模板只读直连**采集实例内现场（空闲事务持锁/xid 分配/按账号语句统计），补齐云厂商 API 看不到的一手事实。**安全敏感能力，默认关闭**；本节即安全模型登记。

**威胁模型与安全不变量**

| 不变量 | 实现 |
| --- | --- |
| 模型/用户不可指定 SQL | SQL 是服务端版本化固定模板（`held_locks.v1`/`xact_xid.v1`/`pg_stat_statements_by_user.v1`，`internal/ai/infrastructure/postgresdirect/templates.go`）；采集输入只有连接坐标，无任何 SQL 片段参数；交互式/Agent Loop 工具面不暴露直连能力 |
| 内核级只读强制 | `pgx.TxOptions{AccessMode: pgx.ReadOnly}`——写操作由数据库内核拒绝（SQLSTATE 25006），不依赖应用层自律 |
| 数据库层超时 backstop | 会话级 `SET statement_timeout=8000` / `SET lock_timeout=2000`；连接超时 5s；单次采集总预算 15s 硬顶 |
| 行数硬顶 | 模板 `LIMIT` 与扫描层双层封顶 200 行/模板 |
| 按需连接不驻留 | 每次采集独立连接即用即关，无连接池驻留——不采集时对实例零开销 |
| 每实例频率上限 | `asset_db_direct_credential.last_collected_at` 原子 check-and-set（`TryMarkCollected`），默认 10 分钟/实例；闸门查询失败 fail-closed 不放行；凭据粒度而非告警粒度——同实例多告警共享同一频率预算 |
| 凭据保护 | 口令 AES-GCM 加密落库（复用 Integration CredentialVault 同一密钥环）；API 响应只回 `has_credential` 布尔（连掩码都不回）；解密只在采集/连通测试内存短暂存在；不进日志/审计/证据/Prompt |
| 证据脱敏 | 账号/库名只留 sha256 截断哈希（`u:`/`d:` 前缀，与 postgres_history 同口径）；对象名白名单形态原样保留、异常形态掩码为 `obj:` 哈希；**SQL 文本与 queryid 不进证据**（模板 SELECT 列表即不含） |
| 审计口径 | 登记/更新/删除/连通测试写审计；审计载荷只含坐标元数据，口令/密文绝不进入；只读查询不写审计 |
| 错误分类 | 采集/探测错误分类码化（timeout/auth_failed/readonly_violation/privilege_or_feature/query_failed），底层错误文案不出采集器、不进 API 响应 |

**触发边界**：只在告警触发取证链（evidence_collect worker，`postgres_direct.v1` collector）执行——告警所选场景 `EvidencePlan` 声明 `postgres_activity`（当前 `pglongtx`/`rdsconn`）、告警 firing 且能推导 RDS 实例坐标时，与 activity 采集同批入队独立作业。交互式会话/Agent Loop/手动触发**都不会**发起直连。诊断侧（chat/analyze）只读已落库证据：按实例坐标取最新一条，走 `LoadEvidenceForInternalReuse` 账号级数据范围校验。

**功能开关**：`ai.postgres_direct_enabled`（默认 false）——未启用时采集编排不装配（无作业入队）、诊断回流不装配（覆盖度如实 optional_missing）；凭据登记管理面始终可用（登记行为本身无害）。`ai.postgres_direct_min_interval_s` 频率下限默认 600s，硬下限 60s 只允许放宽。

**凭据登记管理 API**（asset 上下文，migration 0105/0117 `asset_db_direct_credential`）

| 接口 | 鉴权 | 说明 |
| --- | --- | --- |
| `GET /api/assets/db-direct-credentials?instance_id=&keyword=&page=&page_size=` | `app:assets:read` | 分页查询；响应只含坐标元数据 + `has_credential` + 最近验证/采集时间，口令永不回显 |
| `POST /api/assets/db-direct-credentials` | `app:assets:write` | 按 `(integration_account_id, instance_id)` 唯一键幂等登记/更新；省略 `password` 保留原口令；初次登记口令必填；写审计 |
| `DELETE /api/assets/db-direct-credentials/:credential_id` | `app:assets:write` | 删除登记（密文同行删除）；写审计 |
| `POST /api/assets/db-direct-credentials/:credential_id/test` | `app:assets:write` | 连通测试：验证连接可达 + 只读事务可用 + 版本形态；结果分类码（ok/ok_with_warnings/connect_failed/auth_failed/readonly_degraded）经响应返回；ok_with_warnings 表示连接成功但角色持有 superuser/createdb 等超标属性（只读约束依赖会话级强制，如实提示），**测试失败是业务结果不是系统错误（API 仍 200）**；结果回写登记行 `last_verify_status`；写审计 |

**证据 schema `ai.postgres_held_locks.v1`**：`templates_executed`（成功模板版本清单）+ `held_locks`（pid/user_hash/locktype/lock_mode/object_name/xact_age/idle_in_transaction/backend_xid_held）+ `xact_xids` + `statements_by_user`（聚合计数/耗时，无 queryid/SQL）+ `limitations`/`collection_errors`。落库证据类型 `postgres_held_locks`，与其他维度快照同一独立快照语义：fail-closed，未落库不进模型；触发关联 `alert` context，诊断引用按实例坐标读最新。

**降级语义**（全部如实记录进 limitations，不进 collection_errors 噪声）：

- 未登记凭据：`db_direct_credential_not_configured` → 覆盖度缺口码 `db_direct_credential_missing`（整改映射指向凭据登记）
- 功能关闭：`db_direct_disabled`；频率受限：`db_direct_frequency_limited`
- pg_stat_statements 扩展未启用：`pg_stat_statements_not_enabled`（配置事实如实降级，非采集错误；扩展缺席形态 undefined_table/undefined_column/feature_not_supported 识别）
- 模板级部分失败：`some_templates_failed` + collection_errors 分类码；全部模板失败 → error
- 证据缺席但凭据已登记：覆盖度 `evidence_not_collected`（采集未发生/失败/频率受限无法区分时的诚实口径）

**登记边界**：v1 不做前端登记界面（API/运维通道登记）；实测校准（真实 RDS 实例连接参数/版本兼容/性能开销）留 dev 环境联调；PG14 以下 `total_exec_time` 列缺席时 statements 模板按特征缺席降级。

### 10.32 AI 拓扑编织（migration 0119/0120，adr-huawei-native-first-sync W3）

拓扑编织是平台发起的自动化分析：按批次让模型推断云资源间未记录的拓扑关系，边按信任级三级（verified/inferred/hypothesis）入图。本节登记其数据治理、成本纪律与审计口径（ADR §3.5 的契约化）。

**触发与开关**

| 通道 | 口径 |
| --- | --- |
| 手动触发 | `POST /api/assets/topology/weave-runs`（`app:assets:write`）始终可用；前提是存在启用中的类型 b provider，否则 `FAILED_PRECONDITION` 如实报错。立即返回 running 批次记录，后台执行（与云同步触发同一范式） |
| 周期触发 | `asset.weave_enabled`（2026-12-22 起默认 **true**；显式 false 为部署级上限）；间隔 `asset.weave_interval_seconds` 默认 21600s（6h，与资产同步错峰）。多实例部署只应单实例启用。**周期批次窗口轮转**（migration 0125）：计划批次数超过 `weave_max_batches_per_run` 时，本轮从上一已结束周期批次的 `(batch_offset + batches_completed + batches_failed)` 对当前计划批次数取模处环形选取窗口，连续周期轮转覆盖全部计划批次；无历史/上轮未截断从头开始；手动触发固定前缀、不推进周期游标 |
| 运行时开关 | 前端拓扑页可分别关闭/重新开启周期编织与生命周期重验：`GET /api/assets/topology/weave-settings`（`app:assets:read`）、`PUT /api/assets/topology/weave-settings`（`app:assets:write`，body 可只含 `weave_enabled` / `lifecycle_enabled` 之一）。选择持久化于 `asset_topology_weave_setting`（migration 0126，单行 `setting_id=default`）；无行时按部署配置默认值，有行时生效值 = 部署配置 && 行值；部署配置显式 false 时前端不可开启（`FAILED_PRECONDITION`）。worker 每轮 tick 读取生效值，关闭免重启即时跳过后续轮次；更新写审计 `resource_type=topology_weave_settings`、`action=update_settings`（payload 含两开关目标值）；读取设置失败按关闭 fail-closed |
| 并发 | 进程内守卫同一时刻仅一个编织批次；手动并发触发返回 `FAILED_PRECONDITION` 不排队，周期触发静默跳过本轮 |
| 模型选择 | `asset.weave_provider_id` 可钉住专用 provider（必须启用中的类型 b）；空则取启用中首个类型 b |

**数据治理（Prompt 边界，硬约束）**

- Prompt 只含：资源业务 id/名称/云类型/**cloud_id**（W-fix-3 起，见下）、**脱敏 labels**、既有边紧凑投影（source/target/type/origin）、证据候选投影（source/target/source_types）、**ambiguous_names 同名歧义清单**（W-fix-3 起，仅非空输出）。凭据、连接串、SQL 永不进入。
- label key 命中敏感模式 `(?i)(secret|token|password|passwd|pwd|key|authorization|credential)` 一律剔除不进 Prompt——与 `cesTagSensitiveKeyPattern`（huawei ces_resource_mapper）及前端 `sensitiveLabelKeyPattern` 三处同口径，任一修订需同步评审。
- 私网 IP 保留在 labels 中：它是一等拓扑关联信号而非凭据（与证据链内存阶段 IP 精确匹配同口径，adr-cmdb-trust-provenance 决策 4）。
- **cloud_id grounding（W-fix-3，2026-12-19）**：投影携带每资源 `cloud_id`（云侧资源 ID）——labels 中 `*_id` 引用值（vpc_id/bandwidth_id 等）本就是其他资源的云 id，投影不含 cloud_id 时模型无法把引用值映射到具体资源，同名场景被迫猜测（W6 错例 2 根因）。数据治理评审：cloud_id 非凭据，其值早已随 labels 引用进入 prompt——补全不扩大泄漏面只补齐关联能力。成本影响每资源 +约 40 字节。
- **ambiguous_names 同名歧义清单（W-fix-3）**：分区（账号+Region）级统计同名资源，**裁剪前对全量批次计算**（歧义是世界事实而非编织范围事实）；批内唯一但分区同名的名称仍列入。prompt 纪律：涉及同名资源的边必须有 labels/cloud_id 精确匹配证据才可提议，严禁按名称猜测；reasoning 引用标签值/cloud_id 必须与输入一致不得编造。

**成本纪律**

- `asset.weave_batch_size`（默认 40）单批资源数硬顶，控制单批 prompt 规模；
- `asset.weave_max_batches_per_run`（默认 20）单轮批次硬顶——超出的批次不执行，计 `batches_capped`，这是成本上限生效的可审计证据；`batch_count` 登记裁剪**前**的计划批次总数，审计不变式 `batches_completed + batches_failed + batches_capped == batch_count`；`batch_offset`（migration 0125）登记本轮窗口在计划批次有序列表中的起始下标（0 起，按计划批次数取模）——周期截断轮次据此轮转覆盖全部批次，手动/未截断轮次恒为 0；
- token 消耗逐批累计入 `tokens_used`；单批模型调用超时 120s 兜底。

**结构化输出纪律**

- 模型输出必须是单个 JSON 对象 `{"edges":[{source,target,type,confidence,reasoning}]}`；容忍 markdown 围栏包装，其余自由文本一律失败。
- 两级失败语义精确区分：**结构性失败**（JSON 非法/顶层非对象/edges 非数组/元素类型错误/尾随内容）→ 整批失败一条边都不入（不部分入库）；**语义性非法**（引用批外 resource id/自环/非法 type/confidence 越界/批内重复/超 50 条硬顶）→ 单条丢弃计 `edges_dropped_invalid`——幻觉噪声的量化指标，非静默失真。
- 引用批外 resource id 按幻觉处理：模型无从得知批外资源，引用即越权推断，无论该 id 是否恰好真实存在。

**验证定级与持久化**

- 每条提议边经 W2 验证器管道（字段匹配/链式证据/postgres 会话/trace 证据）定级：`verified→T3`、`inferred→T1`、无命中→`hypothesis→T0`；字段匹配的证据面含 label 精确引用与结构性 ID 前缀（W-fix-1：EVS 复合 `cloud_resource_id`「<服务器ID>-<盘符>」/「<服务器ID>-volume-<卷ID>」，`domain.CloudIDPrefixRules` 与查询期派生共享）；**链式证据验证器**（第二层自动织网质量收口）：ECS→bandwidth 的 `depends_on` 经同账号同 Region 中间 EIP 联合证明——EIP `private_ip` 精确命中 ECS 私网 IP（一等列或 labels.private_ip，支持多 IP 拆分）且 EIP `bandwidth_id` 精确命中带宽 `cloud_resource_id` 即 verified/T3；stale 端点/EIP 不背书，无匹配不虚高；链式证据由 CMDB 当前快照可重放，无 obs 证据引用；编织产出与生命周期重验共用同一管道；`origin=ai_weave`，`ai_run_id` 指向批次，`confidence`/`reasoning_summary`（≤200 字符持久层截断）来自模型输出。
- 冲突让步（ADR §3.2）：同 `(source,target,type)` 已被 `manual/cloud_sync/ai_auto` 占据 → AI 边让步计 `edges_conflict_yield`；已被 `ai_weave` 占据 → 重复提议不重写计 `edges_already_present`（原批次归属不变；重验证/decay/刷新属 W5 生命周期）。
- **pair 级权威覆盖强制（W-fix-4b，2026-12-19）**：同 `(source,target)` 对已被权威覆盖时，任何异型提议按 `edges_already_present` 抑制不持久化——权威口径：查询期派生边全部（`deriveCloudRelations` 与拓扑服务同源，确定性事实按构造权威）+ 持久化边中 `manual` 或 TrustLevel ≥ T3；只计四种可提议类型（contains 等结构归属边占另一语义维度豁免）；方向敏感——倒置 pair 不构成覆盖。轮内 verified 持久化即扩展覆盖集（批内同对次序语义）。`already_present` 语义由此扩展：不再仅指精确 triple 重提，归并为"权威图已覆盖该关系未持久化"的统一系统响应。
- **派生覆盖注入 prompt（W-fix-4b）**：派生边以 `origin=cloud_sync` 注入 `existing_edges` 投影（同 triple 与持久化边去重）——模型看见确定性覆盖后停止复述（复验 813/813 verified 全部与派生同 triple 的 token 浪费通道关闭）；prompt rule 3 扩展 pair 单一关系语义纪律、rule 4d 类型选择代数（labels 引用精确命中时类型由引用语义决定：vpc_id/subnet_id→located_in、bandwidth_id/attached_to→attached_to、member_instance_ids→routes_to、node_instance_ids→depends_on；source 恒为引用标签持有方）。
- **verified 计数语义迁移（W-fix-4 评审裁定）**：凡字段匹配可 verified 的边恒为派生副本（验证器与派生同表——W-fix-1 后的构造性事实），4b 后 verified 编织边只剩会话/trace 证据升档的真实增量路径；未来轮次 `edges_verified` 趋零是**预期而非退化**——确定性覆盖由派生免费承担，verified 计数转而度量"证据升级推断"的真实增量。
- 批次级原子性：单批失败只计 `batches_failed` 不影响其他批次；运行级装配失败整批记 `failed`；计数器逐批增量落库，进程崩溃时批次保留真实进展。

**审计**

- 每批次一条汇总审计：`resource_type=topology_weave_run`、`action=weave_run`、payload 含触发渠道/模型身份/输入规模/逐批计数/token/产出分级统计/冲突计数。不逐边写审计（防洪泛）——边的溯源由 `asset_resource_relation.ai_run_id` 承载。
- 批次表 `asset_topology_weave_run`（migration 0120/0125）登记同一口径全部计数字段（含窗口轮转 `batch_offset`）；`GET /api/assets/topology/weave-runs`（`app:assets:read`，分页 + `status` 过滤）为审计可见性入口，响应投影含 `batch_offset`。

**v1 范围如实登记**

- 只编织 `source=cloud_sync` 且非 stale 的云资源，按（账号, Region）分区——与验证器同账号同 Region 背书边界同构；跨账号边、手工资源、身份登记资源的编织留待后续切片。
- 分区超过 batch_size 时切块，跨块关系本轮不可发现（成本上限优先的有意识取舍）。**2026-12-19 W-fix-2 修订（亲和切批）**：块内资源不再是 id 升序，而是分区内按确定性亲和信号（云字段引用/复合 ID 前缀权重 3、观测证据候选对权重 2、名称家族前缀链权重 1）建图后的 BFS 遍历序切片——连通簇相邻入序，相关资源同批率大幅提升，分裂只发生在簇边缘；批数与批利用率不变（成本纪律不动）；切缝恰落在关联对中间的残余概率约 1/batchSize，由系统提示词的局部视图反替代目标纪律（"真实对端可能不在本批内，此时对该资源不报任何边，严禁连接批内名称相似/类型搭配相近的替代目标"）兜底。
- 进程崩溃遗留的 running 批次行不会自动回收（v1 无 reaper）；不影响后续批次（并发守卫是进程内而非行级）。
- K8s 归属验证器接入属 K 系列衔接。

**边生命周期（migration 0121，adr-huawei-native-first-sync W5 / trust ADR 决策 8）**

| 面 | 口径 |
| --- | --- |
| 重验 worker | `asset.weave_lifecycle_enabled`（2026-12-22 起默认 **true**，显式 false 为部署级上限；与 weave_enabled 独立不联动——编织是模型成本决策，生命周期是无模型成本的维护任务）；间隔 `asset.weave_lifecycle_interval_seconds` 默认 3600s。运行时开关同 `GET/PUT /api/assets/topology/weave-settings`（migration 0126，前端拓扑页可单独关闭/开启）。多实例只应单实例启用 |
| 重验口径 | 对全部 `ai_weave` 边重跑与产出定级**同一验证器管道、同一证据口径**；证据增强升档、减弱降档**直接映射证据当前支撑档位**（非逐级衰减——证据层已有瞬态平滑）；只更新 `trust_level/evidence_refs/verified_at` 三个"当前真相"字段，产出时事实不可变 |
| 冲突让步 | 同对反向 ≥T3 边存在即方向矛盾证伪 → 让步降 T0；T1/T2 反向不具裁决权；编织边互不为权威 |
| 负样本 | 复用 `asset_resolution_negative_sample` 扩展 `weave_edge` kind：`weave_edge_conflict_yield`/`weave_edge_evidence_lost` 聚合 upsert；只在真实换档时写，升级/稳态不写 |
| 审计 | 有换档的轮次写一条汇总审计（`resource_type=topology_weave_lifecycle`、`action=weave_lifecycle`，payload 全计数器）；全稳态轮次静默防噪音 |
| 回滚 | `POST /api/assets/topology/weave-runs/:run_id/rollback`（`app:assets:write`）——物理删除批次产出全部编织边（`ai_run_id` 匹配）并在批次行留痕 `rolled_back_at/by`；running 批次 `FAILED_PRECONDITION`；重复回滚幂等返回 `already_rolled_back=true` 且**不重刷首次留痕**、不重复审计 |
| 显示层权威序 | 同 `(source,target,type)` 多边只渲染最高权威一条：manual 持久化 > cloud_sync 查询期派生 > 其他持久化——verified 编织边与字段匹配派生同源同数据，不去重则拓扑双倍渲染同一事实；持久化边仍留表中供消费链路/审计 |
| 批次投影 | `GET /api/assets/topology/weave-runs` 与触发/回滚响应的 run 投影含 `rolled_back_at/rolled_back_by`——批次列表即可见回滚状态 |
| 扫描上限 | 单轮 2000 边如实登记（超限截断不做游标续传，超出部分下轮重扫同一批前缀） |
| decay 边界 | 不物理删除边——T0 边以纯推断形态留在图中（ADR"接受错边"前提）；清理由回滚承担；负样本是质量反馈信号，尚未接入自动降级闭环 |

## 应用日志证据（ai.application_log.v1，Slice 2）

- 证据类型 `application_log`，schema `ai.application_log.v1`；独立 `ev-<uuid>` 快照，fail-closed（未落库不进模型），可选证据语义同 postgres_db_log（失败不污染 activity 主证据）。
- 采集：厂商中立，经 observability QueryService 路由（当前 SigNoz，未来 LTS/APM 同端口）；服务候选采用 CMDB 依赖+别名混合解析并叠加历史会话 `application_name`：先用 RDS `cloud_resource_id/account_id/region/cloud_resource_type` 精确解析唯一 CMDB 资源，再沿手工 `depends_on` 反向边找到依赖该 RDS 的上游业务应用，按其显式 `observability_service_names` → 应用名 → 资源名生成候选，最后追加会话 `application_name`；全部候选只逐一精确匹配后端 `service.name`，最多 8 个。窗口同窗；条目上限 100。
- 后端选择（批次 F6c 多后端联邦，替代 v1 单后端快照）：启用且声明 logs 能力的账号只是候选，采集器必须逐账号执行当前用户数据范围校验并继承该用户身份写审计。**联邦合并边界 = 数据范围指纹组**：按 `owner_team + regions(排序)` 计算指纹，仅同一指纹组内的后端参与合并——证据详情 API 的对象级数据范围校验以账本 account_id 归属为准，组内成员校验语义等价，合并**不跨账号放大**。指纹不同（含 regions 空与非空差异）的后端一律不参与合并，如实披露 limitation `cross_scope_backends_not_federated`。编排：按 provider/account_id 确定性序分组，第一个含可查询后端的组成为联邦组（组内无可查询后端时回退下一组），组内全部真实后端逐一查询并合并条目；跨后端去重（同秒+同级别+同正文，确定性序先入库者优先）；级别过滤/关键字排序/截断对合并集全局生效。零条目的诚实语义同 v1 扩展：任一后端查询失败且合并零条目时证据为 error，不伪装成"确定无日志"；部分后端失败但有条目时保留条目并标记 `some_backends_failed`（与 `some_service_queries_failed` 并存，前者特指整后端失败）。无凭证材料账号在查询前直接跳过，`fake=true` scaffold 结果一律排除；仅 scaffold 可用时证据为 `unsupported/no real log backend configured`。**应用指标与调用链采集器仍保持单后端快照语义**（各自契约节登记），联邦目前只覆盖应用日志。
- 归属与回放（F6c 联邦语义）：快照顶层 `account_id/provider` 与证据账本 `account_id` 归属**确定性序第一个贡献后端**（空结果时为第一个查询成功后端）；联邦组内成员共享同一数据范围指纹，任一成员对对象级校验语义等价，校验不放大。条目级新增 `backend_provider/backend_account_id` 逐条归属（采集时确定，旧快照无此字段按顶层归属理解）；`query.backends[]` 记录逐后端账本（provider/account_id/status[ok|empty|failed]/entries/queries），供回放核对各后端贡献与失败。`query.backend_account_id` 记录主归属，`query_params` 同时保留 `postgres_account_id` 作为 RDS 上下文。
- 脱敏：IPv4 掩码到 /24、正文压缩空白后截断 300 字符，原文不落库；不做语义级参数识别（风险口径同 db log content_summary）。
- 覆盖度项 `application_logs`（optional）：替代原 `application_logs_changes` 静态占位；证据 ok 且至少 1 条日志时不再列入 missing_evidence。精确候选零条目仍按 optional_missing 展示并保留 evidence_id 供回放查询口径；任一服务查询失败且本轮零条目时证据为 error，不再伪装成“确定无日志”；部分候选失败但有日志时保留 entries 并标记 `some_service_queries_failed`。非 ok 结果不分配 evidence_id，避免悬空回放锚点。
- 事实指针 `/entries/{i}`；ERROR/WARN/FATAL 级别条目优先，上限 3 条。
- payload 键 `application_log`（analyze-alert 与 chat user prompt 平级）；observation `data.application_log_evidence`；手动补采响应含 `application_log_evidence_id`；锚点/关联/回放/校验与其他证据同一管道。
- 证据查询审计：`query.service_candidate_sources` 记录每个候选来源（`cmdb_alias/cmdb_application/cmdb_resource/session_application_name`），CMDB 解析缺口以 limitation 表达（如 `cmdb_resource_unregistered`、`cmdb_resource_ambiguous`、`cmdb_dependency_missing`、`some_cmdb_dependencies_skipped_by_data_scope`、`service_candidates_truncated`）；adr-huawei-native-first-sync W4 起新增 `cmdb_dependency_hypothesis_excluded`——诊断候选解析只消费 verified+inferred（T1+）依赖边，hypothesis（T0）编织边不产生 service 候选、不计"依赖存在"，排除动作以该 limitation 如实登记（纯推断边若生成候选会真实消耗后端查询预算且把臆测喂进证据链）。
- 已知边界：服务名仍是精确匹配；CMDB 未登记资源/依赖或未维护 `observability_service_names` 时不会臆造映射，若所有候选均无日志则本轮零条目（如实呈现 `no_entries_for_exact_service_candidates`）；查询失败逐服务记入 collection_errors，并携带脱敏后的后端失败原因（如 SigNoz HTTP 状态/令牌拒绝），部分失败以 `some_service_queries_failed` 明示。多后端联邦已于批次 F6c 落地（边界如上：同数据范围指纹组内合并，跨组不合并并如实披露）。应用日志候选解析本身不改写告警；告警对象的 application_id/resource_id 由 Alert 接入 AssetMatcher 或 AI 读时兜底链路按同一 CMDB 规则补齐。
- ~~已知偏离（2026-12-11 复核）：采集器按整窗取最新 100 条，不区分级别与时间锚点；未配置 LTS 的华为账号仍逐候选查询并计入 `collection_errors`~~ **2026-12-11 证据完备性 P0-5 已修复**：①**锚点检索**：长事务场景由场景包 `pglongtx.ApplicationLogSearchHints()` 提供提示（最低级别 `WARN`、锚点窗口半宽 120 秒、关键字白名单），经 `PostgresEvidenceQuery.app_log_hints`（随告警触发作业载荷持久化）传给采集器；采集器按 Top 3 会话（生命周期优先级）派生时间锚点（事务开启、进入 idle in transaction、窗口内最后一次观测，最多 8 个），展开为 `[t-120s, t+120s]` 窗口、裁剪到采集窗口、合并重叠并保留最多 4 个窗口，按“候选服务 × 窗口”逐一查询，单后端最多 24 次查询（超出记 limitation `query_budget_exhausted` 并标 `truncated`）。②**级别与关键字**：`LogQuery.MinSeverity` 下推到支持的后端并本地兜底过滤；关键字白名单只用于打标与排序（条目 `matched_keyword`），命中者优先、其次级别更高者，未命中的 WARN+ 日志仍保留；排序后截断到 `limit`（条目上限 100）。快照 `query` 另记 `windows[]`、`min_severity`、`keywords[]`、`queries_issued`。无提示（旧作业载荷或未提供场景化提示的调用）时保持整窗口取最新的旧行为；`rdsconn` 由 `rdsconn.ApplicationLogSearchHints()` 提供连接池、连接异常、超时与重试关键字。③**未配置后端前置跳过**：`provider=huawei_cloud`、`auth_type=ak_sk` 且 extra_config 既缺 `lts_log_group_id`/`lts_log_stream_id` 又显式设置 `lts_auto_discover=false` 的账号在查询前跳过，不发起必然失败的请求、不计 `collection_errors`，记 limitation `lts_not_configured`；仅有此类账号时证据为 `unsupported`，coverage 缺口码为 `lts_not_configured`（有其它后端成功返回时不被该配置缺失掩盖）。**2026-12-23 起 LTS IAM 自动发现默认启用**：未配置显式流但未关闭自动发现的华为 ak_sk 账号允许发起查询，由 LTS 适配器按 service 自动匹配可见日志流（空 service/无匹配返回空结果），不再前置判 `lts_not_configured`。④空结果 limitation 增 `no_entries_at_or_above_min_severity`。**未经真实 SigNoz/LTS 实例校准**：severity_text 过滤键形态与关键字命中口径按单测钉扎，现场验收留 dev 手动。⑤**工作负载锚定检索（2026-12-12，P1-4a 已落地）**：`workload_resolution` 证据中无歧义的工作负载级解析（最多 2 个，按 namespace/kind/name 去重）派生锚定检索范围，按 `k8s.namespace.name` + `k8s.<kind>.name`（Deployment/StatefulSet/DaemonSet/Job/CronJob 类型属性键映射）资源属性过滤检索日志，**不依赖任何自报名称**；锚定查询先于 service.name 候选发出、共享单后端 24 次查询预算，命中条目以 `matched_workload` 标注（查询时归属，不依赖响应投影），事实措辞明示“经工作负载 … 锚定检索（基础设施属性过滤，不依赖自报名称）”。两阶段跨路径按“同秒+同级别+同正文”去重，保留锚定检索的标注副本。Pod 名只记入证据查询上下文 `query.workload_scopes` 供回放核对，不作为过滤条件（工作负载级窗口需覆盖同工作负载全部 Pod）。锚定检索零命中（含候选有日志而锚定无命中）以 limitation `no_entries_for_workload_scopes` 如实区分——这是 k8sattributes 缺失或窗口内无日志的信号；scope 类型无法映射属性键时不发出查询。仍存在的偏离：CMDB 缺口且工作负载未解析时候选只剩会话 `application_name`（T1）；trace 证据（L6）随 P1-4b 落地，见 `docs/ai-diagnosis-evidence-completeness.md` §5、§6.4。


## 连接来源工作负载解析证据（ai.workload_resolution.v1，证据完备性 P1-2）

- 证据类型 `workload_resolution`，schema `ai.workload_resolution.v1`；独立 `ev-<uuid>` 快照，`source_evidence_id` 指向 activity，fail-closed（未落库不进模型，失败只让自身转 error），可选证据语义同 postgres_db_log。
- **目的**：把数据库会话的客户端连接来源解析到“集群/命名空间/工作负载”，由网络与编排层事实得出，不依赖客户端自报的 `application_name`/`service.name`（见 `docs/adr-cmdb-trust-provenance.md` 决策 7）。
- **采集**：`PostgresCollector` 在 history 会话映射后、用采集内存里的完整客户端 IP，为生命周期优先级最高的最多 10 个 pid 各发起一次解析；时间锚点取该 pid 最早事务开启时间（缺失退化为首次采样）。解析器（`internal/ai/infrastructure/asset.WorkloadResolverAdapter`）顺序：①集群网络元数据分类（`evidence.ClassifyClientIP`，容器/ENI 网段）→②Pod IP 时间版本按 `pod_ip + 锚点时间 ±90s` 精确命中（`granularity=workload`、`method=pod_ip_time_version`、`trust_level=T3`；多行命中判歧义 `ambiguous=true`、`pod_ip_ambiguous`，不归属）→③CCE 节点 ECS 私网 IP（`granularity=node`，`overlay_l2` 附带 `overlay_snat_node_only`）→④云同步 ECS 私网 IP（`granularity=resource`）→⑤未解析（缺口码 `client_ip_unclassified`/`pod_inventory_gap`/`cce_rbac_denied`/`sync_mode_ces_no_private_ip`/`cce_network_metadata_missing`）。节点 ECS 都没有同步私网 IP 时（`ces` 模式）探测并给出 `sync_mode_ces_no_private_ip`。
- **payload**（`resolutions[]` 每 pid 一条）：`pid/client_network(/24 脱敏)/ip_class/method/granularity/trust_level/ambiguous/matched_at/cluster_resource_id/cluster_name/cluster_mode/namespace/workload_kind/workload_name/pod_name/node_name/owner_resource_id/gap_code/limitations`；快照另含 `inventory_observed_at`（Pod IP 清单最近观测时间，0=从未观测）、`limitations[]`（`pod_inventory_not_collected/pod_not_in_inventory/cce_rbac_denied/pod_inventory_refresh_failed/cce_network_metadata_missing/cluster_network_unavailable`）。**完整客户端 IP 只存在于采集内存阶段**，不进入 payload、Prompt、日志、审计；底层错误文本不进 payload，只留固定标识（如 `cluster_network:unavailable`）。结论按信息量排序（工作负载 > 节点 > 资源 > 歧义 > 未解析），字节裁剪从尾部丢弃。
- **自报名比对（P1-3）**：解析到工作负载级时，按 `(namespace, workload_kind, workload_name)` 反查 service.name 机器观测绑定（migration 0100，见 `ops/cloud-observability-contract.md` §5.5.12，限近 7 天仍被观测），与会话自报 `application_name` 比对，结果随 `resolutions[]` 输出（`self_reported_name/bound_services/service_binding_comparison`）：`consistent`（T2 名称互证，**不升级** T3 身份结论）/`inconsistent`（本身是需处置的发现：配置错误、连接串共用或中间代理）/`no_self_report`（无自报；有绑定时仍列出观测服务名）/`unverified`（平台无绑定观测，附 limitation `no_service_binding_for_workload`，自报仍只是 T1 线索）；任一侧集群名为空附 `service_binding_cluster_unverified`，两侧集群名均非空且不一致的绑定不参与比对。非工作负载级或歧义解析不输出比对字段。确定性事实措辞区分四态，inconsistent 明示为发现、unverified 不暗示应用无问题。
- **进入分析**：scenario `pglongtx` 生成确定性事实 `postgres_client_workload`（锚点 `/resolutions/{i}`，最多 3 条；节点级/资源级/歧义/未解析的措辞明确不声称工作负载，且不确认应用侧原因）；analyze-alert payload 键 `workload_resolution`、chat observation `data.workload_resolution_evidence`、手动补采响应 `workload_resolution_evidence_id`；锚点/关联/回放/校验与其他证据同一管道；会话级复用按 `source_evidence_id` 重组。
- **覆盖度**：`client_workload_resolution`（`application_cause_required`）：无歧义工作负载级解析 → `ok`（带 evidence_id，才满足应用原因必需组的身份链条件）；仅节点/非容器 ECS → `partial`；无解析 → `missing`，缺口码按 歧义 > `cce_rbac_denied` > `pod_inventory_gap` > `sync_mode_ces_no_private_ip` > `cce_network_metadata_missing` > `client_ip_unclassified` 择优；解析器失败 → `failed`（超时 `collector_timeout`）；解析器未装配 → `missing`（`workload_resolution_unavailable`）。
- **依赖与降级**：解析读 CMDB 集群网络 labels（P1-1）与 Pod IP 清单（0099，`asset.pod_inventory_enabled` 门控，见 `ops/cloud-observability-contract.md` §5.5.11）；清单 worker 未启用时诊断照常运行，解析如实给出 `pod_inventory_not_collected`，不影响会话/日志主链路。启用时诊断前按需刷新清单（陈旧度 >2 分钟，20 秒超时）。
- **未经真实环境验证**：Pod IP 命中依赖 CCE Kubernetes API 网关可达与 AK/SK 签名被接受（前置 E8）；SNAT/代理/NAT 路径下客户端 IP 可能不是 Pod IP（前置 E7，`proxy_in_path` 缺口码尚未自动判定）；以上由单测 + httptest + 回放 `pg-long-tx-workload-001` 钉扎形状，现场验收留 dev 手动。

## 调用链证据（ai.trace_evidence.v1，证据完备性 P1-4b）

- 证据类型 `trace`，schema `ai.trace_evidence.v1`；独立 `ev-<uuid>` 快照，`source_evidence_id` 指向 activity，fail-closed（未落库不进模型，失败只让自身转 error），可选证据语义同 postgres_db_log/workload_resolution。会话级复用按 `source_evidence_id` 重组（缺失退化为同 trace 唯一 activity），TTL 与 PostgreSQL 现场族一致（5 分钟）。
- **目的**：回答“事务开启时刻应用在做什么”——在锚点窗口内检索命中本实例的 db span，与应用日志构成 `application_cause_required` 组的二选一证据（design §6.4/§6.5）。
- **采集**：`PostgresCollector` 在应用日志采集后调用厂商中立 `TraceCollector`（独立超时 `ai.trace_evidence_timeout_ms`，默认 60000ms）。检索输入（服务候选/候选来源/工作负载锚定 scope/时间锚点）与应用日志**一次派生共用**，口径保证一致；无候选且无可用 scope 时证据 skipped（`no service candidates or workload scopes`）。
- **两阶段检索**：①工作负载锚定优先——`workload_resolution` 解析出的无歧义 workload 级 scope（最多 2 个）经 `TraceQuery.ResourceAttributes` 下推为 k8s 资源属性等值过滤（`k8s.namespace.name`/`k8s.deployment.name`/`k8s.pod.name`）；②`service.name` 候选兜底（每候选 × 锚点窗口）。两阶段命中按 (trace_id, span_id) 去重，同 span 以 k8s 锚定注解为准。
- **内存命中与坐标安全（决策 4 同口径）**：RDS 实例私网 IP 经 `ListInstances` 在采集内存阶段解析；`server.address` 机械拆 host:port 后仅按 **IP 字面量**内存比对。证据只持久化 `server_address_match=private_ip_literal` 枚举——**IP 原文/server.address 全文绝不进入 payload、Prompt、日志、审计、`query_params`**。hostname 形式不解析（E14 边界），记 limitation `trace_server_address_hostname_unresolved`；坐标解析失败/为空时证据 error/skipped 并记 `trace_instance_private_ip_unknown`。
- **身份强度如实标注**：`corroboration` 区分 `k8s_attributes`（基础设施属性锚定，不依赖自报 service.name）与 `service_name_only`（仅自报名匹配，强度较弱）；确定性事实与模型措辞不得把后者说成工作负载归属。
- **payload**（`spans[]` 每命中 span 一条）：`trace_id/span_id/service/operation/start_unix/duration_ms/error/db_system/db_name/server_port/server_address_match/corroboration/source_namespace/source_workload`，外加扩展查询派生的 `entry`（入口 span 摘要）与 `longest_child`（最长子 span 摘要）。**不采集 `db.statement`**——SQL 事实由 PostgreSQL 证据家族承担。快照另含 `query`（`service_candidates/service_candidate_sources/workload_scopes/windows/match_basis/queries_issued/backend_provider/backend_account_id`）与 `limitations[]`（`trace_no_service_candidates/trace_instance_private_ip_unknown/trace_server_address_hostname_unresolved/no_db_spans_in_anchor_windows/trace_expansion_budget_exhausted/some_trace_queries_failed/trace_query_budget_exhausted`）。
- **预算受控**：锚点窗口（≤4，与日志同一级联合并算法）×服务候选（≤5）×后端的查询放大上界 16 次，超出记 `trace_query_budget_exhausted` 提前停止；trace 扩展查询最多 5 条 trace，超出记 `trace_expansion_budget_exhausted`；span 上限与字节预算裁剪从尾部丢弃，计数保留。
- **后端诚实分层**：无凭证引用（fake scaffold 风险）的账号前置排除记 `fake_scaffold_results_excluded`；华为 APM 无法按服务/属性诚实聚焦，跳过记 `trace_backend_scoping_unsupported`；单后端查询全失败换下一后端，全部失败证据 error。span 属性查询必须 `IncludeSpanAttributes=true`。
- **进入分析**：scenario `pglongtx` 生成确定性事实 `call_chain_trace`（锚点 `/spans/{i}`，最多 3 条；措辞含入口/最长子 span、命中方式说明与 corroboration 强度区分，绝不出现 IP 原文）；analyze-alert payload 键 `trace`、chat observation `data.trace_evidence`、手动补采响应 `trace_evidence_id`；锚点/关联/回放/校验与其他证据同一管道。
- **覆盖度**：`call_chain_trace`（`application_cause_required`）：ok 且 ≥1 命中 span → `ok`（与 `application_logs` 二选一满足组条件）；ok 但 0 命中 → `optional_missing`（缺口码 `service_without_otel`，坐标缺失时 `call_chain_trace_unavailable`）；skipped/unsupported → `missing`（无候选时 `no_service_candidates`，否则 `call_chain_trace_unavailable`）；error → `failed`（`collector_failed`/`collector_timeout`）。trace 命中后 `missing_evidence` 不再列 `application_logs`（二选一组已被回答）；0 命中不抑制。
- **未校准项如实保留**：SigNoz resource 属性键形态、span 属性列形状、真实命中率的现场表现均**未经真实实例实测校准**（E12/E14 外部前置）；单测 + httptest + 回放 `pg-long-tx-trace-001` 钉扎形状，现场验收留 dev 手动。

## K8s 工作负载事件证据（ai.k8s_workload_events.v1，证据完备性 P1-8）

- 证据类型 `k8s_workload_events`，schema `ai.k8s_workload_events.v1`；独立 `ev-<uuid>` 快照，`source_evidence_id` 指向 activity，fail-closed（未落库不进模型，失败只让自身转 error），可选证据语义同 trace/workload_resolution。会话级复用按 `source_evidence_id` 精确挂回源 activity 重组。
- **目的**：回答“告警前 24h 该工作负载有没有重启/崩溃/OOM/被驱逐/扩缩容、有没有发布或回滚”（design §5.5 L9 的 K8s 侧）。K8s 事件在集群内是瞬态对象（保留期通常一小时级），诊断时按需采集并立即落库快照——适用 design“取到即保留”原则，不做后台全量采集。
- **类型边界（实施决策）**：design §6.4 表中的 `change_events` 是逻辑需求（平台变更单 + K8s 事件 + rollout + CI/CD），实施按“一个来源一个类型”拆分——平台变更单仍由 `recent_changes`（§10.26）承担；K8s 事件与 rollout 由本类型承担；CI/CD 发布仍无采集能力（前置 E20 未决，如实保留为能力边界）。**诊断时 `change_events` 覆盖语义 = `recent_changes` + `k8s_workload_events` 两条覆盖项共同回答**。
- **采集**：`PostgresCollector` 在应用日志/trace 采集后，从 `workload_resolution` 解析结果派生 scope——仅无歧义的工作负载级解析（`granularity=workload` 且 `ambiguous=false`）产生采集 scope，按 `(cluster_resource_id, namespace, workload_kind, workload_name)` 去重，上限 2 个（与应用日志锚定同一焦点约束 `applicationLogMaxWorkloadScopes`）；节点级/资源级/歧义/未解析不产生 scope。无 scope 时证据 skipped（`no workload-level resolutions to collect events for`），缺失整改方向在解析链而非事件采集本身，覆盖度不重复制造噪音。
- **数据源**：CCE Kubernetes API 网关只读 GET（同一签名/凭据/endpoint 模板管道，见 `ops/cloud-observability-contract.md` §5.5.11/§5.5.14）：scope 按 `(集群, 命名空间)` 归组，每组共享一轮三接口读取——`GET /api/v1/namespaces/{ns}/pods`（归属链）+ `GET /apis/apps/v1/namespaces/{ns}/replicasets`（归属链 + rollout 推导）+ `GET /api/v1/namespaces/{ns}/events`（事件本体）。命名空间经严格字符校验防路径注入；仅 GET、不读 secrets/configmaps/环境变量，与 Pod 清单同一 RBAC 只读范围（design §5.3 已含 `events`）。
- **归属与过滤（精确链，无名称猜测）**：事件按 involvedObject 归属——工作负载自身（`attribution=workload`，kind+name 精确相等）或其 ReplicaSet/Pod 后代（`attribution=replicaset|pod`，ReplicaSet 经 ownerReferences 解析到属主 Deployment、Pod 经 ownerReferences 链解析到工作负载，与 Pod IP 清单同一逻辑）；同名前缀工作负载（usage / usage-api）不会互相污染。`involvedObject.namespace` 与查询命名空间不一致的事件一律排除。时间过滤为窗口重叠语义：`lastSeen >= windowStart 且 firstSeen <= windowEnd`；时间为空的事件无法判定重叠，保守纳入（保留期本身就短，宁可保留供模型判断）。窗口为告警最后发生时刻前 24h（与 recent_changes 同一回看口径）。
- **rollout 推导**：仅 Deployment 类工作负载从 ReplicaSet `deployment.kubernetes.io/revision` 注解推导版本时间线：`desired>0` 为当前仍承载副本（Active），creationTimestamp 落窗内为窗内 rollout（InWindow）；回滚到旧 revision 会重新拉起旧 RS，因此 Active 与创建时间独立记录；revision 注解缺失时该字段为空如实呈现。非 Deployment 工作负载不推导，顶层 limitation `rollout_timeline_deployment_only` 如实表达。**该推导只反映 ReplicaSet 视角，无法区分发布与回滚的意图**，事实措辞保持中性。
- **payload**（`workloads[]` 每 scope 一节）：`cluster_resource_id/namespace/workload_kind/workload_name/status(ok|error|forbidden)/reason/events_total` + `events[]`（`type/reason/message/involved_kind/involved_name/attribution/count/first_seen_unix/last_seen_unix`，Warning 优先其次按最近时间倒序、上限 30 条/工作负载，截断计数经 `events_total` 保留）+ `revisions[]`（`replica_set_name/revision/created_at_unix/desired/ready/active/in_window/images(≤4)`，按创建时间倒序上限 10 条）+ **`pods[]`**（2026-12-31 扩容：`name/phase/ready/restart_count/node_name/containers[]`；容器字段 `name/ready/restart_count/waiting_reason/terminated_reason/terminated_exit_code/last_terminated_reason/last_exit_code/last_message`；异常 Pod 优先、上限 20 个）；快照顶层 `query`（`scopes/window_start/window_end/event_rows_read`——归属判定前读取的事件总行数，供回放核对查询口径）与 `limitations[]`（`k8s_events_retention_limited`——ok 且零事件时恒附：空结果不能区分“无事发生”与“保留期已过”；`rollout_timeline_deployment_only`；`cce_rbac_denied`）。**事件 message 客户端侧只保留截断首行（160 字符，probe 详情可能携带冗长响应体）**；容器终止消息同样截断 160 字符；不涉及 IP/凭据；底层错误文本不进 payload，只留稳定标识。
- **降级语义**：归属三接口（pods+replicasets+events）全部读取成功才纳入事件——归属不完整会把“归属不了”伪装成“窗口内无事发生”，宁可该节以 error/forbidden 如实呈现；revision 时间线独立于事件，replicasets 读取成功即推导；**Pod 健康同样独立于事件归属，pods 读取成功即保留 `pods[]`**（部分数据好过没有）。单工作负载失败只影响该节，其余节照常；至少一节 ok → 证据 ok（部分失败进 collection_errors）；全部失败 → 证据 error（`all workload sections failed`）；任一节 forbidden → 顶层 limitation `cce_rbac_denied` 并以同名缺口码进入覆盖度。账号解析/凭据/集群坐标任一失败 → 证据 error/skipped 并如实记 reason；集群资源行的账号归属与查询账号不一致时该组整体失败——**绝不跨账号借用凭据**（纵深防御）。采集总超时默认 30s。
- **进入分析**：scenario `pglongtx` EvidencePlan 声明需求（optional，无补查工具——缺失时整改方向在 RBAC/解析链）；确定性事实 `k8s_workload_events`（锚点 `/workloads/{i}`，最多 3 条；只表达正事实——Warning 事件与窗内 ReplicaSet 创建才生成，零事件零 rollout 不生成，“无重启无发布”由覆盖度 ok 表达不占事实预算；措辞含保留期约束提示与“不区分发布与回滚意图”中性声明）；analyze-alert payload 键 `k8s_workload_events`、chat observation `data.k8s_workload_events_evidence`、手动补采响应 `k8s_workload_events_evidence_id`；锚点/关联/回放/校验与其他证据同一管道。
- **覆盖度**：`k8s_workload_events`（optional）：ok → `ok`（含零命中——窗口重叠语义下"窗内无事件/无 rollout"是采集口径内的确定性回答，但 limitation `k8s_events_retention_limited` 随证据提示保留期约束）；无信封/skipped → `optional_missing`（缺口码 `evidence_not_collected`）；error → `failed`（RBAC 拒绝优先 `cce_rbac_denied`，其次 `collector_failed`/`collector_timeout`）。optional 级，不进应用原因必需组。
- **未经真实环境验证**：与 Pod 清单同源——网关 endpoint 模板、AK/SK 签名接受度、集群事件保留期真实时长均**未经真实集群实测**（前置 E8/E9）；事件 reason 词表按上游 K8s 约定实现，真实 CCE 集群的事件 reason 分布未校准。单测 + httptest 钉扎形状，现场验收留 dev 手动。

## 资产来源标注（migration 0073 配套）

进入 AI 上下文的资产快照携带来源与验证元数据：`source`（`cloud_sync` / `manual` / `identity_registration`）与 `verified` / `verification_source`。Chat prompt 要求模型在回答中引用具体应用或资源时披露其来源与验证状态：

- 云同步资源：来自云 API，视为可信事实；
- 手工登记资源：人工背书，视为可信事实；
- 身份登记资源且 `verified=true`：名称已被独立证据（SigNoz `service.name` 或 CMDB 云资源名） corroborate；
- 身份登记资源且 `verified=false`：名称仅来自客户端自报，模型必须明确标注"未验证"，不得当作既定事实输出结论，并建议在拓扑页"服务身份"中重新验证提升。

该约束属于回答质量契约，无独立接口变更；前端无需特殊处理。

## 附录 C：诊断引擎 v2 灰度（adr-ai-diagnosis-engine-v2）

- ~~`ai.engine_v2_enabled`~~ **已于 2026-12 批次 4.2 退役**：v2 是对话生成的唯一内核
  （意图路由 casual/reuse/refresh + 原生工具循环 + 自由文本最终回答），旧文本协议循环
  与灰度回滚通道一并删除；配置项不再存在，残留配置无效果。
  会话、幂等、证据采集、校验、审计等外层编排语义不变。
  provider 不支持原生协议时的行为：目录中存在该 provider 但缺原生能力——
  消息入口显式拒绝（FAILED_PRECONDITION，不落库不调用）；无可用 provider
  不属于此类，仍按 §10.17 既有 `model_unavailable` 降级语义落库。
- 新引擎协议语义：模型要么发起原生工具调用（`tool_calls`），要么输出自由文本最终回答；
  平台不再解析任何 JSON 回答信封。执行类工具永不下发模型可见清单。
- 能力边界：`tool_protocol`/`engine`/`intent`/`scenario`/`evidence_reused`
  写入回答校验元数据（answer.validation）供审计核对；批次 W10d 起
  `evidence_reuse_skipped`/`evidence_reuse_fallback` 作为可选补充字段记录复用跳过计数与
  无可用证据后回退 refresh 的原因。
  ~~图片输入（vision）走旧引擎~~ **已于 2026-12-06 批次 4.1 迁移**：native 协议多模态承载——
  user 消息带图序列化为 OpenAI 兼容 content parts（text + image_url，与文本协议同形状）；
  vision 门控不变（未开 `vision_enabled` 的模型在消息入口 400 拒绝，不落库不调用）；
  provider 缺原生能力时按上述入口门控显式拒绝（批次 4.2 起不再回退旧引擎 vision 通道）。
  ~~流式增量在 native 协议未实现~~ **已于 2026-12-06 落地**：native 路径流式与文本协议同口径
  （thinking/answer 增量、首块/空闲超时、未输出前重试、部分保留），工具回合中断/截断的
  分流语义见 §10.17.7；底层执行器未实现流式能力时引擎回退非流式 native（能力降级而非错误）。
- 场景包注册：`generic` 兜底 + `pglongtx`（PG 长事务）+ `hostsat`（主机资源饱和）+ `rdsconn`（RDS 连接使用率）+ `elb` + `evs` + `dms` + `dcs` + `rdsinst`（RDS 通用告警兜底）+ `ecsproc`（ECS 进程异常）+ `obs`（OBS 事件/时延）+ `network`（VPC/EIP/Subnet/Peering/Bandwidth/NAT/ER/CFW/VPCEP/可用性探测）+ `storage`（SFS/ES/DWS/CBR/DRS）+ `k8s`（Pod/host 与 SYS.CCE/AGT.CCE）在生产装配注册（`cmd/api/ai_scenarios.go`）；新增场景包不改变引擎内核（adr 决策 1，阶段 5 已验证退出条件）。
- **场景覆盖扩展（2026-12-23）**：`dcs` 增补事件型指标 `masterStandbyFailover` / `redisNodeStatusAbnormal` / `redisNodeStatusNormal`（只确认事件存在）；`network` / `storage` / `k8s` 为新增通用资源场景，均声明 metrics（必需）+ 周期/变更/日志/trace/拓扑/CMDB 拓扑可选证据，确定性分类只确认指标越限/事件存在（现象级），驱动因待证据确认；`generic` 增强为可从指标证据推导反复越限/周期画像事实、从 `recent_changes`/`cmdb_topology` payload 推导变更候选与拓扑规模事实，并产出保守的现象级根因 `metric_threshold_breach`/`metric_periodic_breach`（confidence=medium）与对应建议，Prompt 显式区分现象/驱动因/根因。
- **自由提问同源取证（2026-12-23；步骤 7/8 及同日修订 2026-12-26）**：无告警上下文且非闲聊模式时，优先从问题中确定性识别资源（引号/含 -_ 英文数字串/长实例 ID/≥4 位无横线英文名如 `orderdb` → 资产详情按完全一致 > 前缀 > 包含排序；唯一完全一致才自动取证，多个完全一致最多处理 5 个 ×2 关键指标且并发≤3，仅模糊命中列候选择而不取证，命中应用返回应用信息而非没找到，未命中/无权限明确说明，一类对象先反问名称但页面已选资源且问题未点名其他实例时直接用页面资源；问题资源优先于页面上下文并记录冲突）；无问题候选时再使用页面资源上下文（`resource.analyze`）。追问中出现新时间/新资源/切换资源意图强制刷新不复用旧证据；复用旧证据时分析窗口取复用证据真实窗口。命中资源后首轮自动采集与告警同源证据：所有时段统一由 `analysis_window` 计算（问题时间 > 页面 from/to > time_range > 告警 > 默认 1 小时，支持相对日期+时间段、点时段、最近 N 分钟/半小时/中文数字、今早、`12-24`/`12/24`/`12月24号` 等说法），按资源类型推导 1-2 个关键指标曲线（粒度随窗口自动调整）、自动执行 `cmdb.topology.get` / `changes.list` / `topology.get` 工具（经同一权限校验，变更窗口起点提前 24 小时）、经 CMDB 服务候选解析后采集应用日志（WARN+）与调用链（`ServiceScope`）。所有采集失败只记观测不阻断对话；仍保留模型按需追加只读工具的能力。
- 回放门禁：`go run ./cmd/ai-replay` 驱动 v2 引擎内核（批次 4.0 起唯一通道，`-engine` 开关随
  legacy 通道删除退役），活跃基线 `testdata/replay/baseline/baseline-engine-v2.json`；
  `testdata/replay/baseline/baseline.json` 是旧引擎删除前冻结的对照基准（2026-12-06 验证
  双通道 2/2 通过、turn 结构一致），供删除后行为漂移比对，不再是活跃门禁；
  样例必须提供 `script_native`（缺失即 LoadCase 校验失败）。
