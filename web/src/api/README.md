# Web API 调用说明

前端 API 封装位于 `web/src/api/`，需鉴权的请求必须统一经过 `request.ts` 导出的 `http`。`identity.ts` 中登录、刷新、OAuth 等**公开接口**使用独立 `publicClient`（独立 axios 实例 + `unwrapPublic`），避免与鉴权拦截器的循环依赖；其余模块不得自行创建 axios 实例。后端成功响应使用 `code === "OK"`，前端不要再判断数字 `0`。

全项目调用关系见 `docs/AI运维平台整体流程与调用关系.md`。前端只负责传业务 ID、展示脱敏结果、发起确认动作；权限、风险、审计、凭据保存和真实执行全部由后端 application / Execution 状态机约束。

## 请求与错误处理（`request.ts`）

- 统一 axios 实例：`baseURL` 取 `VITE_API_BASE`（缺省 `/`，dev 由 Vite 把 `/api`、`/healthz` 等代理到后端 8080）；默认超时 30 秒，个别接口可覆盖（`analyzeAlert` 为 90 秒；对话同步封装 `CHAT_SYNC_TIMEOUT_MS` 为 660 秒，对齐后端回合预算 600s+60s 余量与 nginx/server 超时链；流式对话走 fetch 不受该超时约束）。认证走 httpOnly cookie 通道（2026-12-04 起，ops/auth-contract.md §7），浏览器自动携带，不再注入 Authorization 头；变更请求自动附 `X-CSRF-Token`（`csrf.ts` 双提交协同），403 `CSRF_MISMATCH` 自动重试一次自愈。
- 成功判断：HTTP 200 且 `code === "OK"` 才算成功；`code` 非 OK 时按业务失败弹 `Message.error` 并 reject `ApiHttpError(200, code)`。不能只看 HTTP 状态码，也不能判断数字 `0`。
- `ApiHttpError` 统一携带 `status/code/message/traceId`；用 `isApiHttpError` 类型守卫或 `getApiError` 提取，`traceId` 可用于审计中心按 trace 关联。
- 401：非登录/刷新/登出路径会做**一次** `auth.refresh()` 重试（`_retry` 标记防循环，cookie 通道刷新后原请求原样重放）；刷新失败时登出，并在非公开路由上带 `redirect` 跳转 `/login`。
- 403：`Message.warning`；`PERMISSION_DENIED` 时提示检查权限迁移与角色绑定。
- 409 两类业务冲突不弹全局错误：`POST /api/assets/sync` 的 `sync already in progress`（页面用 `isAssetSyncInProgressError` 提示）与 AI 对话消息 409（归档/幂等冲突由对话区给出中文说明）。
- 503 / `UNAVAILABLE`：服务未就绪提示。
- 无响应的网络错误统一 `Message.error`。
- `http<T>()` 返回解包后的 `data.data`；响应无 `data` 字段时得到 undefined，调用方需自行兜底，不能把 undefined 当有效业务值。
- `request.ts` 专项 Vitest 已落地（批次 1，`request.spec.ts` 19 例）：200 非 OK 拒绝、401 单次刷新重试/重放仍 401 直接登出、认证公开路径不刷新、403 迁移提示、503 提示、两类 409 静默与普通 409 提示、网络异常、CSRF 头携带与 403 CSRF_MISMATCH 自愈重试。
- AI 工具调用即使 HTTP 200 且 `code="OK"`，也必须检查 `data.allowed`。

## SSE（`sse.ts`）

对话流式接口使用 POST + Bearer Token，不能用浏览器原生 EventSource，因此基于 fetch ReadableStream 自行解析：

- `SSEParser`：跨分片缓冲并归一化 CRLF/CR；按空行切帧，合并多行 `data`（`\n` 连接），保留 `event` 字段，忽略注释行与 `id/retry` 字段；`flush()` 兜底解析缺少结尾空行的最后一帧。
- `consumeSSE(response, onFrame, signal)`：逐帧回调；`onFrame` 抛错会 cancel 响应体并中断读取（收到 error 事件后立即停止）；每次 read 前检查 signal，主动取消抛 `AbortError`，`releaseLock` 在 finally 保证不泄漏。
- `isAbortError` 同时识别 `AbortError` 与 axios `CanceledError`。
- 使用方：`ai.ts` 的 `streamChatMessage`（`stage/tool/delta/answer/error` 五类事件，`: ping` 注释被解析器忽略）与 `execution-resources.ts` 的执行日志 SSE 流（W2a，error 事件与单帧解析失败容错语义各自登记）。
- 覆盖：`sse.spec.ts` 共 12 个用例——SSEParser 5 例（跨分片拼接、CRLF+注释、多行 data、flush 兜底、无 data 帧）+ isAbortError 2 例 + consumeSSE 5 例（端到端按序产出、flush 尾帧、onFrame 抛错中断、无 body 明确错误、已中止 signal 拒绝）。

## Identity（`identity.ts`）

公开接口的 `unwrapPublic` 会把 HTTP 错误（401/403/429/5xx 等）和网络错误统一转换为 `PublicApiError`（含 `status/code/message/trace_id`），`message` 优先取后端响应体；调用方用 `isPublicApiError` 判断。登录页对 `status === 401` 统一提示“账号或密码错误”（后端对用户不存在/密码错误/账号禁用统一返回 401，避免信息差）。

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `login` | `POST /api/identity/login` | 公开；返回 `LoginResult`（TokenPair 或 MFA 挑战 `{mfa_required, mfa_token}`，用 `isMFAChallenge` 判别）；可选 `provider_id` 切换外部密码身份源 |
| `loginExternal` | `POST /api/identity/login/external` | 公开；LDAP/AD 域登录，必须传 `provider_id` |
| `fetchLoginProviders` | `GET /api/identity/login/providers` | 公开；已启用身份源，不含连接密码或 client_secret |
| `refresh` | `POST /api/identity/refresh` | 公开；凭 refresh_token 换发，body 可省略（回退 `aiops_refresh` cookie）；Redis 模式轮换并作废旧 JTI |
| `logout` | `POST /api/identity/logout` | 公开；吊销当前 refresh token（body 可省略走 cookie），不吊销既有 access token；响应过期两个认证 cookie |
| `fetchOAuthAuthorizeURL` | `GET /api/identity/oauth/:provider_id/authorize` | 公开；获取 OAuth/OIDC 授权跳转 URL 与 state |
| `completeOAuthCallback` | `POST /api/identity/oauth/:provider_id/callback` | 公开；OAuth 回调返回 `LoginResult`（同 login，可能为 MFA 挑战） |
| `loginMFA` | `POST /api/identity/login/mfa` | 公开；`{mfa_token, code}` 二次校验换正式 TokenPair；code 接受 6 位 TOTP 或备份码，失败统一 401 |
| `fetchMFAStatus` | `GET /api/identity/mfa/status` | 自助；`{enabled, enabled_at, backup_codes_remaining}` |
| `enrollMFA` | `POST /api/identity/mfa/enroll` | 自助；返回 `{secret_base32, otpauth_url}`——秘密仅此端点出现一次，禁止持久化 |
| `confirmMFA` | `POST /api/identity/mfa/confirm` | 自助；验码启用并一次性返回 10 个备份码明文（仅此一次） |
| `disableMFA` | `POST /api/identity/mfa/disable` | 自助；需有效 TOTP/备份码证明持有才允许关闭 |
| `regenerateMFABackupCodes` | `POST /api/identity/mfa/backup-codes/regenerate` | 自助；验 TOTP 后作废旧码一次性返回新码 |
| `authorize` | `POST /api/identity/authorize` | 需 Bearer + RBAC；拒绝时按 403 错误响应处理，不能假设 HTTP 200 + `allowed=false` |

登录页只暂存 OAuth state 与 provider 的对应关系到 sessionStorage，用于回调匹配；身份源仍由后端配置，外部用户必须已预置绑定。dev 无 Redis 时 refresh 轮换/吊销和 OAuth state 共享会降级，不能用该模式替代生产验收。

`stores/auth.ts` 负责当前用户快照、并发 refresh 复用、bootstrap 会话恢复（`/me` 探测）与 logout。~~当前实现会将 access/refresh token 和用户摘要写入 localStorage~~ 2026-12-04 起 token 只经 httpOnly cookie 通道，localStorage 仅存非敏感用户展示快照。

契约：`ops/auth-contract.md`、`ops/identity-api-contract.md`。

## Identity 管理员（`identity-admin.ts`）

`adminResetUserMFA` 对应 `POST /api/identity/admin/users/:user_id/mfa/reset`（`app:identity:mfa:reset`）：清空目标用户 MFA 全部状态的高危恢复操作，前端仅在权限管理页经 popconfirm 暴露，管理员不能重置自己。


页面：`views/identity/ldap-import/index.vue`、`views/identity/access-control/index.vue`。

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `connectLDAPSession` | `POST /api/identity/admin/ldap/connect` | 填写 LDAP/AD 连接，建立浏览会话 |
| `closeLDAPSession` | `DELETE /api/identity/admin/ldap/sessions/:id` | 关闭会话 |
| `browseLDAPOrganizations` | `GET .../sessions/:id/organizations` | 浏览 OU |
| `previewLDAPUsers` | `GET .../sessions/:id/users` | 预览可导入用户 |
| `importLDAPUsers` | `POST .../sessions/:id/import` | 勾选/整 OU 导入并绑定角色 |
| `fetchUsers` | `GET /api/identity/admin/users` | 用户分页查询 |
| `fetchUserRoles` / `replaceUserRoles` | `GET/PUT /api/identity/admin/users/:user_id/roles` | 查询或替换用户 manual 来源角色 |
| `fetchRoles` | `GET /api/identity/roles` | 角色字典 |
| `fetchPermissions` | `GET /api/identity/permissions` | 权限字典 |
| `fetchDataScopes` | `GET /api/identity/data-scopes` | 数据范围字典 |
| `fetchAIToolPermissions` | `GET /api/identity/ai-tool-permissions` | AI 工具权限字典 |
| `fetchRolePermissions` / `replaceRolePermissions` | `GET/PUT /api/identity/admin/roles/:role_id/permissions` | 查询或替换角色权限 |
| `fetchRoleDataScopes` / `replaceRoleDataScopes` | `GET/PUT /api/identity/admin/roles/:role_id/data-scopes` | 查询或替换角色数据范围 |
| `fetchRoleAIToolPermissions` / `replaceRoleAIToolPermissions` | `GET/PUT /api/identity/admin/roles/:role_id/ai-tool-permissions` | 查询或替换角色 AI 工具权限 |

实现边界：

- LDAP 连接支持 `attr_subject`，须与后续登录身份源的主体属性一致；Bind 密码只进入约 30 分钟的服务端会话，不写前端本地存储。
- 用户角色 PUT 只替换 `manual` 来源，`ldap_import` 与 `external_group` 来源由页面保留并禁用编辑；三类角色授权 PUT 都是幂等全量替换，空数组表示清空。
- 权限写操作由服务端审计；当前审计失败不回滚授权变更，前端不能把“保存成功”解释为审计一定落库。
- 本地用户创建、外部身份手工预置、认证审计查询和身份源配置目前没有专门前端封装/管理页，不能仅凭权限管理页宣称这些 UI 已完成。

403 时页面必须保留结构并显示权限不足提示；当前路由只校验登录，动态菜单已落地——侧栏按 `me/permissions` 有效权限码过滤（加载失败 fail-open 全量显示，真实鉴权在 API 层）；直接 URL 访问不做前端路由加固，由后端 RBAC 兜底。

## 系统（`system.ts`）

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `fetchVersion` | `GET /version` | 版本信息 |
| `fetchReadiness` | `GET /readyz` | 就绪与迁移状态 |
| `fetchCurrentUser` | `GET /api/identity/me` | 需 Bearer + RBAC |

## Dashboard（`dashboard.ts`）

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `fetchDashboardSummary` | `GET /api/dashboard/summary` | 告警、执行、资产、Runbook 聚合摘要 |

页面：`views/dashboard/index.vue`。权限：`app:dashboard:read`。契约：`ops/dashboard-contract.md`。

实现边界：

- `alerts.active_total/p0/p1` 只排除 closed；recovered 和 silenced 仍可能计入。
- `executions.recent` 最近最多 10 条，不限成功任务；`processing_alerts` 最多 5 条，实际包含 new/acknowledged/processing，不是仅 processing。
- 推荐由前端再取前 3 条告警调用 `listRunbookRecommendations`，每组最多展示 3 个模板；单条推荐失败会被忽略。
- 后端单项统计失败返回 0/空列表，响应携带 `degraded` 数组（批次 W4a）标明降级块名，前端据此渲染降级提示徽标；健康评分另有 `score_degraded`（批次 W6，-1=不可评）。未列入 degraded 的 0 为真实 0。
- 前端 summary 整体失败时指标显示 `—`，最近执行和推荐为空，当前没有专门错误 Alert；版本与 readiness 独立加载。
- 聚合静态 RBAC 之上已接入对象级数据范围（批次 2/Z4）：`owner_team_scope.go` 解析当前用户允许的 owner_team 集合，告警输入块、执行计数/列表与 AI 焦点缓存键（含范围指纹）随归属收窄；无范围解析端口注入时退化为不过滤。
- 独立 Dashboard E2E（`scripts/e2e-dashboard.ps1`）与前端 Vitest（`metricCardsLogic.spec.ts` 等）已落地；`e2e-identity-access.ps1` 只以 viewer 调用一次摘要，不逐项验证字段、降级或 UI。

## Alert（`alert.ts`）

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `listAlerts` | `GET /api/alerts` | 告警分页查询；`active_only=true` 只排除 closed |
| `getAlert` | `GET /api/alerts/:alert_id` | 告警详情与时间线，`related` 当前为空对象 |
| `acknowledgeAlert` | `POST /api/alerts/:alert_id/acknowledge` | 认领告警 |
| `assignAlert` | `POST /api/alerts/:alert_id/assign` | 转派负责人 |
| `startProcessingAlert` | `POST /api/alerts/:alert_id/start-processing` | 开始处理 |
| `recoverAlert` | `POST /api/alerts/:alert_id/recover` | 人工标记恢复 |
| `closeAlert` | `POST /api/alerts/:alert_id/close` | 关闭告警 |
| `silenceAlert` / `unsilenceAlert` | `POST /api/alerts/:alert_id/silence` / `unsilence` | 静默或取消静默；到期不会自动恢复状态 |
| `commentAlert` | `POST /api/alerts/:alert_id/comments` | 追加时间线评论 |
| `requestAlertAIAnalysis` | `POST /api/alerts/:alert_id/ai-analysis` | 请求 AI 分析，写时间线与审计；实际结果再调 `analyzeAlert` |
| `listAlertSources` / `getAlertSource` | `GET /api/alerts/sources` | 告警源查询 |
| `createAlertSource` / `updateAlertSource` / `deleteAlertSource` | `/api/alerts/sources` | 告警源维护；创建字段为 `id/secret`，不是 `source_id/webhook_secret` |
| `syncAlertSource` | `POST /api/alerts/sources/:source_id/sync` | 手动触发 CES 拉取；返回 `AlertSyncResult`，`status` 区分 `success/partial/failed` |

页面：`views/alerts/index.vue`（接入源弹窗拆分为 `views/alerts/components/AlertSourceManager.vue` 与 `AlertSourceForm.vue`）。契约：`ops/alert-contract.md`、`ops/huawei-ces-alert-sync-contract.md`。

实现边界：

- Webhook secret 必须在创建前由调用方安全保存；后端只存哈希，响应只有 `secret_masked`，不会返回可用于 ingest 的明文 Token。
- 当前创建/更新任何来源类型都要求 `app:alerts:ingest` + `app:integrations:read`；删除/查询只要求 `app:alerts:ingest`。拉取源还会校验账号数据范围。
- 手动同步是等待本轮结果的 API，HTTP `code=OK` 时仍须检查 `data.status` 和 `failed_scopes`；后台 worker 单实例默认启用，真实 CES 验收不能用 fake E2E 替代。
- 告警列表/详情已按归属账号 owner_team 派生链应用数据范围过滤；AI 分析的对象级数据范围校验是独立链路。
- 详情支持友好/原始字段、指标语义、完整 ID 复制、敏感值掩码和 matched/unregistered/ambiguous 资源解析；多候选不得默认选择。
- 告警 AI 弹窗展示风险、摘要、建议和引用，并复用共享 `DiagnosisSection`/`AnswerEvidenceGaps`/`RootCauseConfirmPanel` 展示完整 `diagnosis`；证据 ID 可打开公共证据抽屉。
- `/alerts?alert_id=` 支持深链；“问 AI 助手”写入当前告警上下文并打开会话选择。

调用链：Webhook / 页面操作 -> Alert Handler -> AlertService / IngestService -> Asset matcher -> Audit recorder。告警状态流转必须遵守 domain 状态机，不能在页面里模拟。

验证边界：`e2e-alert.ps1` 不含转派、静默、备注、无效 token、通用 Webhook 或完整 UI；`e2e-alert-sync.ps1` 使用 fake，不覆盖真实 CES、多实例、worker 定时调度及全部规则富化分支。

## Asset（批次 L3 起按域拆分：`asset-applications.ts` 应用注册表/级联删除/应用级指标日志、`asset-resources.ts` 资源注册表/资源级指标日志、`asset-match-rules.ts` 匹配规则、`asset-sync.ts` 云同步批次、`asset-credentials.ts` 数据库直连凭据；拓扑独立于 `asset-topology.ts`）

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `getApplication` | `/api/assets/applications/:application_id` | 应用详情（批次 W1d 落地）：按业务 ID 精确读取，下拉回显/跨页定位不再依赖当前页包含目标；响应与列表项同构 |
| `listApplications` / `createApplication` / `updateApplication` / `deleteApplication` | `/api/assets/applications` | 应用注册表 CRUD；`Application` 含 `observability_service_names`（已验证观测别名，migration 0069）、`unverified_service_names` 与 `origin`（migration 0073 可信度分层），创建/更新为整体替换；`listApplications` 返回 `PageResult<Application>`，支持 `page` / `page_size` |
| `getResource` | `/api/assets/resources/:id` | 资源详情（批次 W1d 落地）：按业务 ID 精确读取，`relation_count` 与列表口径一致（双向计数） |
| `listResources` / `createResource` / `updateResource` / `deleteResource` | `/api/assets/applications/:application_id/resources`、`/api/assets/resources` | 资源注册表 CRUD，云同步字段只由后端同步链路写入；`Resource` 含 `verified`/`verification_source`/`relation_count`（migration 0073）；`listResources` 按 `application_id` 返回 `PageResult<Resource>`，支持 `page` / `page_size`、`cloud_resource_type` / `region` / `sync_status` / `source` 精确筛选、`keyword` 跨字段模糊筛选，以及 `sort_by` / `sort_order` 服务端排序（排序字段白名单见 `ops/cloud-observability-contract.md` §5.5.4）；筛选与排序均为服务端行为，前端不做跨页本地假筛选/假排序 |
| `getResourceMetrics` | `GET /api/assets/resources/:id/metrics` | 资源指标时序（批次 W7b）：`window=1h/6h/24h`；整体降级 `no_integration_binding`/`unmapped_resource_type` 与单指标 `query_failed` 均 200 返回，前端须按 `degraded` 分态展示 |
| `getResourceLogs` | `GET /api/assets/resources/:id/logs` | 资源日志（批次 W7d）：`window`/`keyword`/`limit`（默认 100 上限 200）；降级 reason 四类与 `truncated_services`/`service_errors` 语义见契约「资源日志查询」 |
| `getApplicationMetrics` | `GET /api/assets/applications/:application_id/metrics` | 应用指标聚合（批次 K6）：**资源指标聚合非 APM RED**；全部归属资源入行不静默丢弃，逐行/逐指标独立降级，可查询资源排前、上限 10 行 `truncated_resources` 标注 |
| `getApplicationLogs` | `GET /api/assets/applications/:application_id/logs` | 应用日志（批次 K6）：与资源级共享后端编排，应用不存在 404 而非降级（无 `no_application`），其余语义同资源级 |
| `getResourceFilterOptions` | `GET /api/assets/applications/:application_id/resource-facets` | 资源页云类型/Region 下拉字典；仅返回当前应用下非空去重值，按字典序升序；只作候选值，实际过滤仍走 `listResources` 的精确参数（契约 §5.5.5） |
| `getResourceDeletionPrecheck` | `/api/assets/resources/:id/deletion-precheck` | 资源删除预检：返回 `deletable`、阻塞拓扑关系列表（类型/方向/对端资源/来源/时间）与匹配规则计数，驱动删除向导 |
| `getApplicationDeletionPrecheck` | `/api/assets/applications/:id/deletion-precheck` | 应用删除预检：返回资源/关系/规则/未关闭告警/巡检策略计数与 `deletable`、`cascade_required` |
| `cascadeDeleteApplication` | `/api/assets/applications/:id/cascade-delete` | 级联删除应用：请求体 `confirm_text` 必须为大写 `DELETE`，事务内删除关系/规则/资源/应用，返回删除统计 |
| `listMatchRules` / `createMatchRule` / `updateMatchRule` / `deleteMatchRule` | `/api/assets/match-rules` | 匹配规则 CRUD；`listMatchRules` 返回 `PageResult<MatchRule>` |
| `triggerAssetSync` | `POST /api/assets/sync` | 触发云资源同步，立即返回 `running` 批次 |
| `pollSyncBatch` | 轮询 `GET /api/assets/sync/batches/:batch_id` | 触发后轮询到终态（`success`/`partial`/`failed`）或超时（默认 10 分钟）抛 `SyncStillRunningError`；`hybrid` 下只要任一增强失败就应落 `partial`；支持 `shouldStop` 取消（组件卸载） |
| `listSyncBatches` / `getSyncBatch` | `/api/assets/sync/batches` | 查询同步批次，`listSyncBatches` 返回 `PageResult<SyncBatch>` |
| `getSyncBatchSummaryDisplay` | 纯前端辅助 | 从 `SyncBatchSummary` 提取列表页展示字段（sync_mode、resource_group、计数等），避免主列表被诊断字段淹没 |
| `getSyncBatchNotice` | 纯前端辅助 | 按批次 `status` 生成 `SyncBatchNotice`（`success`/`warning`/`error` 类型 + 中文摘要文案） |
| `listDBDirectCredentials` / `upsertDBDirectCredential` / `deleteDBDirectCredential` / `testDBDirectCredential` | `/api/assets/db-direct-credentials`（含 `/:credential_id`、`/:credential_id/test`） | 数据库只读直连凭据登记（批次 G4 前端界面落地）：upsert 以（接入账号，实例）幂等，编辑时省略 `password` 保留原口令、口令只写不回显（响应只有 `has_credential`）；连通测试返回分类状态 `ok`/`ok_with_warnings`/`connect_failed`/`auth_failed`/`readonly_degraded` + `warnings`/`checks`，不透出原始错误文案 |

页面：`views/assets/index.vue`；拓扑 API 独立封装于 `asset-topology.ts`，页面为 `views/assets/topology/index.vue`（路由 `/assets/topology`）。契约：`ops/cloud-observability-contract.md` §5.5、`ops/huawei-ces-sync-contract.md` §15。

分页约定：`page` 从 1 开始，默认 `page_size=20`，后端最大按 `100` 处理。上述 `list*` 函数只返回当前页，不能当作完整应用/资源字典；下拉选择、深链回显或跨页定位需要额外维护已选项，或后续补充按业务 ID 查询/搜索接口。

排序边界：后端白名单已包含 `created_at` 与 `updated_at`，但前端 `SORTABLE_RESOURCE_FIELDS` 当前只开放 `created_at` 等字段，`updated_at` 可展示和导出、暂不提供表头排序。不能写成“后端尚未支持 updated_at”，也不能默认前端已开放。

云同步字段由后端写入，前端只读展示：`source`、`integration_account_id`、`cloud_resource_id`、`cloud_resource_type`、`region`、`sync_status`、`last_synced_at`、`sync_batch_id`、`labels`。未知 `cloud_resource_type` 必须原样展示，不能在前端丢弃。`sync_status=stale` 应明显标识。资源列表的 `cloud_resource_type`、`region`、`sync_status` 筛选必须经 `listResources` 透传到后端，不能做跨页本地假筛选。

`Resource.labels` 来源于后端 `asset_resource.labels`，页面只读展示 CES `namespace/dim_name/resource_group`、已生效 hybrid 增强字段以及未知 key；EVS 当前仅承诺 CES 基础 labels，`volume_type/size_gb/attached_to` 等详情增强尚未支持；VPC 子资源（EIP/带宽/子网/对等连接）与 native VPC `subnet_count` 详情增强已支持。未知 key 不丢弃，敏感 key 名称命中 `secret/token/password/key/authorization/credential` 等兜底掩码。

同步批次展示约定：`status` 至少区分 `running` / `success` / `partial` / `failed`；批次级计数为 `created_count`、`updated_count`、`completed_count`（等于 `created_count + updated_count`）、`stale_count`、`failed_count`。`summary` 是正式结构化摘要，包含 `ces_total`、`raw_fetched_count`、`mapped_count`、`unique_discovered_count`、`persisted_count`、`duplicate_count`、`persist_failed_count`、`discovered_count`、`failed_scopes`、`enriched_count`、`enrichment_failed_count`、`enrichment_failed_types`、`enrichment_warnings`、`enrichment_stage_error`、`writeback_failed_count`、`resource_group_count`、`dimension_group_count`、`group_coverage_mismatches`、`scope_incomplete` 等字段，以及 `scopes[]` 逐 region/project/resource_group 明细。`enrichment_failed_count` 始终等于去重后的 `enrichment_failed_types` 长度（不变式）；`enrichment_warnings` 记录 best-effort 增强缺失，不影响批次状态；增强阶段整体致命错误由 `enrichment_stage_error` 记录，label 回写失败由 `writeback_failed_count` 记录，两者驱动 `partial` 判定但不递增 `enrichment_failed_count`。`resource_group_count > 1` 表示聚合口径（全部资源组并集），`scope_incomplete=true` 表示有资源组未被覆盖、该 region 不标记 stale。native 模式下 `scopes[].type_results` 逐类型登记 16 类枚举状态（`complete`/`truncated`/`partial`/`query_failed`/`not_scanned`），非 complete 类型压缩进 message 的 `type_attention=` 键并给出 `Type attention` 信号标签；权限欠配类型显式可见，按契约 §5.1 补授权后下一轮自动补齐。`dimension_group_count` 为本轮覆盖的 dimension 级资源组数（按服务枚举 + 资源实际维度发现，顶层为各 scope 求和）；`group_coverage_mismatches` 非空表示对应 dimension 组声明总数大于实际发现且差值不可解释（组内未知 namespace 服务未被枚举），此时 `scope_incomplete=true`、该 region 禁止任何 stale。页面应优先读取 `summary`，多区域失败排查必须读取 `scopes[]`（包含 `region`、`project_id`、`sync_mode`、`resource_group_id`、`resource_group_name`、各类失败类型与计数）。`message` 必须保留 tooltip 或可展开展示，仅作为人类可读排查说明；只允许对历史旧数据解析 `message` 兜底。`partial` 表示部分资源或增强信息失败，不等同于整个同步失败，UI 不应把它展示成“失败”。

触发同步错误提示约定：同账号已有 `running` 批次时，后端返回 409 `ALREADY_EXISTS` 与 `message=sync already in progress for this account`。页面必须通过 `asset-sync.ts` 的 `isAssetSyncInProgressError` 判断该错误，并提示“该账号正在同步，请稍后重试”；不要只依赖按钮 loading，也不要直接展示英文后端 message。

异步同步轮询约定：`triggerAssetSync` 立即返回 `running` 批次（后端后台 goroutine 执行同步），页面须用 `pollSyncBatch(batch_id)` 轮询到终态再展示结果。轮询默认 2 秒间隔、10 分钟上限；超时抛 `SyncStillRunningError`，页面应提示「同步仍在进行，可在同步批次页查看」。组件卸载时通过 `shouldStop` 取消轮询，避免泄漏。全局 30 秒超时不影响同步：触发是瞬时 POST，轮询是快速 GET。

调用链：页面触发 -> `asset-sync.ts` -> Asset SyncService -> Observability discovery port -> Provider Adapter。同步失败或局部失败不得破坏 P0 告警匹配闭环。

当前同步实现差距：

- ~~Sync 触发只有 `app:assets:write` 和账号 enabled/assets capability 校验，未按早期契约接入 owner_team/region 数据范围~~（2026-12-04 已落地：触发/批次列表/详情均按数据范围收口）。
- ~~审计统一使用 `action=sync`~~（2026-12-04 已落地三个独立生命周期 action 与 `sync_started` 即时审计、嵌套 summary/scopes 载荷）。
- ~~`triggered_by` 未写入、未装配周期后台 reaper~~（已落地：cmd/api 装配 `StartReaper`，`sync_reaper.go` 周期扫描租约过期 running 批次标记 failed）。
- 新建云应用名仍可能为 `<provider>-cloud`，历史迁移归一化不代表后续新建名称附带 account_id。

## Asset Topology / CMDB（`asset-topology.ts`）

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `getAssetTopology` | `GET /api/assets/topology` | CMDB 应用归属、手工与云派生关系图；按 `application_id` 或 `root_resource_id + depth + direction` 查询，支持跨应用链路；必须展示 `meta.truncated` 与 `unresolved_relation_count` |
| `listAssetResourceRelations` | `GET /api/assets/resource-relations` | 按应用查询手工关系；跨应用关系可出现在源应用和目标应用列表中，不限同一应用 |
| `createAssetResourceRelation` / `deleteAssetResourceRelation` | `POST/DELETE /api/assets/resource-relations` | 创建/删除手工关系；允许跨应用，禁止自环和重复三元组；前端不伪造 `origin` 或云端关系 |
| `getAssetResourceResolution` | `GET /api/assets/resources/resolve` | 按云 ID、账号、Region 和云类型解析真实资源及应用；区分 `matched` / `unregistered` / `ambiguous`，多候选不得默认选择 |
| `listAssetDependencyCandidates` | `GET /api/assets/dependency-candidates` | 按应用查询服务-数据库依赖候选；拓扑页显式传 `status=proposed`，展示证据引用、置信度和观测计数 |
| `confirmAssetDependencyCandidate` / `rejectAssetDependencyCandidate` | `POST /api/assets/dependency-candidates/:candidate_id/confirm` / `POST .../reject` | 一键确认或拒绝候选；确认成功后后端创建/复用手工 `depends_on`，前端必须刷新候选、手工关系和拓扑 |
| `listAssetServiceIdentityCandidates` | `GET /api/assets/service-identity-candidates` | 查询未解析 `application_name` 的服务身份候选；拓扑页默认显式传 `status=proposed`，展示目标数据库、观测计数和证据引用 |
| `registerAssetServiceIdentity` / `ignoreAssetServiceIdentity` | `POST /api/assets/service-identity-candidates/:identity_id/register` / `POST .../ignore` | 一键登记或忽略服务身份；登记二选一传 `application_id` 或 `application_name`，成功后后端立即按已存证据生成依赖候选，前端必须刷新身份、候选、关系和拓扑 |
| `verifyAssetServiceIdentity` | `/api/assets/service-identity-candidates/:identity_id/verify` | 重验证服务身份：组合 SigNoz 精确查询与 CMDB 云资源名匹配，写入 `last_verification` 快照；已登记且命中时把别名从未验证层提升到 `observability_service_names` 并标记资源 `verified`，返回 `{identity, verification, promoted}` |
| `discoverServiceInventory` | `/api/assets/service-identity-candidates/discover-inventory` | 扫描启用 SigNoz 账号的服务清单：未知 `service.name` 生成候选、已登记未验证自动提升，返回 `{scanned, candidates_created, candidates_updated, already_resolved, promoted, skipped}` |
| `evaluateAssetServiceIdentityAutomation` / `listAssetServiceIdentityAutomationBatches` / `rollbackAssetServiceIdentityAutomation` | `POST /api/assets/service-identity-candidates/:identity_id/auto-evaluate` / `GET /api/assets/service-identity-automation-batches` / `POST /api/assets/service-identity-automation-batches/:batch_id/rollback` | 服务身份 AI 双模型判定、批次查询和自动登记回滚；自动通道仍需 SigNoz 精确 service.name 第二证据，低风险依赖边可自动确认，其余保持人工 |
| `getTopologyWeaveSettings` / `updateTopologyWeaveSettings` | `GET/PUT /api/assets/topology/weave-settings` | 运行时织网开关（migration 0126）：返回生效值（`weave_enabled`/`lifecycle_enabled` = 部署配置 && 运行时选择）、部署配置层值（`config_*`）、间隔与最近修改人/时间；PUT 局部更新单个开关，持久化到 `asset_topology_weave_setting` 并写审计；拓扑页头部“自动织网”面板使用 |

页面：`views/assets/topology/index.vue`，路由 `/assets/topology`。拓扑数据来自 Asset 注册表、`asset_resource_relation` 和查询期已验证 labels 派生边，不使用 Observability fake 调用拓扑。

实现边界：手工关系类型为 `depends_on/attached_to/located_in/routes_to`；应用归属为 `origin=registry`、手工关系为 `manual`、云派生为 `cloud_sync`；自动通道另有 `ai_auto`（服务身份自动判定）/`inferred`（确定性推断）/`ai_weave`（AI 拓扑编织，migration 0119/0120 起，W3 worker 已落地——2026-12-22 起周期默认开启，拓扑页头部“自动织网”面板可通过 `GET/PUT /api/assets/topology/weave-settings` 运行时关闭/重新开启（migration 0126），手动触发 `POST /api/assets/topology/weave-runs`、批次查询 `GET /api/assets/topology/weave-runs`；W5 起支持批次回滚 `POST /api/assets/topology/weave-runs/:run_id/rollback`——删除该批次产出全部编织边并留痕，批次投影含 `rolled_back_at/rolled_back_by`）。关系读取模型含 `trust_level`（T0-T4）与编织专有字段 `confidence`/`reasoning_summary`/`ai_run_id`；编织信任级三档映射复用 trust_level（verified→T3/inferred→T1/hypothesis→T0），画布按 T 级渲染即可覆盖编织边，无需感知档位词汇。W4 起画布按信任档区分渲染（verified 实线按 origin 着色/inferred 琥珀虚线/hypothesis 灰细弱渲染）并提供镜像消费门禁的三档视角筛选（全部/诊断/执行），纯函数逻辑在 `composables/topologyTrust.ts`；关系列表页含信任级列。W5 起显示层按权威序去重（manual 持久化 > cloud_sync 派生 > 其他持久化）——verified 编织边冗余于鲜活派生时不重复渲染（持久化边仍供消费链路/审计）；编织边生命周期由后端重验 worker 维护（升降档/冲突让步），前端只渲染当前档位无需感知。根资源支持 1–3 层、上下游和循环保护；最多 299 个资源节点，超出必须展示截断提示。依赖候选只是证据驱动的 proposed 数据，不是权威拓扑；前端不得把 confidence 当成已确认事实，也不得在 confirm 前伪造边。服务身份候选同样不是权威资产，只有用户在登记弹窗显式提交后才创建/更新应用与资源；登记后的依赖默认仍必须人工 confirm；只有 Slice 5 双模型 + SigNoz 双证据全一致且边上全部证据被共同引用的高置信低风险边会由后端自动确认。第一版不支持候选批量操作、撤销拒绝或历史证据扫描回填。普通拓扑/解析/候选路由当前只有静态 RBAC，没有自动数据范围过滤。拓扑没有独立 E2E 脚本，依赖后端单元/HTTP 测试和前端 Vitest。

契约：`ops/cloud-observability-contract.md` §5.5.6、§5.5.7、§5.5.8；设计：`docs/asset-dependency-candidate-discovery.md`、`docs/asset-service-identity-discovery.md`。

## Runbook（`runbook.ts`）

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `listRunbookRecommendations` | `GET /api/runbooks/recommendations?alert_id=` | 按告警上下文推荐模板；API 本身不限制告警状态，创建 Execution 时才强制 processing |
| `listRunbookTemplates` | `GET /api/runbooks/templates` | 模板分页查询，支持 page/page_size/keyword |
| `getRunbookTemplate` | `GET /api/runbooks/templates/:template_id` | 模板详情与有序步骤 |
| `createRunbookTemplate` | `POST /api/runbooks/templates` | 同事务创建模板与至少一个步骤；批次 L5d–L5f 起步骤可携带 `continue_on_fail`（失败容忍）、`condition`（闭集声明式条件，只可引用传递依赖祖先）、模板可携带 `max_parallel`（0..32，0=不限）；非法声明 400；省略 `enabled` 按 false |
| `updateRunbookTemplate` | `PUT /api/runbooks/templates/:template_id` | 全量更新模板并替换步骤；启停前先读取完整详情 |
| `deleteRunbookTemplate` | `DELETE /api/runbooks/templates/:template_id` | 软停用 enabled=false，历史任务与快照保留 |

页面：`views/runbooks/index.vue`。契约：`ops/runbook-contract.md`。

实现边界：

- ~~当前前端没有 create/delete API 封装，也没有新建、完整编辑或删除 UI~~（2026-12-07 已落地：`TemplateFormDrawer` + `StepEditor` + create/delete 封装，删除为 enabled=false 软停用）。
- 更新模板会全量替换步骤，历史 Execution 使用创建时保存的 runbook_snapshot，不随模板变化。
- 告警页只在 processing 显示推荐处置入口，支持任务名、dry-run 和 JSON object 参数；后端仍再次校验 processing、模板 enabled、步骤和 schema。
- 有效 dry-run 为任务 `dry_run && step.dry_run_supported`；模板 `default_dry_run` 只是 snapshot 元数据，不单独触发模拟。
- 步骤模型已落地 `command_spec_id` 与 `medium_selector`（批次 N 系列：`template_crud.go` 校验 medium_selector 需同步 command_spec_id、capabilities 需 medium_type）；Runbook→Agent 展开已落地（`runbook_agent_expansion.go`）。
- 独立 Runbook 前端 Vitest 已落地：`runbookFormLogic.spec.ts`、`StepEditor.spec.ts`、`TemplateFormDrawer.spec.ts`。
- 批次 L5d–L5f：详情响应回显 `depends_on`/`continue_on_fail`/`condition`/`max_parallel`（**此前详情从不回显 `depends_on`，编辑后保存会清空依赖图**，已修复并有往返回归）；编辑器步骤移动/删除时用 `remapStepReferences` 同步重映射 `depends_on` 与条件里的步骤序号引用，删除步骤时对其依赖直接摘除、条件引用保持原文由服务端明确拒绝。

调用链：告警详情 / Runbook 页面 -> Runbook TemplateService -> Alert port / Execution adapter。多步骤任务必须保留步骤结构，不能在前端拼成纯文本。

验证边界：`e2e-runbook.ps1` 覆盖推荐、创建、确认、模拟执行和时间线，不覆盖模板 CRUD E2E、非 processing 拒绝、low 风险、步骤失败、完整 UI、Command Spec 或 Runbook→Agent。

## Execution（`execution.ts`）

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `listExecutionTasks` | `GET /api/executions/tasks` | 任务分页查询，支持状态/来源/keyword |
| `listExecutionMedia` | `GET /api/executions/media` | 执行介体分页查询（巡检转执行对话框选择介体，2026-12-04 起）；批次 J4 起支持 command_spec_id 规格兼容过滤参数（确认页选择器数据源） |
| `getExecutionTask` | `GET /api/executions/tasks/:task_id` | 任务详情与步骤 |
| `createExecutionTask` | `POST /api/executions/tasks` | 创建普通模拟或 Runbook 任务；alert 必须 processing |
| `confirmExecutionTask` | `POST /api/executions/tasks/:task_id/confirm` | 固定提交 confirm=true 和 CONFIRM，推进到 pending_execute；批次 J4 起支持可选 medium_id 介体覆盖（仅 agent 单步非 Runbook 任务，确认弹窗提供兼容介体选择器） |
| `executeTask` | `POST /api/executions/tasks/:task_id/execute` | 同步模拟执行；Agent 任务返回 FAILED_PRECONDITION |
| `retryExecutionStep` | `POST /api/executions/tasks/:task_id/steps/:step_id/retry` | 批次 L5d：failed 任务的未容忍失败步骤手动重试（步骤 pending、`attempt+1`，任务 failed→running）；medium 及以上风险任务必须携带 `confirm_text=CONFIRM`；权限沿用 confirm；412 = 任务/步骤状态不符或命令规格已被禁用 |

页面：`views/executions/index.vue`（步骤表 `components/ExecutionStepsTable.vue`、重试入口 `components/StepRetryAction.vue`）。契约：`ops/execution-contract.md`、`ops/execution-agent-contract.md`。

类型扩展（批次 L5d–L5f）：`ExecutionStep` 增 `continue_on_fail`/`attempt`/`condition`，步骤状态含 `skipped`；`ExecutionTask` 增 `max_parallel`；`ExecutionLogEntry`（`execution-resources.ts`）增 `attempt`——日志按 `(attempt, sequence, stream)` 去重排序，重试后多轮日志不互相覆盖。

实现边界：

- confirm=false 拒绝入口已落地（2026-12-07：`rejectExecutionTask` 封装 + 列表拒绝按钮/二次确认弹窗，不要求 CONFIRM 文本）；pending_execute/running 仍无通用取消接口（仅回滚有 `cancelRollback`）。
- 来源 alert/manual/ai_conversation/inspection 已有后端路径；前端 Create 类型和 Agent 字段并不完整，不能据此认为 Agent 创建 UI 已落地。
- `GET /tasks/:task_id/logs?step_id=`、Medium、Command Spec 查询/创建已封装于 `execution-resources.ts`（见下节）；`execution.ts` 本身仍不含 execution_mode/medium_id/command_spec_id/arguments 入参封装与 Agent 协议。
- `execution-resources.ts`：执行资源（Medium 管理/Agent 管理（含 token 清单 `listAgentTokens` 与吊销 `revokeAgentToken`，批次 K4）/Command Spec 查询+管理面 CRUD（`createCommandSpec/updateCommandSpec/setCommandSpecEnabled`，批次 L5b——创建强制 enabled=false、disable 走 delete 权限、模板/参数闭集由服务端 authoring 校验兜底）/任务日志查询+SSE 实时流，ops/execution-agent-contract.md、ops/execution-contract.md §5.x）
- `notifications.ts`：通知中心（通道 CRUD/启停/测试发送、模板 CRUD、发送记录/手动重发，ops/notification-contract.md）；endpoint 凭据仅脱敏回显
- `/executions` 含列表、详情、CONFIRM、拒绝（2026-12-07）、同步执行、Runbook/dry-run 和 task_id 深链；`/executions/resources` 提供介体（environment/region/network_zone 字段）/代理（列表+启停+token 清单/吊销弹窗，批次 K4）/命令规格管理页（resources.vue），代理创建走 bootstrap token 自注册、UI 无手工创建，租约视图未做；独立 Execution 前端 Vitest 已落地（`executionTaskLogic.spec.ts`、`logEntryLogic.spec.ts`、`agentTokenLogic.spec.ts`）；任务步骤日志为 SSE 实时流（2026-12-06 起，W2a），可关闭实时回退手动刷新。
- Agent 任务时间线回写已落地：创建写 `execution_created`（runbook_agent_expansion.go），lease 派发写 `execution_started`、result 收口写 `execution_finished`（dispatch_service.go，附 agent_id/exit_code 字段）。
- `adapter` 是保留枚举，不是可用生产执行模式。

调用链：Runbook / AI / Inspection 只能创建 Execution Task；真实执行必须由 Execution 状态机、权限、风险、确认文本和审计共同约束。

验证边界：`e2e-execution.ps1` 只覆盖普通 alert 模拟闭环；`e2e-execution-agent.ps1` 使用 PowerShell fake Agent，不运行真实命令——已编码日志读取回环/脱敏（9.5.8）、终态幂等（9.5.9）、审计六动作（9.5.11，批次 K3）断言，不覆盖 Alert 时间线或 Runbook→Agent；permission 脚本覆盖错误注册令牌与 viewer 403 矩阵（批次 K5）。

## AI（`ai.ts` / `ai-alert-cluster.ts`）

> 多告警聚合与爆炸半径类型/调用封装在独立模块 `ai-alert-cluster.ts`（`analyzeAlertCluster`），避免主 `ai.ts` 超过 800 行规模上限。

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `listProviders` | `GET /api/ai/providers` | 数据库 Provider 全量列表；不返回 `api_key`，以 `has_api_key` 表示密钥存在；headers 原样返回 |
| `upsertProvider` | `POST /api/ai/providers` | 同 ID 全量 upsert；类型 `b` 必须填 `model`，省略/空白 `api_key` 保留原密钥，其他省略字段按零值覆盖；写库并同步当前进程 |
| `deleteProvider` | `DELETE /api/ai/providers/:id` | 硬删除并移除当前进程运行时；不存在的 ID 当前也可返回 deleted=true |
| `invokeTool` | `POST /api/ai/tools/invoke` | 直接授权并转发给指定 Provider；成功响应内须检查 `allowed`，类型 b 还须识别 `data.degraded` |
| `analyzeAlert` | `POST /api/ai/analyze-alert` | 告警上下文 AI 分析；返回 summary、risk_level、recommendations、recommendation_items、references，以及长事务场景 `diagnosis`（事实、根因状态、假设、缺失证据） |
| `analyzeAlertCluster` | `POST /api/ai/alert-cluster-analysis` | 多告警聚合根因候选与 CMDB T1+ 拓扑爆炸半径（只读确定性聚合，`{alert_id, window_minutes?, max_alerts?}`；不含模型调用） |
| `listChatModels` | `GET /api/ai/chat/models` | 普通用户可见的启用中类型 b 模型（`provider_id/name/model/vision_enabled`，不含敏感字段） |
| `createChatSession` | `POST /api/ai/chat/sessions` | 创建 AI 助手会话，可带页面上下文与 `provider_id`（会话级模型） |
| `listChatSessions` | `GET /api/ai/chat/sessions?limit=` | 当前用户最近会话 |
| `getChatSession` | `GET /api/ai/chat/sessions/:session_id` | 会话及最近 200 条消息（assistant 消息带 `answer`），不是全量历史分页 |
- `listChatMessages(sessionId, before?, limit?)` — 历史消息向前翻页（契约 §10.25）。
| `sendChatMessage` | `POST /api/ai/chat/sessions/:session_id/messages` | 同步返回结构化回答；Axios 超时 660s（`CHAT_SYNC_TIMEOUT_MS`，对齐后端 600s 回合预算 + 60s 余量，2026-12-04 由 90s 上调）；超时后以同一 `client_message_id` 重试的真实语义：已落库则幂等重放，仍在处理返回 409（契约 §10.6.5）；支持 `provider_id`、`client_message_id` 与 `images` |
| `streamChatMessage` | `POST /api/ai/chat/sessions/:session_id/messages/stream` | fetch 读取 SSE（`stage`/`tool`/`delta`/`answer`/`error`）；`signal` 可中断，取消检查点不写 assistant，最终 answer 落库后的推送失败不回滚 |
| `archiveChatSession` | `POST /api/ai/chat/sessions/:session_id/archive` | 归档会话（只读，可看历史）；幂等 |
| `unarchiveChatSession` | `POST /api/ai/chat/sessions/:session_id/unarchive` | 恢复归档会话；幂等 |
| `deleteChatSession` | `DELETE /api/ai/chat/sessions/:session_id` | 删除会话及消息，不可恢复；重复删除返回 404 |
| `listKnowledgeItems` | `GET /api/ai/knowledge/items?status=&scope=&limit=&offset=` | 知识条目列表（`app:ai:knowledge:manage`） |
| `createKnowledgeItem` | `POST /api/ai/knowledge/items` | 新建知识条目，固定为 `draft`，需审核激活 |
| `updateKnowledgeItem` | `PUT /api/ai/knowledge/items/:item_id` | 编辑条目；编辑 active 条目会回到 `draft` |
| `reviewKnowledgeItem` | `POST /api/ai/knowledge/items/:item_id/review` | `{ "action": "activate" \| "disable" }` |
| `deleteKnowledgeItem` | `DELETE /api/ai/knowledge/items/:item_id` | 删除知识条目 |
| `aggregateKnowledgeFromFeedback` | `POST /api/ai/knowledge/aggregate` | 反馈聚合：`{application_id, min_cases}` → draft；不覆盖 active 条目 |
| `listMemoryCases` | `GET /api/ai/memory/cases` | 管理端检索记忆条目（状态/归属用户/关键词） |
| `updateMemoryCaseStatus` | `POST /api/ai/memory/cases/:case_id/status` | `{ "status": "active" \| "retired" }`；停用后不再参与回答检索 |
| `sendChatFeedback` | `POST .../messages/:message_id/feedback` | 回答有效/无效反馈 |
| `recollectChatEvidence` | `POST .../sessions/:session_id/evidence/recollect` | 回答页手动补充采集；v1 仅 `postgres_activity`，返回 `collection_timing=ai_query`、activity/lock/Top SQL/等待事件/日志证据锚点 |
| `createChatShare` | `POST /api/ai/chat/sessions/:session_id/shares` | 创建只读分享（默认 7 天，1–720 小时）；token 只返回一次 |
| `listChatShares` | `GET /api/ai/chat/sessions/:session_id/shares` | 分享记录（含撤销/过期），仅 owner |
| `revokeChatShare` | `DELETE /api/ai/chat/sessions/:session_id/shares/:share_id` | 撤销分享，幂等 |
| `getSharedChatSession` | `GET /api/ai/chat/shares/:token` | 只读访问共享会话；过期/撤销/删除统一 404 |

页面：

- AI 运维助手工作台 `views/ai-assistant/index.vue`（三栏：会话列表 / 对话 / 上下文与工具），对话逻辑在 `views/ai-assistant/composables/useChat.ts`，与全局浮层 `layouts/components/AIAssistantOverlay.vue` 共用。独立工作台使用 streamChatMessage；同步 sendChatMessage 仅保留为 API 能力。
- 全局浮层与排队（契约 §10.8/§10.9）：控制器由 `BasicLayout` provide，跨页路由不丢状态；排队消息已落地 sessionStorage 标签页级持久化（2026-12-07，`chatQueuePersistence.ts`：只持久化未发送的排队消息、刷新自动续发、幂等键恢复命中服务端幂等重放，不写 localStorage 不扩暴露面，`chatQueuePersistence.spec.ts` 覆盖）。顶栏/`Alt + A` 默认入口自动选中最近会话；告警详情「问 AI 助手」先写入告警上下文并打开会话选择器，新建会话携带 `alert_id`。同一会话生成中继续发送进入本地队列（context/provider/幂等键按入队快照冻结），回答结束自动逐条发送；「停止」清空队列并中止当前流；队列管理只作用于当前激活会话，后台队列需切回才能管理。
- 会话交互（2026-12-03/04/07 逐批修复）：归档会话发送在清空输入框前拦截且发送按钮禁用、已输入内容保留；生成中禁用模型切换；输入区工具栏手动刷新按钮回读会话详情（生成中禁用）；重试按降级换键重生成/中断复键回放分流（`ops/ai-contract.md` §10.6.5 前端语义）。模型切换时前端会同时发送顶层 provider_id 和 context.provider_id，自定义客户端只传顶层字段时，已有会话模型不会被持久改写。
- AI 配置（Provider 管理 + 工具调用调试 + 知识沉淀 + 记忆管理）在 `views/system/ai-config/index.vue`，路由 `/system/ai-config`；`views/ai-assistant` 不再承载 Provider 管理。ProviderManager 已落地：headers 编辑器（2026-12-07，编辑显式回传、留空=明确清除）、测试连接探针与健康状态列（批次 F4：四态语义+0106 探测结果持久化）、类型/启用客户端筛选；ToolConsole 已补齐 owner_id/dept/team/region/tags 对象字段与按工具定义动态化的确认提示（批次 F4d）。专项 Vitest 已落地（`providerHealth.spec.ts`、`toolCatalog.spec.ts`）。
- AI 工具权限字典与角色绑定由 `identity-admin.ts` 和 `views/identity/access-control/index.vue` 维护；角色绑定是全量替换。ToolConsole 工具目录已按 `GET /api/identity/me/ai-tool-permissions` 角色实授渲染（批次 F4d，选项标注模式、deny 如实呈现，保留手填目录外编码调试能力）；工具执行仍以后端二次校验为准，不能据页面显示推断必定 allowed。
- 告警详情 `views/alerts/index.vue` 会写入页面上下文（`stores/aiContext.ts`），并支持 `/alerts?alert_id=` 深链打开详情。
- 资源级上下文写入方：资产页（应用 + 高亮资源）、执行页（任务详情 `execution_id`）、观测页（指标查询后的资源维度与时间范围）；`ChatSessionContext` 与 `stores/aiContext.ts` 已支持 `from`/`to`/`namespace`/`metric`（`from`/`to` 优先于 `time_range`，均为业务字段不存标签原文/曲线），字段与规则见 `ops/ai-contract.md` §10.8。

契约：`ops/ai-contract.md`（§10 为 AI 助手会话与对话）。要点：

- 批次 L5h（AI 开放 `execution.tasks.propose`）：模型可在 Agent Loop 内提议**待人工确认**的执行任务；回答 `actions` 新增 `view.execution`（`allowed=true`、`target=/executions?task_id=…`，走通用导航，不是 `execution.propose` 那条"点击创建"出口）。`tool_calls` 中 `execution.tasks.propose` 条目有两种来源：回答收尾的权限校验（summary 为"权限校验"）与模型真实提议（summary 为"已创建待人工确认的执行任务…"，非 ok 状态含 `rejected` / `quota_exceeded` / `invalid_argument`，必须如实展示 `reason`，见 `toolReason.ts`）。AI 来源任务即使低风险也落 `pending_confirm`，前端不得假设 `source_type=ai_conversation` 的任务可直达 `pending_execute`。契约 `ops/ai-contract.md` §10.12.3。
- 成功判断使用 `code === "OK"`；`sendChatMessage` 的 `data.status` 为 `ok` / `degraded` / `insufficient_context` / `incomplete`，前端必须分别展示降级、无足够上下文和生成中断状态。`data.answer.conversation_mode=casual` 表示短问候/普通闲聊，AnswerCard 必须按普通气泡渲染，不显示风险标签、证据/影响/建议、工具区或“上下文不足”；降级/中断回答不会标记 casual。
- `data.answer.diagnosis` 为可选场景诊断结构（当前长事务、RDS 连接使用率与 ECS 主机饱和场景都会产出）：`facts`（平台事实及 evidence_id/pointer；按场景可含匹配 Query ID 的 Top SQL 脱敏摘要、CPU/内存/连接/IO/网络伴随资源事实、14 天周期画像事实和 ECS 进程级事实）、`root_cause`（undetermined/suspected/confirmed、code、说明、证据 ID）、`hypotheses`、`missing_evidence` 和可选 `evidence_coverage`（当前结构化 coverage 剖面仍为 `profile=postgres.long_transaction.v2`：非 ok 项带 `gap_code` 结构化缺口码，前端以“缺口码 …”展示；`application_cause={satisfied,missing[]}` 汇总“应用原因必需”证据组，`satisfied=false` 时不得把应用侧原因渲染成已推断；ECS/RDS 连接场景主要以 `missing_evidence` 暴露缺口，不得假设必有 coverage）；coverage item 状态可为 `ok/partial/missing/failed/context_only/optional_missing/not_applicable`，其中伴随资源证据部分可用会显示 `partial` 与 aspect 原因。前端不得把 suspected 渲染成人工已确认根因。`answer.analysis` 携带模型、Prompt 版本、分析时间与 trace_id，回答页在「查看分析依据」折叠区展示。空闲长事务的 confirmed 只表示分类有直接会话证据，页面显示“分类已确认”，应用代码级原因仍为未定；summary/recommendations 可能来自模型，也可能在模型失败或无事实锚点时来自 `postgres-long-transaction.v2` 兜底模板，前端只渲染服务端结果，不在本地推断。
- 诊断 AnswerCard 按“结论优先”渲染：首屏突出 summary、关键证据缺口和最多前 3 条 recommendations；诊断结论、事实、分析依据、影响、缺失/失败证据、工具/引用和生成追踪默认折叠。low/info 且无需确认时不显示风险标签；复制全文仍包含完整诊断 Markdown。
- `data.answer.actions` 由服务端按权限生成；`execution.propose.allowed=false` 时必须禁用按钮并展示 `reason`。
- 「生成执行计划」动作调用既有 `createExecutionTask`（`source_type=ai_conversation`，`source_id=session_id`），任务进入 Execution `pending_confirm`；前端不得提供任何直接执行入口。响应 tool_calls 中 finalize 阶段的 `execution.tasks.propose` 只是权限校验和审计记录，不表示模型已创建任务；批次 L5h 起 Loop 内合法提议会真实创建待确认/待审批任务并返回 `view.execution`，两种来源必须按 summary/status/action 区分。
- 回答 `recommendation_items` 是 `recommendations` 的逐条来源标注：`platform_rule`/`evidence`/`knowledge_item`/`general_practice`。前端只按服务端标注展示徽标（AI 助手回答卡与告警分析结果共用同一标签组件），不在本地推断来源；缺失 items 时按无标注处理。
- 工具调用结果必须检查 `allowed`；被拒绝是业务结果，需展示 `reason`（`toolReason.ts` 负责原因码的中文映射）。
- 对话内置只读工具共 23 个（批次 L5h 口径，`ops/ai-contract.md` §6）：既有 9 个（`alarm.analyze`、自由参数 `metrics.query`、`postgres.activity.query`、`alert.rules.list`、`alert.rules.health`、`rds.backup.query`、`accounts.list`、`resource.analyze`、`resources.list`）+ 批次 L5h Runbook 目录 1 个（`runbooks.list`）+ P1-5 定点补查 6 个（`postgres.session.lifecycle`、`postgres.db_log.query`、`workload.resolve`、`trace.query`、`logs.query`、`changes.query`）+ P1-6 证据补全 2 个（`app.metrics.query`、`rds.parameters.query`）+ 批次 J5a 资产详情 1 个（`assets.get`，CMDB 应用/资源详情含非云资源，migration `0108`）+ 批次 J5b 变更浏览 1 个（`changes.list`，migration `0109`）+ 批次 J5c 日志检索 1 个（`logs.search`，`0002` 既有种子补齐本地实现）+ 批次 J5d 链路/拓扑 2 个（`traces.search` / `topology.get`，migration `0110`；cloud.* 规划命名映射关闭见契约 §10.12.2）。它们由后端本地 Port 执行，不经 AI Provider 转发；`status=invalid_argument / skipped / unsupported / permission_denied / denied` 都需展示原因，不能当作网络错误。实时 ChatPanel/ContextPanel 展示较完整，AnswerCard 当前只对 allowed=false 的调用把 reason 放进提示，allowed=true 的非 ok 原因仍有展示缺口。
- 规则体检证据有覆盖边界：规则资源优先通过 CES `ListAlarmRuleResources` 补全并校正 `resource_count`、透传 `dimension_name`；分组规则再展开实例；无绑定规则按 namespace + 维度名发现实例兜底（`scope_source=resource_discovery`，此时 `resource_count` 为空），并按引擎线索匹配实例；零数据规则返回 `probe_point_count` 区分“近期无数据/窗口无点”；预算内尽量覆盖全部实例（单规则上限 200），统计取越限最严重样本（`checked_resources`/`sampled` 标明覆盖），并附带 `recent_*` 近 24h/60s 分钟级复核；曲线定稿最多 288 点，峰值时刻与越限时长在降采样前计算保留，规则窗口小于 60s 时以 `recent_*`（24h/60s）近似评估频率，不再要求 1s 原始数据。页面展示峰值不代表原始粒度证据完整，不能以“展示正常”排除取数问题。
- 引用类型：`alert`、`observability_evidence` 带 `url` 可跳转；`memory_case`（相似案例记忆，`ops/ai-contract.md` §10.14）与 `knowledge_item`（知识沉淀，§10.15）无 `url`，只展示标签与条数提示。
- 知识沉淀管理接口（§10.15）要求 `app:ai:knowledge:manage`（当前仅 admin），入口在「系统设置 → AI 配置 → 知识沉淀」（`KnowledgeManager.vue`）；未授权时全局拦截器提示。页面已展示审核人/审核时间/创建者/创建时间，激活/停用有 popconfirm 二次确认，聚合暴露 `min_cases` 入参（默认 3）与应用 ID 输入；scope_ref 前端 max-length 128 与后端校验双控。
- 记忆管理接口（§10.19）要求 `app:ai:memory:manage`（当前仅 admin），入口在「系统设置 → AI 配置 → 记忆管理」（`MemoryManager.vue`）；停用/启用只影响后续检索并写 `memory_review` 审计，回答注入仍按归属用户隔离。页面支持 status/keyword/user_id/application_id/resource_id 筛选与 offset 分页（useOffsetPager，页大小 20），详情展示 session_id/application_id/resource_id。
- 会话归档后只读：`sendChatMessage` 会返回 409 `FAILED_PRECONDITION`；2026-12-03 起发送在清空输入框前拦截且归档会话发送按钮禁用，已输入内容保留。重复归档/恢复不推进 updated_at，仍会写状态审计；已生成回答在归档后仍可幂等重放。
- 消息幂等：每次提问生成 `client_message_id`，传输重试复用同一值；服务端不比较内容 hash，已生成回答（含 degraded/incomplete）一律重放，回答缺失时返回 409。新的提问必须换新 key；2026-12-07 起“重新提问”按降级换键重生成/中断复键回放分流（`ops/ai-contract.md` §10.6.5 前端语义），不再是单纯复用旧 key 重放。
- 归档/恢复/删除入口在会话列表（`SessionList.vue`），三者均需二次确认；删除当前会话后自动切到下一个会话。详情单次只含最近 200 条（更早历史经 `listChatMessages` before 游标向前翻页，契约 §10.25），模型 Prompt 历史另取最近 12 条；用户与助手消息分属两个事务。
- 流式对话（§10.17）：`streamChatMessage` 走 `fetch` + `web/src/api/sse.ts`，401 刷新一次，error 事件转 `ApiHttpError`，无 answer 结束转 ABORTED。stage 驱动阶段，tool 展示观测，thinking delta 展示过程文本，answer delta 只计数；`: ping` 注释与未知事件忽略。停止后回读会话；取消检查点保留 user/不写 assistant并写 chat_canceled，最终 answer 已落库后的断开不回滚。当前无 answer 的传输中断可能仍显示 failed，需与主动停止分开验收。
- 会话分享（§10.18）：仅**对内只读**，访问者必须登录且具备 `app:ai:chat`；token 只在创建响应返回一次，前端不持久化。共享页路由 `/ai-assistant/shared/:token`（`SharedSession.vue`）只读渲染，禁用反馈与动作；过期/撤销/源会话删除统一 404。入口在会话列表「分享」→ `ShareDialog.vue`。共享页当前只渲染文本气泡，不展示用户附图（接口已返回 `images`），见 §10.20 已知差距。
- Provider 列表不返回 `api_key` 或 `****` 掩码字段，只用 `has_api_key` 和页面“已配置/未配置”表达；自定义 headers 会原样返回，不应存放 Token/Authorization。页面上下文只保存业务 ID，不保存凭据或告警正文。
- 直接 `/tools/invoke` 入口对非 all 数据范围用户会因缺少路由对象上下文返回 403；进入 Gateway 后的业务拒绝才是 200 + allowed=false。审计已区分 result=success/denied/failure 且 denied 携带 reason（handler 层按 resp.Allowed 分流）；Provider 新建/更新/删除均写操作审计（`provider_upsert`/`provider_delete`，payload 经 AuditFields 脱敏不含 api_key），可在审计中心追溯配置变更。

## AI 根因人工确认（`ai-root-cause.ts`）

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `confirmRootCause` | `POST /api/ai/alerts/:alert_id/root-cause-confirmations` | 对当前诊断根因做人工确认；快照式保存 code/statement/evidence_refs/note |
| `listRootCauseConfirmations` | `GET /api/ai/alerts/:alert_id/root-cause-confirmations` | 查询确认历史；`include_revoked=true` 时含已撤销记录 |
| `revokeRootCauseConfirmation` | `POST /api/ai/root-cause-confirmations/:confirmation_id/revoke` | 撤销确认；幂等语义以后端契约为准 |

该文件从 `ai.ts` 拆出以控制文件规模；`ChatRootCause` 等诊断类型仍由 `ai.ts` 导出。

## AI 证据缺口治理（`ai-evidence-gaps.ts`）

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `getEvidenceGapSummary` | `GET /api/ai/evidence-gaps/summary?window_hours=` | 窗口内缺口码聚合（影响告警/出现次数/覆盖项分布/样例）+ 周期探测合并状态 + 确定性整改映射；`truncated=true` 表示超扫描上限 |
| `getEvidenceGapDetails` | `GET /api/ai/evidence-gaps/details?gap_code=&window_hours=&limit=&offset=` | 缺口明细分页（DB 侧分页，`total` 供分页器）；`probe_targets` 返回该缺口码周期探测目标最新状态（`target_key/probe_type/status/detail/probed_at` + 可读 `display_name/account_name/region/resource_id`），probe-only 缺口在抽屉展示目标明细 |
| `getEvidenceGapNarrative` | `GET /api/ai/evidence-gaps/narrative?window_hours=` | AI 整改叙述（批次 G5）：建议性增强非事实证据；`degraded=true` 时 items 为空语义是"不可用"而非"无缺口"，降级原因五类（service_disabled/no_enabled_chat_model/input_collection_failed/model_call_failed/output_parse_failed）由 `narrativeReasonLabel` 映射中文；仅用户点击触发、不落库不缓存 |
| `createRemediationExecution` | `POST /api/ai/evidence-gaps/remediation-executions` | 一键转执行（批次 F5）：仅 requires_execution 闭集码可转，config 类拒绝；创建 simulated 待确认任务；同码未终态去重 409 |

证据完备性 P2-1（闭环 C），鉴权 `app:ai:evidence-gaps:read`（当前仅 admin），页面 `/ai-evidence-gaps`；周期探测由 `ai.gap_probe_enabled` 门控（默认关闭），未启用时 probe 列显示「未探测」。整改动作是确定性映射的事实层文案；变更类动作（`requires_execution=true`）支持一键转执行（`POST /remediation-executions`，鉴权 `app:executions:create`）——创建 simulated 待确认整改任务跟踪人工变更闭环，平台不自动执行云侧变更，真实生效以周期探测为准（契约 §10.30）。

URL 前缀约定（批次 D 存量修复）：本文件与 `ai-root-cause.ts` 的接口路径此前缺 `/api` 前缀（nginx/compose 只反代 `/api/`，页面实际无法加载），2026-12-13 已统一修正；新增接口必须以 `/api/` 开头（`/healthz`/`/readyz`/`/version` 等根级探针除外）。

## Audit（`audit.ts`）

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `fetchAudits` | `GET /api/audits` | 操作审计分页查询，支持 `resource_type` / `resource_id` / `user_id` / `action` / `trace_id` 精确筛选；每页最多 100 条 |
| `downloadAuditExport` | `GET /api/audits/export` | 服务端流式全量导出（批次 F6a）：按当前筛选无行数硬顶，blob 下载（timeout=0）；返回 rows/completed/filename，completed=false 即部分导出 |
| `exportFilename` | — | 解析 Content-Disposition 文件名的纯函数 |

页面：`views/audits/index.vue`。权限：`app:audits:read`。契约：`ops/audit-contract.md`；真实资源类型和 action 目录见 `internal/audit/README.md`。

实现边界：

- 五个筛选均为精确匹配，资源 ID 输入框的“模糊或精确匹配”提示不代表后端支持模糊查询；`trace_id` 匹配 `payload.trace_id`。
- 明细支持分页、详情抽屉、Payload 格式化、Trace 复制和点击反向筛选；详情/CSV 的敏感键掩码只影响前端展示，不改变原始 API 响应或数据库内容。
- 总数卡使用当前筛选 `total`，Alert/Execution/AI 分类卡和 Resource/User/Trace 聚合只统计当前页 `items`，不能当作全量聚合。
- 无 Trace 的记录被合入前端 `NO_TRACE` 占位组，不是真实链路 ID。
- 导出为服务端流式全量 CSV（批次 F6a）：无行数硬顶、末行 `# export_completed rows=N` 完成标记、敏感键递归掩码前后端同规、完成/中断均写 `audit_export` 治理审计；时间列 UTC 格式；长连接/网关超时为实际上限。W4b 浏览器端分页拉取实现已退役。
- 资源类型下拉选项已按契约真实写入目录对齐（2026-12-04，`views/audits/resourceTypes.ts` 单一实现，`resourceTypes.spec.ts` 覆盖）。
- 操作审计只有静态 RBAC，无业务对象数据范围过滤；路由和侧栏不按该权限动态控制。
- 登录/refresh/logout 属于 Identity `iam_auth_audit`，通过 `/api/identity/admin/auth-audits` 独立查询，不会出现在 `fetchAudits` 结果中。
- 专用 `e2e-audit.ps1` 已于 2026-12-07 落地（写操作审计产生/精确检索/分页元数据/trace 闭环/脱敏，live 执行留 dev）；前端 Vitest 已落地（`resourceTypes.spec.ts`、`useAuditExport.spec.ts`）；跨模块 E2E 审计断言不能替代页面和导出边界验收。

## Integration（`integration.ts`）

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `listIntegrationAccounts` | `GET /api/integrations/accounts` | 分页列表 |
| `getIntegrationAccount` | `GET /api/integrations/accounts/:account_id` | 账号详情 |
| `createIntegrationAccount` | `POST /api/integrations/accounts` | 创建账号；凭据只写入不回显 |
| `updateIntegrationAccount` | `PUT /api/integrations/accounts/:account_id` | 更新；`credential` 省略时后端保留原凭据 |
| `deleteIntegrationAccount` | `DELETE /api/integrations/accounts/:account_id` | 软删除账号行；凭据密文一并硬删除 |
| `checkIntegrationAccount` | `POST /api/integrations/accounts/:account_id/check` | 连通性测试 |

页面：`views/integrations/index.vue`。契约：`ops/cloud-observability-contract.md` §4、`ops/huawei-ces-sync-contract.md` §15.1。

调用链：页面表单 -> `integration.ts` -> Integration AccountService -> CredentialVault / Provider checker。凭据只在表单内存中短暂持有，不写入前端持久化状态。`extra_config` 仅用于 provider 非敏感扩展配置，例如华为云 `sync_mode/per_type_budget/resource_group_name/max_resources`；密钥、Token、AK/SK、密码仍只能通过 `credential` 写入。

实现边界：

- 六个接口分别使用 `app:integrations:read/create/update/delete/check`，当前只有静态 RBAC，无 owner_team/region 数据范围过滤。
- 列表 API 支持 `keyword`（name/account_id/owner_team ILIKE），页面只有 Provider 和 enabled 筛选；删除是账号软删除 + enabled=false + 凭据硬删除，当前无恢复接口。
- 更新省略或传空 credential 都保留原凭据，没有清空语义；切到 `auth_type=none` 不删除旧密文。后端允许 provider 更新，页面禁用 provider 编辑。
- 2026-12-04 起 signoz/prometheus/华为 AKSK checker 已真实探测（signoz `GET /api/v1/version`、prometheus `GET /api/v1/status/buildinfo`、华为 AKSK 只读 CES ListMetrics）；华为 agency/none 与 prometheus none 无 base_url 仍为材料校验占位。`status=ok` 和 capabilities 仍不代表实际 Adapter 全部能力可用（capabilities 是默认声明非实测矩阵）。
- checker 失败结果成功落库时 HTTP 仍为 200 + `code="OK"`，必须检查 `data.status`。页面已按 status 区分 success/warning 提示（2026-12-03 修复），failed/unsupported 不再误用成功样式。
- 页面已支持 `agency_name/domain_name` 配置（`CredentialMaterialFields.vue` 按 auth_type 渲染凭据材料字段）；检查历史或凭据清空 UI 仍未做。
- 当前 Vault 只有当前密钥/版本，未提供多版本解密、外部 Secret Manager 或在线重加密流程。
- `huaweiConfig.spec.ts` 只覆盖配置纯函数。`e2e-integration.ps1` 只使用 `huawei_cloud + none` 覆盖创建、列表/详情、检查 ok、更新、viewer 创建 403 和删除，不覆盖真实凭据/网络、其他 auth_type、检查 failed、keyword、审计或完整 UI。

### 华为云资源同步前端契约

`huawei_cloud` 账号的同步配置统一写入 `extra_config`，不要平铺为账号顶层字段。TypeScript 类型以 `integration.ts` 中的 `HuaweiCloudExtraConfig`、`HuaweiCloudRegionProject`、`HuaweiCloudSyncMode` 为准。

| 字段 | 类型 | 默认/建议值 | 提交与回显规则 | 说明 |
| --- | --- | --- | --- | --- |
| `sync_mode` | `native` / `ces` / `hybrid` | `native` | 新建 `huawei_cloud + ak_sk` 推荐默认提交 `native`；编辑时回显后端值 | `native`（native-first 默认，ADR 决策 1）逐类型调用 16 类原生 API 全量发现，私网 IP/规格等详情首轮即有；`ces` 按**指定 CES 资源分组**口径同步（未指定资源组时同步该 region 下全部资源组的并集），适合仅授予 CES 只读权限或需分组口径对账；`hybrid` 先 CES 后原生 API 增强 |
| `resource_group_name` | `string` | 空（占位提示“全部资源”） | 空值可省略；填写后写入 `extra_config` | 留空时后端按 `ops/huawei-ces-sync-contract.md` §8.4 依次尝试默认候选名（全部资源/All resources/All Resources），均未命中则进入**聚合口径**同步该 region 下全部资源组的并集；显式填写业务分组名则精确匹配，未命中即失败（不回退聚合） |
| `resource_group_id` | `string` | 空 | 可选；填写后写入 `extra_config` | 指定后后端优先使用该资源组，优先级高于 `resource_group_name` |
| `enterprise_project_id` | `string` | 空 | 可选；支持 `all_granted_eps` | 企业项目过滤或授权范围控制 |
| `max_resources` | `number` | `20000` | 只提交正整数；空值可省略让后端兜底 | 单区域单次同步保护上限，按 region 独立计额；多区域账号实际可同步 `区域数 × max_resources`；native 模式下为全局总量保险丝（单 region 全部类型合计上限） |
| `per_type_budget` | `number` | `2000` | 只提交正整数；空值可省略让后端兜底；表单仅 native 模式展示 | 仅 native 消费：每类型每 region 最多枚举条数；触及预算的类型标记 `truncated` 不做反向 stale，其余类型不受影响 |
| `region_projects` | `{ region: string; project_id: string; resource_group_id?: string; resource_group_name?: string }[]` | 空数组 | 过滤空行后提交；编辑时按数组回显 | 多区域 `region -> project_id` 映射，每项可选填 `resource_group_id` / `resource_group_name`；未配置的区域后端回落账号顶层 `project_id`，未配置的资源组后端回落全局 `resource_group_id` / `resource_group_name` |

前端实现要求：

- 创建/编辑账号时必须保留后端返回的 `extra_config` 中未知 key，不能因为页面未渲染而丢弃。
- 编辑账号时回显 `extra_config`；未修改凭据时不要提交 `credential`，后端会保留原凭据。
- `extra_config` 不允许放 AK/SK、Token、密码、Authorization header 或任何密钥类字段。
- 多区域账号缺少 `region_projects` 时，页面应提示未配置区域会回落使用账号 `project_id`。
- `sync_mode=native` 需要提示“逐类型调用云服务 API 全量发现（16 类），私网 IP/规格等详情首轮即有；需按服务授予只读权限，未授权类型记入批次 type_results 不阻塞其他类型；数量口径与 CES 控制台分组视图可能不同”。
- `sync_mode=ces` 需要提示“按指定 CES 资源分组同步，适合仅授予 CES 只读权限或需要分组口径对账；资源详情较少（指标面不含私网 IP）”。
- `sync_mode=hybrid` 需要提示“增强失败只影响详情丰富度，不影响 CES 基础资源入库”。
- `views/integrations/index.vue` 已渲染上述字段；后续若调整 UI，仍必须保持本节 `extra_config` 写入、回显、未知 key 保留和凭据不回显规则。

## Observability（`observability.ts`）

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `queryMetrics` | `POST /api/observability/metrics/query` | 指标时序 |
| `searchLogs` | `POST /api/observability/logs/search` | 日志搜索，返回脱敏摘要 |
| `queryTraces` | `POST /api/observability/traces/query` | 链路 Span |
| `queryTopology` | `GET /api/observability/topology` | 服务拓扑 |
| `getEvidence` | `GET /api/observability/evidence/{evidence_id}` | 证据详情（定稿 payload 快照/哈希/截断状态/脱敏查询条件/留存清理元数据），供 `components/EvidenceDrawer.vue` 证据抽屉复查原始数据；`payload_purged_at/payload_purge_reason` 区分 payload 被治理清理与历史 summary-only；无权限返回 403，契约 `ops/cloud-observability-contract.md` §5.4.2 |

页面：`views/observability/index.vue`。契约：`ops/cloud-observability-contract.md` §5。

调用链：页面查询条件 -> `observability.ts` -> Observability QueryService -> IntegrationAccountPort -> ProviderRegistry -> fake / Huawei / SigNoz / Prometheus adapter。返回结果要通过 `evidence_id` 串联巡检和审计。

实现边界：

- 只有上述四个公共路由，统一 `app:observability:read` 静态 RBAC，无 owner_team/region 数据范围过滤；资源发现、告警规则、RDS 历史会话和证据详情没有同名公共 API。
- `provider` 省略时由后端按账号解析。公共 `MetricQueryInput` 没有 `project_id`，多项目只能依赖账号顶层 project_id 或 `extra_config.region_projects`；内部 AI 路径才支持显式 project_id。
- 公共指标窗口最长 7 天、period 默认 60/平台最小 10、估算最多 1440 点；logs 最大 500、traces 最大 1000。真实 CES 另有 period/filter 枚举和 1–4 个 dimensions 等约束，period=10 等通用合法值不一定被真实 CES 接受。
- 华为 `none` 全部 fake；AK/SK 指标真实，logs 配置 `lts_log_group_id`/`lts_log_stream_id` 后走真实 LTS（2026-12-04 起，未配置显式失败），traces/topology 配置 `apm_business_id`（拓扑还需 `apm_env_id`）后走真实 APM（2026-12-04 起，未配置显式失败、service 过滤不支持），资源/规则走真实 Adapter；agency 全部 unsupported。SigNoz 凭据材料含 `base_url` 时 logs/traces/metrics/topology 走真实查询（metrics/topology 2026-12-04 起接入，topology 为 trace 派生，均未经实例实测校准；未配置凭据引用时回退 fake，样本带 `fake=true`），告警规则仍为 fake；Prometheus 凭据材料含 `base_url` 时 metrics/告警规则走真实查询（2026-12-04 起，未配置回退 fake），不能把 fake 响应当作外部平台实测数据。
- 普通 evidence 保存脱敏 summary/query_hash，普通 Metrics 另有 query_params/window/collected_at 但没有 payload。AI Metrics 先 collecting，定稿快照保存成功后才进入模型；失败不作为支持性引用。
- AI 定稿快照可经 `getEvidence`（`GET /api/observability/evidence/{evidence_id}`）查询详情；AI 回答、依赖候选与服务身份表格中的 `ev-` 链接打开 `EvidenceDrawer`，观测页普通查询结果仍只显示 evidence_id 文本。
- 页面加载前 100 个 enabled 账号，指标只展示 `series[0].points`，Logs 固定 limit=100、Traces 固定 50；当前 Vitest 只覆盖指标参数与 AI 上下文。
- `e2e-observability.ps1` 使用 `huawei_cloud + none` 覆盖四类 fake 查询；`e2e-ai-evidence.ps1` 使用 fake 指标 + mock 模型 + Docker PostgreSQL 比对定稿 hash，均不代表真实 CES 通过。

## Inspection（`inspection.ts`）

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `listPolicies` / `createPolicy` / `updatePolicy` / `deletePolicy` | `/api/inspections/policies` | 巡检策略 CRUD |
| `getPolicy` | `GET /api/inspections/policies/:policy_id` | 策略详情；后端和封装均已存在，页面未使用 |
| `triggerRun` | `POST /api/inspections/policies/:policy_id/runs` | 同步执行巡检并通常返回 success/partial/failed 终态 |
| `getRun` / `listRuns` | `/api/inspections/runs` | 运行状态与时间线 |
| `listFindings` | `GET /api/inspections/findings` | 发现与嵌套建议，含 `evidence_refs`；建议带 `task_id`/`execution_status`（2026-12-04 起）与结构化方案字段 `steps/impact/verification/rollback/expected_effect`（migration 0127） |
| `getFinding` | `GET /api/inspections/findings/:finding_id` | 单发现详情：返回 `evidence_details[]`（`stats` 趋势统计/越限/容量预测、`series` 降采样曲线、`context` 拓扑/变更上下文），供详情抽屉趋势曲线与方案展示（2026-12-23） |
| `createExecutionFromRecommendation` | `POST /api/inspections/recommendations/:id/execution` | 建议转执行（仅创建 agent 任务，medium_id 必填；2026-12-04 起前端对话框已落地） |
| `updateRecommendationLinks` | `PUT /api/inspections/recommendations/:id/links` | 更新关联 Runbook 模板/知识库文档（`runbook_template_id?`/`knowledge_document_id?`，省略保留、空串清空；migration 0129） |
| `submitRecommendationEffect` | `POST /api/inspections/recommendations/:id/effect` | 回写效果验证（`status=effective/ineffective/inconclusive`，`note?`；仅 accepted/execution_created 可写；migration 0129） |

页面：`views/inspections/index.vue`。契约：`ops/cloud-observability-contract.md` §6。迁移依赖 `0020`/`0075`/`0127`/`0129`。

`EvidenceDrawer.vue`（证据抽屉）对 payload 中的 `metrics[].points` / `series[].points` 渲染只读趋势曲线与阈值线（`components/evidenceChart.ts` + `EvidenceMetricChart.vue`，2026-12-23），无曲线数据时退回 JSON 快照展示；聊天诊断事实中的 `ev-*` 证据 ID 点击即可查看曲线。

调用链：策略/运行操作 -> `inspection.ts` -> Inspection RunService -> ObservabilityQueryPort -> EvidenceAnalyzer -> Finding / Recommendation。建议转执行时只创建 Execution Task，不在前端或 AI 侧直接执行。

实现边界：

- 后端共 11 个路由（含 2026-12-23 单发现详情），策略/运行/发现使用 `app:inspections:read/write`，建议转执行使用 `app:executions:create`，全部静态 RBAC，无 scope 数据范围过滤。
- `scope.account_id` 和 checks 必填；application_ids 校验注册表存在。schedule 已由调度 worker 消费（2026-12-04 起，`scheduler.go` 装配于 cmd/api，写入期拒绝非法 cron 表达式）；run 执行与建议状态流转已接通知（NotificationSender 接线）。`agent_profile` 与 `notification_policy_id` 仍只是配置，AI Agent 编排未落地。
- TriggerRun 在同一请求同步执行，HTTP 200 也可能返回 `status=failed`；页面 Toast 内嵌 run.status 文本但样式不区分成败，须以运行列表状态为准。Run 取消已落地：`POST /runs/:run_id/cancel`（pending/running → cancelled 如实终态），页面有取消按钮与二次确认。
- 采集口径已演进（详见 `internal/inspection/README.md`）：resource_types 经 `scope_resolution.go` 映射 namespace（host→SYS.ECS 等，未命中回退 SYS.ECS 并如实记 timeline）；服务目标来自 CMDB 已验证观测别名层，逐服务独立采集归因（上限 8 个），无已验证别名显式失败 `no_verified_service_names`，不再伪造 payment-service 占位（2026-12-05 起）。fake E2E 不能代表真实云巡检。
- `POST /api/inspections/recommendations/:id/execution` 只允许 agent 模式，medium_id 必填，无自动介体选择；~~Recommendation 不保存 task_id 或完成回写~~ 2026-12-04 起 task_id 持久化且执行终态回写建议行（migration 0075），任务创建与状态更新非同一事务。`inspection.ts` 已封装该接口，页面建议行有「转执行」入口（can_create_execution 且未创建时显示）并展示 task_id 与执行终态回写。
- 页面已含策略列表/新建/编辑/启停/立即巡检/删除、运行列表+取消、发现筛选、发现详情抽屉（趋势曲线/阈值带/越限与容量预测/结构化方案，2026-12-23）、建议采纳/忽略/转执行与执行状态回写展示；策略表单检查项新增 `metrics.cpu_trend`/`metrics.memory_trend`/`metrics.disk_trend`；Run 时间线与通知配置 UI 未做。前端 Vitest 已落地 `policyFormLogic.spec.ts`。
- `e2e-inspection.ps1` 使用 fake 账号覆盖创建应用/账号/策略、同步运行、Run 详情、Finding/Recommendation 和删除清理，不覆盖更新/列表、partial/failed、审计、真实云、转执行或 UI；Execution Agent E2E 也不经过 Inspection Recommendation。

## Change（`change.ts`，含发版事件）

| 函数 | 接口 | 说明 |
| --- | --- | --- |
| `listChanges` / `getChange` / `createChange` / `updateChange` | `/api/changes` 等 | 变更单 CRUD、审批提交、流转、报告、步骤编排、AI 风险分析（`ops/change-contract.md` §1–§6） |
| `listReleaseEvents` | `GET /api/changes/release-events` | 发版事件分页查询（`service_name`/`environment`/`cluster_id`/`namespace`/`workload_kind`/`workload_name`/`application_id`/`kind`/`status`/`origin`/`started_from`/`started_to` RFC3339）；返回 `items/total/page/page_size` 并附 `last_success_at` 与 `stale`（超过 10 分钟未成功更新或从未成功） |
| `createReleaseEvent` | `POST /api/changes/release-events` | 手工补录发版事件（支持过去时间，`source_id=manual`，写审计；`external_id` 重复返回 `ALREADY_EXISTS`/409） |

页面：`views/changes/index.vue` 分页签“变更单”/“发版记录”（`components/ReleaseEventsTab.vue`，展示最近成功读取 CCE 时间与过期提示，手工补录按钮按 `app:changes:write` 控制）。契约：`ops/change-contract.md` §7；发版事件查询与变更单一致为静态 RBAC，无对象级数据范围。迁移依赖 `0131`。

## 环境变量

| 变量 | 说明 |
| --- | --- |
| `VITE_API_BASE` | axios baseURL；dev 默认 `/`（走 Vite proxy）；生产见 `deployments/README.md` |


### AI 诊断结构化推断

`ChatDiagnosis` 可携带 `inferences`：每项含 `statement`、`confidence`（`low/medium/high` 校准标签）和 `evidence[]`（`evidence_id` + 可选 JSON Pointer 子集 `pointer`）。前端只能按服务端结构展示，不得本地推断置信度或篡改证据锚点。

- `knowledge.ts`：知识库文档 CRUD/检索/版本/状态迁移（批次 N4，ops/knowledge-contract.md）。
