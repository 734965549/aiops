# 云厂商只读接管与观测智能体契约
> 增强链路的实施事实与实测基线以 ops/huawei-ces-sync-contract.md §8.2 批次 X9–X16 补登为准（2026-12-09 活体验收校准）。


> 本文是云厂商只读接管与观测智能体的稳定契约：已落地章节对本闭环具备约束力，改动接口/状态机/权限码/迁移行为时必须同步更新本契约；尚未落地的事项以章节内"实现状态"块和"后续阶段/规划"标注为准，章节级总览见 §0。
> 当前 P0 主链路仍以 `alert-contract.md`、`ai-contract.md`、`execution-contract.md` 为准；本契约覆盖 Integration、Observability、Asset Sync、Inspection 及 Recommendation 到 Execution 的衔接。
> 全项目调用关系见 `docs/AI运维平台整体流程与调用关系.md`，用于对齐 Integration、Observability、Inspection、Execution 之间的调用边界。

## 0. 章节落地状态

| 章节 | 落地状态 | 说明 |
| --- | --- | --- |
| §2 权限码 | 大部分落地 | `integrations`/`observability`/`inspections` 已种子化（迁移 0018/0019/0020）；`notifications` 权限码已种子化（迁移 0077，批次 3.5） |
| §3 统一响应 | 已落地 | 沿用平台统一 envelope |
| §4 Integration API | 已落地 | 账号 CRUD、凭据不回显、字段级连接检查（见 §4.5）；checker 真实探测：signoz/prometheus 已实测 HTTP 探测，华为 AKSK 实测 CES ListMetrics（2026-12-04 起）；华为 agency 已落地 IAM token 真实探测（批次 N5a，边界见 §4.5），none 与 prometheus none 无 base_url 仍为材料校验占位（如实登记），capabilities 是默认声明非实测 |
| §5 Observability API | 部分落地 | 华为 AK/SK 指标真实、logs 配置 LTS 后真实、traces/topology 配置 APM 数字 ID 后真实（均 2026-12-04 起，未经真实账号验收）；SigNoz 凭据材料含 `base_url` 时 logs/traces/metrics/topology 走真实查询（topology 为 trace 派生；未配置凭据引用时回退 fake，样本带 `fake=true`），告警规则仍为 fake；Prometheus 凭据材料含 `base_url` 时 metrics/告警规则走真实查询（2026-12-04 起，否则回退 fake）；AI 定稿快照与证据详情 API/前端抽屉已落地（§5.4.2） |
| §5.5 Asset Sync | 已落地（增强覆盖按需） | CES `ces`/`hybrid` 主路径完成；EVS/OBS/ELB/CCE 增强缺口已修复（批次 H1/H2/3.6，未经真实账号验收）；CBR/SFS/NAT/VPCEP/APM 无原生增强客户端（非阻塞登记，见 `docs/huawei-ces-sync-backlog.md`） |
| §6 Inspection API | 已落地（边界见节内） | 策略 CRUD、手动触发、Finding/Recommendation、定时 Worker（2026-12-04 起，配置开关默认关闭）与转执行闭环已落地 |
| §7 Recommendation 到 Execution | 已落地 | 只允许 agent；medium_id 可选、缺省自动选择介体（批次 N2）；前端转执行对话框与 task_id/终态回写闭环已落地（2026-12-04 起）；任务创建与建议状态更新已经 ctx 事务传播合并（W1c），详见 §7 |
| §8 审计动作 | 大部分落地 | Integration/Observability/Inspection/Asset Sync 审计已接入；`notification` 审计动作已随通知模块落地（批次 3.5）；建议生成通知事件已接入巡检（3.5d，策略开关默认关） |
| §9 错误码 | 已落地 | 沿用平台错误码 |
| §10 验收脚本 | 大部分落地 | `e2e-integration`/`e2e-observability`/`e2e-asset-sync`/`e2e-inspection`/`e2e-execution-agent` 已存在；`e2e-notification.ps1` 已落地（2026-12-07，执行验收留 dev） |
| §11 运行配置 | 已落地 | 凭据加密密钥独立配置 |

> 维护者：改动"已落地"章节的对外接口、状态机、权限码、迁移行为时，必须同步更新本契约及对应 §0 状态；调整"未落地/规划"事项时更新对应章节内"后续阶段"标注即可。

## 1. 范围

本契约覆盖：

- 云厂商和可观测系统账号只读接入。
- 资源、拓扑、指标、日志、链路、告警的统一查询。
- 巡检策略、巡检运行、巡检发现和 AI 建议。
- Agent 工具调用权限、审计和安全边界。
- 建议通知与生成 Execution Task 的衔接。

不覆盖：

- 云厂商写操作。
- 绕过 Execution 的自动变更。
- 在 Prompt、日志、审计或前端状态中暴露密钥。

## 2. 权限码

| 模块 | 权限码 | 说明 |
| --- | --- | --- |
| integrations | `app:integrations:read` | 查看接入账号、能力和连通性 |
| integrations | `app:integrations:create` | 创建接入账号 |
| integrations | `app:integrations:update` | 更新、禁用接入账号 |
| integrations | `app:integrations:delete` | 删除接入账号 |
| integrations | `app:integrations:check` | 连通性测试 |
| observability | `app:observability:read` | 查询指标、日志、链路、拓扑和证据详情（§5.4.2） |
| inspections | `app:inspections:read` | 查看巡检策略、运行、发现和建议 |
| inspections | `app:inspections:write` | 创建/更新巡检策略，手动触发巡检 |
| notifications | `app:notifications:read` | 查看通知通道、模板和发送记录 |
| notifications | `app:notifications:manage` | 创建/更新/启停通知通道和模板 |
| notifications | `app:notifications:send` | 触发测试发送和发送记录手动重发 |

AI 工具权限建议：

| tool_code | mode | 说明 |
| --- | --- | --- |
| `cloud.resources.list` | readonly | 查询资源 |
| `cloud.metrics.query` | readonly | 查询指标 |
| `cloud.logs.search` | readonly | 查询日志 |
| `cloud.traces.query` | readonly | 查询链路 |
| `cloud.topology.get` | readonly | 查询拓扑 |
| `inspection.runs.create` | confirm | 手动触发巡检 |
| `notification.messages.send` | confirm | 对外发送建议 |
| `execution.tasks.propose` | confirm | 从建议生成执行任务 |
| `execution.media.list` | readonly | 查询可用执行介体 |
| `execution.tasks.dispatch` | deny | Agent 不得直接分发或执行任务 |

migration `0020` 另种子 `inspection.runs.create` 和 `inspection.findings.analyze` AI 工具权限，但当前没有对应可执行 AI 工具注册或 Handler；权限种子不代表工具能力已交付。

## 3. 统一响应

所有接口沿用平台统一响应：

```json
{
  "code": "OK",
  "message": "ok",
  "trace_id": "abc123",
  "data": {}
}
```

成功码必须是字符串 `"OK"`。

## 4. Integration API

当前提供 6 个账号路由和 `read/create/update/delete/check` 五类权限。所有路由使用 `AuthorizeStatic`：只检查 RBAC，不按 `owner_team`、region 或其他对象字段自动应用数据范围过滤。migration `0018` 默认将五类权限绑定 admin，并迁移/移除旧 `app:integrations:write`。

Integration 只管理账号、凭据引用、默认能力声明和字段级检查；真实观测/资源能力由对应 Provider Adapter 单独验收。

### 4.1 创建接入账号

- Method: `POST`
- Path: `/api/integrations/accounts`
- Auth: Bearer + `app:integrations:create`

请求体：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `account_id` | string | 否 | 业务 ID；为空时后端生成 |
| `name` | string | 是 | 显示名称 |
| `provider` | string | 是 | 当前支持 `huawei_cloud` / `signoz` / `prometheus` / `loki` / `elasticsearch` / `kubernetes` / `postgresql` / `mysql` / `zabbix`（批次 F6b），不含 `custom`；真实能力按 Provider Adapter 分开验收（kubernetes/postgresql/mysql 为 execution 凭据载体，见批次 11/12 登记） |
| `auth_type` | string | 是 | `ak_sk` / `agency` / `api_token` / `none`；须与 `provider` 兼容，见下表 |
| `regions` | string[] | 否 | 区域列表 |
| `project_id` | string | 否 | 华为云 project_id |
| `credential` | object | 视 auth_type | 凭据输入，仅写入时接收，不在响应中返回；`auth_type=none` 时可省略或传空对象 |
| `enabled` | boolean | 否 | 默认 true |
| `owner_team` | string | 否 | 数据归属团队 |
| `description` | string | 否 | 描述 |
| `extra_config` | object | 否 | provider 专属非敏感配置；华为新建省略或传空对象时默认 `sync_mode=native`（native-first N3 翻转；ces/hybrid 为分组口径显式可选项，模式语义见 `ops/huawei-ces-sync-contract.md` §4） |

`provider` 与 `auth_type` 兼容矩阵（创建/更新时校验，不兼容返回 `INVALID_ARGUMENT`）：

| provider | 支持的 auth_type |
| --- | --- |
| `huawei_cloud` | `none`, `ak_sk`, `agency` |
| `signoz` | `none`, `api_token` |
| `prometheus` | `none`, `api_token`, `ak_sk` |
| `loki` | `none`, `api_token`, `ak_sk` |
| `elasticsearch` | `none`, `api_token`, `ak_sk` |
| `zabbix` | `api_token`（批次 F6b） |

非 none 创建必须提供对应凭据：AK/SK 为 `access_key + secret_key`，agency 为 `agency_name + domain_name`，api_token 接受 `api_token` 或 `access_token`；Prometheus 非 none 另需 `credential.base_url`。

**Elasticsearch 凭据语义（批次 7d）**：`credential.base_url` **任意认证方式必填**（同 signoz/loki）；**token 双键语义**——`api_key` 发送原生 `Authorization: ApiKey` 头（优先级最高），`api_token`/`access_token` 发送 Bearer；`ak_sk` 复用为 basic auth 用户名/密码（同 loki）；可选 `index` 指定索引模式（默认 `logs-*`，**不建议 `*`**——会扫全集群索引）。鉴权头优先级：ApiKey > Bearer > basic。

**Zabbix 凭据语义（批次 F6b）**：`credential.base_url` **必填**（Zabbix 前端根，api_jsonrpc.php 由客户端拼接）+ `api_token` 必填（Zabbix 5.4+ Bearer 认证）；user.login 用户名/口令会话流程不支持（如实登记）。zabbix 账号能力声明仅 `alerts`——服务于告警拉取接入（ops/alert-contract.md §6.4），不进入观测查询/资产同步链路。regions 对 zabbix 无意义，不参与校验。

**Loki 凭据语义（批次 7c）**：`credential.base_url` **任意认证方式必填**（与 signoz 同语义——日志查询强依赖服务定位，none 时材料只含 base_url）；`api_token` 作 Bearer 令牌；`ak_sk` 复用为 **basic auth 用户名/密码**（`access_key`=用户名、`secret_key`=密码，适配 nginx/反向代理 basic auth 前置的 Loki 部署）；可选 `org_id` 发送 `X-Scope-OrgID` 头（多租户 Loki）。`none` 可省略凭据，但传入的非空配置仍会加密保存并使 `has_credential=true`。

regions 会去除空项、去重并排序。华为 region 只允许小写字母、数字和合法连字符；创建时的格式校验不代替 checker 对非 none 华为账号至少一个 region 的检查。

示例：

```json
{
  "name": "华为云生产账号",
  "provider": "huawei_cloud",
  "auth_type": "ak_sk",
  "regions": ["cn-north-4"],
  "project_id": "project-xxx",
  "credential": {
    "access_key": "AK...",
    "secret_key": "SK..."
  },
  "extra_config": {
    "sync_mode": "ces",
    "resource_group_name": "全部资源",
    "max_resources": 20000,
    "region_projects": [
      { "region": "cn-south-1", "project_id": "pid-south", "resource_group_id": "rg-south", "resource_group_name": "南方全量" }
    ]
  },
  "enabled": true,
  "owner_team": "sre"
}
```

`extra_config` 只允许保存 provider 专属非敏感配置，例如华为云资产同步的 `sync_mode`、`resource_group_name`、`resource_group_id`、`enterprise_project_id`、`max_resources`、`region_projects`（region → project_id 映射数组，每项可选填 `resource_group_id` / `resource_group_name`；多区域账号按 region 选用对应 project_id 与资源组，未命中回落账号顶层 `project_id` / 全局资源组）。服务端递归拒绝明显敏感键，普通未知非敏感键可保留；`region_projects` 数组项的未知字段会被拒绝。密钥、Token、AK/SK、密码等仍只能通过 `credential` 写入凭据仓库，不能进入 `extra_config`。

响应 `data`：

```json
{
  "account_id": "acc-<uuid>",
  "name": "华为云生产账号",
  "provider": "huawei_cloud",
  "auth_type": "ak_sk",
  "regions": ["cn-north-4"],
  "project_id": "project-xxx",
  "has_credential": true,
  "extra_config": {
    "sync_mode": "ces",
    "resource_group_name": "全部资源",
    "max_resources": 20000,
    "region_projects": [
      { "region": "cn-south-1", "project_id": "pid-south", "resource_group_id": "rg-south", "resource_group_name": "南方全量" }
    ]
  },
  "enabled": true,
  "owner_team": "sre",
  "created_at": 1710000000,
  "updated_at": 1710000000
}
```

账号、可选凭据引用和默认 capabilities 在同一事务创建。响应不包含 `credential`、密文、指纹或 `credential_ref_id`；`capabilities` 为 provider 默认声明，`last_check_status` 在首次检查前省略。

migration `0024` 增加 `extra_config`；`0029` 将仍为空配置的历史华为账号回填为 `sync_mode=native`，与新建账号默认 CES 区分。

### 4.2 列表

- Method: `GET`
- Path: `/api/integrations/accounts?page=1&page_size=20&provider=huawei_cloud&enabled=true`
- Auth: Bearer + `app:integrations:read`

查询参数：

- `page` 默认 1，`page_size` 默认 20、最大 100。
- `provider` 精确匹配，`enabled` 可选布尔筛选。
- `keyword` 对 name、account_id、owner_team 执行 ILIKE 包含匹配；前端列表筛选已含关键字输入（2026-12-07 起）。

列表只包含 `deleted=false`，按 `created_at DESC, id DESC` 排序，响应使用 `pagination.PageData` 形态。每项包含当前 capabilities 和最近一次检查的 `last_check_status`，不包含检查历史或凭据内容。

`GET /api/integrations/accounts/:account_id` 使用同一读权限；已软删除账号按 404 处理。

### 4.3 更新

- Method: `PUT`
- Path: `/api/integrations/accounts/:account_id`
- Auth: Bearer + `app:integrations:update`

更新为部分字段语义：

- `credential` 省略或传空对象时保留原凭据；传入非空内容时替换。当前没有通过更新清空凭据的语义，切换到 `auth_type=none` 也不会自动删除旧密文。
- `regions` 省略时保留，传 `[]` 时清空；`extra_config` 省略时保留，传 `{}` 时恢复 provider 默认配置。
- provider/auth_type 变化会校验新凭据或已存凭据；provider 变化还会刷新默认 capabilities。后端允许 provider 更新，但当前前端编辑弹窗禁用了该字段。
- 更新凭据或 provider 时使用事务；审计在更新成功后 best-effort 写入，不与业务同事务。

后端会拒绝明显敏感字段名，响应也会清理旧数据中的敏感 extra_config 键。

### 4.4 删除或禁用

- Method: `DELETE`
- Path: `/api/integrations/accounts/:account_id`
- Auth: Bearer + `app:integrations:delete`

账号行软删除并同时设置 `enabled=false`，保留用于审计/巡检证据；`integration_credential_ref` 中的凭据密文会在同一事务中硬删除，不再保留。capabilities 和检查历史没有随删除清理，软删除账号不再出现在列表，详情/更新/检查按 404 处理，当前无恢复接口。

仅需停用时可通过 PUT 设置 `enabled=false`，此时凭据仍保留，但连通性检查返回 412 `FAILED_PRECONDITION`。

### 4.5 连通性测试

- Method: `POST`
- Path: `/api/integrations/accounts/:account_id/check`
- Auth: Bearer + `app:integrations:check`

响应：

```json
{
  "status": "ok",
  "provider": "huawei_cloud",
  "capabilities": ["assets", "metrics", "logs", "traces", "topology", "alerts"],
  "checked_at": 1710000000,
  "message": "ok"
}
```

checker 出错时，服务生成 `status=failed` 的检查结果并保存脱敏 `message`；只要检查结果和 capabilities 成功落库，HTTP 仍为 200 且 `code="OK"`，调用方必须检查 `data.status`。账号不存在为 404，disabled 为 412，checker 未配置为 503，结果持久化失败才作为请求错误返回。

失败时 `message` 只能是脱敏摘要，不返回 AK/SK、Token、原始请求头或完整云端响应。每次检查写入 `integration_check_result`，账号 DTO 只返回最近一次 `last_check_status`，当前没有检查历史 API。

**实现状态（checker 按 provider 分形态——真实探测与材料校验占位并存）**：

| provider / auth_type | 检查方式 | 说明 |
| --- | --- | --- |
| `huawei_cloud` + `auth_type=none` | 字段校验 | 无需凭据，直接返回默认能力 |
| `huawei_cloud` + `auth_type=ak_sk` | 真实探测 | CES ListMetrics 只读探测验证凭据有效性（2026-12-04 起） |
| `huawei_cloud` + `auth_type=agency` | 真实探测 | 批次 N5a 起：IAM `POST /v3/auth/tokens`（assume_agency）换 token 探测，边界见下 |
| `signoz` | 真实探测 | `base_url` 缺失显式 failed_precondition；`GET /api/v1/version` 探测 query-service（2026-12-04 起），token 仅进请求头，401/403 归类凭据拒绝 |
| `prometheus` | 真实探测/占位 | 非 none 有 `base_url` 时 `GET /api/v1/status/buildinfo` 真实探测（2026-12-04 起）；`auth_type=none` 且无 base_url 无探测目标，保持材料校验占位绿（如实登记） |
| `loki` | 真实探测/占位 | 有 `base_url` 时 `GET /ready` 真实探测（批次 7c）；`auth_type=none` 且无 base_url 占位绿 |
| `elasticsearch` | 真实探测/占位 | 有 `base_url` 时 `GET /` 根端点真实探测（批次 7d，鉴权头优先级 ApiKey > Bearer > basic 与查询客户端一致）；`auth_type=none` 且无 base_url 占位绿 |
| `zabbix` | 真实探测 | 批次 F6b 双跳：`apiinfo.version` 端点探测 + `event.get` 凭据/权限验证；token 不落失败消息（alert-contract §6.4） |

`status=ok` 不证明网络可达、凭据有效、云端权限足够或每项 capability 可用。真实云 API/观测平台探活可在后续替换对应 Checker，不影响 Observability HTTP 契约。

**多区域探测语义（2026-12-21 多区域收口）**：华为云账号按配置区域逐 region 独立探测——`ak_sk` 对每个 region 用 `extra_config.region_projects` 解析后的 project_id（未命中回落顶层 `project_id`）执行 CES ListMetrics；`agency` 逐 region IAM endpoint 执行 assume_agency。聚合规则：全部区域通过 → `ok`，部分通过 → `degraded`，全部失败 → `failed`。多区域或失败场景 `message` 编码逐区域明细（`cn-south-1: ok; cn-north-4: credential rejected (401)` 形式，分号分隔，脱敏）；单区域账号保持旧消息形状（成功 `ok`、失败为脱敏详情）。`iam_endpoint` 显式覆盖时只探测该端点。`degraded` 表示至少一个配置区域的 project_id/权限/endpoint 存在问题——此前只测首区域，此类问题要到真正同步才暴露。

**agency 探测诚实边界（批次 N5a）**：assume_agency 语义上需要基础身份——材料中可选 `security_token` 作为 X-Auth-Token 基础 token；缺省时 IAM 返回 401，探测如实报告失败（不伪造占位绿）。实例元数据委托模式（ECS 附加 agency）v1 不支持，属上游设计决策项。`iam_endpoint` 材料字段可覆盖端点（专有云/测试）。探测通过仅代表 token 可换，不代表 Observability 数据面 agency 路径可用（`ResolveAKSK` 仍拒绝 agency，属后续批次）。

### 4.6 Provider 能力声明

连通性检查与 `integration_capability` 表使用下列 capability 字符串；Observability QueryService 按能力校验后再路由 Provider Port。

| capability | 说明 | 典型 Provider |
| --- | --- | --- |
| `metrics` | 指标时序 | `huawei_cloud` / `signoz` / `prometheus` |
| `logs` | 日志搜索 | `huawei_cloud` / `signoz` / `loki` / `elasticsearch` |
| `traces` | 链路 Span | `huawei_cloud` / `signoz` |
| `topology` | 服务/资源拓扑 | `huawei_cloud`（资源关系）、`signoz`（trace 派生） |
| `alerts` | 告警规则 | 全部 |
| `assets` | 云资源发现 | `huawei_cloud` |

**topology 与 traces 的关系**：`topology` 是独立能力，不隐含于 `traces`。Trace 派生拓扑的 Provider（如 SigNoz）在连通性检查时同时声明 `traces` 与 `topology`；来自 CMDB 或云资源关系的拓扑 Provider 可只声明 `topology` 而不声明 `traces`。`QueryTopology` 只校验 `topology` 能力，不复用 `traces`。

默认占位能力（fake / 连通性 checker）见 `internal/integration/domain/capability.go` 的 `DefaultCapabilitiesForProvider`；`prometheus` 默认仅 `metrics` + `alerts`，不含 `topology`。

创建时直接写默认声明；检查时若 checker 未返回 capabilities，也会补默认声明，包括 `status=failed` 的结果。因而 capabilities 是后续模块的门控元数据，不是在线实测通过清单，真实支持范围仍须按 §5 和对应 Provider 契约验收。

### 4.7 凭据存储与轮换边界

- 使用独立密钥派生 AES-GCM 密钥、随机 nonce 加密 credential JSON，密文首字节为当前 key version。
- `integration_credential_ref.external_ref` 和 `store_type=external_ref` 为预留模型，当前写入路径固定 `local_encrypted`，没有外部 Secret Manager 实现。
- 批次 N5b 起 Vault 支持 keyring 多版本解密：`integration.credential_encryption_keyring`（版本→密钥 map）中的历史密钥仅用于解密旧版本密文，加密写入始终使用当前版本。轮换流程：①新密钥进 `credential_encryption_key`/`_version`，旧密钥移入 keyring；②运行离线工具 `cmd/rotate-credentials`（`AIOPS_ROTATE_KEYRING` 环境变量提供旧密钥，不入配置文件/命令行）将存量密文批量重加密为当前版本——逐行事务，失败即中止，重跑安全（幂等）；③全部轮换完成后从 keyring 移除旧密钥。外部 Vault/KMS 集成仍不做（`external_ref` 为预留模型）。
- 创建账号/凭据/capabilities、更新凭据或 provider、删除账号/凭据、保存检查结果/capabilities 分别使用对应事务；审计不在这些事务内。

### 4.8 前端与审计边界

当前 `/integrations` 支持列表、Provider/启用筛选、创建/编辑、启停、删除、检查和 Asset Sync 入口；API 的 keyword、provider 更新、检查历史和凭据清空没有对应完整页面能力。

- 编辑不回显凭据，留空即保留；provider 在页面禁用修改。
- ~~页面缺少 `agency_name/domain_name`，agency 只能通过 API 完整配置~~（2026-12-13 复核：`CredentialMaterialFields.vue` 已提供 agency 材料字段，页面可配置 agency；`security_token`/`iam_endpoint` 等可选材料仍需 API）。
- 检查 HTTP 成功后页面统一显示成功 Toast，即使 `data.status=failed`；默认 capabilities 非空时可能不显示失败 message，验收必须看业务 status，不能只看 Toast。
- 页面只有华为 extra_config 纯函数 Vitest，没有完整账号页面测试。
- 创建/更新/删除/检查写 `resource_type=integration_account`、同名 action，Payload 不含凭据；审计为业务事务后的 best-effort，失败不回滚业务。

## 5. Observability API

当前只有 metrics/logs/traces/topology 四个公共查询路由，统一要求 Bearer + `app:observability:read`，使用静态 RBAC；账号删除/禁用由 AccountAdapter 拒绝，但公共查询不按 owner_team/region 做对象级数据范围过滤。AI 专用采集链路的账号数据范围校验是独立边界。

Provider 当前支持矩阵：

| Provider / auth | metrics | logs / traces / topology | assets / alerts |
| --- | --- | --- | --- |
| `huawei_cloud + none` | fake | fake | fake |
| `huawei_cloud + ak_sk` | 真实 CES `ShowMetricData` | logs：配置 `lts_log_group_id`/`lts_log_stream_id` 后真实 LTS**（2026-12-04 起），未配置显式失败；traces/topology：配置 `apm_business_id`（拓扑还需 `apm_env_id`）后真实 APM***（2026-12-04 起），未配置显式失败；均不返回 fake | 真实资源发现/同步与 CES 规则；CES 告警拉取见 Alert 契约 |
| `huawei_cloud + agency` | unsupported | unsupported | unsupported |
| `signoz`（含 api_token） | 真实（time_series builder，未实测校准） | logs/traces 真实*（未配置凭据引用时回退 fake）；topology 真实（trace 派生，未实测校准） | fake 告警规则，无 assets Port |
| `prometheus`（含 api_token/ak_sk） | 凭证材料含 `base_url` 时真实（2026-12-04 起，见下）；否则 fake | 无对应 Port | 凭证材料含 `base_url` 时真实 `/api/v1/rules`；否则 fake。无 assets Port |

> \* signoz logs/traces（2026-11-30 起）：凭证材料含 `base_url` 时走真实 `POST {base_url}/api/v3/query_range`（builder noop 列表查询，token 经 `SIGNOZ-API-KEY` 头传递、不落日志）；未配置凭证引用的账号回退 fake scaffold（数据自带 `fake=true` 标签）；该 fake scaffold 仅供产品脚手架/联调使用，AI 生产诊断证据链必须按 `fake=true` 显式排除，不得作为应用故障事实来源；凭证引用存在但材料缺 `base_url` 按配置错误显式失败（连通性检查同样拦截），401/403 映射 permission_denied；`base_url`/`api_token` 通过前端 Integration 账号表单写入凭证材料（signoz 任意认证方式都展示 Base URL 必填项），不直改数据库。logs 过滤映射 serviceName/body contains/traceID，traces 映射 serviceName/traceID，时间窗对齐 ms。契约按 SigNoz v0.x v3 API 实现，已经真实实例（ee 版本）实测校准：`selectColumns` 元素字段为 `key`；响应结构 `data.result[].list[]`、item 级 `timestamp`；日志 service 位于 `resources_string` 资源属性（过滤键 `service.name`）、trace id 为 snake_case `trace_id`；traces 的 `hasError` 为 bool、`durationNano` 为数字；客户端超时 60s（实测 1h 窗口 14-20s 且偶发抖动，长窗口建议控制）。连通性检查真实探测 `GET /api/v1/version`（10s 超时），失败如实返回 failed 不再占位绿色。过滤键经实测必须是 `v3.AttributeKey` 对象 `{key,dataType,type}`（字符串形式 400）：日志 service=`service.name`/resource、keyword=`body`/tag、trace_id=`trace_id`/span；链路 service=`service.name`/resource、traceID=`traceID`/span（驼峰）；`error_only` 翻译为服务端 `hasError`(bool/span) 过滤加本地兜底，`min_latency_ms` 按已解析 durationNano 本地过滤（数值型服务端过滤口径未实测不臆造）。
>
> metrics（2026-12-04 起）：走真实 `POST /api/v3/query_range`（time_series 面板 + metrics 数据源，builder 查询）。映射口径：`metric` 写入 `aggregateAttribute`（v3.AttributeKey 对象 `{key,dataType:"float64",type:""}`，形状按 SigNoz 开源仓库 `pkg/query-service/model/v3` 权威定义实现）；`aggregator` 仅支持 `avg/max/min/sum`（同时写入 time/space aggregation），空值默认 `avg`（time_series 面板必须有时间聚合，noop 对 metrics 无意义），其余显式报错不臆造（rate/increase 语义依赖指标类型知识，不在最小诚实口径内）；`dimensions` 转 AND 等值过滤（键 type=tag，与 logs/traces 的 AttributeKey 对象形式一致）；`stepInterval` 取 period（默认 60）。响应按 `data.result[].series[]` 解析（labels 携带分组、points 携带 `{timestamp(ms),value}`，数字与数字字符串宽容解析）。**该实现未经真实实例实测校准**（logs/traces 的 ee 实例实测在 metrics 接入前完成），响应形状与字段名以现场验收为准，契约如实登记；真实凭据下报错如实上抛不回退 fake。
>
> topology（2026-12-04 起）：**trace 派生**而非独立拓扑 API——单查询采样窗口内最近 1000 条 span（list 面板，selectColumns 含 `parentSpanID`），按 trace 内父子关系派生服务间调用边（父子 service 不同记一条 parent.service -> service；父 span 不在采样内或同 service 内部调用不产生边），节点 error_rate=错误 span 占比、p95 为最近秩百分位，边携带 call_count/error_rate。已知限制如实登记：采样截断导致跨窗/远端子图缺失时不臆造边；`application_id` 与 SigNoz service 无映射，不参与范围过滤（返回窗口内全图）；单查询 1000 上限不分页。未经真实实例实测校准。

> \* prometheus metrics/alert rules（2026-12-04 起）：凭证材料含 `base_url` 时走真实 `GET {base_url}/api/v1/query_range` 与 `GET /api/v1/rules?type=alert`（token 经 `Authorization: Bearer` 头传递、不落日志，401/403 映射 permission_denied）；未配置凭证引用的账号回退 fake scaffold（与 signoz 同语义），凭证引用存在但缺 `base_url` 按配置错误显式失败。PromQL 映射为**最小诚实口径**：`metric` 必须是合法 Prometheus 指标名（拒绝注入式表达式），`dimensions` 转 label matcher（键名校验、值转义），`aggregator` 仅支持 `avg/max/min/sum`（映射对应 `_over_time` 窗口函数，窗口=period）或空（原始值直查），其余 aggregator 显式报错；Prometheus 无 namespace 概念，`namespace` 非空显式报错不静默丢弃。规则无原生 ID，`rule_id` 为 `group/name` 组合；`enabled` 恒为 true（已加载即参与评估），运行态 state 不进 enabled 语义。未经真实实例实测校准，响应形状按 Prometheus v2 API 文档实现，真实环境验收留 dev 手动。

> \* signoz metrics（2026-12-04 起，批次 7e 复核登记）：凭证材料含 `base_url` 时走真实 `POST {base_url}/api/v3/query_range`（builder 查询，`dataSource=metrics`/`panelType=time_series`）；`metric` 作为 `aggregateAttribute`，`aggregator` 仅支持 `avg/max/min/sum`（同时作为 time/space aggregation）或空（默认 avg），其余显式报错；`dimensions` 逐项转 `tag` 类型 `=` 过滤（键序排序保证证据哈希确定性）；`period` 对齐 `stepInterval`（默认 60s），时间窗 ms。响应映射 `data.result[].series[].points`（ts 秒化），point value 宽容解析 float/数字字符串。fake 回退语义、鉴权与错误映射同 logs/traces 脚注。**未经真实实例实测校准**（logs/traces 已实测、metrics 按 v3 API 文档实现），真实环境验收留 dev 手动。


> \*\* huawei logs LTS（2026-12-04 起；2026-12-23 增多流与 IAM 自动发现）：`auth_type=ak_sk` 且 extra_config 配置 `lts_log_group_id` + `lts_log_stream_id` 时走真实 `POST /v2/{project_id}/groups/{group}/streams/{stream}/content/query`（LTS ListLogs，时间窗闭区间毫秒、倒序取新、`keywords` 精确搜索映射 keyword）。**多流（可选）**：extra_config 可追加 `lts_streams:[{lts_log_group_id,lts_log_stream_id,lts_service_name}]`，与主字段流去重合并；查询 service 时只查匹配服务名的流（无匹配且仅单个未命名流时保留单流兼容），空 service 查全部流；多流结果合并后按时间倒序截断到 Limit，任一目标流失败显式报错不静默丢流。**IAM 自动发现（2026-12-23 起，默认启用）**：未配置显式日志组/流且 `lts_auto_discover` 未显式设为 `false` 时，通过 LTS `ListLogGroups` + `ListLogStreams`（全局列表失败时回退逐组 `ListLogStream`）发现账号可见日志组/流，按 `service` 匹配流名/别名/组名/标签值（精确匹配优先，子串匹配要求 service 至少 3 字符），最多选择 20 条目标流；空 service 或无匹配返回空结果，不做全流扫描；发现结果按凭证哈希/项目/区域缓存 5 分钟，最多保留 500 条流。显式流配置始终优先且不触发发现；`lts_auto_discover:false` 且无显式流时保持显式失败不回退 fake。SigNoz 保持首选日志源。映射口径与限制如实登记：平台 LogQuery 无 region 字段，取账号首个 region 解析 project_id 与 endpoint；可选 `lts_service_name` 配置后作为该流的服务语义，查询 service 不匹配显式失败防静默查错流；`trace_id` 无服务端索引，按返回 content 本地子串过滤；`level` 无来源不臆造（空值）；LTS 响应无独立时间戳字段，`line_num` 官方文档描述为纳秒级时间戳但示例位数矛盾（16 位近微秒），按数量级启发式转换（>=1e18 纳秒/>=1e15 微秒/>=1e12 毫秒），解析失败 timestamp=0；未配置两 ID 且关闭自动发现时显式失败不回退 fake。前端 Integration 账号表单已暴露三个 LTS 字段（写入 extra_config）。**203 真实账号已验证**（2026-12-23）：ListLogGroups/ListLogStreams/ListLogs 可读，RDS 慢日志/错误日志流可按实例 ID 关键词检索并返回 labels（详见 `ops/ai-contract.md` postgres_db_log LTS 回退）。 AI 应用日志证据采集自 2026-12-11（证据完备性 P0-5）起对 `auth_type=ak_sk` 账号在既无显式 LTS 配置、又显式设置 `lts_auto_discover=false` 时查询前跳过，不发起必然失败的请求、不计入 `collection_errors`，改记 limitation/缺口码 `lts_not_configured`；默认开启自动发现时允许查询（见 `docs/ai-diagnosis-evidence-completeness.md` §3 D6）。

> \*\*\* huawei traces/topology APM（2026-12-04 起）：`auth_type=ak_sk` 且 extra_config 配置 `apm_business_id`（数字应用 ID）后链路走真实 `POST /v1/apm2/openapi/view/trace/span-search`，再配 `apm_env_id` 后拓扑走真实 env-topology。APM 为数字 ID 体系（应用/环境/组件均为 int64），平台无法推导必须由用户从 APM 控制台配置。映射口径与限制如实登记：`trace_id`/`min_latency_ms`（time_used_min）服务端过滤；**service 过滤无诚实映射**（span 无服务名只有数字 ID），传入非空 service 显式失败不静默丢弃；`error_only` 按 has_error 本地过滤；时间格式按官方文档 `"2006-01-02 15:04:05"`（UTC 转换，时区未文档化）；单页查询不分页；span 的 Service 字段无来源留空，operation 取 real_source->source->class_name 最佳可用；start_time/time_used 毫秒单位未实测。拓扑：`application_id` 与 APM 数字 ID 无映射不过滤（返回环境全图）；env 拓扑响应无错误率/调用量统计，节点 error_rate/p95 与边 call_count 留零不臆造；单 trace 调用链拓扑（ShowTopology）与平台窗口拓扑语义不同未接入。前端账号表单已暴露两个 APM 字段（数字校验，非法输入不入库）。**未经真实云账号验收**。


capabilities 是 Integration 默认声明和 QueryService 的第一道门控，不是实测结果。真实凭据下不支持的能力必须显式失败，不能回退 fake。~~`signoz` 和 `prometheus` 当前即使配置 token 也仍返回确定性 fake 样本~~ signoz logs/traces/metrics/topology 与 prometheus metrics/alert rules 已真实接入（未配置凭证引用时回退 fake 样本）；signoz alert rules 仍 fake。

真实华为资源同步以 CES 资源分组为主路径：显式组未命中失败，默认候选名均未命中时进入 `all_groups` 并集；该并集不等于未分组资源全量。完整模式与 stale 门控见 `ops/huawei-ces-sync-contract.md`。

响应、日志、审计中不得出现 AK/SK、`Authorization` header 或原始敏感云端报错；真实华为凭据由服务端 `CredentialProvider(integration_credential_ref + vault)` 解密，见 `cmd/api/main.go`。

### 5.0 Provider Port（Application 层）

Observability application 通过以下 Port 屏蔽厂商差异；infrastructure 按 `provider` 注册 `ProviderEntry`，QueryService 按能力对小 Port 做类型断言（真实 adapter 只需实现其支持的能力，如 Prometheus 仅 metrics/alerts）：

| Port | 方法 | 说明 |
| --- | --- | --- |
| `MetricQueryPort` | `QueryMetrics` | 指标时序 |
| `LogSearchPort` | `SearchLogs` | 日志搜索（脱敏摘要） |
| `TraceQueryPort` | `QueryTraces` | 链路 Span |
| `TopologyQueryPort` | `QueryTopology` | 服务拓扑（需账号声明 `topology` 能力） |
| `AssetDiscoveryPort` | `ListResources` | 云资源发现，供 Asset Sync / AI 资源工具复用；无独立公共 HTTP 路由 |
| `CloudFullSyncPort` | `ListAllResources` | 云资源全量同步发现（Asset Sync 专用，不受交互查询 `limit <= 500` 限制） |
| `AlertRuleQueryPort` | `ListAlertRules` | 告警规则（AI 规则体检复用）；返回含 `metric/operator/threshold/unit/window_seconds` 可选字段以及 `resource_count/resources`（关联资源总数与前 3 个维度样本）。huawei `auth_type=none` 走 fake，`ak_sk` 走真实 CES V2 `ListAlarmRules`，`agency` 返回 unsupported |
| `AlarmRecordPullPort` | `PullAlarmRecords` | CES V2 告警记录拉取，供 Alert 模块使用；不是公共 Observability 路由 |

`rds_history_client.go` 另为 AI RDS for PostgreSQL 历史会话、等待事件、Top SQL、可选实例 `time_zone` 元数据与私网坐标（均走 `ListInstances` 的 `private_ips`）提供只读客户端；它不属于公共 Observability HTTP 路由，实例和数据范围由 AI 调用链约束。私网坐标仅用于调用链证据（P1-4b）`server.address` 的**内存命中判定**：绝不写入证据 payload/日志/Prompt/审计，也不下推为可观测后端的查询过滤（`obs_evidence_ref.query_params` 会持久化查询口径，坐标下推等同于落库）。

账号解析依赖 `IntegrationAccountPort`（adapter 包装 Integration 仓储），QueryService 编排：能力校验 → Provider Port → `obs_evidence_ref` → 审计。生产仓储已配置时，证据保存失败会终止查询；审计在证据之后 best-effort 写入。测试或未装配仓储的调用可只生成 evidence_id，不能据此证明生产已落库。

第一阶段 fake provider 覆盖 `huawei_cloud`、`signoz`、`prometheus`；CI 无需云密钥。`huawei_cloud` 在 API 装配时已注入 `CredentialProvider`（integration credential repo + vault），`auth_type=ak_sk` 可走真实 CES 指标查询；`signoz`（logs/traces/metrics/topology）与 `prometheus`（metrics/alert rules，2026-12-04 起）含 base_url 凭证时走真实查询，其余仍 fake。

查询服务在 application 层统一归一化默认值和上限后再调用 Provider Port。`ListResources` 与 `ListAlertRules` 的 `limit` 默认 100、最大 500；超过上限返回 `INVALID_ARGUMENT`，不得把超大 limit 透传给真实 provider。

### 5.1 查询指标

- Method: `POST`
- Path: `/api/observability/metrics/query`
- Auth: Bearer + `app:observability:read`

请求体：

```json
{
  "account_id": "acc_xxx",
  "provider": "huawei_cloud",
  "region": "cn-north-4",
  "namespace": "SYS.ECS",
  "metric": "cpu_util",
  "dimensions": {
    "instance_id": "ecs-xxx"
  },
  "from": 1710000000,
  "to": 1710003600,
  "period": 60,
  "aggregator": "avg"
}
```

`period` 默认 60 秒，平台通用最小 10 秒；HTTP 查询单次时间窗口最大 7 天，按 window/period 估算最多 1440 点，超过限制返回 `INVALID_ARGUMENT`。AI 只读工具路径（`ops/ai-contract.md` §10.12.1）允许超过 7 天、最长 30 天的窗口，但 `period` 不得小于 3600（小时级），仍受 1440 点上限约束。

~~当前公共 HTTP Handler 不接收 `project_id`~~ 2026-12-04 起公共指标查询请求体支持可选 `project_id`（前端类型已同步），显式指定时优先于账号解析；缺省仍按账号顶层 project_id 或 `extra_config.region_projects` 的 region 映射解析。内部 `domain.MetricQuery` 和 AI 路径才支持显式 project_id，不能把早期示例当作公共逐请求覆盖能力。

华为真实指标另要求 region 属于账号、namespace 必填、1–4 个 dimensions，且最终 project_id 可解析。CES 请求只接受其 period/filter 枚举，filter 为 average/avg/max/min/sum/variance/var。平台公共查询仍要求 period>=10；华为适配层不会把非枚举值直接发给 CES，而是向上归一到最近支持的聚合粒度（例如 period=10→60、61→300），超过最大枚举时钳到 86400，因此请求 period 不保证等于实际取数粒度，调用方应优先使用 CES 枚举值。CES `period=1` 表示“指标原始周期”而非 1 秒，但当前公共 QueryService 因通用最小值不直接接受；AI 证据链对告警 `period=1` 有单独的保守粒度推导。

响应 `unit` 优先取 provider 数据点单位；provider 未返回时按官方文档固定表推断（`rds001/rds002/rds039` 使用率、`rds072/rds083` 连接数使用率为 `Percent`，`rds045` 为 `MiB`，`rds073` 为 `s`，`rds042`/`active_connections` 为 `Count`，`oldest_transaction_duration` 为 `ms`）。未登记指标保持空字符串，不得按名称后缀臆造单位。

响应：

```json
{
  "series": [
    {
      "metric": "cpu_util",
      "unit": "Percent",
      "labels": {
        "instance_id": "ecs-xxx"
      },
      "points": [
        { "ts": 1710000000, "value": 42.1 }
      ]
    }
  ],
  "evidence_id": "ev-<uuid>"
}
```

### 5.2 搜索日志

- Method: `POST`
- Path: `/api/observability/logs/search`
- Auth: Bearer + `app:observability:read`

请求体：

```json
{
  "account_id": "acc_xxx",
  "provider": "huawei_cloud",
  "service": "payment-service",
  "resource_id": "res_xxx",
  "keyword": "timeout",
  "trace_id": "",
  "from": 1710000000,
  "to": 1710003600,
  "limit": 100
}
```

`limit` 默认 100，最大 500；超过上限返回 `INVALID_ARGUMENT`。响应只返回脱敏日志摘要和原始日志引用，不默认返回完整敏感日志。

**内部字段 `MinSeverity`（2026-12-11，证据完备性 P0-5）**：`domain.LogQuery` 另有仅供 AI 只读证据采集使用的最低日志级别（TRACE/DEBUG/INFO/WARN/ERROR/FATAL，经 `normalizeLogQuery` 大写归一），**不属于本接口请求体**，HTTP handler 不绑定该字段；为空时不参与查询哈希，既有 `query_hash` 不变。signoz 下推为 `severity_text IN (…)`（枚举 ERROR/error/Error 等常见大小写拼写，过滤键与 `trace_id` 同为日志静态列，**未经真实实例校准**）；其它后端不下推，由 AI 采集器按 `domain.SeverityAtLeast` 本地过滤（级别无法识别的条目，如 LTS 不返回级别，保守保留）并以 limitation `min_severity_filtered_locally` 登记。`obs_evidence_ref.summary` 不保存 `keyword` 原文，只可保存 `has_keyword`、`keyword_hash`、`keyword_len` 等脱敏摘要字段。

**内部字段 `ResourceAttributes`（2026-12-12，证据完备性 P1-4；2026-12-13 P1-4b 扩展到 TraceQuery）**：`domain.LogQuery` 与 `domain.TraceQuery` 另有仅供 AI 只读证据采集使用的资源属性等值过滤，**不属于本接口请求体**，HTTP handler 不绑定该字段；用于按 k8sattributes 属性（`k8s.namespace.name`/`k8s.deployment.name` 等）做工作负载锚定检索。归一规格与日志同一套（`normalizeResourceAttributes` 共用）：键值 trim、空键值丢弃、键 ≤128 字符、值 ≤256 字符、最多 6 个键（超出按排序确定性截断）。signoz 两侧均下推为 `resource` 类型 string 等值过滤（按键排序确定性渲染，键形态**未经真实实例校准**，与 service.name 过滤同一口径）；其它后端忽略该字段与否取决于 provider 实现，采集侧按显式失败/空结果如实处理。trace 侧的 `ErrorOnly`/`MinLatencyMS` 本地过滤回退语义不因该字段改变。

### 5.2.1 Loki LogQL 映射约定（批次 7c）

`provider=loki` 账号的日志搜索编译为 LogQL `GET /loki/api/v1/query_range`：

| 统一查询字段 | LogQL 映射 |
| --- | --- |
| `service` 非空 | 流选择器 `{service=~"<字面转义>"}`（正则元字符转义为字面匹配） |
| `service` 为空 | `{job=~".+"}` 宽选择器（Loki 强制至少一个流匹配器） |
| `keyword` / `trace_id` / `resource_id` | 依次追加行过滤 `` |= `内容` ``（反引号剥离防注入） |

- `direction=backward`（最新优先），时间戳 ns epoch 与秒互转；`limit` 默认 100。
- 响应映射：`service`/`level` 按流标签 `service|service_name|app|job|container`、`level|severity|log_level` 优先级提取；`trace_id` 从行内 `trace_id=` 标记 best-effort 提取。

**已知边界**：
- 宽选择器（无 service）在大日志量 Loki 上开销高，调用方应尽量传 service/keyword 收窄；
- Loki 标签体系部署差异大（service/job/app 命名无标准），平台不做标签自动探测——资源维度统一走行过滤而非标签假设；
- `/ready` 探测覆盖连通性但不验证租户数据可见性。

### 5.2.2 Elasticsearch query DSL 映射约定（批次 7d）

`provider=elasticsearch` 账号的日志搜索编译为 `POST /<index>/_search` query DSL：

| 统一查询字段 | DSL 映射 |
| --- | --- |
| `service` 非空 | `bool.filter` 加 `multi_match`（fields：`service.name`/`service`/`job`，best_fields） |
| `from`/`to` | `bool.filter` 加 `range @timestamp`（epoch_millis） |
| `keyword` / `trace_id` / `resource_id` | 依次追加 `bool.must` `match_phrase` on `message` |
| 全部为空 | `match_all` |

- `size=limit`（默认 100）、`sort @timestamp desc`、`track_total_hits=false`；索引来自 `credential.index`（默认 `logs-*`）。
- 响应映射：`_source` ECS 字段兼容**点号键与嵌套对象两形态**（`service.name`/`service`/`job`、`log.level`/`level`、`trace.id`/`trace_id`）；`@timestamp` ISO8601 转 epoch 秒；`ref` 携带 `<index>/<doc_id>` 可回查原文。

**安全决策**：keyword 走 `match_phrase` 而非 `query_string`——match_phrase 不解析查询操作符，输入天然注入免疫（测试钉扎）。

**已知边界**：
- 假设 ECS `message` 字段存在——非 ECS 命名部署搜索返回空而非报错；
- `multi_match` 是对 ES 字段类型（keyword vs text）部署不确定性的折中，极端定制 mapping 可能失配；
- 深分页（search_after/scroll）v1 不支持，单页语义与 signoz/loki 一致；
- 连接探测 `GET /` 根端点在部分托管 serverless ES 行为差异如实返回，不假装绿。

### 5.3 查询链路

- Method: `POST`
- Path: `/api/observability/traces/query`
- Auth: Bearer + `app:observability:read`

请求体：

```json
{
  "account_id": "acc_xxx",
  "provider": "signoz",
  "service": "payment-service",
  "operation": "POST /pay",
  "error_only": true,
  "min_latency_ms": 500,
  "from": 1710000000,
  "to": 1710003600,
  "limit": 50
}
```

`limit` 默认 50，最大 1000；超过上限返回 `INVALID_ARGUMENT`。

### 5.4 查询拓扑

- Method: `GET`
- Path: `/api/observability/topology?account_id=acc_xxx&application_id=app_xxx&from=1710000000&to=1710003600`
- Auth: Bearer + `app:observability:read`

`account_id`、`from`、`to` 必填。响应包含节点、边、调用量、错误率和 P95 等摘要字段；当前 DTO 没有 P99。这里的运行时调用拓扑与 CMDB `/assets/topology` 是不同模型。

### 5.4.1 证据引用与 AI 定稿快照

普通成功查询生成 `ev-<uuid>` 并保存 query_hash、脱敏 summary 和 status=ok；Metrics 还保存 provider、trace_id、实际 query_params、资源标识、业务窗口和 collected_at，但 payload 为空。Logs 的 keyword 只保存 hash/len，不保存原文。历史 0019 证据在 0060 后仍保持 summary-only，不伪造 payload。

AI 指标使用 SnapshotRequired 时，初始记录为 collecting；只有定稿快照保存成功后才以 ok 进入模型支持性证据：

```text
采集 -> 统计/降采样/大小裁剪 -> SaveSnapshot -> payload/payload_hash -> 模型输入
```

- 对话路径每序列最多 288 点，`sampling.strategy=stride_first_last` 保留首末点；峰值时刻（`peak_at`）、破限片段/越限时长统计与紧凑 `breach_episode_windows`（连续破限片段首末点）都基于完整序列计算并在裁剪后保留。
- payload 默认最多 32KiB，超限时先清 points、再清 metrics；original_count/retained_count 记录裁剪前后总点数，retained_count 在 payload/summary 而非独立列。
- payload_hash 是定稿 payload 经规范化 JSON/JSONB 的 SHA-256，不是云端原始响应 hash。
- OK 证据存储未配置、编码或保存失败会 fail-closed：转 error、清 metrics/evidence_id，不作为支持性 references。
- skipped/permission_denied/unsupported/error 可尽力保存失败快照用于追踪，但不能作为支持性引用。

`SnapshotStore` 也保存 PostgreSQL 长事务证据族：主证据为 `evidence_type=postgres_activity`、`schema_version=ai.postgres_activity.v2`，payload 是按 pid 聚合的会话生命周期与轮次元数据，不再嵌入原始会话/Top SQL/等待事件数组；Top SQL 与等待事件分别保存独立 `evidence_type=postgres_top_sql`（`ai.postgres_top_sql.v1`）和 `postgres_wait_events`（`ai.postgres_wait_events.v1`）快照，携带各自 evidence_id、`source_evidence_id` 与截断计数；存在锁信号时还会保存独立 `evidence_type=postgres_lock`、`schema_version=ai.postgres_lock.v1` 快照（blocked/blocking edge、limitations 与截断计数）。这些证据共用同一业务窗口和 hash/canonical JSON 校验；v1 activity 历史快照仍按原 payload 解码用于详情、会话复用与回放。详细诊断语义见 `ops/ai-contract.md`。 2026-12-13 起（证据完备性 P2-2）新增 `evidence_type=postgres_held_locks`、`schema_version=ai.postgres_held_locks.v1`：告警触发链只读直连采集的实例内现场（空闲事务持锁/xid 分配/按账号语句统计），固定版本化模板、内核级只读事务、每实例频率上限；payload 只含 `u:`/`d:` 前缀哈希与对象名白名单形态，账号名/SQL 文本/queryid 不进证据；安全模型与触发边界见 `ops/ai-contract.md` §10.31。 2026-12-19 起（证据完备性 P1-8）新增 `evidence_type=k8s_workload_events`、`schema_version=ai.k8s_workload_events.v1`：诊断链随连接来源解析派生的工作负载 K8s 事件/rollout 快照（CCE Kubernetes API 只读三接口，ownerReferences 精确归属，ReplicaSet revision 推导），`source_evidence_id` 指向 activity；读取面与安全口径见 §5.5.14，诊断语义见 `ops/ai-contract.md` "K8s 工作负载事件证据"节。 2026-12-08 起（批次 W1f）新增 `evidence_type=alert_snapshot`、`schema_version=ai.alert_snapshot.v1`：AI 分析/对话读取告警快照即定稿落库（evidence_id 注入快照本体，模型所见与证据抽屉逐字节一致），诊断 facts 携带 `evidence_id` + pointer `/alert`；payload 为 `AlertSnapshotEvidenceResult`（schema_version/evidence_id/trace_id/collected_at/status/alert_id/application_id/resource_id/truncated/alert），无账号归属（数据范围校验按无账号行回退 RBAC 既有口径），超限先裁 annotations 再裁 labels/description；落库失败 best-effort 降级为无锚点事实，不阻断分析主链路。

证据详情公共查询接口与前端证据抽屉见 §5.4.2；普通 evidence_id 不保证存在 payload（历史 summary-only 证据 payload 为 null）。

**留存治理（migration 0068，P1-3 首版）**：后台 `EvidenceRetentionWorker` 默认每 3600 秒执行一轮。`ai.evidence_retention_days` 默认 180 天，按证据行 `created_at` 判定到期；`ai.evidence_storage_budget_bytes` 默认 5 GiB，容量口径为仍保留 `payload` 的 JSONB 文本化字节数近似值（不承诺包含索引、summary 或存储页开销）。到期或超预算时按最旧优先清理，仅把 `payload` 置空并写入 `payload_purged_at` 与 `payload_purge_reason=retention_expired/storage_budget`；证据行、`payload_hash`、脱敏查询、窗口、采集时间、状态、截断计数以及 `obs_evidence_link` 关联均保留。单轮最多扫描 20 批以防异常占用；极端超过该批量的 backlog 会在后续周期继续收敛。清理成功写一条 `observability_evidence/evidence_retention_cleanup` 审计，payload 只含数量、预算和保留天数，不含证据内容。

**证据-主体关联（migration 0066，P0-3 切片 1）**：`obs_evidence_link` 记录 `evidence_id -> subject_type + subject_id + relation`；subject_type 枚举 `alert/ai_session/ai_message/analysis_run/asset_resource`，relation 枚举 `supporting/missing/context`。关联写入按自然键幂等、best-effort（失败只写 Warn 日志，不阻断诊断）；悬空 evidence_id 拒绝关联。当前写入点与语义（P0-3 切片 4 完成）：

| 链路 | subject_type / subject_id | relation | 说明 |
| --- | --- | --- | --- |
| AI 对话（SendMessage） | alert / ai_session / ai_message（assistant 消息 ID） | supporting | status=ok 证据实际支撑回答；关联在回答落库后写入 |
| AI 对话与告警分析 | 同上主体 | missing | 非 ok 但已落库（error/denied/skipped）的证据表达本轮覆盖缺口 |
| 告警分析（analyze-alert） | alert / analysis_run（conversation_id） | supporting / missing | analysis_run 主体 ID 即本次分析的 conversation_id（与审计同一标识） |
| 告警触发采集（P1-2 worker） | alert | context | 平台主动采集的现场快照，区别于对话诊断的 supporting |
| 全部链路 | asset_resource（证据资源标识） | context | 证据携带平台 resource_id 时按资源归属导航 |

analysis_run 无独立实体表：analyze-alert 每次执行生成 conversation_id 作为运行标识并写入审计 ResourceID，关联表以同一标识导航回放。

### 5.4.1.1 按主体反查证据（回放导航，design §5.7）

- Method: `GET`
- Path: `/api/observability/evidence-links?subject_type={type}&subject_id={id}`
- Auth: Bearer + `app:observability:read`

返回某主体（alert/ai_session/ai_message/analysis_run/asset_resource）关联证据的导航条目：`evidence_id/relation/evidence_type/provider/collector/status/reason/account_id/resource_id/window/collected_at`，按 collected_at 倒序，上限 100 条。**不返回 payload**——原始数据复查仍走 §5.4.2 详情接口。

**权限语义**：与详情接口同一对象级数据范围校验，但校验失败的条目**静默排除**而非整单拒绝（列表是导航便利，详情接口才是强制点）；悬空关联（证据行不存在）跳过。非法 subject_type 或空 subject_id 返回 `INVALID_ARGUMENT`（HTTP 400）。每次反查写一条 `evidence_links_list` 审计（含 subject 与计数）。

### 5.4.2 证据详情查询（migration 0060 快照基础，P0-2 落地）

- Method: `GET`
- Path: `/api/observability/evidence/{evidence_id}`
- Auth: Bearer + `app:observability:read`

返回单条证据的完整详情，供前端证据抽屉做原始数据复查。与普通查询只回 evidence_id 不同，本接口返回定稿 payload 快照与完整性校验字段。

**权限模型**：

1. 路由层静态 RBAC `app:observability:read`（与四类查询端点同一权限码，不新增权限）。
2. 服务层对证据所属账号做对象级数据范围校验：按 `account_id` 解析账号归属（`owner_team` / 首个 `region`），经统一授权服务判定；不通过返回 `PERMISSION_DENIED`（HTTP 403）。
3. 归属解析包含已停用与软删除账号——历史证据在账号停用/软删除后仍按原归属校验；账号行完全不存在（从未入库或硬删除）时无法确定归属，回退为仅 RBAC，并写 Warn 日志。该回退是已登记边界，不能据此宣称全量对象级隔离。
4. `account_id` 为空的平台内部证据只做 RBAC。
5. 数据范围校验失败、证据不存在、无权限三种情况语义分离：403 表示拒绝（含数据范围不覆盖），404 表示证据不存在，401 表示未认证；错误响应不返回 payload 的任何部分。

**响应字段**（`data`）：

| 字段 | 说明 |
| --- | --- |
| `evidence_id` / `trace_id` | 证据业务 ID 与采集链路 trace |
| `account_id` / `provider` / `collector` | 来源账号、Provider 与采集器版本 |
| `evidence_type` / `query_type` / `query_hash` | 证据类型、查询类型与规范化查询哈希 |
| `query_params` | 脱敏后的完整查询参数（对象；无凭据） |
| `resource_id` / `cloud_resource_id` | 平台资源与云资源标识，未关联为空串 |
| `window_start` / `window_end` / `collected_at` | Unix 秒；业务时间窗口与实际采集时间 |
| `status` / `reason` | `ok` / `error` / `skipped` / `denied` 等及原因；非 ok 证据不能支撑事实 |
| `summary` | 列表用脱敏摘要（对象） |
| `payload` | 定稿快照原始 JSON；**历史 summary-only 证据（0060 之前）、采集失败证据或已被留存治理清理的证据为 null** |
| `payload_hash` / `schema_version` | 规范化 payload 的 SHA-256 与结构版本 |
| `truncated` / `original_count` | 截断标记与原始数据点数；截断证据不能把样本当全集 |
| `payload_purged_at` / `payload_purge_reason` | 留存治理清理时间与原因（`retention_expired` / `storage_budget`）；为空且 `payload=null` 表示历史 summary-only 或采集失败，不代表已清理 |

时间字段统一为 Unix 秒（与审计、指标点口径一致）。审计：成功查阅写 `observability_evidence` / `evidence_get`（best-effort，仅成功）；payload 只含证据/账号/类型/状态等业务 ID 与枚举，不含快照内容。

**前端入口**：AI 助手回答卡片中诊断事实、根因证据与分析依据里的 `ev-<uuid>` 渲染为可点击链接，点击打开证据抽屉；抽屉展示来源/资源/采集时间/业务窗口/脱敏查询条件/payload/截断状态/哈希。无权限时抽屉显示 403 提示，不白屏。

验证：`internal/observability/application/evidence_detail_test.go`（服务层权限/降级/映射）、`internal/observability/interfaces/http/handler_evidence_test.go`（成功/401/403/404/数据范围拒绝）、`internal/observability/infrastructure/identity/evidence_access_test.go`（数据范围适配）。

### 5.5 云资源同步（Asset Sync，native-first：原生 API 逐类型发现为默认主路径）

> **实现状态**（native-first N3，2026-12-19 起）：`huawei_cloud` + `auth_type=ak_sk` 默认 `sync_mode=native`，逐类型调用 29 类原生云服务 List API 全量发现，base payload 即原生全量响应（私网 IP/规格/VPC 等首轮即有）；`sync_mode=ces`/`hybrid` 为分组口径可选模式，需显式钉住——`ces` 走 CES 资源分组/资源列表发现，`hybrid` 先按指定资源分组入库再按权限调用原生 API 补充详情。`auth_type=none` 仍为 fake，供 CI/E2E。同步写 `asset_resource`（`source=cloud_sync`）与 `asset_sync_batch`。完整功能依赖迁移链：`0023`（`asset_resource`/`asset_sync_batch` 基表）、`0024`（`integration_account.extra_config` 存放 `sync_mode`/`max_resources`/`region_projects` 等配置）、`0025`（`asset_resource.labels`）、`0026`（含 `region` 的部分唯一索引，区分多区域同类型同云 ID）、`0028`（`asset_sync_batch` 账号级 running 互斥与租约自愈）、`0031`（`asset_sync_batch.summary` 结构化摘要，替代 `message` 作为协议解析来源）、`0032`（破坏性 DELETE：按 `application_id = 'cloud-' || trim(account_id)` 精确关联 `integration_account` 删除旧格式 `cloud-<account_id>` 应用及其关联 `asset_resource`/`asset_match_rule`，不处理 `alert_alert`/`inspection_policy` 由 `0039` 补全清理）、`0033`（增加 `asset_sync_batch.triggered_by` 列；当前运行时写入与原操作者归因尚未完整落地，见本节差距说明）、`0034`（按 `labels->>'dim_name'` 把 `SYS.VPC` 子资源拆分为 `eip`/`bandwidth`/`subnet`/`peering`/`vpc`）、`0035`（按 rune 截取修复多字节账号字节版 `application_id`，无损改写为 rune 版并合并子表引用，纯 ASCII 账号无影响）、`0036`（云同步应用名称追加 `account_id`，避免多账号同名混淆，影响 `asset_application.name`）、`0037`（修复 legacy/new `application_id` 并存时的安全合并：先迁移去重子表引用再删旧应用，仅 legacy 时安全重命名，仅 new 时幂等）、`0038`（归一化反向格式云同步应用名 `<provider>-<account_id>-cloud` 为契约格式 `<provider>-cloud-<account_id>`，收敛 `ensureCloudApplication` 代码曾误用的反向格式，仅改 `asset_application.name`，不改 `application_id`）、`0039`（清理 `0032` DELETE 遗留的 `alert_alert`/`inspection_policy` 孤儿引用，按 `integration_account` 计算 old->new 映射改写为新格式，不依赖 `has_old`）、`0040`（创建持久视图 `v_asset_app_ref_integrity` 暴露指向不存在 `asset_application` 的孤儿引用，不修改数据不阻断迁移，验收方式 `SELECT * FROM v_asset_app_ref_integrity` 期望 0 行）、`0041`（legacy 应用收敛硬阻断守卫：若 `asset_application` 中仍存在 `cloud-<account_id>` 格式 legacy 应用则 `CHECK(n=0)` 失败导致迁移终止，不修改业务数据；若 0041 阻断需排查 0032/0037 收敛失败或代码路径仍在创建旧格式应用，修复后由 `0042` 收口补建）、`0042`（补建 0039 改写后仍被引用但不存在的新格式 cloud application ID 对应的 `asset_application` 记录，字段与 `ensureCloudApplication` 一致，并将 `v_asset_app_ref_integrity` 作为硬验收 `CHECK(n=0)`，补建后仍有孤儿则迁移失败；幂等 `ON CONFLICT DO NOTHING`；依赖 pgcrypto `digest()`）；升级后需对已有接入账号重新触发同步，无需重新录入账号。
>
> **当前资源组口径**：资源分组口径仅 `ces`/`hybrid` 模式消费（native 默认模式不依赖任何 CES 资源分组）。显式指定 `resource_group_id` 或非默认 `resource_group_name` 时，未命中即失败；未指定或默认候选名（全部资源 / All resources / All Resources）均未命中时，进入 `all_groups`，同步该 region/project 下全部资源组的并集。该并集仍不等于 CES 总览中未分组资源的全量口径，stale 必须按 `all_groups` 的保守门控处理。完整实现顺序、分页、映射、权限和验收标准见 `ops/huawei-ces-sync-contract.md`。
>
> **同步模式**：`native` 是默认完整性口径（`docs/adr-huawei-native-first-sync.md` 决策 1），逐类型独立预算（`per_type_budget` 默认 2000/类型/region）+ 全局保险丝（`max_resources` 默认 20000/region），逐类型枚举状态登记 `scopes[].type_results`；`ces` 是分组口径可选模式，仅依赖 CES 资源分组发现指定分组下资源；`hybrid` 是增强模式，先按指定资源分组入库，再按权限调用原生 API 补详情。native 覆盖缺口（legacy `sfs`/`apm` 无原生客户端）如实登记，需要者钉 `hybrid`。
>
> **当前增强状态**：`sync_mode=hybrid` 已落地指定资源分组发现 + 原生 API 增强路由；ECS 当前补充 `private_ip`、`flavor`、`vpc_id`、`az`，RDS 当前补充 `private_ip`、`vpc_id`、`subnet_id`、`flavor`，DCS 补充 `instance_name/engine/engine_version/capacity_gb/spec_code/private_ip/az/vpc_id/charging_mode/created_at`，DMS（Kafka+RocketMQ 合并）补充 `instance_name/engine/engine_version/spec_code/capacity_gb/vpc_id/charging_mode/created_at`（Kafka 含 `private_ip`、无 `az`；RocketMQ 含 `az`、无 `private_ip`），VPC 子资源补充：EIP `public_ip/private_ip/bandwidth_id/share_type/status/ip_type`、带宽 `size_mbps/share_type/charge_mode/status`、子网 `cidr/gateway_ip/vpc_id/az/available_ip_count`、对等连接 `request_vpc_id/accept_vpc_id/status`。EVS 增强匹配键已于 2026-12 修复（批次 H1：`device` label + `attached_to+device`/`attached_to+volume+volume_id` 别名键命中，`volume_type/size_gb/attached_to/device` 等详情增强生效）；OBS 原生增强已于 2026-12 落地（批次 H2：`huaweicloud-sdk-go-obs`，`bucket_type/created_at`）；NAT/VPCEP/CBR 已于 2026-12 落地（批次 H3）；ELB/CCE 增强已于 2026-12-05 生效（批次 3.6a）。保留缺口：legacy SFS（`sfsturbo` 已作为独立产品线接入 native）与 APM（CES `SYS.APM` 无兜底维度，匹配键不成立）。以上增强均经 fixture 测试验证命中，**未经真实云账号验收**（留 dev 实测），详见 `docs/huawei-ces-sync-backlog.md` 缺口章节与 `ops/huawei-ces-sync-contract.md` §21。增强按 `ProviderRef` 匹配并只新增缺失 label，不覆盖 CES 已有 label；增强失败不影响 CES 基础资源入库，批次 `message` 追加 `enriched=N enrichment_failed=type1,type2` 摘要。
>
> **2026-11-23 代码复核差距**：以下历史契约目标尚未完整落地，不能计入当前完成度：
> 1. ~~Sync 触发和批次查询的数据范围校验未按 §5.5.1/§5.5.2 接入~~ **已于 2026-12-04 修复**：触发逐一校验 owner_team 与全部 region（部分命中即 403 fail-closed），批次详情按账号范围校验，列表按可访问 owner_team 集合过滤；AI 资源读取的独立校验是另一条调用链。
> 2. ~~审计仍统一使用 `action=sync`，没有独立的 `sync_started/sync_finished/sync_reaped`，也没有完整的嵌套 summary/scopes 审计载荷~~ **已于 2026-12-04 修复**：`sync_started`（触发即时）/`sync_finished`（终态，载荷含嵌套 summary/scopes）/`sync_reaped`（actor 取原批次 triggered_by）三个独立 action 落地，周期后台 reaper 已装配。
> 3. ~~`triggered_by` 未在 TriggerSync 写入，reap actor 仍取当次请求用户；过期批次只在下次同账号触发时内联 reap，未装配周期后台 reaper~~ **已于 2026-12-04 修复**：TriggerSync 写入 `triggered_by`；周期后台 reaper（默认 60s）随 main 装配，回收写 `sync_reaped` 审计且 actor 还原原批次 triggered_by（migration 0033 前历史批次该字段为空时 actor 留空）。
> 4. ~~新建云同步应用名仍可能为 `<provider>-cloud`~~ **已于 2026-12-04 修复**：`ensureCloudApplication` 新建应用名改为契约格式 `<provider>-cloud-<account_id>`，与 0036/0038 迁移归一化口径一致。

#### 5.5.1 触发同步

- Method: `POST`
- Path: `/api/assets/sync`
- Auth: Bearer + `app:assets:write`

> **数据范围边界（2026-12-04 起）**：HTTP 中间件完成 RBAC（`app:assets:write`）后，`SyncService` 除校验账号 enabled 与 assets capability 外，调用 `AuthorizationPort` 对 `integration_account.owner_team` 与账号**每个 region 逐一**二次授权（`resource=assets`/`action=write`，team 命中覆盖全部 region，region 命中仅覆盖该 region）；任一 region 越权即 403，多 region 部分命中不放行。授权端口未装配时 fail-closed 返回 503。专项测试覆盖 owner_team 命中/拒绝、all/无范围、region-only、多 region 全命中与部分命中（`sync_scope_test.go`）。AI 资源读取/发现有独立对象级校验，是另一条调用链。

请求体：

```json
{
  "account_id": "acc_xxx"
}
```

响应 `data`（触发后立即返回 `running` 批次，同步在后台执行；`running` 批次尚未生成 `summary`、`message` 为空，二者因 `omitempty` 均省略）：

```json
{
  "batch_id": "sync-xxx",
  "integration_account_id": "acc_xxx",
  "provider": "huawei_cloud",
  "status": "running",
  "created_count": 0,
  "updated_count": 0,
  "completed_count": 0,
  "stale_count": 0,
  "failed_count": 0,
  "application_id": "cloud-12345678901234567-a1b2c3d4e5f6",
  "started_at": 1710000000,
  "created_at": 1710000000,
  "updated_at": 1710000000
}
```

> `application_id` 采用新格式 `cloud-<账号前17位>-<sha1(账号)前12位>`（由 `cloudApplicationID` 生成；前 17 位按字符（rune）截取，与 SQL `left(trim(...),17)` 语义一致；迁移 `0032` 把存量旧格式 `cloud-<完整账号ID>` 应用及其关联 `asset_resource`/`asset_match_rule` 破坏性删除，保留 `integration_account`，由后续同步重建新格式应用，`alert_alert`/`inspection_policy` 中的孤儿引用由 `0039` 改写为新格式；迁移 `0035` 把旧实现按字节截取的多字节账号 application_id 无损改写为 rune 版），不再是旧格式 `cloud-<完整账号ID>`。终态批次才会填充 `summary` 与 `message`。

`status`：`running` / `success` / `partial` / `failed`。触发同步立即返回 `running`；客户端应轮询 `GET /api/assets/sync/batches/:batch_id` 到终态（`success`/`partial`/`failed`）。云端已删除资源仅标记 `sync_status=stale`，不物理删除。

终态批次返回 `summary` 结构化摘要（对齐 `SyncBatchSummaryDTO`），`message` 仅保留人类可读排查说明。`summary` 字段如下（计数/标志字段固定输出，零值表示该阶段无相关计数；`string`/`[]string`/`scopes` 等可空字段带 `omitempty`，空值不输出）：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `sync_mode` | string | 同步模式（`ces`/`hybrid`/`native` 等） |
| `resource_group_name` | string | 资源组名称（聚合口径下固定为 `全部资源`） |
| `resource_group_id` | string | 资源组 ID（聚合口径下为空） |
| `resource_group_count` | int | 本轮实际覆盖的资源组数量（聚合口径下 > 1） |
| `dimension_group_count` | int | 本轮覆盖的 dimension 级资源组数（按服务枚举 + 资源实际维度发现；顶层为各 scope 求和） |
| `group_coverage_mismatches` | string[] | dimension 组覆盖对账不符的组名（声明 total 大于实际发现且差值不可解释）；非空时 `scope_incomplete=true`，该 scope 禁止任何 stale |
| `scope_incomplete` | bool | 聚合口径下有资源组未被覆盖（含 dimension 组对账不符）；该 scope 禁止 stale 标记 |
| `projects` | string[] | 涉及 project 列表（兼容聚合，丢失归属关系） |
| `regions` | string[] | 涉及 region 列表（兼容聚合，丢失归属关系） |
| `ces_total` | int | CES 拉取的指标维度总数（各 scope 求和） |
| `raw_fetched_count` | int | **本轮预算内实际进入后续处理链路的原始行数**；只统计已被 `max_resources` 接住并进入映射/去重/落库流水线的行，不表示云端总返回数，尾部被 `max_resources` 裁掉的行不计入 |
| `mapped_count` | int | 命名空间映射成功条目数 |
| `unique_discovered_count` | int | 去重后唯一发现资源数 |
| `persisted_count` | int | 持久化成功资源数（由 Asset 层按真实 upsert 结果回填） |
| `completed_count` | int | 完成数（summary 汇总口径下等于 `persisted_count`） |
| `duplicate_count` | int | 去重丢弃的重复条目数 |
| `persist_failed_count` | int | 持久化失败条目数（含逐条回退定位的坏资源） |
| `discovered_count` | int | 发现资源数（兼容历史口径，取 provider 的 `discovered`） |
| `failed_scopes` | string[] | 失败 scope 列表 |
| `enriched_count` | int | 原生 API 增强成功资源数 |
| `enrichment_failed_count` | int | 增强失败类型数；恒等于去重后的 `enrichment_failed_types` 长度 |
| `enrichment_failed_types` | string[] | 增强失败类型列表 |
| `enrichment_warnings` | string[] | best-effort 增强缺失列表（如 `dms.kafka`、`dms.rocketmq`、`vpc.subnet_count`、`<type>.truncated`）；`<type>.truncated` 表示该类型原生 API 结果因达到 `max_resources` 上限被截断，增强数据可能不完整；不影响批次状态，独立于 `enrichment_failed_types`，不参与 partial 判定 |
| `enrichment_stage_error` | string | 增强阶段整体致命错误描述（如端口不可用、装配错误）；非空时驱动 partial 判定，但不递增 `enrichment_failed_count` |
| `writeback_failed_count` | int | label 回写阶段失败次数；大于 0 时驱动 partial 判定，但不递增 `enrichment_failed_count` |
| `unknown_namespace_count` | int | 未知命名空间计数（未命中类型映射） |
| `invalid_resource_count` | int | 非法/无法解析资源计数 |
| `max_resources_reached` | bool | 是否触及单批次资源上限（命中时禁止该 scope 执行 stale） |
| `product_names_empty` | bool | 资源组 `product_names` 是否为空（空时回落兜底白名单） |
| `query_failed_types` | string[] | scope 查询失败的类型（已从 `successful_types` 剔除） |
| `conversion_failed_types` | string[] | 资源转换失败的类型（禁止该类型执行 stale） |
| `scopes` | object[] | 逐 scope 明细，结构见下表 |

客户端应优先读取 `summary`，仅对历史旧数据允许解析 `message` 兜底。

`scopes[]` 按 `region/project_id/resource_group` 保留逐 scope 明细（对齐 `SyncBatchScopeSummaryDTO`），每个元素字段如下（`region` 必填；计数/标志字段固定输出，零值表示该 scope 无相关计数；其余可空字段带 `omitempty`，空值不输出）：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `region` | string | 区域（必填） |
| `project_id` | string | project ID |
| `sync_mode` | string | 该 scope 同步模式 |
| `resource_group_id` | string | 资源组 ID |
| `resource_group_name` | string | 资源组名称 |
| `resource_group_selection` | string | 资源组选择方式（`specified_id`/`specified_name`/`default_name`/`all_groups`） |
| `resource_group_count` | int | 该 scope 实际覆盖的资源组数量（聚合口径下 > 1） |
| `dimension_group_count` | int | 该 scope 覆盖的 dimension 级资源组数 |
| `group_coverage_mismatches` | string[] | 该 scope 内 dimension 组覆盖对账不符的组名；非空时 `scope_incomplete=true` |
| `scope_incomplete` | bool | 聚合口径下有资源组未被覆盖；该 scope 禁止 stale 标记 |
| `ces_total` | int | 该 scope CES 指标维度总数 |
| `raw_fetched_count` | int | **本轮预算内实际进入后续处理链路的原始行数**；只统计已被 `max_resources` 接住并进入映射/去重/落库流水线的行，不表示云端总返回数，尾部被 `max_resources` 裁掉的行不计入 |
| `mapped_count` | int | 命名空间映射成功条目数 |
| `unique_discovered_count` | int | 去重后唯一发现资源数 |
| `persisted_count` | int | 持久化成功资源数 |
| `duplicate_count` | int | 去重丢弃的重复条目数 |
| `persist_failed_count` | int | 持久化失败条目数 |
| `discovered_count` | int | 发现资源数（兼容历史口径） |
| `failed_scopes` | string[] | 失败 scope 列表 |
| `successful_types` | string[] | 查询/转换成功的类型列表；native 模式下仅 `complete` 类型计入 |
| `query_failed_types` | string[] | 查询失败类型（已从 `successful_types` 剔除） |
| `conversion_failed_types` | string[] | 转换失败类型 |
| `type_results` | object[] | 仅 native 模式填充：逐类型枚举明细（29 类全量登记含 `not_scanned`），每项 `{type, status, discovered}`，`status` 枚举 `complete`/`truncated`/`partial`/`query_failed`/`not_scanned`（语义表见 `ops/huawei-ces-sync-contract.md` §8.3）；非 complete 类型同时压缩进批次 message 的 `type_attention=` 键 |
| `enriched_count` | int | 增强成功资源数 |
| `enrichment_failed_count` | int | 增强失败类型数 |
| `enrichment_failed_types` | string[] | 增强失败类型列表 |
| `enrichment_warnings` | string[] | best-effort 增强缺失列表（如 `dms.kafka`、`dms.rocketmq`、`vpc.subnet_count`、`<type>.truncated`）；`<type>.truncated` 表示该类型原生 API 结果因达到 `max_resources` 上限被截断，增强数据可能不完整；不影响批次状态，独立于 `enrichment_failed_types`，不参与 partial 判定 |
| `enrichment_stage_error` | string | 增强阶段整体致命错误描述（如端口不可用、装配错误）；非空时驱动 partial 判定，但不递增 `enrichment_failed_count` |
| `writeback_failed_count` | int | label 回写阶段失败次数；大于 0 时驱动 partial 判定，但不递增 `enrichment_failed_count` |
| `unknown_namespace_count` | int | 未知命名空间计数 |
| `invalid_resource_count` | int | 非法资源计数 |
| `max_resources_reached` | bool | 是否触及资源上限 |
| `product_names_empty` | bool | `product_names` 是否为空 |

多区域排查“哪个 region 失败、用了哪个 project/group”必须读取 `scopes[]`，不要依赖顶层 `regions`/`projects`/`resource_group_name`（它们是兼容聚合字段，会丢失归属关系）。失败 region 的 scope 同样会写入 `scopes[]`，并补齐 `project_id`/`sync_mode`/`resource_group_id`/`resource_group_name`，便于定位。

**stale 标记语义**：`ces`/`hybrid` 模式下 `resource_level=product` 且 `product_names` 非空的资源组是权威 scope，采用反向 stale 标记——把 account+region 下所有 `active` 的 cloud_sync 资源（排除当前批次）标记为 `stale`，但跳过不确定类型（查询失败/转换失败/持久化失败）。这样从资源组移除的类型其旧资产也会被标记 stale，避免永久保持 `active`。`resource_level=dimension` 的资源组（按服务枚举 + 资源实际维度发现）**不是权威 scope**，显式指定时只走逐类型 stale，不做区域级反向标记；聚合口径（`all_groups`）一律只走逐类型 stale。`native` 路径按逐类型权威口径标记 stale——仅 `complete`（分页拉到底、无子服务失败、未触及逐类型预算）且全部资源转换成功、本轮无 upsert 失败的类型参与，截断/部分失败不清空其他类型权威（`ops/huawei-ces-sync-contract.md` §13.1）；通用/fake 路径 scope 非权威，仅对查询成功的类型逐类型标记 stale。`product_names` 为空时回落兜底白名单（不完整），批次至少标记 `partial`，message 含 `product_names_empty=true`。`scope_incomplete=true`（资源组被跳过、层级未知或 dimension 组覆盖对账不符 `group_coverage_mismatches` 非空）时该 region 禁止任何 stale 标记。

**partial 判定规则与计数不变式**：批次终态为 `partial` 的条件（满足任一即 partial）：`failed_count > 0`、`max_resources_reached`、`product_names_empty`，或任一 scope 出现 `enrichment_failed_count > 0`/`enrichment_failed_types` 非空/`enrichment_stage_error` 非空/`writeback_failed_count > 0`/`invalid_resource_count > 0`/`conversion_failed_types` 非空/`query_failed_types` 非空。`enrichment_warnings` 非空不触发 partial。计数不变式：`enrichment_failed_count == len(enrichment_failed_types)` 始终成立；`enrichment_stage_error` 与 `writeback_failed_count` 驱动 partial 但不递增 `enrichment_failed_count`，保持该不变式不被破坏；`enrichment_warnings` 独立于 `enrichment_failed_types`，不参与计数与 partial 判定。

**账号级并发互斥**：同一 `integration_account_id` 同一时刻仅允许一个 `running` 批次（迁移 `0028` 部分唯一索引 `(integration_account_id) WHERE status='running'`）。若已有 `running` 批次，`POST /api/assets/sync` 返回 `409 ALREADY_EXISTS`，`message` 为 `sync already in progress for this account`，前端应提示「该账号正在同步，请稍后重试」。

**异步生命周期与租约续租**：同步在后台 goroutine 执行（`runCtx` 派生自进程级 `shutdownCtx` + 30 分钟硬超时），与 HTTP 请求生命周期解耦。`running` 批次写入 `lease_expires_at`（TTL 5 分钟），后台 goroutine 每 60 秒续租；终态写入与审计使用独立短 context（10 秒），保证取消后仍尽可能落终态。同账号 running 互斥与 fencing 防止并发批次交错污染 stale。进程崩溃遗留的 running 批次由两处回收：**周期后台 reaper**（2026-12-04 装配，默认 60 秒一轮扫描全部账号）与**下一次同账号 TriggerSync** 插入前内联 reap，多实例并发经原子 UPDATE ... RETURNING 防重。`triggered_by` 在 TriggerSync 创建批次时写入（2026-12-04 起）；`sync_started` 即时审计、`sync_finished` 终态审计与 `sync_reaped` 回收审计为独立 action，reap actor 取原批次 triggered_by 还原操作者（migration 0033 前历史批次该字段为空，actor 留空不回退）。

#### 5.5.2 同步批次列表

- Method: `GET`
- Path: `/api/assets/sync/batches?page=1&page_size=20&account_id=acc_xxx`
- Auth: Bearer + `app:assets:read`

> **数据范围边界（2026-12-04 起）**：批次列表经 `ResolveAccessibleOwnerTeams` 按用户数据范围过滤——无范围或含 all 范围时不过滤；team 范围仅返回账号 owner_team 命中集合内的批次（仓储子查询 `integration_account`，避免跨上下文 join 模型）；仅 region/dept 等粒度、无法映射到 owner_team 集合时直接返回空列表（不查询仓储）。批次详情按所属账号 owner_team 与全部 region 逐一校验，任一越权即 403。授权端口未装配时两者均 fail-closed 返回 503。actor/user_id 自 HTTP 层 `actorFromContext` 传入应用服务。`app:assets:read` 仍是路由准入条件。测试覆盖无范围/all/team/region-only 与单批次详情命中/拒绝。

响应使用统一 envelope，`data` 为 `pagination.PageData<SyncBatch>`：

```json
{
  "code": "OK",
  "message": "ok",
  "trace_id": "abc123",
  "data": {
    "items": [],
    "total": 0,
    "page": 1,
    "page_size": 20
  }
}
```

#### 5.5.3 资源注册表扩展字段

`GET /api/assets/applications/:application_id/resources` 的 `Resource` 项新增：

| 字段 | 说明 |
| --- | --- |
| `source` | `manual` / `cloud_sync` |
| `integration_account_id` | 来源接入账号 |
| `cloud_resource_id` | 华为稳定 ID（如 ECS instance_id） |
| `cloud_resource_type` | 云资源类型，如 `ecs` / `cce` / `rds` / `elb` / `evs` / `vpc` / `dcs` / `dms` / `obs`；CES 新增 namespace 映射出的类型应原样返回 |
| `region` | 区域 |
| `sync_status` | `active` / `stale`（仅 cloud_sync） |
| `last_synced_at` | Unix 秒 |
| `sync_batch_id` | 最近成功批次 |
| `labels` | 云同步标签对象，空时返回 `{}`。CES 同步写入 `namespace/dim_name/resource_group`；原生 API 增强按类型写入 ECS `private_ip/flavor/vpc_id/az`、RDS `private_ip/vpc_id/subnet_id/flavor/rds_instance_role/primary_instance_id/private_dns_names/proxy_addresses/proxy_dns_names`、DCS `engine/capacity_gb`、DMS `engine/spec_code`、EIP `public_ip/private_ip/bandwidth_id`、带宽 `size_mbps/share_type`、子网 `cidr/gateway_ip/vpc_id/az`、对等连接 `request_vpc_id/accept_vpc_id/status` 等；EVS 当前仅保证 CES 基础 labels，`volume_type/size_gb/attached_to` 等详情增强尚未支持；manual 资源为 `{}`。每次同步整体覆盖 |

审计：`resource_type=asset_sync_batch`，生命周期三个独立 action（2026-12-04 起）：`sync_started`（创建 running 批次后即时写入，payload 含 account/provider/regions/triggered_by/started_at）；`sync_finished`（终态落库后写入，payload 含 status、基础计数、flat 兼容字段与完整嵌套 summary/scopes，和批次行 summary 一致）；`sync_reaped`（回收崩溃批次时逐批次写入，actor 与 payload 取原批次 triggered_by）。历史行为统一 `action=sync`。

#### 5.5.4 资产注册表列表分页

应用、资源、匹配规则三个列表接口统一采用标准分页（与 §5.5.2 同一 `pagination.PageData` 形态）。`page` 从 1 开始，默认 `page_size=20`，最大 `page_size=100`；HTTP 层通过 `pagination.Query.Normalize` 修正，application 层也会兜底归一化，避免非 HTTP 调用绕过分页上限。

资源列表支持服务端筛选与排序；前端不得做跨页本地假筛选或假排序（列表只返回当前页）。

| 参数 | 语义 | 匹配方式 |
| --- | --- | --- |
| `cloud_resource_type` / `region` / `sync_status` | 云类型 / Region / 同步状态 | 精确匹配，空值不生效 |
| `source` | `manual` / `cloud_sync` | 精确匹配，空值不生效 |
| `keyword` | 资源名、资源类型、namespace、pod、instance、云账号、云资源 ID、云类型、Region | `ILIKE '%keyword%'` 跨字段模糊匹配；输入中的 `%` / `_` / `\` 转义为字面量 |
| `sort_by` | 排序字段，取值见下方白名单 | 未命中白名单时回退默认排序 |
| `sort_order` | `asc` / `desc`（兼容 `descend` / `descending`） | 非法值按 `asc` 处理 |

排序白名单：`name`、`resource_type`、`source`、`cloud_resource_type`、`integration_account_id`、`cloud_resource_id`、`region`、`sync_status`、`last_synced_at`、`namespace`、`pod`、`instance`、`sync_batch_id`、`created_at`、`updated_at`。默认 `created_at ASC, id ASC`；指定排序时固定追加 `id ASC` 作为稳定 tie-breaker。`ORDER BY` 只作用于取数查询，不进入 `COUNT(*)`。表头排序由 `sorterChange` 触发一次带 `sort_by` / `sort_order` 的重新查询，并重置到第 1 页。

| 接口 | Method | Path | Auth | 排序 |
| --- | --- | --- | --- | --- |
| 应用列表 | `GET` | `/api/assets/applications?page=1&page_size=10` | Bearer + `app:assets:read` | `created_at ASC, id ASC` |
| 资源列表 | `GET` | `/api/assets/applications/:application_id/resources?page=1&page_size=10&cloud_resource_type=ecs&region=cn-north-4&sync_status=active&keyword=elb&source=cloud_sync&sort_by=name&sort_order=asc` | Bearer + `app:assets:read` | 默认 `created_at ASC, id ASC`，可按 `sort_by` / `sort_order` 覆盖 |
| 匹配规则列表 | `GET` | `/api/assets/match-rules?page=1&page_size=10` | Bearer + `app:assets:read` | `priority DESC, created_at ASC, id ASC` |

响应使用统一 envelope，`data` 为 `pagination.PageData<T>`：

```json
{
  "code": "OK",
  "message": "ok",
  "trace_id": "abc123",
  "data": {
    "items": [],
    "total": 0,
    "page": 1,
    "page_size": 10
  }
}
```

- `items` 元素结构：应用列表为 `Application`；资源列表为 `Resource`（含 §5.5.3 云同步扩展字段）；匹配规则列表为 `MatchRule`。
- 资源列表按 `application_id` 过滤；`application_id` 缺省返回 `INVALID_ARGUMENT`。
- 未传 `page` / `page_size` 时分别回退为 `1` / `20`；`page_size > 100` 时按 `100` 返回。
- 列表接口只承诺返回当前页数据，不是完整字典接口。前端用于下拉选择、按 URL 业务 ID 回显或跨页定位时，不能假设当前页包含目标应用/资源；如需完整选择能力，应使用搜索型选择接口或补充按业务 ID 查询接口。
- ~~当前阶段尚未提供 `GET /api/assets/applications/:application_id` 或 `GET /api/assets/resources/:resource_id` 的公开详情接口~~ **2026-12-08 起已落地（批次 W1d）**：两个详情接口均为 Bearer + `app:assets:read`，响应与列表项同构（资源详情 `relation_count` 与列表双向计数口径一致）；`/resources/resolve` 静态段优先于 `/resources/:id` 参数段，不受详情路由遮蔽。

#### 5.5.4.1 应用、资源和匹配规则写接口

以下写接口均要求 Bearer + `app:assets:write`：

| 接口 | Method/Path | 关键字段与语义 |
| --- | --- | --- |
| 创建应用 | `POST /api/assets/applications` | `id` 可选，`name` 必填；`environment/namespace/business_line/cluster/description` 可选；`business_line/cluster` 为全局维度锚点字段（migration 0111，adr-global-context-switcher 决策 1）；`observability_service_names` 为显式观测后端 `service.name` 别名数组（migration 0069） |
| 更新应用 | `PUT /api/assets/applications/:id` | 按业务 ID 更新名称、环境、namespace、business_line、cluster、描述和 `observability_service_names`；数组整体替换，空数组表示清除别名 |
| 删除应用 | `DELETE /api/assets/applications/:id` | 资源、匹配规则、未关闭告警或 Inspection Policy 引用按删除保护处理 |
| 创建资源 | `POST /api/assets/resources` | `application_id` 必填；`name/resource_type/namespace/pod/node/instance` 按注册表写入，云同步字段只读 |
| 更新资源 | `PUT /api/assets/resources/:id` | 更新注册表基础字段，不能借该接口伪造云同步归属 |
| 删除资源 | `DELETE /api/assets/resources/:id` | 存在匹配规则或资源关系时返回 `FAILED_PRECONDITION` |
| 创建匹配规则 | `POST /api/assets/match-rules` | `name/label_key/label_value_pattern/application_id` 必填；支持 priority、source_type、target_type、resource_id |
| 更新匹配规则 | `PUT /api/assets/match-rules/:id` | 按业务 ID 更新规则与 enabled 状态 |
| 删除匹配规则 | `DELETE /api/assets/match-rules/:id` | 删除后后续告警回退默认匹配 |

上述 `:id` 都是业务 ID 路径参数，不是数据库自增 ID。创建/更新/删除写 Operation Audit，审计失败不回滚主业务。应用删除还需遵循跨上下文引用完整性：未关闭告警阻断，已关闭告警可在事务内解除引用，Inspection Policy 引用阻断。

#### 5.5.4.2 资源/应用删除预检与级联删除（migration 0073）

删除资源或应用前的阻塞检查从"报错文案"升级为结构化预检 API，前端删除向导基于预检结果驱动操作。

| 能力 | 方法 | 路径 | 鉴权 |
| --- | --- | --- | --- |
| 资源删除预检 | `GET` | `/api/assets/resources/:id/deletion-precheck` | Bearer + `app:assets:read` |
| 应用删除预检 | `GET` | `/api/assets/applications/:application_id/deletion-precheck` | Bearer + `app:assets:read` |
| 级联删除应用 | `POST` | `/api/assets/applications/:application_id/cascade-delete` | Bearer + `app:assets:write` |

资源预检响应 `data`：`{resource_id, resource_name, deletable, relations[], match_rule_count}`；`relations` 每项含 `relation_id/relation_type/origin/direction/peer_resource_id/peer_resource_name/created_at`。资源被拓扑关系或匹配规则引用时删除返回中文错误（如"资源 X 存在 2 条拓扑关系，请先删除关系"）。

应用预检响应 `data`：`{application_id, application_name, deletable, resource_count, resource_names, relation_count, match_rule_count, open_alert_count, inspection_policy_count, cascade_required}`。未关闭告警与巡检策略引用**不是删除阻塞项**，而是删除后果：级联删除会解除全部告警的应用关联（告警行保留）、把应用移出巡检策略 scope（策略保留，scope 变空的策略不再选中任何应用）。`cascade_required=true` 表示存在需要一并处理的资源/关系/规则/告警关联/策略引用。普通删除（`DELETE /applications/:id`）同样解除告警关联并移出策略 scope，但仍有资源或匹配规则时拒绝，引导走预检与级联。

级联删除请求体 `{ "confirm_text": "DELETE" }`（大写敏感，必须精确匹配）。事务内按顺序处理：解除告警关联 -> 巡检策略 scope 移除 -> 拓扑关系 -> 匹配规则 -> 资源 -> 应用，响应 `data` 为统计 `{relations_deleted, match_rules_deleted, resources_deleted, alerts_detached, policies_updated}`。级联删除写 `action=delete` 审计（cascade=true），payload 含统计计数，不含敏感内容。

#### 5.5.5 资源筛选字典

列表接口不是字典接口（§5.5.4），资源页的云类型 / Region 下拉使用独立字典接口：

| 接口 | Method | Path | Auth |
| --- | --- | --- | --- |
| 资源筛选字典 | `GET` | `/api/assets/applications/:application_id/resource-facets` | Bearer + `app:assets:read` |

响应 `data`：

```json
{
  "cloud_resource_types": ["ecs", "elb"],
  "regions": ["cn-east-3", "cn-north-4"]
}
```

- 只统计该 `application_id` 下实际出现的非空值，按字典序升序去重；无数据时返回空数组，不返回 `null`。
- 字典仅作为下拉候选值，最终过滤仍必须通过 §5.5.4 的 `cloud_resource_type` / `region` 精确匹配参数下传，禁止前端用字典做本地筛选。
- `application_id` 为空白时返回 `INVALID_ARGUMENT`。

#### 5.5.5a 全局维度字典（migration 0111，adr-global-context-switcher 决策 1.1）

顶栏业务线/环境/集群切换器的候选值使用独立字典接口：

| 接口 | Method | Path | Auth |
| --- | --- | --- | --- |
| 全局维度字典 | `GET` | `/api/assets/dimension-options` | Bearer + `app:assets:read` |

响应 `data`：

```json
{
  "business_lines": ["支付", "电商"],
  "environments": ["prod", "staging"],
  "clusters": ["cn-east-3a"]
}
```

- 字典只含**已登记应用**上实际出现的非空值（distinct 派生，字典序升序）；无数据时返回空数组。
- 诚实边界：告警 ingestion label 中独有的 environment/business_line 不在字典内（维度锚定应用，不反向归并）；哨兵值 `unknown` 由前端静态补充展示为「未知/未指定」，不由本接口下发。
- 字典仅作为下拉候选值，最终过滤仍必须通过各模块列表接口的维度精确匹配参数下传，禁止前端用字典做本地筛选。

#### 5.5.6 CMDB 资源拓扑与手工关系（migration 0058）

CMDB 拓扑描述应用归属和资源配置关系，与 §5.4 的 Observability 运行时调用拓扑是不同领域模型，不复用 DTO、权限或 fake Provider 数据。

| 接口 | Method | Path | Auth |
| --- | --- | --- | --- |
| 查询应用资源拓扑 | `GET` | `/api/assets/topology?application_id=app-1` | Bearer + `app:assets:read` |
| 查询手工关系 | `GET` | `/api/assets/resource-relations?application_id=app-1` | Bearer + `app:assets:read` |
| 解析云资源 | `GET` | `/api/assets/resources/resolve?cloud_resource_id=rds-1&account_id=acc-1&region=cn-south-1&cloud_resource_type=rds` | Bearer + `app:assets:read` |
| 创建手工关系 | `POST` | `/api/assets/resource-relations` | Bearer + `app:assets:write` |
| 删除手工关系 | `DELETE` | `/api/assets/resource-relations/:relation_id` | Bearer + `app:assets:write` |
| 手动触发拓扑编织 | `POST` | `/api/assets/topology/weave-runs` | Bearer + `app:assets:write` |
| 查询编织批次 | `GET` | `/api/assets/topology/weave-runs?page=&page_size=&status=` | Bearer + `app:assets:read` |
| 回滚编织批次 | `POST` | `/api/assets/topology/weave-runs/:run_id/rollback` | Bearer + `app:assets:write` |
| 查询运行时织网开关 | `GET` | `/api/assets/topology/weave-settings` | Bearer + `app:assets:read` |
| 更新运行时织网开关 | `PUT` | `/api/assets/topology/weave-settings` | Bearer + `app:assets:write` |

拓扑查询必须指定 `application_id` 或 `root_resource_id` 之一。`region` / `cloud_resource_type` 精确过滤；`keyword` 匹配资源业务 ID、名称、云资源 ID 和资源类型；`relation_type` 过滤手工边和云派生边，不影响 `contains`；`include_stale=true` 时才包含 stale 资源，默认 false。

根资源查询使用 `root_resource_id=<业务 ID>&depth=2&direction=both`：`depth` 默认 2、允许 1–3；`direction` 支持 `both` / `upstream` / `downstream`，分别表示双向、仅上游、仅下游。根节点始终保留，其他节点按层级和筛选条件扩展，支持跨应用链路。

- 应用→资源的 `contains` 边由 `asset_resource.application_id` 实时派生，`origin=registry`，不重复落库。
- 手工关系持久化于 `asset_resource_relation`，`origin=manual`，关系类型仅支持 `depends_on` / `attached_to` / `located_in` / `routes_to`。migration 0074 起关系携带 `trust_level`（T0-T4，adr-cmdb-trust-provenance 决策 1）/`evidence_refs`（≤10 条）/`decided_by`/`automation_batch_id`/`verified_at`，`origin` 取值扩展为 `manual/cloud_sync/ai_auto/inferred`；资源同样携带 `trust_level`。级别语义：T4 人工确认、T3 基础设施观测、T2 双渠道名称互证、T1 单源自报、T0 模型推断。**migration 0119 起（native-first W1）**：`origin` 取值再扩展 `ai_weave`（AI 拓扑编织 worker 产物，W3 已落地——手动触发/周期触发语义、验证定级、冲突让步与批次审计见 `ops/ai-contract.md` §10.32）；关系新增 `confidence`（AI 自报置信度 0–1，非编织边为 NULL 不输出）/`reasoning_summary`（≤200 字符推理摘要）/`ai_run_id`（产出该边的编织批次业务 ID）。编织信任级三档（verified/inferred/hypothesis）**不设平行存储列**，映射复用 `trust_level`：`verified→T3`、`inferred→T1`、`hypothesis→T0`；映射评审与消费端一致性论证见 `docs/asset-dependency-candidate-discovery.md` §13。对关系边场景，T1 的正式语义澄清为"线索级——单源自报、未证实推断或带间接证据但未达确定性证明的关系"（对 adr-cmdb-trust-provenance 决策 1 的澄清性补充）。
- 创建时两端资源必须存在且不能相同，允许跨应用；`(source_resource_id, target_resource_id, relation_type)` 唯一，重复返回 `ALREADY_EXISTS`。响应同时返回两端 `source_application_id` / `target_application_id`。
- 云派生边 `origin=cloud_sync` 仅在查询时由已验证字段生成，不伪造持久化关系：ECS/RDS/DCS/DMS/Subnet/ELB 的 `vpc_id`、RDS 的 `subnet_id`、EVS 的 `attached_to`、EIP 的 `bandwidth_id`、Peering 的 `request_vpc_id` / `accept_vpc_id`。**2026-12-31 步骤 14.1 增补（RDS 主从）**：RDS 原生采集写入 `rds_instance_role`（`single`/`ha`/`replica`）与 `primary_instance_id`（`related_instance` 中 `type=replica_of` 的主库实例 ID），派生从库 → 主库 `depends_on` 边（同账号同 Region 精确匹配，主库缺失计入 unresolved，不猜边）；该规则同时被编织字段匹配验证器消费。来源账号、Region、云资源类型和云资源 ID 必须唯一匹配；不跨账号/Region 猜边。**2026-12-19 W-fix-1 增补（结构性 ID 前缀证据）**：除 label 引用外，EVS 的 `cloud_resource_id` 复合结构——格式 A「<服务器ID>-<盘符>」/格式 B「<服务器ID>-volume-<卷ID>」（与 CES disk_name 真实格式同源）——同为确定性挂载证据，派生 EVS `attached_to` ECS 边；判定要求服务器 UUID 全前缀 + `-` 边界且尾部非空（`domain.CloudIDPrefixRules`/`MatchCloudIDPrefix`，与编织字段匹配验证器共享同一权威定义）；纯卷名/纯 UUID 卷 ID 非复合形态，静默不派生且不计 unresolved。**2026-12-19 native-first W5 增补（显示层权威序去重）**：同 `(source,target,type)` 多边只渲染最高权威一条——manual 持久化 > cloud_sync 查询期派生 > 其他持久化（ai_weave/ai_auto）。verified 编织边与字段匹配派生同源同数据，不去重则拓扑双倍渲染同一事实；被让步的持久化边仍留表中（消费链路/审计/回滚语义不受影响），只是不在显示层与更高权威事实重复。
- 无法唯一解析的云关系端点不创建“幽灵节点”，计入 `meta.unresolved_relation_count`；无该字段的既有空实现按 0 处理。
- 资源仍存在源端或目标端关系时，删除资源返回 `FAILED_PRECONDITION`，必须先删除关系。
- 关系创建/删除写 `resource_type=resource_relation`、`action=create/delete` 审计，payload 包含两端业务 ID 与关系类型，不记录敏感 labels。
- 单次最多返回 299 个资源节点及其关联应用节点；超出时 `meta.truncated=true`，调用方必须继续用筛选或降低深度缩小范围，不得把结果描述为完整拓扑。

云资源解析用于把告警中的云 ID 转换为 CMDB 真实资源：`cloud_resource_id` 与 `account_id` 必填，`region` / `cloud_resource_type` 可选但必须精确匹配。响应 `data.status`：

- `matched`：唯一候选，`candidates[0]` 包含资源业务 ID、真实名称、应用业务 ID 和名称、云类型、Region 与同步状态，可跳转资产页。
- `unregistered`：无匹配，返回空数组，前端只能显示原始云 ID 与推断资源类型，不能编造资源名。
- `ambiguous`：多个候选，返回全部候选，前端提示需要确认，不能默认选择第一项。

解析接口只读，不创建应用或资源，不返回凭据，也不把其他账号或 Region 的同名云 ID 当作匹配。

**AI 应用日志依赖+别名解析（migration 0069 起）**：`depends_on` 的方向固定为“源资源依赖目标资源”。AI 诊断 RDS 等下游资源时，以告警/证据中的 `cloud_resource_id + account_id + region + cloud_resource_type` 精确解析唯一 CMDB 云资源，再只读取 `target_resource_id=<该资源>` 的手工 `depends_on` 反向边，得到依赖它的上游业务资源。云同步容器应用（`cloud-*`）只是账号归集，不作为业务服务候选。对每个上游应用，候选顺序为显式 `observability_service_names` → 应用名 → 资源名；候选只用于后端 `service.name` **精确查询**，不得模糊匹配。资源不唯一、未登记、无依赖或依赖资源越出当前用户数据范围时如实记录 limitation，不猜测、不越权。

拓扑响应 `data`：

```json
{
  "nodes": [
    { "node_id": "application:app-1", "entity_type": "application", "entity_id": "app-1", "name": "payment" },
    { "node_id": "resource:res-1", "entity_type": "resource", "entity_id": "res-1", "name": "gateway", "application_id": "app-1" }
  ],
  "edges": [
    { "edge_id": "contains:res-1", "source_node_id": "application:app-1", "target_node_id": "resource:res-1", "relation_type": "contains", "origin": "registry" }
  ],
  "meta": { "generated_at": 1760000000, "truncated": false, "node_count": 2, "edge_count": 1, "unresolved_relation_count": 0 }
}
```

创建关系请求：

```json
{
  "source_resource_id": "res-1",
  "target_resource_id": "res-2",
  "relation_type": "depends_on"
}
```

关系列表响应 `data` 为 `{ "items": [], "total": 0 }`；单项包含 `relation_id`、两端资源业务 ID、显示名和应用 ID、`relation_type`、`origin`、`trust_level`、`evidence_refs`、`decided_by`、`automation_batch_id`、`confidence`（编织边专有，0–1）、`reasoning_summary`、`ai_run_id`（后三项非编织边缺省/为空）、`verified_at`、`created_at`、`updated_at`。跨应用关系在源应用和目标应用的关系列表中均可出现。删除成功返回 `{ "deleted": true }`。创建请求体只接受 `source_resource_id` / `target_resource_id` / `relation_type`（人工确认通道，`origin` 强制 manual）；`ai_auto`/`inferred`/`ai_weave` 等自动通道字段仅供内部服务层调用，不暴露于公开 API 输入。

前端独立路由为 `/assets/topology?application_id=app-1`：默认以根资源展示上下游分层链路，支持完整路径高亮、1–3 层扩展和循环依赖保护；“全景”使用力导向网络展示应用归属与资源关系；“列表”提供可访问性降级。节点详情可切换为新的根资源，手工关系表单可分别选择源资源和目标应用/资源。观测页对应入口明确命名为“调用拓扑”。

#### 5.5.7 服务-数据库依赖候选（migration 0070）

依赖候选是证据驱动的 CMDB 拓扑辅助数据，不是权威拓扑事实。第一版只使用已成功定稿并写入 `obs_evidence_ref` 的 `postgres_activity` 快照，从会话 `application_name` 精确解析“业务服务资源 -> depends_on -> RDS 资源”候选；完整设计与边界见 `docs/asset-dependency-candidate-discovery.md`。

| 接口 | Method | Path | Auth |
| --- | --- | --- | --- |
| 查询依赖候选 | `GET` | `/api/assets/dependency-candidates` | Bearer + `app:assets:read` |
| 确认候选 | `POST` | `/api/assets/dependency-candidates/:candidate_id/confirm` | Bearer + `app:assets:write` |
| 拒绝候选 | `POST` | `/api/assets/dependency-candidates/:candidate_id/reject` | Bearer + `app:assets:write` |

查询参数：

- `application_id` 必填；返回源资源或目标资源属于该应用的候选，支持跨应用依赖。
- `status` 可选，精确匹配 `proposed` / `confirmed` / `rejected` / `expired`；为空返回全部状态。拓扑页默认显式查询 `proposed`。
- `target_resource_id` 可选精确过滤。
- `page` / `page_size` 遵循统一分页，默认 `1/20`，最大 100。

列表按 `last_seen_at DESC, id DESC` 排序。响应使用统一 `PageData` 形态，单项包含：

- `candidate_id`、`source_resource_id/source_resource_name/source_application_id/source_application_name`、`target_resource_id/target_resource_name/target_application_id/target_application_name`；
- `relation_type`（第一版固定 `depends_on`）、`status`、`confidence`、`source_types`、`conflict_reason`；
- `evidence_refs`、`first_seen_at`、`last_seen_at`、`observation_count`；
- `confirmed_relation_id/confirmed_by/confirmed_at`、`rejected_by/rejected_at/reject_reason`、`created_at/updated_at`。

`evidence_refs` 是最多 10 条 JSON 数组，每项包含 `evidence_id/evidence_type/observed_at/application_name/database_names/session_count`。候选表不保存 SQL、数据库用户名、完整客户端 IP、连接串或凭据。`confidence` 只表示候选证据强度，第一版不产生 `low`；`medium` 在至少 2 个不同证据快照中累计 3 次观测后提升为 `high`。

候选生成规则的稳定语义：

- 只处理 `status=ok` 且已成功落库的 `postgres_activity` 证据；生成失败只降级记录日志，不影响证据采集、AI 分析或对话。
- 目标 RDS 必须由 `cloud_resource_id + account_id + region + cloud_resource_type=rds` 精确唯一解析，且不是 stale；多候选或未登记时不猜测。
- `application_name` 只做精确匹配：优先唯一资源名，其次唯一应用的显式 `observability_service_names` 别名，最后唯一应用名。应用内无法唯一确定源资源、或多个应用/资源同名时，不生成候选。
- 同 `(source_resource_id,target_resource_id,relation_type)` 幂等；重复观测只更新证据、计数、时间和置信度。
- 已存在同方向手工 `depends_on` 时不创建新的 proposed 候选。
- 自动候选永远不覆盖手工关系；候选生成本身不写入 `asset_resource_relation`。例外：§5.5.8 的 AI 自动判定通道会对满足条件的边调用本节确认流程写入关系（见 §5.5.8 “AI 自动判定通道”）。

确认请求无 body。确认行为：

1. `proposed` 或 `rejected` 候选可确认；`confirmed` 候选重复确认按幂等成功返回。
2. 创建或复用同方向手工 `depends_on` 关系，响应 `data` 为 `{ "candidate": ..., "relation": ... }`。
3. 确认写 `resource_type=dependency_candidate`、`action=confirm` 审计；创建关系本身仍按 §5.5.6 写 `resource_type=resource_relation`、`action=create` 审计。

拒绝请求体为可选 JSON：

```json
{ "reason": "共享数据库，不应归属该服务" }
```

`reason` 最长 256 字符。拒绝后候选仍为 `rejected`，后续证据只更新观测元数据，不自动恢复 `proposed`；用户改变判断时仍可对该候选执行 confirm。拒绝写 `resource_type=dependency_candidate`、`action=reject` 审计。

第一版明确边界：候选生成不使用 LLM 猜测，不做模糊/大小写归一化匹配，不用脱敏客户端 IP 反推 Pod，不回填扫描历史证据；候选生成本身不落库拓扑（AI 自动判定通道的例外见 §5.5.8）。~~不使用 trace attributes~~ **已于批次 X5 解除**——trace `server.address` 依赖证据经 §5.5.10 周期扫描链落地（adr 步骤 6 收官）。

**decay/expiry（批次 W9b 落地；步骤 14.2 起 config.example 默认 14 天）**：`asset.candidate_expiry_days > 0` 时启用衰减 worker（0=关闭；config.example 默认 14，显式 0 可关闭）。语义：

- 仅 `proposed` 候选参与衰减：`last_seen_at` 早于 cutoff（now − days）即迁移 `expired`，每轮上限 200 条，扫描间隔 `asset.candidate_expiry_scan_interval_s`（默认 3600）。
- `confirmed/rejected` 是决策结果永不衰减。
- **`expired` 不是终态**：新观测到达 upsert 路径时自动复活 `proposed`——decay 是被动衰减而非决策，与 `rejected`（人工决策永不自动恢复）语义根本不同。
- 每轮迁移写一条汇总审计（`resource_type=dependency_candidate`、`action=expire`，含数量/前 20 个 ID/cutoff），不逐条写防止审计洪泛；空轮不写。
- 服务身份候选本期**不参与**衰减（其状态机无 expired 预留值，生命周期由登记/忽略工作流管理）——如需扩展须先修订契约。

#### 5.5.8.1 私网 IP 一等字段（migration 0090，批次 W9c，adr 决策 4 前置）

- `asset_resource.private_ip` 一等列：索引支撑采集内存阶段 IP 精确关联的高频查询（不再 JSONB 提取）。
- **持久化边界提取**：写入时 `PrivateIP` 显式值优先，否则自动从 `labels.private_ip` 提取——全部同步/登记路径（hybrid/native/手工登记）经 `toResourceModel` 单一边界获益；labels 原始值保留，列是权威查询入口。
- **多 IP 投影口径（2026-12-20，live 实证修复）**：DCS 集群实例等资源的 `labels.private_ip` 是逗号分隔多 IP（现网实测 79/314/411 字符），整串写入 varchar(45) 导致持久化直接失败，且整串永远不可能等值命中单 IP 查询。列投影规则：**取第一个逗号 token**（去空白）；单 token 超 45 字符（非 IP 形态异常值）投影为空串而非截断——截断值是错误数据，空串是诚实的"不可投影"。labels 始终保留完整多 IP 串。**已知召回缺口如实登记**：非首 IP 无法经列等值命中，多 IP 全量匹配（数组列/`ANY` 查询）留待后续架构增强。
- **列刷新路径（2026-12-20 修复）**：`private_ip` 列在全部四条云同步写入路径同步维护——逐条 create/update、批量 upsert（INSERT 与 ON CONFLICT DO UPDATE 均含列）、hybrid 第二阶段 labels patch（重投影）。修复前 update/批量/patch 路径均不刷新列，hybrid 账号列永久为空、update 路径列随 labels 漂移。
- 存量回填：0090 迁移将既有 `labels.private_ip` 提升为列值。**注意**：0090 只回填单值时代数据；多 IP 存量的列值由下次同步按投影口径自动纠正（update 路径已修复刷新）。
- `ListByPrivateIP` 仓储查询已切换为列等值（`private_ip = ?` + 部分索引 `WHERE private_ip <> ''`）。
- **诚实边界**：ces 模式的 ECS 私网 IP 采集缺口仍存（CES 是指标面而非资源面，私网 IP 需原生 API——native 默认模式 base 即含，hybrid 模式经增强补齐）；ces 模式下列值为空不视为数据错误。跨 VPC/NAT/代理（PgBouncer）场景客户端 IP 是中间层地址，按 adr 决策 4 边界不得直接归属。
- **诊断消费缺口（2026-12-11 复核）**：采集时 IP 精确匹配结果目前只写依赖候选，不进入诊断归属与应用日志候选；CCE 容器场景缺少 Pod 级观测（集群只同步到节点 ECS），hybrid 增强也只覆盖 CES 资源分组 scope 内的节点 ECS。处理方案见 `docs/adr-cmdb-trust-provenance.md` 决策 7 与 `docs/ai-diagnosis-evidence-completeness.md` §5。

#### 5.5.9 解析负样本统计（migration 0089，批次 W9a）

依赖/身份解析失败的**原因**持久化与聚合统计，帮助运维发现 CMDB 登记缺口（缺失的 RDS、未登记别名、应用内无可归属资源）。设计动机见 Slice 3 §12 项 1 与 `docs/adr-cmdb-trust-provenance.md`。

| 接口 | Method | Path | Auth |
| --- | --- | --- | --- |
| 负样本分页查询 | `GET` | `/api/assets/resolution-negative-samples` | Bearer + `app:assets:read` |
| 聚合统计 | `GET` | `/api/assets/resolution-negative-samples/stats?kind=`（默认 dependency；weave_edge 是 W5 编织质量反馈视图） | Bearer + `app:assets:read` |

**记录语义**：

- 同一 `(kind, reason_code, observed_key, cloud_resource_id)` 聚合一行：`occurrence_count` 原子递增（数据库侧 `count = count + 1`），刷新 `last_seen_at/last_evidence_id`——不产生的行爆炸。
- best-effort 旁路：负样本写入失败**只记日志不阻断**候选发现主流程（统计缺失可接受，候选丢失不可接受）。
- "已存在同方向手工 depends_on"的幂等跳过**不是**负样本——那是设计内行为而非登记缺口。
- 隐私口径：`observed_key` 只承载名称类对象（application_name / cloud_resource_id / evidence_id）；完整客户端 IP、数据库用户名、SQL 原文永不进入本表（ADR 非目标）。

**原因码目录**（`kind=dependency`）：

| reason_code | 含义 | 运维动作 |
| --- | --- | --- |
| `target_resource_not_found` | 目标 RDS 在 CMDB 无唯一活跃行（缺失/多行/stale） | 同步或登记该 RDS |
| `evidence_context_incomplete` | 证据缺 account/region/cloud_resource_id 上下文 | 采集侧问题排查 |
| `source_name_unresolved` | 名称未命中任何资源/别名/应用（同时生成服务身份候选，两机制互补） | 登记别名或应用 |
| `source_resource_ambiguous` | 多个同名活跃资源命中 | 名称消歧 |
| `source_app_no_eligible_resource` | 应用唯一命中但应用内无可用源资源 | 在该应用下登记资源 |
| `self_dependency` | 解析结果与目标相同（防御性——常规数据模型下不可达，仅防数据腐坏） | 检查登记错误 |

**查询参数**：`kind`、`reason_code` 精确过滤 + 统一分页（默认页大小 50，上限 200）。列表按 `last_seen_at` 倒序。

**统计响应**：`total_samples`（聚合行数=涉及多少不同对象）、`total_occurrences`（实际观测失败总次数）、`by_reason[]` 按原因分组的双重计数。两维度区分"面广"与"频发"。

#### 5.5.10 trace `server.address` 依赖证据扫描（批次 X5，adr-cmdb-trust-provenance 步骤 6）

**这是 ADR 迁移步骤表的收官切片**。trace 数据库类 span 的 `server.address` 是网络/平台层真实存在的连接证据（决策 1 表内 T3），与客户端 IP 精确关联并列的两条边级 T3 通道之一。

**架构**：周期扫描 worker（`asset.trace_scan_enabled`，**默认关闭**——多实例部署只应单实例启用）：

1. 枚举启用且声明 `traces` 能力的集成账号（与 `ListLogAccounts` 同模式的 `ListTraceAccounts`），逐账号查询窗口内 span。**步骤 14.2 起**：SigNoz 走专用 DB 查询端口（`DBTraceQueryPort` / `Client.QueryDBTraces`）——服务端 filters `db.system exists` 预过滤，只取数据库调用 span（不再先取最新 N 条再丢弃非 DB span）；同时请求 `db.system/server.address/db.name/server.port/net.peer.name/net.peer.ip/net.peer.port/peer.address`（tag）与 `k8s.namespace.name/k8s.cluster.name/k8s.pod.name`（resource）属性列。其他 provider 退回 `QueryTraces` + 内存过滤。
2. 过滤：`db.system` + **任一地址字段**非空才构成依赖证据；地址按 `server.address → net.peer.name → net.peer.ip → peer.address` 回退（203 实测当前数据使用 `server.address`，旧字段作为兼容回退）。
3. **按“服务 + 地址 + 命名空间 + 集群”汇总**：同一关系每轮只产生一条观测（`pair_count`），避免 busy 服务刷满证据引用；`ObservedAt` 为扫描窗口结束时刻（轮次时间），供自动确认判定“≥2 轮、间隔 >1h”。每个有命中的账号扫描批次持久化一条 `obs_evidence_ref` 证据（`evidence_type=traces`、`query_type=trace_dependency_scan`），摘要只含窗口坐标与计数（span 数/命中数/服务数/关系对数）——**server.address 的 IP 原文不进入证据摘要、审计载荷、日志**（决策 4 同口径安全边界，单测钉住）。
4. 双端确定性解析：source 端（**P1-7 起 k8sattributes 锚定优先**）先按机器观测绑定 `asset_service_workload_binding` 反查 service.name→活跃工作负载（7 天窗口，span 的 namespace/cluster 提示用于过滤同名跨命名空间绑定），按 workload 名+命名空间在 CMDB 精确匹配唯一活跃资源；未命中/不唯一时退回 `observability_service_names` 显式验证别名路径（未验证别名不参与）再按既有资源选择规则定位；**步骤 14.2 起再退回精确名称唯一匹配**（12.2 从 CCE 自动登记的 `asset_resource` 工作负载，同名多资源时用 span 的 `k8s.namespace.name`/`k8s.cluster.name` 消歧——cluster name 经云同步 CCE 集群资源名映射到 `labels.cluster_id`，仍不唯一则跳过）。target 按地址解析：**账号映射（步骤 14.2 断点 2）**——SigNoz 账号 `extra_config.cloud_account_ids`（数组或逗号字符串，兼容 `cloud_account_id`）非空时只在映射的云账号内匹配；未配置时在全部云账号中唯一命中才采用（`ListByPrivateIPAnyAccount`）。IP 字面量（含 host:port 拆端口）精确命中 `asset_resource.private_ip` 一等列（唯一、非 stale）；hostname 先按 RDS 标签 `private_dns_names/proxy_addresses/proxy_dns_names` 逐 token（逗号列表、大小写不敏感）唯一匹配，再经扫描时 DNS 解析（3s 硬顶）为 IP 集合后走私有 IP 通道——域名标签与 DNS 命中必须收敛到同一资源，任一未命中/命中多个/命中不同资源均保守跳过。AI 诊断读取侧补充：`ResolveObservabilityServiceCandidates` 除云资源锚点外支持 `application_id` 应用锚点（应用未挂在 `cloud-*` 容器时直接产出 `observability_service_names`→应用名候选，资源未登记/歧义时仍可回退应用锚点）；日志/调用链工作负载属性查询零命中时可回退 Pod 级 `k8s.pod.name` 属性过滤（`matched_pod`/`source_pod` 标记），非 RDS 场景调用链使用 `ServiceScope` 服务级检索（`server_address_match=service_scope`，不依赖实例私网 IP）。
5. 命中后复用既有候选 upsert 链：`source_type=trace_server_address`（T3）、`confidence=high`、证据引用指向扫描批次证据（可附 `database_names`）；幂等合并/手工边跳过/expired 复活语义与 IP 精确关联链一致。
6. **观测型自动确认（步骤 14.2）**：每轮扫描后由 `AutoConfirmObservedDependencies` 扫描 `proposed` 候选——`high`、`depends_on`、含 T3 证据源（`trace_server_address` 或 `client_ip_exact_match`）、至少 2 轮不同 evidence 且轮次时间首尾间隔 **> 1 小时**、两端资源存在且非 stale、非自环 → 自动确认：候选转 `confirmed`，创建关系 `origin=ai_auto`、`trust_level=T3`（证据源推导），保留证据引用可查看依据/撤销；逐条写确认审计。人工 `rejected` 候选不在 proposed 集合内、永不自动确认；`confirmed` 不重复处理；单轮/间隔不足保持 proposed。14 天未再观测由 `asset.candidate_expiry_days`（config.example 默认 14）衰减 worker 迁移 `expired`（不删除；新观测自动复活 proposed）。

**RDS 同步标签补充（步骤 14.2 断点 7）**：`mapRDSInstance` 写入 `private_dns_names`（`ListInstances.private_dns_names`，小写逗号拼接）；`listRDS` 对 MySQL 实例只读调用 `ListRdSforMySqlProxy`（并发 6、失败 best-effort 跳过）补充 `proxy_addresses`（`Proxy.Address`）与 `proxy_dns_names`（`Proxy.DnsName`）。这些标签供 trace `server.address` 域名唯一解析，不保存任何凭据。

**配置**（`asset.*`）：`trace_scan_enabled`（默认 false）、`trace_scan_window_seconds`（默认 900）、`trace_scan_interval_seconds`（默认 900，与窗口等长不留空隙）、`trace_scan_per_account_limit`（默认 500，上限 1000；仅 DB span 占限额）。`candidate_expiry_days`（config.example 默认 14，0=关闭）。

**诚实边界**：

- ~~**hostname 形式的 server.address 不解析**~~ **已于 P1-7 解除（2026-12-13）**：hostname 经扫描时 DNS 解析为 IP 后走同一私网精确匹配通道；时-变性以扫描时点解析+多 IP 收敛约束+人工确认门槛兜住。DNS 只在扫描内存阶段使用，IP/hostname 原文仍不进证据/日志/审计。
- **华为 APM 已弃用，依赖扫描跳过华为账号（2026-12-23）**：`TraceScanService` 对 `huawei_cloud`/`huawei` provider 账号直接跳过并记 debug 日志，不再周期性调用 APM 路径产生 `apm_business_id` 缺失噪音；trace 依赖扫描统一走 SigNoz 等厂商中立 trace provider（APM 适配器仅保留历史查询兼容，不再作为扫描/诊断依赖源）。
- **SigNoz 属性列查询形状未经真实实例实测校准**（fixture 钉住 `type=tag` 完整 AttributeKey 形态与行映射；真实 schema 差异时宽容为空不报错——扫描静默无命中，需按真实实例校准后翻正本登记）。
- **步骤 14.2 修复（2026-12-31）**：上述 2026-12-27 登记缺陷已修复——target 解析按 SigNoz 账号 `extra_config.cloud_account_ids` 映射到云账号（未配置时全部云账号唯一命中），扫描改用服务端 `db.system exists` 过滤 + 按服务/地址汇总，并补充地址回退字段、k8s 资源属性源端消歧、RDS 内网域名/代理标签与观测型自动确认。203 实测：SigNoz span 100% 携带 k8s 资源属性；RDS 61 实例（Ha 25/Replica 13/Single 23，`related_instance` 含 replica/replica_of 各 13）私网 IP 均单值、内网域名共 59 条、MySQL 代理地址 4 条。边界：`pv-upms` 的 MySQL span 的 `server.address` 为集群内 Service 地址（`10.51.0.x`）而非 RDS 私网 IP/域名/代理，按唯一性规则跳过（非规则漏配，需 A 数据库当前连接通道或 Service→后端映射补充）；`net.peer.name`/`net.peer.ip` 在当前数据中未出现（回退列已请求，命中 0）。
- 跨 VPC/NAT/代理场景 server.address 是中间层地址时不得直接归属（决策 4 同边界）——唯一性约束部分缓解（中间层 IP 通常不登记为 CMDB 资源私网 IP），但不能根除。
- 扫描是后台批量链：单账号失败降级记 Warn 不阻断其他账号；观测逐条记录失败不阻断其余观测。
- source 端 P1-7 起优先按 k8sattributes 机器观测绑定锚定工作负载（独立证据通道，不依赖自报名），绑定缺失/不唯一时退回已验证别名路径；扫描结果只进依赖候选。绑定锚定依赖 `asset_service_workload_binding` 数据——绑定扫描 worker（§5.5.12）未启用时自然退回别名路径。诊断时定点查询已由证据完备性 P1-4b 落地（2026-12-13，见下节）；决策 7 的 `k8sattributes` 资源属性锚定在该切片中一并实现，见 `docs/ai-diagnosis-evidence-completeness.md` §6.4、§8。

**自动判定链联动（决策 6；步骤 14.2 补充观测型通道）**：`trace_server_address` 在 `IsDependencySourceT3` 已登记。原双模型引用门槛（`AutoConfirmLowRiskPostgresCandidates`：cited evidence 同时被两个 accept 判断引用）保留；步骤 14.2 新增观测型自动确认通道（见架构第 6 条），两条通道均写 `origin=ai_auto`、`trust_level` 按证据源推导。decay worker 对 trace 候选通用兼容（expired 复活语义一致）。

#### 5.5.10.1 长事务诊断调用链证据采集（证据完备性 P1-4b，2026-12-13）

P1-4b 把 trace 从“仅后台依赖扫描”扩展到**诊断时定点查询**：PG 长事务诊断在事务开启/进入 idle/最后观测的锚点窗口内，向声明 `traces` 能力的后端检索命中本实例的 db span，产出独立 `trace` 类型证据（schema `ai.trace_evidence.v1`）。检索口径与安全边界：

- **两阶段检索**：工作负载锚定优先——`WorkloadResolutionEvidence` 解析出的明确 workload 级 scope（最多 2 个）经 `TraceQuery.ResourceAttributes` 下推为 k8s 资源属性等值过滤（与日志同一归一规格，见 §5.2 内部字段节）；`service.name` 候选兜底（与日志同一候选派生链）。命中证据以 `corroboration` 如实区分身份强度：`k8s_attributes`（基础设施属性锚定，不依赖自报名）/ `service_name_only`。
- **内存命中，坐标零持久化**：RDS 实例私网 IP 经 `rds_history_client` 的 `InstancePrivateIPs`（`ListInstances`）在采集内存阶段解析；`server.address` 拆 host:port 后按 IP 字面量内存比对。命中方式只持久化 `server_address_match=private_ip_literal` 枚举——**IP 原文、坐标、server.address 全文绝不进入证据 payload/日志/Prompt/审计/查询过滤**。hostname 形式不解析，记 limitation `trace_server_address_hostname_unresolved`（E14 边界，与依赖扫描同一口径）。
- **不采集 `db.statement`**：调用链形状（服务/操作/时长/入口/最长子 span）足够回答“应用在做什么”，SQL 内容仍由 PostgreSQL 证据家族承担。
- **trace 扩展**：命中 span 按 `trace_id` 扩展查询同 trace span，派生入口 span 与最长子 span；扩展最多 5 条 trace，超出记 `trace_expansion_budget_exhausted`。
- **预算受控**：锚点窗口（≤4，与日志同一合并算法）×服务候选（≤5）×后端的查询放大上界 16 次，超出记 `trace_query_budget_exhausted` 并提前停止；span 属性查询必须 `IncludeSpanAttributes=true`（db.system/server.address/db.name/server.port 依赖属性列，与依赖扫描同一机制——该字段自此同时服务两条链路，不再是扫描专用）。
- **后端诚实分层**：无凭证引用（fake scaffold 风险）的账号前置排除并记 `fake_scaffold_results_excluded`；华为 APM 无法按服务/属性诚实聚焦，跳过并记 `trace_backend_scoping_unsupported`；单后端全部失败换下一后端，全部失败才 error。
- SigNoz trace 查询 selectColumns 现含 `parentSpanID`（拓扑派生已用）并映射到 `TraceSpan.ParentSpanID`，供扩展查询确定入口/父子关系。
- **未校准项如实保留**：SigNoz resource 属性键形态、`resource` 类型过滤在 trace 侧的行为、span 属性列形状均未经真实实例实测校准；真实 SigNoz/华为云联调属外部验证项（E12/E14 前置），代码切片不以单测通过冒充生产验证。

#### 5.5.11 Pod IP 时间版本清单（migration 0099，证据完备性 P1-2，adr 决策 7）

- **目的**：把数据库会话的客户端 IP 在“采样时刻”解析到工作负载（集群/命名空间/类型/名称）。清单是可重建的观测缓存，Pod IP 与 ECS 私网 IP 同属基础设施资产属性；不进入证据 payload、Prompt、日志或审计。
- **数据来源**：CCE Kubernetes API 网关，IAM AK/SK 签名，只读 `GET /api/v1/pods` 与 `GET /apis/apps/v1/replicasets`（分页 `limit=500&continue`）；授权为集群级只读 RBAC，**不读取 secrets/configmaps，不读 Pod 环境变量/容器 spec**。工作负载经 ownerReferences 解析：ReplicaSet 上溯 Deployment，StatefulSet/DaemonSet/Job 取控制器，裸 Pod 以自身为工作负载。
- **endpoint 与签名边界（如实登记）**：网关地址模板缺省 `https://{cluster_id}.cce.{region}.myhuaweicloud.com`（`asset.pod_inventory_endpoint_template` 或账号 `extra_config.cce_kube_endpoint_template` 覆盖），客户端强制 https 且主机必须落在 `myhuaweicloud.com`/`huaweicloud.com`，集群 ID/区域限定字母数字短横线；该缺省模板与网关接受 AK/SK 签名均**未经真实集群验证**（前置 E8，`GET /api/v1/pods` 实测后回写）。401/403 映射为 RBAC 拒绝（`cce_rbac_denied`），不被当成“集群没有 Pod”。
- **版本语义**：一行 = 某 Pod 在某 IP 上的存活区间。同 UID 同 IP 刷新 `last_seen_at`；IP 变化或 Pod 消失关闭旧版本（`deleted_at`）并（IP 变化时）开新版本，不覆盖旧区间；`first_seen_at` 取 `min(观测时刻, status.startTime)`。`hostNetwork` Pod（podIP 是节点 IP）、`Succeeded/Failed` Pod、无 IP/UID 的 Pod 不建版本。拉取失败不会触发关闭（只计数）。部分唯一索引保证每个 Pod 至多一个开放版本。
- **匹配**：`FindByIPAt(account, pod_ip, 会话时间, 容差)` 命中覆盖该时刻的版本（结束时间=`deleted_at`，开放版本取 `last_seen_at`）；命中多行视为歧义，不归属。清单最近一次观测时间（`LatestObservedAt`）用于识别采集空档（缺口码 `pod_inventory_gap`）。
- **运行方式**：`asset.pod_inventory_enabled`（默认 false，多实例只应单实例启用）、`asset.pod_inventory_interval_seconds`（默认 60）、`asset.pod_inventory_retention_days`（默认 7，每小时清理）；目标集群来自云同步的 CCE 资源（需 `ak_sk` 的 `huawei_cloud` 账号，声明 `assets` 能力）；单集群失败只计数。云同步模式的 CCE 发现口径见 `ops/huawei-ces-sync-contract.md`——默认 `native` 模式即发现 CCE 集群，无需 hybrid；ces/hybrid 模式则需对应集群落入所选 CES 分组 scope。

#### 5.5.12 service.name ↔ 工作负载机器观测绑定（migration 0100，证据完备性 P1-3，adr 决策 7）

- **目的**：平台侧观测“哪个 service.name 运行在哪个工作负载上”，供诊断把会话自报的 `application_name` 与平台观测比对（consistent/inconsistent/no_self_report/unverified），并为后续按工作负载定点检索 trace/日志（P1-4）提供锚点。绑定与人工维护的 `observability_service_names` 别名**分开存放，不覆盖别名**。
- **数据来源**：SigNoz 遥测的资源属性，由 OTel Collector `k8sattributes` 处理器按连接来源反查 K8s 打标（`k8s.cluster.name`/`k8s.namespace.name`/`k8s.deployment.name` 等），不是应用自报。logs 与 traces 两个数据源都扫描，任一失败不阻断另一源；按 `service.name × k8s 属性` 分组 count 聚合。同一 service.name 绑定多个工作负载、或同一工作负载出现多个 service.name 时**不按名称合并**，查询一律以工作负载属性过滤。**2026-12-23 真实 SigNoz 校准**：一次 groupBy 带多个工作负载属性时，只要某属性键在当前数据中不存在，SigNoz 会返回 200 但 series 为空——因此按工作负载类型逐项查询（每次只带一个 kind 键：deployment/statefulset/daemonset/job/cronjob）；若全类型均无观测再退回仅 `service.name` 的基线查询区分“无遥测”与“有遥测但缺 k8sattributes”；聚合计数优先兼容 EE `values` 与开源 `points`（`dataPoints()`）；宽窗口 groupBy 遇服务端 5xx 资源限制时按账号+数据源逐次减半（1h→30m→15m→10m，下限 10m）并缓存可用窗口，降级经 `EffectiveWindowSeconds` 如实返回（探测 detail 的 `window_seconds` 为实际生效窗口）。
- **绑定语义**：一行 = 某 SigNoz 账号内某 service.name 在某工作负载上被观测到；每轮扫描按身份唯一键 upsert，累加 `observation_count` 并刷新 `last_seen_at`，`first_seen_at`/`binding_id` 保持首次值。观测缺 service.name/命名空间/工作负载名任一项时不建绑定——这是 k8sattributes 缺失或非容器进程的信号，扫描日志以 `missing_k8s_attributes` 计数。
- **运行方式**：`asset.service_binding_scan_enabled`（默认 false，多实例只应单实例启用）、`asset.service_binding_scan_interval_seconds`（默认 900）、`asset.service_binding_scan_window_seconds`（默认 3600 回看窗口）、`asset.service_binding_retention_days`（默认 14，每小时清理超期未观测绑定）；扫描范围为启用且可解析凭证的 SigNoz 账号（无凭证账号静默跳过）。
- **诊断侧消费**：`workload_resolution` 解析到工作负载后按 `(namespace, workload_kind, workload_name)` 反查近 7 天仍被观测的绑定；两侧集群名均非空且不一致的绑定被排除（那是恰好同名同命名空间的另一个集群的工作负载），任一侧集群名为空时比对可用但附 limitation `service_binding_cluster_unverified`。worker 未启用时反查照常进行（表可能为空），比对如实输出 `unverified`。
- **未经真实环境验证（前置 E13）**：分组键形态按 SigNoz v3 builder 资源属性约定实现、响应 labels 键名做宽容解析，**未经真实 SigNoz + k8sattributes 实例校准**；现场验收需确认 OTel Collector 已启用 k8sattributes 且遥测携带上述属性，如有偏差按错误信息再校准。


#### 5.5.13 数据库账号归属登记（migration 0103，证据完备性 P1-7，adr 决策 7）

数据库账号归属回答“这个数据库账号属于哪个工作负载/应用、是否共用”（design §5.5 L5）。
登记表 `asset_db_account_attribution` 存账号名（非密钥标识，不存密码）——属 CMDB 登记事实而非证据；
**证据链路（payload/Prompt/日志/审计）仍只保留 `user_hash`**，账号名只在采集内存阶段、哈希之前存在，
离开 AI 模块的唯一通道是共现候选上报适配器。

**候选生成（机器共现）**：postgres 证据采集的内存阶段，把“会话账号名 × 无歧义工作负载级解析”配对上报——
节点级/资源级/歧义解析不产生候选（候选同样不按猜测放大）。upsert 按身份唯一键
`(integration_account_id, instance_id, account_name, namespace, workload_kind, workload_name)`：
新建为 `candidate` 状态，已存在**只累加 observation_count/刷新 last_seen_at，不回写 status/source/confirmed_***——
人工确认/拒绝的决定优先于机器共现，扫描绝不翻盘。

**人工工作流**：

| 接口 | Method | Path | Auth |
| --- | --- | --- | --- |
| 查询归属登记 | `GET` | `/api/assets/db-account-attributions` | Bearer + `app:assets:read` |
| 人工登记（T4） | `POST` | `/api/assets/db-account-attributions` | Bearer + `app:assets:write` |
| 确认候选 | `POST` | `/api/assets/db-account-attributions/:attribution_id/confirm` | Bearer + `app:assets:write` |
| 拒绝候选 | `POST` | `/api/assets/db-account-attributions/:attribution_id/reject` | Bearer + `app:assets:write` |

- 查询参数：`instance_id` / `status`（candidate/confirmed/rejected）/ `keyword`（账号名/工作负载名/实例模糊）+ 统一分页。
- 人工登记直接生效为 `confirmed`（**登记人即核实人**，记 confirmed_by/confirmed_at）——这是 design §5.5 的 T4 登记语义主体；
  body 必填 `integration_account_id/instance_id/account_name`，workload 坐标与 `application_id/is_shared/note` 可选。
- 确认/拒绝写审计（resource_type=`db_account_attribution`）；共现上报为高频扫描路径不写审计。
- **`is_shared=true`（共用账号）不得用于区分工作负载**（决策 7）；诊断消费侧以 confirmed 归属为准，
  candidate 只能表述“待确认”。

**诊断消费（当前状态如实登记）**：本切片交付登记表+候选生成+人工工作流；诊断链消费 confirmed 归属
（归属表→身份链证据 enriched）属后续增强，未实施不伪装。外部实测 E12（真实 RDS 会话账号样本）仍开放。


#### 5.5.14 CCE K8s 只读客户端读取面扩展（证据完备性 P1-8）

Pod IP 清单（§5.5.11）的 CCE Kubernetes API 客户端自 P1-8 起扩展三个只读接口，供诊断链按需采集工作负载事件/rollout 证据（证据类型与诊断语义见 `ops/ai-contract.md` "K8s 工作负载事件证据"节）：

| 接口 | 路径 | 用途 |
| --- | --- | --- |
| `ListNamespacePods` | `GET /api/v1/namespaces/{ns}/pods` | 事件归属链（Pod → ownerReferences → 工作负载） |
| `ListNamespaceReplicaSets` | `GET /apis/apps/v1/namespaces/{ns}/replicasets` | 事件归属链 + rollout revision 推导（`deployment.kubernetes.io/revision` 注解） |
| `ListNamespaceEvents` | `GET /api/v1/namespaces/{ns}/events` | 事件本体（重启/OOM/探针/调度/扩缩容） |

- **同一安全口径**：仅 GET；不读 secrets/configmaps/环境变量/容器 spec；命名空间按 RFC 1123 标签严格形态校验后拼路径，拒绝路径注入；分页 `limit=500&continue`；401/403 映射 `ErrCCEKubeForbidden`（→ `cce_rbac_denied`），429/5xx/网络错误为普通读取失败。endpoint 模板/签名/host 白名单约束与 §5.5.11 完全一致（`asset.pod_inventory_endpoint_template` 或账号 `extra_config.cce_kube_endpoint_template` 覆盖，客户端强制 https + `myhuaweicloud.com`/`huaweicloud.com` host）。
- **读取范围**：诊断按 workload_resolution 解析出的工作负载派生 scope（上限 2 个），按 `(集群, 命名空间)` 归组共享读取——**不做全集群 events 扫描**，单命名空间三接口各一次；与 Pod 清单的后台周期全量采集是不同的访问模式（诊断时按需 + 证据快照落库，适应事件短保留期）。
- **事件字段映射**：`type/reason/count` 直取；时间戳兼容 series 新形态（`series.lastObservedTime`）与 legacy（`lastTimestamp/firstTimestamp/eventTime`）；message 只保留截断首行（160 字符，probe 失败详情可能携带冗长响应体）；`involvedObject` 的 kind/name/namespace 是归属判定的全部依据。
- **未经真实集群验证（前置 E8/E9）**：与 §5.5.11 同源——三接口的真实网关行为、事件保留期、reason 词表分布均未实测；单测 + httptest 钉扎形状，现场验收留 dev 手动。

#### 5.5.15 CCE 集群级快照读取（步骤 12.2，发版事件 + Pod 清单共享）

为支持发版事件自动发现，CCE Kubernetes API 只读客户端新增集群级快照读取 `ListClusterSnapshot`（接口 `CCEKubeSnapshotClient`，与现有 `CCEKubeClient` 同一实现，不改变既有方法行为）：

| 只读 GET 路径 | 用途 |
| --- | --- |
| `/api/v1/pods`（分页） | Pod 清单 + ownerReferences 归属工作负载；额外解析 `spec.containers[].image` 与 `status.containerStatuses[].imageID`（固定标签实际摘要） |
| `/apis/apps/v1/replicasets`（分页） | ReplicaSet 镜像、`deployment.kubernetes.io/revision`、属主 Deployment、创建时间、副本数、`kubectl.kubernetes.io/restartedAt` |
| `/apis/apps/v1/deployments`（分页） | Deployment 名称/镜像/副本/就绪/代次/失败 condition/创建时间/restartedAt |
| `/apis/apps/v1/statefulsets`（分页） | StatefulSet 最小只读视图（同上） |
| `/apis/apps/v1/daemonsets`（分页） | DaemonSet 最小只读视图（desiredNumberScheduled/numberReady） |

- **安全口径**：全部为 GET；仅保留名称/镜像/镜像摘要/状态/时间/revision 与 restartedAt 注解；**不读取** Secret、ConfigMap、环境变量、容器 args/env 等字段；endpoint 模板、host 白名单与 429 退避重试沿用 §5.5.11/§5.5.14。
- **共享读取**：装配层（`cmd/api/wire_cce_snapshot.go`）按集群缓存快照（TTL 90s + 并发 singleflight 合并请求）。Pod IP 清单 worker 每 60s 强制刷新；发版事件采集每 2 分钟读取同一缓存，不额外重复请求 CCE。仅启用发版采集时由采集自身按周期读取并包含三类工作负载接口；仅启用 Pod 清单时仍只读 pods/ReplicaSets。
- **失败语义**：任一子读取失败则本轮快照失败，上层保留上一轮事件与工作负载状态；不把读取失败当成“没有发版”。


#### 5.5.7.1 数据库只读直连凭据登记（migration 0105/0117，证据完备性 P2-2）

直连凭据登记是告警触发只读直连证据采集（design §6.4/§11）的凭据来源。登记表 `asset_db_direct_credential`
存连接坐标与 AES-GCM 加密口令（复用 Integration CredentialVault 密钥环）；口令明文只在采集/连通测试
内存短暂存在，API 响应只回 `has_credential`（掩码也不回——掩码是口令派生信息）。
**完整威胁模型、安全不变量与触发边界见 `ops/ai-contract.md` §10.31**——直连能力仅告警触发取证链使用，
交互式/Agent Loop 不暴露，`ai.postgres_direct_enabled` 默认关闭。

| 接口 | Method | Path | Auth |
| --- | --- | --- | --- |
| 查询凭据登记 | `GET` | `/api/assets/db-direct-credentials` | Bearer + `app:assets:read` |
| 登记/更新 | `POST` | `/api/assets/db-direct-credentials` | Bearer + `app:assets:write` |
| 删除 | `DELETE` | `/api/assets/db-direct-credentials/:credential_id` | Bearer + `app:assets:write` |
| 连通测试 | `POST` | `/api/assets/db-direct-credentials/:credential_id/test` | Bearer + `app:assets:write` |

- 登记按 `(integration_account_id, instance_id)` 唯一键幂等；省略 `password` 保留原口令，初次登记口令必填。
- `enabled=false` 只停用采集链路与覆盖度判定，不隐藏管理面登记；upsert 判重、编辑回读与列表查询不受 `enabled` 过滤影响。
- 连通测试验证连接可达 + 内核级只读事务可用 + 角色权限画像；结果分类码（ok/ok_with_warnings/connect_failed/auth_failed/readonly_degraded），**测试失败是业务结果不是系统错误（API 仍 200）**。
- 登记/更新/删除/连通测试写审计，载荷只含坐标元数据——口令/密文绝不进入；查询不写审计。
- 直连证据（`evidence_type=postgres_held_locks`，schema `ai.postgres_held_locks.v1`）经证据账本统一详情接口消费，
  数据范围校验与留存治理口径与其他证据类型一致。

#### 5.5.8 服务身份候选、登记与 AI 自动判定（migration 0071/0072/0073）

服务身份候选是证据驱动的 CMDB 引导数据，不是权威资产。第一版只从已成功落库的 `postgres_activity` 快照收录：目标 RDS 已唯一解析，但会话 `application_name` 无法解析为可用业务源资源（包括只命中 `cloud-*` 容器应用或被基础设施类型排除）时，按精确 `identity_name` 合并为候选。完整设计见 `docs/asset-service-identity-discovery.md`。

| 接口 | Method | Path | Auth |
| --- | --- | --- | --- |
| 查询服务身份候选 | `GET` | `/api/assets/service-identity-candidates` | Bearer + `app:assets:read` |
| 登记服务身份 | `POST` | `/api/assets/service-identity-candidates/:identity_id/register` | Bearer + `app:assets:write` |
| 重验证/提升身份 | `POST` | `/api/assets/service-identity-candidates/:identity_id/verify` | Bearer + `app:assets:write` |
| 扫描观测服务清单 | `POST` | `/api/assets/service-identity-candidates/discover-inventory` | Bearer + `app:assets:write` |
| 忽略服务身份 | `POST` | `/api/assets/service-identity-candidates/:identity_id/ignore` | Bearer + `app:assets:write` |
| 显式触发 AI 判定 | `POST` | `/api/assets/service-identity-candidates/:identity_id/auto-evaluate` | Bearer + `app:assets:write` |
| 查询 AI 判定批次 | `GET` | `/api/assets/service-identity-automation-batches` | Bearer + `app:assets:read` |
| 回滚 AI 自动登记批次 | `POST` | `/api/assets/service-identity-automation-batches/:batch_id/rollback` | Bearer + `app:assets:write` |

查询参数：`status` 可选，精确匹配 `proposed` / `registered` / `ignored`；`keyword` 按 `identity_name` 模糊匹配；`page` / `page_size` 遵循统一分页。列表按 `last_seen_at DESC, id DESC` 排序，响应为统一 `PageData`。单项包含 `identity_id/identity_name/status/evidence_refs/first_seen_at/last_seen_at/observation_count`、登记产物 `registered_application_id/registered_application_name/registered_resource_id/registered_resource_name`、忽略字段与审计时间，不暴露数据库自增 `id`。`evidence_refs` 最多 10 条，每项为 `evidence_id/evidence_type/observed_at/target_resource_id/target_resource_name/database_names/session_count/client_subnets`，不保存 SQL、数据库用户名、客户端 IP 或凭据；`client_subnets` 为脱敏网段（IPv4 /24、IPv6 /64，非 IP 值哈希）。候选还包含 `last_verification`（最近验证快照：`matched/source/service_name/all_sources/entry_count/warning/verified_at`）与顶层 `client_subnets` 汇总。

收录语义：目标 RDS 未唯一解析时不收录；源已成功解析时走 §5.5.7 依赖候选链，不重复收录；同一 `evidence_id` 重复观测不重复计数；`ignored` 或 `registered` 后继续观测只更新证据、计数与时间，不改变状态。首次收录写 `resource_type=service_identity_candidate`、`action=propose` 审计。

登记请求体：

```json
{
  "application_id": "",
  "application_name": "usage-service",
  "resource_name": "jgcloud-usage",
  "resource_type": "service"
}
```

`application_id` 与 `application_name` 必须二选一；`resource_name` 默认 `identity_name`，`resource_type` 默认 `service`，不得为 `database/cache/middleware/storage/network`。已有应用必须存在且不能是 `cloud-*` 容器应用；登记事务内创建或复用应用、创建源资源（来源 `identity_registration`），并按验证结果分层写入别名：命中独立证据（SigNoz `service.name` 或 CMDB 云资源名）时合并进 `observability_service_names`（已验证层，最多 20 条）并标记资源 `verified=true`；未命中时只写入 `unverified_service_names`（未验证层），资源保持 `verified=false`，日志证据采集与外部观测查询不使用未验证别名，但依赖候选解析等内部事实解析可使用。登记不拒绝未验证身份（降级登记），响应中携带 `verified/verification_source/trust_warning`。仅 `proposed` / `ignored` 可登记；`registered` 重复请求幂等返回已登记结果，并发登记由行锁与唯一约束兜底。事务提交后后端立即用候选中已存证据回放生成 §5.5.7 的 proposed 依赖候选；目标删除/stale、已有手工边或单目标失败只计入跳过，不回滚登记。响应 `data` 包含 `identity/application/resource/candidates_created/candidates_skipped`。登记写 `action=register` 审计，payload 只含业务 ID 与名称。

忽略请求体为可选 JSON `{ "reason": "通用驱动名" }`，`reason` 最长 256 字符。仅 `proposed` 可改变为 `ignored`；重复忽略幂等，`ignored` 后仍可登记，`registered` 不可忽略。忽略写 `action=ignore` 审计。

`verify` 端点无请求体，对任意状态候选重新执行独立证据验证（SigNoz 精确查询 + CMDB 云资源名匹配组合），并把快照写入 `last_verification`。若候选已登记且资产仍处于未验证层而本次验证命中，事务内把别名从 `unverified_service_names` 提升到 `observability_service_names` 并标记资源 `verified=true`、`verification_source` 与 `verified_at`；响应 `data` 含 `identity/verification/promoted`。验证写 `action=verify` 审计。

`discover-inventory` 端点无请求体，扫描全部启用 SigNoz 集成账号的服务清单（按数据资产聚合 `service.name`）：未登记的名称按证据新建候选（来源 `signoz_service_inventory`），已登记未验证的同名资产直接执行为验证提升。响应 `data` 为 `{scanned, candidates_created, candidates_updated, already_resolved, promoted, skipped}`。扫描按账号逐条容错，单个账号失败不中断整体扫描，失败原因写日志。该端点是运维手动触发入口，也可由外部调度系统定时调用。

扫描窗口语义（批次 L11）：对每个账号×数据源（logs/traces）从 24h 窗口起步，SigNoz 服务端 5xx（ClickHouse 资源限制在大窗口 groupBy 聚合上以 500 表现）时逐次减半重试（下限 10m），成功窗口按账号+源缓存于内存供后续扫描直接复用。窗口收窄意味着覆盖是 best-effort（静默期超窗的服务本轮不可见），降级写 `signoz service inventory scan window degraded` warn 日志如实呈现；4xx/网络错误不重试。聚合计数解析兼容 SigNoz 开源版 `points` 与 EE 构建 `values` 两种 series 数据点字段名。

边界：收录与人工登记链路不做垃圾身份硬编码黑名单，不做大小写或模糊匹配合并身份，不回填历史证据扫描；登记动作本身利用候选已存证据引用立即生成依赖候选。

**AI 自动判定通道（migration 0072，设计见 `docs/asset-service-identity-ai-automation.md`）**：

- 开关 `ai.service_identity_automation_enabled`，未配置时默认启用；显式 `false` 时不装配自动判定服务。
- 触发：候选观测次数跨过 `ai.service_identity_automation_min_observation_count`（默认 2）后，每次新观测到达且候选仍为 proposed 时异步触发评估；自动触发入口带防护：仅首次或上次因第二证据缺失（`independent_evidence_missing`）进入 `manual_required` 时才实际评估，模型已给出结论的候选需 `auto-evaluate` 显式重判（2026-12-03 修正，决策 6）。
- 第二证据：组合验证器（SigNoz 24h 窗口精确 `service.name` 查询 + CMDB `source=cloud_sync` 资源名匹配，资源名匹配按小写且 `-`/`_` 等价归一）；未命中时不调用模型，批次记为 `manual_required`。
- 双模型：取两个不同的已启用 chat provider，各自输出 `accept/reject/uncertain`、置信度与引用证据；两者均 accept、置信度不低于 `ai.service_identity_automation_min_confidence`（默认 0.8）且引用集合一致时，以 `labels.auto_created=true` 自动创建新应用与 `service` 资源。
- 自动确认依赖边：登记回放生成的候选中，高置信 PG 边且其证据全部被双模型共同引用、**且含边级 T3 独立证据源**（`client_ip_exact_match`/`trace_server_address`，决策 6 门槛）时，调用 §5.5.7 确认流程写入 `depends_on`（`origin=ai_auto`+按证据定级+`automation_batch_id`）；纯名称类证据与其余边保持 proposed。T3 证据源落地前自动确认不生效。
- 每次判定写 `asset_service_identity_automation_batch` 与审计；`rollback` 只撤销仍保持自动产物原貌的应用、资源、自动创建的依赖边与候选。

**已知偏差（2026-12 按源码核对，处理方案见 `docs/adr-cmdb-trust-provenance.md`（提议中））**：

1. ~~自动确认写入的关系与人工确认一样为 `origin=manual`~~ **已于 2026-12-03 修复**：自动通道确认的关系写 `origin=ai_auto`+按边级证据定级+`automation_batch_id`，人工确认写 `origin=manual`/T4/`decided_by` 并随边持久化证据（migration 0074 + 写入路径修正）；告警归属与 AI 消费侧按级别治理仍在后续步骤；与 `docs/asset-dependency-candidate-discovery.md` §1“不把推断结果伪装成人工事实”和 §12“`origin=inferred` 需独立物化”冲突。
2. ~~自动确认依赖边时第二证据只证明“服务名存在”而非依赖关系~~ **已于 2026-12-03 修复（决策 6）**：自动确认门槛改为必须存在边级 T3 独立证据（`client_ip_exact_match`/`trace_server_address` 证据源）；纯名称类证据（`postgres_session_*`，同一自报渠道，最高 T1）一律保持 proposed。在 IP 精确关联（决策 4）与 trace span 证据落地前，依赖边自动确认不生效，自证循环由此切断。
3. 未验证登记（`unverified_service_names`）生成的依赖候选经人工确认后同样为 `origin=manual`，~~告警归属不检查边可信度~~ **2026-12-03 部分修复**：`MatcherService` 归属改为只采用 ≥T3 边（人工 T4/基础设施观测 T3），AI 自动产物（T1/T2）不再写入权威归属；应用日志候选解析允许 T1+ 边发起只读取证查询但随候选记录 `edge_trust_level`。资源 `verified` 状态的消费侧校验与 T1/T2 候选归属展示仍待后续；AI 侧已贯通：候选信任级别经端口注入应用日志证据（`query.service_candidate_trust_levels`）并写入 Prompt 规则——T1/T2 归属只能表述“未验证/待确认”，会话自报候选按 T1 标注。拓扑页已按级别消费：CMDB 拓扑边 DTO 暴露 `trust_level`，~~画布对 T0/T1/T2 边渲染橙色虚线并标注“未验证(Tx)”，图例提供“隐藏未验证边”开关~~ **2026-12-19 按 native-first W4 修订**：画布升级为信任三档区分渲染——verified（T3/T4）实线按 origin 着色（手工蓝/云派生青/AI 紫，出处可见）、inferred（T1/T2）琥珀虚线标注“推断(Tx)”、hypothesis（T0）灰细虚线低透明标注“纯推断(T0)”最弱渲染但默认展示（ADR Q6）；单一隐藏开关替换为镜像消费门禁的三档视角筛选（全部/诊断视角隐藏纯推断/执行视角仅已验证），contains 归属结构边任何视角保留；关系列表页新增信任级列（档位文本+色彩标签）；**批量回滚已落地（2026-12-03）**：新增 `POST /api/assets/service-identity-automation-batches/rollback-bulk`（body `batch_ids` 最多 50 批，逐批独立成败、互不影响，单批失败返回脱敏原因），批次表支持多选 + 批量回滚，结果汇总成功/失败计数；回滚覆盖批次内自动创建的应用/资源/依赖边（含 ai_auto 依赖边）。**告警候选归属展示已落地（2026-12-03）**：告警详情读时派生——权威归属缺失（无应用或仅 cloud-* 容器）但 T1/T2 边唯一收敛时，related.candidate_application 携带候选应用与 trust_level 及 unverified=true；前端详情页应用栏展示「候选归属·待确认」徽标并指引到 CMDB 拓扑确认。绝不写入告警权威 application_id，多个候选应用共享资源时拒绝猜测。至此决策 3 消费方治理全部落地。**决策 4 采集侧已落地（2026-12-03）**：postgres 采集器内存阶段用完整客户端 IP 精确匹配同账号私网 IP（`labels.private_ip` JSONB 等值查询），命中即记录 `session_resource_matches`（资源业务 ID + `private_ip_exact` + 会话数），完整 IP 不落库/日志/审计；多命中（共享 IP/代理/SNAT）放弃归属不猜测。**T3 证据消费闭环已落地（2026-12-03）**：证据落库后 chat/analyze 两条路径经 `NetworkDependencyRecorder` 端口上报观测，资产侧 `RecordObservedNetworkDependency` 幂等创建/更新携带 `client_ip_exact_match`（T3）源类型的依赖候选（合并证据引用、跳过手工边/stale/自环），自动确认通道的 T3 门槛由此可获得满足；写入的是 proposed 候选，权威确认仍走 T3+双模型门槛。**私网 IP 同步链路已修复（2026-12-03）**：hybrid 第二阶段增强此前在 observability 层实现但 asset 同步层从未调用（`CloudDiscoveryPort` 缺方法、同步编排无线第二阶段），导致任何模式下 `labels.private_ip` 实际都不会写入；现已补齐端口方法与同步编排——hybrid 模式基础资源落库后自动执行原生增强并带租约回写 labels（增强失败只记 `enrichment_stage_error` 不影响基础入库，租约丢失中止批次）。ces 默认模式按设计不调用原生 API，需要 IP 精确关联（决策 4）的账号应配置 `sync_mode=hybrid` 或 `native`。
4. ~~批次 `policy.second_evidence` 固定记录 `signoz_service_name`~~ **已于 2026-12-03 修复**：改为记录 `{matched, sources[], trust_level}`，sources 取组合验证器实际命中来源（`independent_evidence.all_sources`/`source`），级别按决策 1 分类（名称类 T2，IP/trace 类 T3）。
5. ~~设计 §5 自动降级未实现~~ **已于 2026-12-03 实现**：近 20 个批次内登记失败率或回滚率超 30%（相关样本 ≥5 才生效，阈值可经 `SetDegradationPolicy` 调整）时自动降回仅预填阶段，候选记 `manual_required`+`auto_degraded_*` 失败原因并写审计与 Warn 日志。另：`manual_required`（第二证据缺失）候选在第二证据源可用（清单扫描命中/新观测到达）时自动重判，不再只触发一次；模型已给出结论的候选不随观测重复调用模型。

> **已知修正（2026-11-30）**：CES 告警记录时间字段（`first_alarm_time`/`last_alarm_time`/`begin_time`/`alarm_recovery_time`）线上实为北京时间（`+08:00`），但 huaweicloud-sdk-go-v3 `sdktime`（v0.1.201-v0.1.225）解析时丢弃偏移按 UTC 处理，映射层统一回拨 8 小时修正。修正前已入库的 CES 告警 `first_seen_at`/`ces_last_alarm_time` 仍偏晚 8 小时（历史脏数据，是否回填修正由运维决策）。若华为未来改用 UTC/Z 格式返回需重新校准。

## 6. Inspection API

当前提供策略 CRUD、同步手动运行、Finding/Recommendation 和后端建议转执行接口。分析为**双路径**（2026-12-07 起，批次 N1，见 §6.8）：配置启用中的类型 b 模型时由 AI 基于证据生成结论，模型缺席/失败/输出非法时回退固定阈值规则；`agent_profile` 仍只是元数据，不驱动模型选择。运行在同一 HTTP 请求内完成并通常返回 success/partial/failed 终态。

**自动化边界**：~~schedule 和 `trigger_type=scheduled` 已保存/定义，但没有定时 worker~~ **2026-12-04 起定时 worker 落地**（见 §6.5）；cancelled 已有取消 API（2026-12-06 起，见 §6.6；前端按钮 2026-12-07 起）；建议生成通知后端已落地（批次 3.5d，策略 notify 绑定默认关闭；前端策略表单 notify 绑定与编辑能力 2026-12-07 起落地）；Recommendation accepted/dismissed 已落地（见 §7；前端按钮 2026-12-07 起）。~~Execution 完成回写未落地~~ **2026-12-04 起执行终态回写建议行**（见 §7）。

**真实数据边界**：当前采集固定最近 1 小时；region 取账号登记首个值（2026-12-05 起，无登记透传空串按 provider 语义处理）；Metrics 自批次 N7（2026-12-07）起按 CMDB 应用关联资源的真实云维度采集（namespace 映射/维度上限/无维度资源诚实缺失，见 §6.9），不再是无维度 namespace 级聚合——真实华为 CES 指标链路已按维度结构化，但仍未经真实账号验收；真实 logs/traces 同样未经验收。服务依赖型检查只消费 CMDB 已验证观测别名（2026-12-05 起），无已验证别名显式失败 `no_verified_service_names` 并记 `evidence_scope_gap`。现有可重复主路径主要是 `huawei_cloud + none` fake，不能笼统写成真实 Provider 巡检已完成。

### 6.0 策略 scope 与权限

| 字段 | 类型 | 必填 | 当前语义 |
| --- | --- | --- | --- |
| `account_id` | string | 是 | Integration 账号业务 ID；创建时只校验非空，运行时再由 Observability 校验存在/启用 |
| `provider` | string | 否 | 默认取账号 provider |
| `environment` | string | 否 | 仅保存，当前不参与证据查询 |
| `application_ids` | string[] | 否 | 去空/去重并校验注册表存在；仅第一个 ID 作为 service 字符串 |
| `resource_types` | string[] | 否 | 批次 N7 起参与 metrics namespace 映射与资源过滤（§6.9）；traces/logs 证据不使用 |

所有 Inspection 路由使用静态 RBAC，不按 scope 做对象级数据范围过滤。`app:inspections:read/write` 默认由 0020 绑定 admin；建议转执行只要求 `app:executions:create`，不额外要求 inspections:write。

### 6.1 创建巡检策略

- Method: `POST`
- Path: `/api/inspections/policies`
- Auth: Bearer + `app:inspections:write`

请求体：

```json
{
  "name": "生产核心应用巡检",
  "enabled": true,
  "schedule": "*/5 * * * *",
  "scope": {
    "environment": "prod",
    "account_id": "acc_xxx",
    "provider": "huawei_cloud",
    "application_ids": ["app_xxx"],
    "resource_types": ["host", "pod", "service"]
  },
  "checks": [
    "metrics.cpu",
    "metrics.memory",
    "metrics.disk",
    "traces.latency",
    "traces.error_rate",
    "logs.error_burst"
  ],
  "agent_profile": "sre_default",
  "notification_policy_id": "np_xxx",
  "notify_enabled": true,
  "notify_channel_id": "nch_xxx",
  "notify_template_id": "ntpl_xxx"
}
```

name 和至少一个合法 checks 必填，enabled 默认 true。agent_profile 默认 `sre_default` 但不驱动 AI；notification_policy_id 仅保存。notify_enabled 默认 false；开启后巡检 run 生成建议时经 notify_channel_id 通道发送一封摘要（notify_template_id 可空 = 默认内容格式，模板 channel_type 须与通道匹配），发送失败不阻断 run（通知契约 §4）；关闭时 channel/template 绑定应一并清空。前端策略抽屉（新建/编辑同一表单）已暴露三个 notify 字段：通道下拉仅列启用中通道、模板按所选通道类型过滤、开启通知未绑通道时表单拦截（2026-12-07 起）。schedule 自 2026-12-04 起由定时 worker 消费（§6.5），写入时校验标准 5 段 cron 表达式（空串合法=仅手动触发），非法表达式返回 400。更新为部分字段语义，checks 省略保留、空数组拒绝。删除为软删除并清空 application_ids，历史 Run/Finding/Recommendation 保留。

其他管理接口：

| 方法 | 完整路径 | 权限 |
| --- | --- | --- |
| `GET` | `/api/inspections/policies` | `app:inspections:read` |
| `GET` | `/api/inspections/policies/:policy_id` | `app:inspections:read` |
| `PUT` | `/api/inspections/policies/:policy_id` | `app:inspections:write` |
| `DELETE` | `/api/inspections/policies/:policy_id` | `app:inspections:write` |

列表支持 page/page_size、enabled 和 name keyword，统一最大 page_size=100。

### 6.2 手动触发巡检

- Method: `POST`
- Path: `/api/inspections/policies/:policy_id/runs`
- Auth: Bearer + `app:inspections:write`

响应：

```json
{
  "run_id": "run-<uuid>",
  "policy_id": "pol-<uuid>",
  "status": "success",
  "trigger_type": "manual",
  "summary": "completed with 1 findings",
  "timeline": [],
  "created_at": 1710000000,
  "updated_at": 1710000000
}
```

该接口同步执行采集和分析，通常直接返回终态，不是异步 pending 任务。全部证据失败时也可在成功落库后返回 HTTP 200 + `status=failed`；调用方必须检查 run.status。disabled 策略返回 412。

### 6.3 查询巡检运行

- Method: `GET`
- Path: `/api/inspections/runs/:run_id`
- Auth: Bearer + `app:inspections:read`

状态机：

```text
pending -> running -> success|partial|failed|cancelled
```

`GET /api/inspections/runs` 支持 page/page_size、policy_id 和 status 筛选。success 表示所有计划检查均获得证据，可以有 0 个 Finding；partial 表示部分证据失败但至少有成功项；全部证据失败为 failed。cancelled 由取消 API 产生（§6.6，2026-12-06 起）。

Findings、Recommendations 和最终 Run 同事务保存；Run 创建、running 更新和 best-effort 审计不在该事务内。分析/保存失败时会尽量另写 failed 终态并返回错误。

### 6.4 查询发现和建议

- Method: `GET`
- Path: `/api/inspections/findings?run_id=run_xxx&risk_level=high`
- Auth: Bearer + `app:inspections:read`

`Finding` 必须包含：

- `finding_id`
- `risk_level`
- `summary`
- `affected_resources`
- `evidence_refs`
- `recommendations`
- `confidence`
- `uncertainty`

列表支持 page/page_size、run_id、policy_id 和 risk_level。confidence/uncertainty 的来源取决于分析路径（§6.8）：规则路径为规则内置常量，AI 路径为模型自评（prompt 约束 0-1，平台不背书其准确性）——消费方按 run 的 `analysis_mode` 区分口径。affected_resources 按证据真实归因的观测服务名展开（2026-12-05 起），namespace 级指标证据无服务维度保持空集；`resource_types` 自批次 N7 起参与 metrics 采集（§6.9），environment 仍不参与。

**单发现详情（2026-12-23，migration 0127）**：`GET /api/inspections/findings/:finding_id`（`app:inspections:read`）返回单个 Finding 与 `evidence_details[]`——脱敏证据快照（evidence_id/check/type/metric/unit/service/dimension_target、operator/threshold、`stats` 趋势统计、最多 168 点降采样 `series`、拓扑/变更 `context`）。列表接口不返回 evidence_details 控制响应体积；前端发现摘要点击打开详情抽屉，渲染指标曲线、阈值带、越限/周期/容量预测与结构化建议方案。

**结构化解决方案（2026-12-23，migration 0127）**：Recommendation 新增 `steps[]`（有序动作步骤）、`impact`（风险与影响）、`verification`（验证方式）、`rollback`（回滚方案）、`expected_effect`（预期效果）字段。规则路径按检查项模板填充；AI 输出契约新增同样字段，模型未提供时以平台模板兜底，模型提供的内容经长度校验后保留（steps 最多 8 条、每条 ≤300 字符，其余字段 ≤1000 字符）。历史建议字段为空，前端按缺失省略展示。

**建议关联与效果回写（2026-12-23，migration 0129）**：Recommendation 新增 `runbook_template_id`/`knowledge_document_id`（关联预案模板/知识库文档业务 ID）与 `effect_status`（effective/ineffective/inconclusive）、`effect_note`、`effect_verified_by`、`effect_verified_at`（效果验证快照）。新增接口：
- `PUT /api/inspections/recommendations/:recommendation_id/links`（`app:inspections:write`）：body `{runbook_template_id?, knowledge_document_id?}`，省略字段保留原值、空串清空；非空值经只读适配端口校验 Runbook 模板存在/知识库文档存在且未归档（不存在返回 400 `INVALID_ARGUMENT`；校验端口未装配返回 412），审计 `inspection_recommendation/link_update`。
- `POST /api/inspections/recommendations/:recommendation_id/effect`（`app:inspections:write`）：body `{status, note?}`；仅 `accepted`/`execution_created` 可回写（open/dismissed 返回 412 `FAILED_PRECONDITION`），status 仅 `effective`/`ineffective`/`inconclusive`，note ≤1000 字符；有效/无效且已关联知识库文档时 best-effort 回写知识库有效性计数（失败只记 warn 不阻断），审计 `inspection_recommendation/effect_feedback`。两接口均返回 RecommendationDTO（含新字段）。

规则阈值：CPU >=80 high、60–80 medium；内存 >=75 high；磁盘 >=70 medium；有错误 Span 为 high；有高延迟样本为 medium；error 日志摘要 >=2 为 medium。可执行建议对应 high/critical Finding 时，Recommendation 风险降为 medium。

**趋势/容量检查项（2026-12-23，migration 0127）**：新增 `metrics.cpu_trend` / `metrics.memory_trend` / `metrics.disk_trend` 三个检查项。采集最近 7 天小时级曲线（period=3600、`AllowLongWindow`），经共享 `pkg/metricstats` 计算首末值、峰值/时刻、均值/P95、最小二乘斜率与 R²、基线（前 25% 均值）偏移、阈值越限画像（越限点数/比例/片段/自然日/高峰时段/最长持续）与容量耗尽预测（容量目标 100%，仅在线性拟合 R²≥0.5 且 7 天内到达时输出 `hours_to_threshold`/`predicted_exhaust_at`）。只有命中持续攀升、周期性越限（≥3 天且 ≥3 个片段）、基线偏离（≥30%）或容量预测时产出 Finding；规则阈值 `metrics.*_trend` 采用预警线 70%、容量目标 100%，风险在容量预测 ≤72h、末值 ≥85 或越限跨 ≥5 天且占比 ≥15% 时升为 high；趋势建议可转只读诊断任务。普通 metrics 检查也保留 1h 曲线采样点与 stats 供详情展示。

**同源证据与上下文（2026-12-23）**：
- traces/logs 服务目标仍优先使用 CMDB 已验证观测别名；别名不足时经 `ServiceResolutionPort` 回退 CMDB 业务应用名候选（T2，只读取证；云容器应用不参与），timeline 记 `service_targets_resolved services=N fallback=cmdb_application_name`。候选仍为空时显式失败 `no_verified_service_names`。
- 运行在逐 check 采集后追加上下文证据（timeline `context_evidence_collected`），并进入 AI 分析输入：服务调用拓扑（Observability `QueryTopology`，带真实 evidence_id，不输出 IP）、CMDB T1+ 资源关系边（经 `ResourceTopologyPort` 读取，T0 假设边排除；无独立 evidence_id，仅作为 Prompt 上下文与规则 Detail 拓扑附注）以及近期变更（经 `ChangeEvidencePort`；趋势检查回看 7 天、其余 24 小时，无变更也显式记录）。拓扑上下文每应用最多 6 条边，整体最多 8 个应用。
- AI 分析 Prompt 的 evidence 输入新增 `stats`/`series`/`context`（脱敏），要求引用确定性趋势/越限/容量预测字段并区分现象、驱动因与根因；规则路径仍以阈值/趋势规则为准。


### 6.7 告警触发巡检（2026-12-06，W1a）

告警 firing 后置钩子自动触发匹配巡检策略：`trigger_type=alert`，`actor=system-alert-trigger`。**匹配三维**：账号（告警 `labels.account_id` 对齐 `scope.account_id`，无 account_id 标签的告警不匹配任何策略）、资源类型（`scope.resource_types` 空=不限，否则须含告警 resource_type）、应用（`scope.application_ids` 空=不限，否则须含告警 application_id）。**批次 W1g 扩展两维触发筛选（空=不限，向后兼容——存量策略 JSON 无此两键即空集，匹配语义与扩展前一致）**：`scope.severities` 非空时须含告警平台级别小写枚举（p0/p1/p2/p3/info，策略 Validate 拒收其他值）；`scope.regions` 非空时须含告警 `labels["region"]`，告警无 region 标签不匹配非空筛选（宁可少触发不可错触发，与 account_id 缺标签口径一致）。两维只筛触发目标、不扩采集面——采集侧 region 仍由策略账号证据解析固有承载（§6.2 region 语义）。前端策略表单已暴露 severity 多选与 region 逗号分隔输入（2026-12-08 起）。**执行语义**：best-effort 不阻塞告警接入主链路——匹配与去重同步完成，真实巡检在受并发约束（上限 2）的后台 goroutine 执行（`context.WithoutCancel` 保留 trace 链值），并发饱和时跳过并记日志不排队。**去重**：同 (告警,策略) 1 小时窗口内只触发一次（进程内实现——多实例/重启下重复 firing 可能重复触发，巡检只读采集幂等无害）。**边界**：告警触发与手动/定时触发共享同一执行链路与状态机；取消 API 对告警触发运行同样有效。

### 6.6 取消巡检运行（2026-12-06，W1b）

`POST /api/inspections/runs/:run_id/cancel`（权限 `app:inspections:write`）：仅 `pending`/`running` 可取消，终态返回 412。取消与终态保存经条件更新（`WHERE status IN ('pending','running')`）原子互斥——先到者赢：取消获胜时执行流在协作点（逐项检查前重读）或终态保存时检测，artifact 事务回滚丢弃在途 findings/recs，不覆盖 `cancelled`；触发方收到的响应以 run.status 为准（`cancelled` 是如实终态而非错误）。取消写审计 `inspection_run/cancel` 与时间线 `cancelled` 事件。前端运行列表对 pending/running 行提供"取消"按钮（2026-12-07 起，popconfirm 明示在途结果丢弃）。

## 6.5 定时调度 worker（2026-12-04 起）

- 装配：`inspection.scheduler_enabled` 控制启用；**2026-12-17 起面向单实例部署默认 true**，显式 `false` 关闭。`inspection.scheduler_scan_interval_s` 扫描间隔默认 60 秒；当前无 worker leader election，多实例/水平扩展必须只保留一个后台 worker 实例（K8s 参考 `deployments/kubernetes.md` 的 `aiops-worker` 单副本形态）。
- 语义对齐系统 cron（at-most-once）：每分钟窗口 `(lastTick, now]` 内到期的激活至多触发一次；停机/重启期间错过的激活不补跑。
- 防重：本地 per-policy in-flight（上一轮未执行完跳过）+ 仓储行去重（同激活已存在 `trigger_type=scheduled` 运行则跳过，覆盖重启与单副本故障转移后的可见状态）；仓储查询失败保守跳过本轮。该检查不是跨并发实例的强一致唯一约束，因此不能替代单副本 worker 部署约束。
- 触发：`trigger_type=scheduled`、actor 为空（系统）；运行在 goroutine 内同步执行，进程关闭时 rootCtx 取消传播收尾，WaitContext 纳入关闭等待。
- cron：标准 5 段表达式（robfig/cron 解析）；写入期校验（§6.1），worker 对存量非法表达式只记 warn 并跳过该策略。

## 6.8 巡检 AI 分析路径（2026-12-07 起，批次 N1）

巡检分析由固定阈值规则单路径演进为 **AI 优先、规则兜底** 双路径。采集链路完全不变——两条路径消费同一条脱敏证据链（EvidenceSummary：指标峰值/错误 Span 计数/日志条数等计数级摘要，不含日志正文）。

**分流语义**：

- `inspection.ai_analysis_enabled`（默认 true，*bool nil 缺省启用）为 false 时恒走规则路径。
- 无启用中的类型 b 模型、或无证据可分析时，走规则路径——这不是失败，`analysis_mode=rule`。
- 模型调用失败/超时（90s）或输出违反契约时，回退规则路径：`analysis_mode=rule_fallback`，`ai_fallback_reason` 为 `model_invoke_failed` / `model_output_invalid`。
- 模型输出合法时 `analysis_mode=ai`。
- 分析模式是 **run 级**属性：记入 run 时间线 `analysis_completed` 事件、finish 审计 payload（`analysis_mode`/`ai_fallback_reason`），并经 `RunDTO.analysis_mode`/`ai_fallback_reason` 暴露；前端运行表格按模式打标（AI 分析/规则兜底/规则）。

**模型调用性质**：平台发起的自动化分析（手动/定时/告警触发共享同一链路），定时与告警触发没有可继承的用户身份，因此与服务身份双判（ADR-CMDB）同一先例走 `ProviderRegistry` 结构化单发通道，不经用户工具权限网关。安全边界：分析只读、不产生任何执行动作；建议转执行仍走 Execution 原有权限/确认/审计链。

**输出契约与平台强制**：

- 模型输出 JSON `{"findings":[{category,risk_level,summary,detail,affected_services,evidence_refs,confidence,uncertainty,recommendations[{title,reason,suggested_action,steps,impact,verification,rollback,expected_effect}]}]}`。`steps/impact/verification/rollback/expected_effect` 为结构化解决方案字段；模型省略时平台按检查项模板兜底。
- 校验（任一违反即整体非法，不做部分保留）：evidence_refs 必须逐条来自本次采集的 evidence_id；affected_services 必须逐条来自证据 service 字段；category 必须属于策略 checks；risk_level ∈ low/medium/high/critical；confidence ∈ [0,1]（缺省 0.5）；summary/uncertainty/recommendations 必填；findings ≤20 条、每发现建议 1-3 条；文本字段超长截断。
- **执行安全不变量由平台派生而非信任模型**：`can_create_execution` 按 category 查表（metrics.cpu/memory/disk、traces.error_rate 可执行，与规则路径同一张表）；建议风险等级按规则路径同一降级推导（可执行建议遇 high/critical 降为 medium）；模型只提供文本内容。
- 空 findings（`{"findings":[]}`）是合法结论（无异常可报），不视为失败。

**边界**：

- 模型输入为 EvidenceSummary 计数级摘要（含趋势 stats 与降采样曲线点 `series`，最多 168 点）、拓扑/变更上下文行 `context`；不含原始日志正文/SQL/凭据。日志原文仍需在源系统核对。
- 规则路径行为逐字节不变（既有单测钉住）；fallback 场景产出与纯规则装配一致。
- 真实模型分析质量未经生产验证；观察指标为 finish 审计的 `analysis_mode` 分布与 `ai_fallback_reason` 分布。

## 6.9 metrics 证据 dimensions 真实化（批次 N7，2026-12-07）

metrics 检查按 CMDB 应用关联资源的真实云维度采集，不再做无维度 namespace 级聚合：

- **维度来源**：`scope.application_ids` 关联应用的 CMDB 资源，`cloud_resource_id` 非空者才参与——空者无法定位云侧实体，不臆造维度。
- **namespace 映射**：`scope.resource_types` 首个命中映射表的类型生效（`host`→`SYS.ECS`、`database`→`SYS.RDS`），空集/未命中默认 `SYS.ECS` 保持兼容；维度键按 namespace 派生（`instance_id`/`rds_instance_id`）。
- **resource_types 过滤**：非空时只采集匹配类型的资源。
- **上限**：单 check 维度目标上限 8 个（防采集爆炸，与服务目标上限一致），去重保序截断。
- **诚实缺失**：范围内无可用维度资源时，该 metrics check 不产出任何证据，timeline 打 `evidence_scope_gap` / `no_dimension_resources`——**不回退** namespace 级聚合伪造证据。无 `application_ids` 的账号级策略同样落入此语义。
- **归因**：维度证据经 `dimension_target`（cloud_resource_id）归因进证据摘要。
- **未做**：`environment` 仍不参与采集过滤（CMDB 环境标签到云侧维度映射属上游设计项）；多云 namespace 映射表未建（多云扩展属后续阶段）。

## 7. Recommendation 到 Execution

- Method: `POST`
- Path: `/api/inspections/recommendations/:recommendation_id/execution`
- Auth: Bearer + `app:executions:create`

请求体：

```json
{
  "execution_mode": "agent",
  "medium_id": "med-prod-jumpbox-01",
  "command_spec_id": "cmd_linux_disk_usage",
  "arguments": {
    "mount_point": "/"
  },
  "confirm_intent": "create_task_only"
}
```

当前要求与边界：

- Recommendation 必须 `can_create_execution=true`；已 execution_created 返回 409，不幂等返回原任务。
- 只能创建 Agent 模式 Execution Task，不能直接执行；execution_mode 省略默认 agent，其他模式返回 400。
- ~~`medium_id` 在 HTTP 层必填，没有自动介体选择~~ **批次 N2（2026-12-07）起**：`medium_id` 可选，缺省时由 Execution 按规格类型/caps/风险/在线槽位自动选择介体（与手动 Agent 任务同一逻辑，ops/execution-contract.md §5.1）；无匹配返回 412 FAILED_PRECONDITION 并带逐介体排除原因，不做静默降级。前端转执行对话框默认「自动选择（推荐）」。
- `confirm_intent` 省略或必须为 create_task_only；medium/high/critical 进入 pending_confirm，low 按 Execution 规则进入 pending_execute。
- command_spec_id 省略时按标题选择默认只读 Spec，未命中兜底 `cmd_linux_disk_usage`；磁盘空 arguments 默认 mount_point=/。调用方必须复核默认值，最终 Spec 和参数 schema 由 Execution 校验。
- Adapter 固定 source_type=inspection、source_id=recommendation_id、operation_type=command；后续确认、lease、日志和结果由 Execution 负责。
- ~~Recommendation 只更新 `execution_created`，不保存 task_id~~ **2026-12-04 起**：Recommendation 持久化 `task_id`（migration 0075），响应与 create_execution 审计照常返回；列表/详情 DTO 带 `task_id`/`execution_status`/`execution_finished_at`。
- ~~Execution 创建与 Recommendation 状态更新不在同一事务~~ **2026-12-06 起合并（W1c）**：任务创建（execution 模块经 `pkg/database` ctx 事务传播加入，`CreateWithSteps` 嵌套 SAVEPOINT）与建议状态更新由 artifact UoW 统一驱动同事务提交，任一失败整体回滚；未装配 UoW 时退化顺序写，重试前仍应核对建议行 `task_id`（2026-12-04 起持久化）或 Execution/审计，避免重复创建。
- ~~Execution 完成回写未落地~~ **2026-12-04 起闭环**：`source_type=inspection` 任务终态（同步执行与 Agent ReportResult 两条完成路径）经 execution application 层 `InspectionResultWriter` 端口回写建议行 `execution_status`（success/failed）与 `execution_finished_at`；task_id 不匹配拒绝写入，相同终态重复回写幂等；回写 best-effort，失败只记 warn 不影响执行结果，并写审计 `inspection_recommendation/execution_finished`。跨模块依赖方向保持 execution→端口←inspection 实现，无反向 import。
- ~~前端无转执行入口~~ **2026-12-04 起**：发现与建议表格内嵌转执行对话框（介体下拉默认「自动选择（推荐）」（批次 N2）、Spec/参数可空走默认、风险等级提示待确认），已转执行建议展示 task_id 与执行终态。
- accepted/dismissed 已落地（2026-12-06）：`POST /api/inspections/recommendations/:recommendation_id/accept` 与 `/dismiss`（权限 `app:inspections:write`）——仅 `open` 可流转，同态重复请求幂等返回当前状态，`execution_created` 拒绝（412）；审计动作 `accept`/`dismiss` 写入 `inspection_recommendation` 资源。前端对 open 建议提供"采纳/忽略"按钮（2026-12-07 起）。~~accept/dismiss 事件通知未落地~~ **2026-12-08 起已落地**：accept/dismiss 真实状态流转后复用策略级 notify 绑定发送事件通知（source_type `inspection_recommendation_accepted`/`inspection_recommendation_dismissed`，与建议生成通知同一受众）；幂等重复请求不重发，lookup/发送失败只记 warn 不阻断流转。

执行介体、执行代理、Command Spec、租约和日志回传契约见 `execution-agent-contract.md`。

## 8. 审计动作

| resource_type | action |
| --- | --- |
| `integration_account` | `create` / `update` / `delete` / `check` |
| `asset_sync_batch` | `sync_started` / `sync_finished` / `sync_reaped`（2026-12-04 起，生命周期三独立 action；finished 载荷含嵌套 summary/scopes，reaped 的 actor 取原批次 triggered_by）。历史行为统一 `sync` |
| `observability_query` | `metrics_query` / `logs_search` / `traces_query` / `topology_get`；内部资源和规则采集另有 `resources_list` / `alerts_list` |
| `observability_evidence` | `evidence_get`（证据详情查阅，仅成功时 best-effort 写入，见 §5.4.2）；`evidence_retention_cleanup`（留存治理批次清理，仅含计数/预算，不含证据内容，见 §5.4.1） |
| `inspection_policy` | `create` / `update` / `enable` / `disable` / `delete` |
| `inspection_run` | 当前实际写入 `create` / `start` / `finish` / `cancel`（cancel 2026-12-06 起随取消 API 落地，见 §6.6） |
| `inspection_recommendation` | 当前实际写入 `create` / `create_execution` / `execution_finished`（2026-12-04 起，执行终态回写，actor 为空=系统）/ `accept` / `dismiss`（2026-12-06 起）/ `link_update` / `effect_feedback`（2026-12-23 起，migration 0129）；notify 不作为本资源动作——通知发送统一审计在 `notification` 资源（send/retry/fail），accept/dismiss 事件通知 2026-12-08 起已发送 |
| `notification` | `send` / `retry` / `fail` |
| `execution_medium` | `select` |
| `execution_agent` | `dispatch` |

审计 payload 只能保存参数摘要、计数、业务 ID、风险等级和脱敏错误，不保存密钥、Token、完整日志正文。

## 9. 错误码

| code | HTTP | 说明 |
| --- | --- | --- |
| `INVALID_ARGUMENT` | 400 | 参数错误 |
| `UNAUTHENTICATED` | 401 | 未登录或 token 无效 |
| `PERMISSION_DENIED` | 403 | 无权限 |
| `NOT_FOUND` | 404 | 账号、策略、运行或建议不存在 |
| `ALREADY_EXISTS` | 409 | 业务 ID 重复 |
| `FAILED_PRECONDITION` | 412 | 账号禁用、能力不支持、状态不允许 |
| `RESOURCE_EXHAUSTED` | 429 | 云 API 或平台限流 |
| `UNAVAILABLE` | 503 | 外部 Provider 不可用 |
| `INTERNAL` | 500 | 内部错误 |

## 10. 验收脚本

| 脚本 | 范围 | 状态 |
| --- | --- | --- |
| `scripts/e2e-integration.ps1` | 使用 `huawei_cloud + none` 覆盖创建、列表/详情、检查 ok、更新、viewer 创建 403、删除 | 已落地；不覆盖真实凭据/网络、其他 auth_type、检查 failed、keyword、审计或完整 UI |
| `scripts/e2e-observability.ps1` | `huawei_cloud + none` 的指标/日志/链路/拓扑 fake 查询与 evidence_id | 已落地；不验证真实 CES、权限负向、审计或证据详情 |
| `scripts/e2e-ai-evidence.ps1` | fake 指标 + 本地 mock 模型 + Docker PostgreSQL，比对模型输入与定稿 payload 的规范化 SHA-256 | 已落地；不是实际 CES 验收，不覆盖公共证据详情 API/UI |
| `scripts/e2e-asset-sync.ps1` | 云资源同步、批次、stale 标记、cloud_resource_id 入库 | 已落地 |
| `scripts/e2e-inspection.ps1` | fake 账号下创建应用/账号/策略、同步运行、Run 详情、Findings/Recommendations 和删除清理 | 已落地；不覆盖更新/列表、partial/failed、审计、真实云、转 Execution 或 UI |
| `scripts/e2e-notification.ps1` | 通知通道、发送记录、失败重试 | 已落地（2026-12-07）；活体执行留 dev（需 dev API 环境） |
| `scripts/e2e-execution-agent.ps1` | 直接创建 Medium 和 manual Agent 任务，注册/心跳、确认前后 lease、日志、结果及非法参数 | 已落地；不经过 Inspection Recommendation，不覆盖真实命令、审计或完整幂等 |

没有真实云账号的 CI 环境应使用 fake provider 或本地 mock server，避免将云厂商密钥放入测试环境。

## 11. 运行配置

凭据加密密钥与 JWT 独立配置，避免轮换 JWT 导致历史凭据无法解密：

```yaml
integration:
  credential_encryption_key: "<独立强密钥>"
  credential_encryption_key_version: 1   # 写入密文首字节，便于后续多版本轮换
```

环境变量：`AIOPS_INTEGRATION__CREDENTIAL_ENCRYPTION_KEY`、`AIOPS_INTEGRATION__CREDENTIAL_ENCRYPTION_KEY_VERSION`。

非 dev 环境 `Validate()` 会拒绝空密钥、弱密钥、以及与 `auth.jwt_secret` 相同的值。

`auth_type=none` 时 `credential` 可省略；若需保存 `base_url` 等非密钥连接参数，可传入 `credential` 对象，后端仍会加密存储但不强制密钥字段。

密钥版本字节标识密文所用密钥版本。~~当前运行时只接受配置的当前版本，没有多版本解密和在线重加密流程~~ 批次 N5b 起已支持 keyring 多版本解密 + 离线重加密工具 `cmd/rotate-credentials`，轮换流程见 §4.7；不能只修改 key/version 而不把旧密钥放入 `credential_encryption_keyring`，否则历史凭据不可解密。

## 资源指标查询（2026-12-08，批次 W7b）

`GET /api/assets/resources/:id/metrics?window=1h|6h|24h`（权限 `app:assets:read`）返回资源维度指标时序。

- **解析链**：资源 -> `integration_account_id`/`cloud_resource_id`/`cloud_resource_type` 坐标 -> 指标目录（namespace/metric/dimension 映射）-> observability QueryService（继承其账号解析/能力校验/证据持久化/审计——资产层不绕过观测链）。
- **指标目录口径**：仅覆盖有 provider 验证先例的映射（当前 ecs -> SYS.ECS cpu_util/mem_util/disk_util dimension instance_id、rds -> SYS.RDS cpu_util/mem_util dimension rds_instance_id，华为云 CES 命名）；新增映射必须经实际 provider 验证，不得臆造命名。
- **降级语义**（均 200 返回）：
  - 整体降级 `degraded=true` + `metrics` 为空：`no_integration_binding`（无账号绑定/云坐标）/ `unmapped_resource_type`（类型无目录映射）；
  - 单指标降级：`metrics[*].degraded=true` + `reason=query_failed`，不阻塞其它指标；
  - `window` 非法（非 1h/6h/24h）返回 400。

## 资源日志查询（2026-12-08，批次 W7d）

`GET /api/assets/resources/:id/logs?window=1h|6h|24h&keyword=&limit=`（权限 `app:assets:read`）返回资源归属应用的观测日志条目。

### 解析链与账号语义（"不唯一绝不猜测"）

- **服务名**：资源 -> 归属应用 -> `observability_service_names`（仅已验证名称；未验证名称不参与）。0 个降级 `no_service_name`；多个（上限 3 个）逐一查询并合并按时间倒序，**每条日志标注来源 service，不做归属猜测**；超过 3 个时截断并在 `truncated_services=true` 显式标注。
- **账号**：枚举 enabled 且声明 logs 能力的集成账号——唯一则用；0 个降级 `no_logs_capable_account`；多个降级 `ambiguous_logs_account`（运维侧需显式指定，自动选择违反不猜测原则）。
- 日志查询继承 observability QueryService 的账号解析/能力校验/证据持久化/审计链，资产层不绕过。

### 降级与参数

- 整体降级（200）：`no_service_name` / `no_logs_capable_account` / `ambiguous_logs_account` / `no_application`；单服务查询失败降级 `query_failed` 不阻塞其它服务。
- `window` 默认 1h，非法 400；`limit` 默认 100 上限 200；`keyword` 透传观测层过滤。

## 应用指标聚合查询（2026-12-14，批次 K6）

`GET /api/assets/applications/:application_id/metrics?window=1h|6h|24h`（权限 `app:assets:read`）按资源行聚合应用维度指标。

- **解析链**：应用 -> 枚举归属资源 -> 逐资源复用资源指标查询同一目录链（integration 坐标 -> ecs/rds 华为云 CES 目录 -> observability QueryService，证据/审计链不绕过）。应用不存在返回 404（错误而非降级）。
- **v1 范围边界（诚实声明）**：本端点是**资源指标聚合**，不是 APM RED 语义——不提供应用级请求量/错误率/时延。RED 指标需要新建观测查询能力（service 维度 promql/span 聚合）且无真实实例校准先例，登记为后续切片，不得用资源聚合冒充。
- **行语义**：`resources[*]` 每行 `resource_id/name/resource_type` + `metrics`（与资源级同构的 `display/metric/unit/degraded/reason/series`）。**全部归属资源都入行**——无云坐标的资源不静默丢弃，逐行降级 `no_integration_binding`；类型无目录映射逐行降级 `unmapped_resource_type`；单指标失败仅该指标 `query_failed`，不拖累同行其它指标。
- **排序与截断**：可查询资源（有云坐标且有目录映射）排前，同组内按 `resource_id` 字典序——确定性排序且截断时优先保留有数据行。上限 10 行，超出 `truncated_resources=true` 显式标注。
- **整体降级**（200）：`no_resources`（应用无归属资源）；`window` 非法（非 1h/6h/24h）返回 400。
- **成本口径**：v1 逐资源串行查询，最坏成本为行数 x 目录指标数次观测查询；10 行截断是成本控制阀。并发化留待后续切片评估，不以牺牲单资源降级独立性为代价。

## 应用日志查询（2026-12-14，批次 K6）

`GET /api/assets/applications/:application_id/logs?window=1h|6h|24h&keyword=&limit=`（权限 `app:assets:read`）返回应用观测日志条目。

- **解析链**：应用 -> `observability_service_names`（仅已验证名称）-> 日志账号枚举 -> observability SearchLogs 逐服务合并——与资源日志查询共享同一编排实现，资源版仅多 resource -> app 一跳。账号语义、上限 3 服务、truncated_services、合并倒序、单服务失败不阻塞、limit/window 参数全部与「资源日志查询」节一致。
- **降级差异**：应用版无 `no_application` 降级——应用不存在直接 404；其余 `no_service_name`/`no_logs_capable_account`/`ambiguous_logs_account` 语义不变。
- 响应以 `application_id` 替代 `resource_id`，其余字段与资源级同构。
