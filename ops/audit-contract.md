# Audit 审计中心契约

本文档定义 `audit_operation` 操作审计的写入边界、只读查询接口和当前前端行为。Identity 认证审计使用独立表和接口，不属于本契约的 `/api/audits` 数据集。

## 1. 当前实现状态

| 能力 | 状态 | 边界 |
| --- | --- | --- |
| 统一操作审计写入服务 | 已落地 | 各模块通过 recorder 写入；载荷和失败策略由调用方决定 |
| 分页与精确筛选 | 已落地 | 单接口 `GET /api/audits`，每页最多 100 条 |
| 明细与 Payload 抽屉 | 已落地 | 前端按敏感键名做展示掩码，原始 API 不做相同转换 |
| Resource/User/Trace 聚合 | 前端已落地 | 只统计当前页，不是服务端全量聚合 |
| CSV 导出 | 服务端已落地 | `GET /api/audits/export` 流式全量导出（批次 F6a，2026-12-14）：无行数硬顶、键集分页、敏感键掩码、完成标记行；浏览器端分页拉取实现已退役 |
| 认证审计统一展示 | 已落地（2026-12-07） | 登录/refresh/logout 等认证事件写路径同步汇流操作审计（`resource_type=auth_session`，action 统一 `auth_` 前缀，best-effort 不阻塞认证主流程）；Identity 原生 auth_audit 独立表与接口保留 |
| 时间范围、模糊搜索、详情 API | 未提供 | 当前只有精确筛选和分页列表 |
| 服务端聚合/异步导出任务 | 部分提供 | 全量流式导出已落地（§6.3）；异步导出任务（大结果集落盘后下载）与服务端聚合仍属后续项 |
| 存储级防篡改与保留策略 | 未提供 | 无修改/删除 HTTP API 不等于 WORM 或哈希防篡改 |
| 专用 Audit E2E/前端测试 | 已提供 | `scripts/e2e-audit.ps1` + `useAuditExport.spec.ts` 分页导出 Vitest（均 2026-12-07 落地；脚本已静态校验，执行记录留 dev 验收） |

## 2. 鉴权与权限

`GET /api/audits` 要求 Bearer Token 和 `app:audits:read`。

- migration `0009_init_audit` 种子该权限并绑定 admin；其他角色需要另行授权。
- 未认证返回 401，权限不足返回 403 `PERMISSION_DENIED`。
- 路由使用 `AuthorizeStatic`，不执行 Alert、Asset、Execution 等对象级数据范围过滤。
- 前端 `/audits` 路由只校验登录，侧栏为静态配置；页面可见不代表接口已授权。
- 查询和导出共用同一个读权限（`app:audits:read`），没有独立导出权限。
- 查询不写审计；**服务端全量导出写一条 `audit_export` 治理审计**（批次 F6a：批量数据外发是治理事件，payload 含筛选条件/实际流出行数/completed 标记；best-effort，客户端中断用脱钩 context 写，不丢外发证据）。浏览器端"导出只是重复读查询"的旧边界随 W4b 实现退役而失效。

## 3. 获取操作审计列表

- Method：`GET`
- Path：`/api/audits`
- 响应：统一 `code/message/trace_id/data` 结构，成功码为字符串 `OK`。

### 3.1 Query 参数

| 参数 | 默认值/上限 | 当前语义 |
| --- | --- | --- |
| `page` | 默认 1 | 页码；小于 1 时归一为 1 |
| `page_size` | 默认 20，最大 100 | 超过 100 时按 100 处理，不是报错 |
| `resource_type` | 可选 | 资源类型精确相等筛选 |
| `resource_id` | 可选 | 资源业务 ID 精确相等筛选，不支持模糊查询 |
| `user_id` | 可选 | 操作人业务 ID 精确相等筛选；系统来源也可能是 `system` 或 `source:<id>` |
| `action` | 可选 | 动作精确相等筛选；同一动作可在不同资源类型下复用 |
| `trace_id` | 可选 | 精确匹配 `payload->>'trace_id'` |

`trace_id` 不是独立列。写入时 context 的 Trace ID 会补入 Payload，但调用方已提供 `payload.trace_id` 时保留调用方值。查询参数与本次响应顶层 `trace_id` 不是同一概念。

当前没有开始/结束时间、用户名、关键字、多个动作、多个资源类型或模糊匹配参数。

### 3.2 响应

```json
{
  "code": "OK",
  "message": "ok",
  "trace_id": "request-trace-id",
  "data": {
    "items": [
      {
        "id": "00000000-0000-0000-0000-000000000001",
        "user_id": "user-admin-001",
        "resource_type": "alert",
        "resource_id": "alt-prod-cpu-high-01",
        "action": "close",
        "payload": {
          "comment": "已完成扩容处置",
          "trace_id": "request-trace-id"
        },
        "ip": "192.0.2.10",
        "user_agent": "client-example",
        "created_at": 1773300000
      }
    ],
    "total": 1,
    "page": 1,
    "page_size": 20
  }
}
```

字段约束：

- `id` 是 Audit 生成的 UUID，不是数据库自增 ID。
- `created_at` 是 Unix 秒。
- `payload` 为对象；空载荷返回 `{}`。
- `user_id`、`ip`、`user_agent` 为空时可省略。
- 结果按 `created_at DESC, id DESC` 排序。
- `total` 是当前筛选条件的总数，`items` 仅为当前页。

## 4. 写入模型与失败语义

写入链路：

```text
业务 application AuditRecorder
  -> 模块 infrastructure/audit Recorder
  -> audit.OperationAuditService.Record
  -> audit_operation
```

`Record` 负责生成 UUID、修剪必要字段、补空 Payload 和自动注入 Trace。`resource_type`、`resource_id`、`action` 任一为空会拒绝写入。IP 和 User-Agent 字段有长度限制；2026-12-06（W4b）起标准模块 recorder 经 `pkg/requestmeta` context 传播自动回填——`RequestMeta` 中间件在 Trace 之后把 ClientIP/User-Agent 注入请求 context，`OperationAuditService.Record` 在调用方未显式提供时回填（显式传入优先，后台 worker 等非 HTTP 入口留空）；认证审计的 IP/UA 是另一条 Identity 写入链路。

Audit 不与业务操作共享统一事务。当前主要业务写入点普遍采用 best-effort，审计错误被忽略或只记录日志：

- 业务接口成功不能作为审计一定存在的证明。
- Alert CES 轮次先提交最终同步状态，再独立尝试写 `alert_source_sync`；二者不是同一事务。
- Asset Sync 审计失败只记录告警日志，不回滚同步终态。
- 需要“审计失败即业务失败”的场景必须另建明确契约和测试，不能套用本模块默认行为。

服务端不会对任意 Payload 做通用敏感字段清洗。写入方必须只放业务 ID、状态、计数、原因和已脱敏摘要，不得写入凭据、Token、JWT secret、完整 Prompt 或原始敏感日志。前端掩码只改变页面和 CSV 展示，数据库及原始 API 响应仍按已存内容返回。

## 5. 资源类型与动作

以下为当前代码中的主要写入目录；动作必须结合 `resource_type` 解释。新增写入点时应同步更新本目录和对应模块契约。

| 模块 | `resource_type` | 典型动作 |
| --- | --- | --- |
| Alert | `alert`、`alert_source` | 告警 `ingest/acknowledge/assign/start_processing/recover/close/silence/unsilence/comment/ai_analysis_requested/execution_create`；来源 `source_create/source_update/source_delete/alert_source_sync` |
| Asset | `application`、`resource`、`match_rule`、`resource_relation`、`asset_sync_batch` | 注册表与关系 `create/update/delete`；同步批次 `sync_started` / `sync_finished` / `sync_reaped`（2026-12-04 起；历史行为统一 `sync`） |
| Asset 证据驱动 | `dependency_candidate`、`service_identity_candidate` | 依赖候选 `propose/confirm/reject/expire`；服务身份候选 `propose/register/ignore/promote`、自动判定 `auto_evaluate/auto_register/rollback`（资源类型记候选而非批次） |
| Ticket | `ticket` | 工单 `create/update/transition/assign/comment/ai_summary`、关联 `add_link/remove_link`、协同 `add_participant/remove_participant` |
| Incident | `incident` | 事件 `create/update/transition/escalate`、复盘 `publish_postmortem`、知识沉淀 `create_knowledge_draft`、关联 `add_link/remove_link` |
| Change | `change` | 变更 `create/update/transition/submit_approval/approval_decided`、风险分析 `analyze_risk`、发布步骤 `define_steps/complete_step/resume_step`、报告 `record_report` |
| Approval | `approval` | 审批 `submit/approve/reject/cancel` |
| Knowledge | `knowledge_document` | 动作用 `knowledge/` 前缀：`knowledge/create/knowledge/update/knowledge/publish/knowledge/archive`（与 AI 行的 `knowledge_edit/knowledge_review` 是不同写入入口，查询时注意区分） |
| Runbook | `runbook`、`alert` | 模板 `runbook_create/runbook_update/runbook_delete/runbook_enable/runbook_disable`；推荐 `runbook_recommend` |
| Execution | `execution`、`alert`、`execution_medium`、`execution_agent`、`execution_command_spec` | 任务 `create/create_from_runbook/confirm/reject/execute/dispatch/agent_log/agent_result`；编排控制 `step_retry`（批次 L5d，payload 含 step_id/step_order/attempt/previous_attempt/previous_error/risk_level）、`step_skipped`（批次 L5e，payload 含 step_id/step_order/reason/detail，reason 为 condition_false/eval_error/invalid_condition）；审批门禁 `approval_submitted/approval_approved/approval_rejected`（批次 L5c，resource_type=execution，payload 含 approval_id/decision）；告警关联 `execution_create`；Medium `create/update/disable`；Agent `register/heartbeat`；Command Spec `create/update/enable/disable`（批次 L5b，payload 含模板全文） |
| Identity 权限管理 | `identity_user`、`identity_role` | `set_user_roles/set_role_permissions/set_role_data_scopes/set_role_ai_tools` |
| AI | `ai` | `analyze_alert/tool_invoke/chat_session/chat_message/chat_feedback/chat_session_status/chat_session_delete/chat_canceled/chat_share_create/chat_share_revoke/chat_share_view/knowledge_edit/knowledge_review/memory_review/rc_confirmation_confirm/rc_confirmation_revoke/provider_upsert/provider_delete` |
| Integration | `integration_account` | `create/update/delete/check` |
| Observability | `observability_query` | `metrics_query/logs_search/traces_query/topology_get/resources_list/alerts_list` |
| Inspection | `inspection_policy`、`inspection_run`、`inspection_recommendation` | 策略 `create/update/delete/enable/disable`；运行 `create/start/finish`；建议 `create/create_execution` |

表中使用 `/` 只是为了紧凑列举独立 action，查询时必须传完整动作字符串。例如应传 `chat_share_create`，而不是 `chat_share_create/revoke/view`。

AI Provider upsert/delete 写 `resource_type=ai`、`action=provider_upsert/provider_delete` 操作审计（2026-12-03 补齐），payload 使用 ProviderConfig.AuditFields 脱敏，不含 api_key 或 headers 内容。直接 `POST /api/ai/tools/invoke` 的 `tool_invoke` 由 HTTP Handler 写入，result 三态（2026-12-03 修正语义）：Go error 为 `failure`；无 error 但 `allowed=false` 为 `denied` 并把 reason 记入 error 字段；真正获准执行为 `success`。payload 含 provider_id/tool_code/resource/action/result，但不含对话内置工具记录的 allowed/status/reason 等完整观测字段，两种记录字段覆盖度不同，查询时注意区分入口。

## 6. 前端明细、聚合与导出

页面为 `web/src/views/audits/index.vue`，只通过 `web/src/api/audit.ts` 调用列表接口。

### 6.1 明细和筛选

- 支持五个筛选条件、分页、详情抽屉、Payload 格式化、Trace 复制和点击记录反向筛选。
- 所有筛选最终都调用同一个精确查询 API。
- 详情和 CSV 会按 `password/secret/token/apikey/authorization/jwt/accesskey/ak/sk` 等敏感键名递归显示 `******`；这不是任意文本的通用脱敏或存储脱敏。
- 查询失败时显示错误消息；页面没有独立 Audit 错误状态契约。

### 6.2 指标与聚合口径

- “总操作审计”卡片使用当前筛选的 `total`。
- Alert、Execution、AI 分类卡片只统计当前页 `items`，与总数的统计范围不同。
- Resource、User、Trace 三个聚合视图都只遍历当前页 `items`，不代表当前筛选下所有记录。
- 无 Trace 的记录在前端合并为 `NO_TRACE` 占位组；该值不是真实 Trace ID，不应当作链路查询依据。

后端没有 `/audits/aggregate` 等聚合接口，也没有按资源、用户或 Trace 的全量统计响应。

### 6.3 服务端全量导出（批次 F6a，2026-12-14）

`GET /api/audits/export?resource_type=&resource_id=&user_id=&action=&trace_id=`（鉴权 `app:audits:read`，筛选参数与列表 API 同义、无分页参数）：

- **流式键集分页**（`created_at DESC, id DESC`，与列表 API 同序；游标行值比较避免 offset 在并发写下
  行移/重复），每批 500 行内存有界；**无行数硬顶**——超大数据集的实际上限是长连接/网关超时，
  中断只得到部分文件（诚实边界，不伪装完整性）。
- 响应 `text/csv` + `Content-Disposition`（`audit-export-<utcDate>.csv`）；UTF-8 BOM + CRLF 行尾
  （Excel 兼容），列：`ID,时间(UTC),资源类型,资源ID,动作,用户ID,TraceID,客户端IP,UserAgent,载荷Payload`。
  时间列为 UTC `2006-01-02 15:04:05`（与浏览器端旧实现的 locale 格式差异如实登记——服务端无 locale 语义）。
- **敏感键掩码与前端展示同一规则**（password/secret/token/apikey/authorization/jwt/accesskey/ak/sk，
  递归掩码 `******`）——导出文件离开平台边界，按展示口径掩码；服务端/前端两处实现须同步演进。
- **完成标记行**：扫描无错误时文件末行写 `# export_completed rows=N`（单列行）——
  缺该行的文件即中断的部分导出，行数自检不依赖审计交叉核对。
- **并发语义**：导出期间新写入的行不保证进入导出（键集游标只含游标前已存在行）。
- 导出完成/中断均写 `audit_export` 治理审计（见 §2）。
- 中断语义补充：响应头发出后（200）流中段错误无法改状态码——部分文件与完整文件在 HTTP 层不可区分，
  以完成标记行/治理审计为准。

W4b 浏览器端分页拉取实现（1000 条硬顶+前端拼 CSV）随本端点落地退役。异步导出任务
（服务端落盘+事后下载）与超大数据集断点续传仍属后续迭代。

### 6.4 资源类型快捷选项（2026-12-04 已对齐）

下拉选项按 §5 真实写入目录分组生成（`web/src/views/audits/resourceTypes.ts` 单一实现）：`alert/alert_source`、`application/resource/match_rule/resource_relation/asset_sync_batch`、`runbook`、`execution/execution_medium/execution_agent`、`identity_user/identity_role`、`ai`、`integration_account`、`observability_query`、`inspection_policy/inspection_run/inspection_recommendation`。旧的 `asset/identity/inspection/observability/integration` 模块别名选项已移除；类型颜色按模块族归一，未知类型兜底 gray。

API 精确查询不受下拉选项限制，手工输入其他类型仍可查询。新增写入类型时必须同步更新 §5 目录与前端字典（`resourceTypes.spec.ts` 钉住两者一致）。

## 7. 认证审计边界

登录、refresh、logout 的成功/失败事件写入 `iam_auth_audit`，通过以下独立接口查询：

- `GET /api/identity/admin/auth-audits`
- 权限：`app:identity.auth_audits:read`
- migration：`0006_auth_audit`

这些记录不写入 `audit_operation`，也不会出现在 `GET /api/audits` 或当前 `/audits` 页面。认证审计字段和筛选语义见 `ops/auth-contract.md` 与 `ops/identity-api-contract.md`。

## 8. 完整性与保留（批次 N3，2026-12-07）

### 8.1 哈希链

`audit_operation` 自迁移 `0079` 起具备哈希链列：`chain_seq`（链序，单调递增唯一）、`prev_hash`、`entry_hash`。每条新写入在事务内接续链尾：

```
entry_hash = sha256(resource_type | resource_id | action | user_id | canonical(payload) | created_at-utc-rfc3339nano-microsecond | prev_hash)
```

- canonical JSON：对象键字节序递归排序、紧凑无空白，与写入端 payload 键序无关。
- **created_at 精度契约（2026-12-17 修复）**：哈希输入的时间戳先截断到**微秒**再格式化。PostgreSQL `timestamptz` 只保留微秒，系统记录精度即微秒；写入端落库前同样截断，保证哈希输入与读回重放逐位一致。**修复前**按纳秒原值入哈希而库存微秒，读回重算几乎必然失配——存量行修复见 §8.5。
- `chain_seq` 唯一索引兜底并发冲突——冲突即写入整体失败，**宁可审计写入失败也不产生断链**（低频写入路径可接受）。
- 迁移前存量行（`chain_seq IS NULL`）不参与链：SQL 迁移无法确定性复现 canonical JSON，回填由 `go run ./cmd/audit-verify -backfill` 按 id 升序幂等补链。

### 8.2 校验

- **CLI**：`go run ./cmd/audit-verify [-max N]` 顺序扫描重算校验，断点非零退出（退出码 2）；`-backfill` 执行存量补链；`-repair` 修复精度缺陷存量行（见 §8.5）。
- **API**：`POST /api/audits/verify`，权限 `app:audits:verify`（0079 种子，仅 admin）。请求体 `{"max_entries": 0}`，0=全量。响应：`scanned/verified/first_seq/last_seq/breaks[]/truncated/head_truncated`。
- **语义**：`entry_hash` 自一致性对全部扫描行生效；`prev_hash` 连续性从第二行起生效。首扫描行 `prev_hash` 非空时标记 `head_truncated=true`（不计断点）——表示链前缀已不在库。

### 8.3 保留清理与诚实边界

`audit.retention_days`（默认 **0=不清理**）+ `audit.retention_scan_interval_s`（默认 3600）控制保留 worker；启用后每轮分批删除早于 cutoff 的行，并写一条 `audit_retention_cleanup` 审计（自身入链作为见证，含删除条数/cutoff/days）。

**诚实登记**：

- 删除已链化行使链前缀不可恢复；此后校验报 `head_truncated`，**计划内清理与恶意删除前缀在链上不可区分**——只能靠 `audit_retention_cleanup` 见证条目与外部日志交叉研判。
- ~~需要完整链证据的合规部署必须保持 `retention_days=0`，或先归档导出再清理（归档导出属后续迭代，未实现）。~~ **2026-12-08 起归档导出已落地（批次 W1c）**：`audit.archive_dir` 非空时保留 worker 每批先导出 JSONL 归档再按 audit_id 精确删除，导出失败 fail-closed 放弃整轮删除（证据优先于清理进度）；`archive_dir` 为空保持原语义，本节的诚实边界不变。
- 哈希链是**篡改证据**（tamper-evident）而非篡改防护（tamper-proof）：持库写权限者仍可整链重算；它保证的是"静默单点篡改/删除中段必留断点"。WORM/外部见证存储仍属后续运维方案。
- 认证审计 `iam_auth_audit` 不在链内（第 7 节边界不变）。

### 8.4 归档导出格式与离线校验（批次 W1c，2026-12-08）

**配置**：`audit.archive_dir`（默认空=不归档）。非空时保留 worker 行为变化：

1. 每批 `ListOlderThan`（id 升序，500 条）先导出 `<archive_dir>/audit-archive-<utcTS>-<unixnano>.jsonl`（先写 `.tmp` 再 rename，崩溃不留半个正式文件）；
2. 再按本批 audit_id 精确删除——只删已归档的确切行，不存在"删了没归档"的窗口；
3. 导出失败整轮放弃删除（fail-closed），下轮重试；删除失败下轮重导出产生跨文件重复段，校验端按 `(chain_seq, entry_hash)` 去重，不产生断链误报；
4. 见证审计 `audit_retention_cleanup` payload 增加 `archived` 条数与 `archive_dir`，供交叉研判。

**行格式**：每行一个 JSON 对象，字段 `audit_id/user_id/resource_type/resource_id/action/payload/ip/user_agent/created_at/chain_seq/prev_hash/entry_hash`；`created_at` 为 UTC RFC3339Nano，与 entry_hash 输入精度一致。

**离线校验**：`go run ./cmd/audit-verify -archive <dir|file>`——复用 `VerifyChain` 同一实现，不连数据库（配置文件缺失也按默认值容忍）：

- 仅 `chain_seq>0` 的行参与链校验；未链化存量行归档留档但不入链（与库内口径一致）；
- 全部归档行在内存按 chain_seq 排序后验连续性：entry_hash 自一致性逐行生效，prev_hash 连续性从第二行起生效；归档段首行 prev_hash 非空标记 `head_truncated`（预期语义——归档段本就起于链中段）；
- 同一 chain_seq 不同 entry_hash 的行全部保留并自然报断点（链分叉证据）；
- 诚实边界：内存排序意味着超大规模归档需按子目录分批验证；归档文件本身仍是 tamper-evident 而非 tamper-proof——持写权限者可整段重算重放，WORM/外部见证存储仍属后续运维方案。

### 8.5 存量精度缺陷修复（2026-12-17）

**缺陷背景**：2026-12-07 至 2026-12-17 之间写入的链化行，`entry_hash` 按纳秒精度 `created_at` 计算，而 `timestamptz` 落库只保留微秒——读回重算几乎必然失配（实测环境断链率 99.87%，仅纳秒恰好微秒对齐的行幸免）。缺陷期间链结构（`chain_seq` 顺序、`prev_hash` 指向）本身一致，问题只在 `entry_hash` 自一致性。

**第二处缺陷（203 修复演练发现，2026-12-17 二轮修复）**：`ComputeEntryHash` 的 canonical 输入是写时内存表示，与 JSONB 回读表示不一致——①写时 typed nil map/slice 经 `case map`/`case []` 输出 `{}`/`[]`，而 `json.Marshal` 落库为 `null`、回读为 nil（`tool_invoke.query`，实测 247 行）；②写时 struct 值经 `json.Marshal` 保持字段声明序，回读为 map 后 canonical 按键字节序排序（`sync_finished.summary`，实测 12 行）。这 259 行既不是篡改也不能被精度窗口解释，首轮 `-repair` 门控正确中止（退出码 3）。二轮修复：`ComputeEntryHash` 先把 payload 做 `json.Marshal→Unmarshal` 归一化为纯 JSON 值再 canonical——写时内存表示与回读表示产生相同哈希输入（归一化对纯 JSON 幂等，int 与 float64、struct 与 map、typed nil 与 null 各归一统）；`-repair` 取证恢复扩展为「时间候选 × payload 表示变体」枚举，变体由装配层按 action 注册写时表示重建器（typed nil 复原、struct 反序列化复原）。

**修复手段**：`go run ./cmd/audit-verify -repair [-force] [-batch 500]`，两阶段：

1. **取证扫描（只读）**：逐行先做现行口径（归一化 canonical + 微秒）校验；未过的行跨「时间候选 × payload 表示变体」枚举重算比对——时间候选为库内微秒原值（覆盖二轮修复前写入的第二代行）加 `[-500ns, +999ns]` 纳秒窗口（覆盖首轮修复前的第一代行）；payload 变体为写时内存表示的取证重建（`tool_invoke` typed nil `query` 复原为 `{}`、`sync_finished.summary` 反序列化回 `*SyncBatchSummaryDTO` 复现字段序，见 `cmd/audit-verify/legacy_variants.go`）。**命中即证明该行内容与写入时一致**——对这类行重链不掩盖任何篡改证据；仅靠变体命中的行在报告中以 `payload_variant` 单独计数。
2. **重链写回**：按库内微秒时间重算全链 `entry_hash` 并写回；链首行 `prev_hash` 保留原值（链头锚定不弱化前缀缺失证据）；分批事务提交，幂等可重跑。

**门控语义**：

- 存在既不满足现行口径也未命中恢复窗口的行（`unverifiable`）时，默认**中止不写回**（退出码 3）并列出 audit_id——重链会覆盖原始哈希，可能抹除真实篡改证据，必须人工研判确认 benign 后加 `-force`。
- `-force` 写回时仍如实列出 unverifiable 行并输出警告；该操作不可逆（原始哈希不可恢复），运维侧应在外部记录本次修复动作。

**诚实边界**：

- 恢复窗口命中是"内容与写入时一致"的充分证据，但未命中不能反推篡改（也可能存在窗口外舍入、变体未覆盖的新型表示分歧等未知路径）——unverifiable 行的研判责任在运维。新型分歧出现时须按既有模式扩展重建器再重跑，不得直接 `-force`。
- 归一化后写时 `int` 等整数按 float64 口径入哈希（与 encoding/json 回读解码一致）：超过 2^53 的整数写时即按 float64 精度入链，这是与存储精度对齐的有意语义而非缺陷。
- payload 含 channel/func 等不可 JSON 编码值时归一化回退原值、canonical 逐值降级 null（行为不劣于修复前），此类行读回不可验证、如实进入 unverifiable。
- 修复应在低写入窗口执行：修复期间新入链的行可能仍指向重链前旧尾哈希，重跑一次 `-repair` 即可收敛（幂等），随后用默认校验确认 `chain intact`。
- 已归档导出的精度缺陷行**不在** `-repair` 修复范围（归档是离线只读证据）；其离线校验会如实报断点，研判方式同上。


## 9. 验证覆盖与剩余验收

现有覆盖：

- `operation_service_test.go`：Record、自动 Trace 注入、Trace 查询命中与未命中。
- 业务模块单元测试：各模块 recorder/application 的写入动作和部分 Payload。
- 跨模块 E2E：Identity 用户角色、Alert CES 同步及多项 AI 流程包含审计断言。

~~现有脚本不是专用 Audit E2E~~ 2026-12-07 起 `scripts/e2e-audit.ps1` 落地（写操作产生审计、精确分页、page_size 上限 100、记录形状）；在此之前不能据跨模块断言认定以下项目已通过：

- 所有筛选条件、精确匹配、排序、分页上限和空字段。
- 401/403、数据范围边界和 Handler 错误响应。
- GORM 仓储的真实 PostgreSQL 查询。
- 当前页指标/聚合、`NO_TRACE`、资源类型快捷选项和服务端全量导出语义（批次 F6a：完成标记行/`audit_export` 治理审计/敏感键掩码，W4b 浏览器端 1000 硬顶实现已退役）。
- 审计写失败时各业务模块的实际影响。

本轮仅静态复核，未执行 Go 测试、前端 Vitest 或业务 E2E，不形成运行通过结论。
