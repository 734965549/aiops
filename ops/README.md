# ops 契约说明

`ops` 目录保存平台对外接口、状态机、权限、迁移和运维契约。后端实现、前端联调、测试验收和运维接入应优先对齐这里的内容；源码已经演进时，必须同步更新契约，不能仅凭文档标题判断能力已经落地。

契约可能同时包含已实现章节和规划章节。阅读时应结合章节状态、根 README 的模块矩阵及实际代码路径；`draft`、`规划`、`未落地` 不得当作生产可用能力。E2E 脚本名称只证明有验收覆盖，不代表当前环境已执行通过。

## 当前契约

- `auth-contract.md`：登录、JWT、refresh token、登出和认证审计契约。
- `identity-api-contract.md`：身份、角色、权限、当前用户、统一授权校验、管理员用户预置与 LDAP 导入契约。
- `alert-contract.md`：告警源管理、Webhook ingest、状态流转、AI 分析入口和时间线契约。
- `huawei-ces-alert-sync-contract.md`：华为云 CES 告警拉取、游标、租约、手动同步、可选 worker 和审计契约。
- `runbook-contract.md`：处置预案模板、告警推荐、多步骤执行任务生成契约。
- `execution-contract.md`：告警处置执行任务创建、确认、执行与时间线回写契约。
- `execution-agent-contract.md`：Execution Medium、Agent 控制面、Command Spec、租约和日志回传契约；已实现控制面与规划能力需按章节区分。
- `audit-contract.md`：操作审计写入与精确检索、当前页聚合、CSV 实际上限、认证审计及完整性边界。
- `dashboard-contract.md`：Dashboard 只读聚合、降级、推荐组装、前端跳转与验证边界。
- `ai-contract.md`：AI Provider、工具网关、助手会话、Agent Loop、记忆/知识、分享、多模态、证据快照与 RDS 诊断契约。
- `health-contract.md`：`/healthz`、`/readyz`、`/version` 契约。
- `migration-contract.md`：数据库迁移 runner、版本文件、checksum 和回滚责任边界。
- `cloud-observability-contract.md`：Integration、Observability、Inspection、资产与建议转执行接口契约。
- `huawei-ces-sync-contract.md`：华为云 CES 资源同步范围、同步模式、批次、结构化摘要、计数和对账契约。
- `notification-contract.md`：通知通道、模板、发送记录、自动重试与事件目录契约。
- `knowledge-contract.md`：知识库文档、版本快照、分类、有效性反馈与 AI 注入契约。
- `ticket-contract.md`：工单与协同 CRUD、状态机、参与人、评论、关联与 AI 摘要契约。
- `incident-contract.md`：事件管理、告警升格、时间线聚合、复盘与知识沉淀契约。
- `approval-contract.md`：平台级审批引擎、审批链快照与对象衔接契约。
- `change-contract.md`：变更与发布管理、审批冻结、发布步骤编排与 AI 风险分析契约。
- `telemetry-contract.md`：OpenTelemetry 链路追踪开关、trace_id 派生、插桩覆盖面与导出契约（批次 14B）。

全项目串联关系见 `docs/AI运维平台整体流程与调用关系.md`，当前实现状态见根 `README.md` 和 `docs/documentation-review.md`。

## 契约使用方式

```text
开发 / 测试 / 运维
  -> 阅读 ops 契约及章节实现状态
  -> 对照代码、前端和迁移确认当前边界
  -> 前端按契约传参并处理业务拒绝
  -> 后端按契约实现接口、权限和审计
  -> 测试按契约验证结果并记录实际执行结论
  -> 文档、契约和验收脚本随接口变化同步更新
```

## 契约到实现的对应关系

| 契约 | 主要代码与前端 | 迁移/验证证据 | 当前边界 |
| --- | --- | --- | --- |
| `auth-contract.md`、`identity-api-contract.md` | `internal/identity`、`pkg/auth`、`web/src/api/identity*.ts` | `migrations/0001-0006`、`0015-0017`、`0044`；`e2e-identity-access.ps1` | E2E 主要覆盖用户角色主链路；动态菜单已落地（`GET /api/identity/me/permissions` + 前端侧栏权限过滤）；MFA 二次校验已落地（批次 F6d，契约 §10，迁移 0107；live 联调留 dev） |
| `alert-contract.md` | `internal/alert`、`web/src/api/alert.ts`、`web/src/views/alerts` | `migrations/0007` 及后续 Alert 迁移；`e2e-alert.ps1` | Webhook 与状态流转已落地 |
| `huawei-ces-alert-sync-contract.md` | `internal/alert`、`internal/observability`、告警源页面 | `migrations/0046-0047`；`e2e-alert-sync.ps1` | 手动同步已落地；后台 worker 单实例默认启用，显式 false 关闭 |
| `runbook-contract.md` | `internal/runbook`、告警详情、`web/src/views/runbooks` | `migrations/0012`、`0076`；`e2e-runbook.ps1` | 模拟路径生成结构化 Execution Task；前端列表/详情/启停/新建/编辑/删除已落地；步骤 command_spec_id/medium_selector 与 Runbook→Agent 展开 v1（同介体约束）已落地 |
| `execution-contract.md`、`execution-agent-contract.md` | `internal/execution`、`web/src/api/execution.ts` | `migrations/0011`、`0012`、`0022`、`0076`、`0093`–`0097`、`0112`–`0115`；`e2e-execution*.ps1` | 模拟闭环、Agent 控制面、独立 `cmd/agent` 二进制、管理 UI、自动介体选择（批次 N2）、Runbook→Agent 跨介体 DAG 编排（批次 13）与 Agent Alert 时间线已落地；cloud_run_command/kubernetes_pod/database_readonly 三介体平台直连（批次 9/11/12）、回滚编排（批次 8）、Agent Token 轮换（批次 10）、高风险审批门禁（L5c）、编排控制（失败容忍/手动重试/条件跳过/并发度上限，L5d–L5f）已落地；mTLS 经评估暂缓（`docs/execution-agent-evolution-evaluation.md`） |
| `audit-contract.md` | `internal/audit`、`web/src/api/audit.ts`、`web/src/views/audits` | `migrations/0009`、`0079`；服务单元测试、跨模块 E2E 审计断言、`e2e-audit.ps1` | 精确分页查询；聚合仅当前页；服务端流式全量导出无行数硬顶（批次 F6a）；哈希链防篡改与保留 worker 已落地（批次 N3）；认证审计独立 |
| `ai-contract.md` | `internal/ai`、`cmd/ai-orchestrator`、`web/src/api/ai*.ts`、`web/src/views/ai-assistant`、`web/src/views/system/ai-config` | `migrations/0048-0057`、`0059-0069`、`0072`、`0091`、`0098`、`0101-0102`、`0104`；`e2e-ai-*.ps1`、`e2e-postgres-history.ps1` | type=b 是助手主路径，type=c 为可选参考服务；直接转发与本地只读工具分离；会话详情向前翻页（before 游标）已落地；记忆/知识管理筛选分页已补齐；Provider 测试连接（W3a）与 CRUD 审计已落地；根因人工确认通道已落地（W10c）；mock/fake 不证明真实模型或云可用 |
| `cloud-observability-contract.md` | `internal/integration`、`internal/observability`、`internal/inspection`、`internal/asset` 及对应前端 | `migrations/0018-0020`、`0024`、`0029`、`0045`、`0060` 及后续 Asset/拓扑迁移；对应 E2E | Integration checker 部分真实探测（signoz/prometheus/华为 AKSK；agency/none 占位）；Observability 真实/fake 分能力；Inspection 定时 worker、运行取消、建议接受/忽略、通知绑定、转执行前端与完成回写均已落地 |
| `huawei-ces-sync-contract.md` | `internal/asset`、`internal/observability/infrastructure/provider/huawei`、资产与接入页 | `migrations/0023-0045`、`0058`；`e2e-asset-sync.ps1`、可选 `e2e-asset-sync-real.ps1` | fake E2E 不等于真实云对账；原生增强 ECS/RDS/DCS/DMS/EIP/Bandwidth/Subnet/Peering/ELB/CCE/EVS/OBS/NAT/VPCEP/CBR 已生效（SFS/APM 保留缺口）；Sync 数据范围、审计生命周期、周期 reaper 与云应用命名已修复（2026-12-04） |
| `dashboard-contract.md` | `internal/dashboard`、`web/src/api/dashboard.ts`、`web/src/views/dashboard` | `migrations/0013`；单元/HTTP 测试、`e2e-dashboard.ps1`、metricCardsLogic.spec.ts | 只读聚合；降级可经 `degraded` 数组与真实 0 区分；健康评分与 AI 今日重点风险已落地（W6）；告警派生块与执行计数/列表已按数据范围收窄（批次 2/Z4，契约 §3.7），资产/Runbook/变更/事件计数不过滤为协作对象设计决策 |
| `health-contract.md` | `internal/server`、`internal/bootstrap`、`pkg/config` | 后端单元测试和 `/readyz` 抽检 | liveness 与 readiness 语义不能混用 |
| `migration-contract.md` | `pkg/database`、`cmd/migrate`、`cmd/api -migrate`、`migrations` | `go test ./pkg/database/...`、migration readiness | 只能使用自研 runner；当前版本顺序以 `migrations/README.md` 为准 |
| `notification-contract.md` | `internal/notification`、巡检策略 notify 绑定、`web/src/views/notifications` | `migrations/0077-0078`；`e2e-notification.ps1` | webhook/企业微信/钉钉/飞书/邮件/Slack 通道已落地（真实机器人验收留 dev）；自动重试 worker 单实例默认启用；巡检建议通知已接入 |
| `knowledge-contract.md` | `internal/knowledge`、`web/src/views/knowledge` | `migrations/0080`、`0088`；`e2e-knowledge.ps1`、`e2e-ai-knowledge.ps1` | 文档 CRUD/版本快照/分类/反馈已落地；RAG-lite 正文分片注入与复盘草稿自动归类已落地（W8）；无 pgvector 向量检索 |
| `ticket-contract.md` | `internal/ticket`、`web/src/views/tickets`、告警详情创建工单入口 | `migrations/0081`、`0092`；`e2e-ticket.ps1` | 工单状态机/参与人/评论/关联/AI 摘要已落地；附件本地存储（X4，compose 单实例默认启用，空配置可关闭）与创建/流转/指派通知联动（X2）已落地；AI 复盘（X3）已落地；数据范围过滤已落地（批次 G1，契约 §9） |
| `incident-contract.md` | `internal/incident`、`web/src/views/incidents`、告警升格入口 | `migrations/0082`；`e2e-incident.ps1` | 事件状态机/告警升格/时间线聚合/复盘发布/知识沉淀草稿已落地 |
| `approval-contract.md`、`change-contract.md` | `internal/approval`、`internal/change`、`web/src/views/changes`、`web/src/views/approvals` | `migrations/0083-0086`；`e2e-change.ps1` | 审批引擎与变更状态机、发布步骤编排、变更/审批前端、AI 风险分析已落地（W4）；多级审批扩展在 W5 后 |

## 关键实施约束

- AI 工具调用即使 HTTP 200 且 `code="OK"`，仍必须检查 `data.allowed`；业务拒绝不能被当成调用成功。
- AI、Inspection 或 Recommendation 只允许创建待确认 Execution Task，不能跳过 Execution 状态机。
- Provider 凭据、注册令牌、JWT secret 和数据库密码不得进入接口明文响应、日志、审计或文档示例。
- 真实云验收与 fake/mock 验收必须分开记录；未实际执行的脚本不得写成“已通过”。
- 新增或修改接口、状态机、权限码、迁移和健康检查时，同步更新对应契约、前端 API 说明和验收清单。
