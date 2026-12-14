# scripts 目录说明

`scripts` 存放 E2E 验收、生产运维与工程检查脚本。E2E 均为 **API/PowerShell 验收脚本**（Invoke-WebRequest/curl 级别），不是浏览器 UI 验收；`PASS` 只表示脚本内断言通过，单项覆盖边界以 `docs/acceptance-checklist.md` 各节说明为准（单一事实源，本文不重复罗列）。

## 通用前置

```powershell
# 标准环境（与各脚本头部注释一致）
docker compose -f deployments/docker-compose.yml -f deployments/docker-compose.dev.yml up -d
go run ./cmd/migrate
go run ./cmd/api            # 或 compose 内 api 服务
.\scripts\e2e-alert.ps1     # 默认 API_BASE=http://127.0.0.1:8080，admin/admin123 登录
```

- 所有脚本支持 `-ApiBase`（或环境变量 `API_BASE`）指向远端/staging。
- 默认登录凭据 `admin/admin123` 仅限 dev（迁移 0044 后生产锁定）。
- 多数脚本**保留业务数据**（告警/会话/任务/审计），仅清理探针资源（fake 账号、mock provider、临时文件）；个别脚本有 SKIP 分支（见下表），SKIP 后 `exit 0`，不代表覆盖完成。

## E2E 验收脚本

| 脚本 | 迁移前置 | 外部依赖 | 写数据与清理 | 特殊语义 | 验收对照 |
| --- | --- | --- | --- | --- | --- |
| `e2e-alert.ps1` | 0001–0009 | — | 告警源/告警/时间线保留 | 主链路第一步，产出 alert_id 供 execution/runbook 复用（`-AlertId`） | 验收 §1 |
| `e2e-alert-sync.ps1` | 0046/0047 | fake CES 账号（`auth_type=none`，仅非 prod env） | finally 清理 integration account；告警与流水保留 | 三轮拉取、独立恢复、审计断言 | 验收 §1.4 |
| `e2e-datascope-alerts.ps1` | 0015 起 | 直写 DB 种子 team 数据范围/角色/两账号/两告警（幂等） | 种子数据保留 | 范围用户列表只见归属告警；详情/写动作收窄见验收 1.2.9 三层口径注记 | 验收 §1.2.9 / 批次 2 |
| `e2e-asset.ps1` | 0008/0014 | — | 应用/资源/规则保留 | 注册表 CRUD、筛选排序、告警绑定 | 验收 §2.1/2.2/2.4 |
| `e2e-asset-sync.ps1` | 0023–0033 | fake 华为账号 | 清理同步资源/应用/账号 | running/partial 终态、批次列表、stale | 验收 §2.3 |
| `e2e-asset-sync-real.ps1` | 同上 | **真实华为 AK/SK**（不进 CI） | 人工比对 CES 总数 | 可选对账脚本，打印 region/type 摘要 | 验收 §2.3.12 |
| `e2e-runbook.ps1` | 0011/0012 | 0012 种子模板；可复用 processing 告警 | 任务/时间线保留 | `confirm_text=CONFIRM`、dry-run 标记、三类时间线 | 验收 §3 |
| `e2e-execution.ps1` | 0011 | 依赖 e2e-alert 产出的告警 | 任务保留 | 确认/拒绝/模拟执行 | 验收 §4 |
| `e2e-execution-agent.ps1` | 0022 | — | agent/租约数据保留 | 注册/心跳/租约/日志流 | 验收 §4 Agent 部分 |
| `e2e-execution-agent-permission.ps1` | 0022 | — | viewer 用户/种子介质保留 | 错误注册令牌 + viewer 403 矩阵（Medium/Agent 管理面/执行创建）+ agent 面 401（批次 K5） | 同上 |
| `e2e-dashboard.ps1` | 0001 起 | — | — | 聚合摘要形状与 degraded 数组语义（W4a）；计数恒为非负整数；降级注入依赖后端故障场景，脚本只验证形状 | 验收 §5 |
| `e2e-audit.ps1` | 0001 起 | — | 写操作审计数据保留 | 操作审计写入、精确分页检索、page_size 硬上限 100、trace_id 闭环、payload 脱敏不含明文密钥 | 验收 §5A |
| `e2e-identity-access.ps1` | 0015 | — | 角色/绑定保留 | RBAC/数据范围/权限管理 | 验收 Identity 部分 |
| `e2e-inspection.ps1` | 0020 | fake 观测账号 | **清理 policy/应用/账号** | 巡检策略/运行/Finding/建议 | 验收 Inspection 部分 |
| `e2e-integration.ps1` | 0018/0024 | — | **删除测试账号** | 账号 CRUD/能力/字段检查 | 验收 Integration 部分 |
| `e2e-observability.ps1` | 0019 | fake provider 账号 | **清理账号** | 四类查询 fake 主路径 | 验收 Observability 部分 |
| `e2e-notification.ps1` | 0077/0078 | 本地 mock webhook 接收器（脚本内起） | 通道/模板/通知记录保留 | 通道 CRUD 与 endpoint 脱敏、模板 CRUD、同步直发真实捕获出站 POST、失败手动重发 attempts 累计、巡检建议模板渲染 | 契约 `ops/notification-contract.md` |
| `e2e-knowledge.ps1` | 0080 | — | 知识条目保留 | 知识库 CRUD/检索/关联主路径 | 验收《知识库》节（批次 N4）/ 契约 `ops/knowledge-contract.md` |
| `e2e-ticket.ps1` | 0081 | — | 工单数据保留 | 工单创建/流转/协同/权限主路径 | 验收《工单与协同》节（批次 W2）/ 契约 `ops/ticket-contract.md` |
| `e2e-incident.ps1` | 0082 | — | 事件数据保留 | 创建/编辑/流转/根因/处置/复盘/知识沉淀/关联/权限/升格/错误码语义 | 契约 `ops/incident-contract.md`（批次 W3e） |
| `e2e-change.ps1` | 0084/0085/0086 | — | 变更单数据保留 | 创建/编辑/审批流（拒绝打回+通过推进）/发布步骤编排/暂停点/生命周期/回滚/权限/错误码语义 | 契约 `ops/change-contract.md`（批次 W4g） |
| `e2e-ai-assistant.ps1` | 0049/0050/0053 | mock provider（共享 fixture） | 业务会话/任务/审计保留，仅删 probe 会话 | 分享步骤覆盖；degraded 仍可结构通过 | 验收 §9.8/9.13 |
| `e2e-ai-stream.ps1` | 0049 | mock；`-SkipSlow` 跳慢流 | 临时文件/mock 清理，业务数据保留 | SSE/429/部分输出/取消 | 验收 §9.12 |
| `e2e-ai-agent-loop.ps1` | 0049/0055 | mock + active 告警 | 会话保留 | 无 active 告警 **SKIP 后 exit 0** | 验收 §9.11 |
| `e2e-ai-rules.ps1` | 0055/0062 | mock + fake 账号 | finally 清理 fake 账号 | 规则列表/自由指标/批量体检 | 验收 §9.14 |
| `e2e-ai-tooling.ps1` | 0048/0055 起 | mock provider（共享 fixture） | provider/角色绑定 finally 恢复 | 9.7.16 专项：provider CRUD 生命周期（api_key 掩码/省略保留）+ 直接 `/tools/invoke`（read_only 正向、未绑定/deny 负向、缺 provider）+ viewer 角色工具绑定 PUT/GET/me 反射 | 验收 §9.7.16（批次 J6 落地） |
| `e2e-ai-orchestrator.ps1` | 无（不依赖平台 API） | 本地 mock 模型 + orchestrator 进程（脚本内起，端口 18091/18092） | — | 自包含：healthz、api-key 鉴权拒绝、正常分析无 degraded、postgres_activity/similar_cases 进入模型 prompt、模型端点宕机时 degraded=true 回退 | 批次 W1e（type=c 参考服务，非主链路） |
| `e2e-ai-evidence.ps1` | 0060 | mock + fake 账号 | 清理账号 | 快照 SHA-256 与 obs_evidence_ref 一致；支持 `-MockBaseUrl`/`-ProviderBaseUrl` 外部托管 mock（批次 G8） | 验收 §9.2 |
| `e2e-ai-evidence-trigger.ps1` | 0066/0067 | fake 账号（auth_type=none）+ docker exec psql | 清理账号；告警/作业/证据保留 | 告警触发采集链：入队冻结坐标+包装指标查询、worker 终结、指标证据 context 关联、冷却期 frequency_limited skipped；postgres 腿封闭环境必须如实非 ok | 验收 §9.23 |
| `e2e-evidence-docker.ps1` | 全部（compose 自动迁移） | **Docker daemon**；无需本地 Go/API/PG | compose project 整体 down -v | 一键 docker 化入口：`aiops-e2e` 隔离栈（PG 5434/Redis 6381/API 8081/mock 18081）+ 顺序跑上述两链；`-KeepStack` 保留调试 | 验收 §9.23 注记 |
| `e2e-ai-memory.ps1` | 0051 | **真实 type b provider** | 会话/案例保留（案例最终 retired） | 首条回答 degraded **SKIP 后 exit 0** | 验收 §9.9 |
| `e2e-ai-knowledge.ps1` | 0052/0054 | mock 即可 | finally 清残留条目、retire 案例、删 mock | 覆盖 draft/激活/聚合/retire | 验收 §9.10 |
| `e2e-postgres-history.ps1` | 0061 | **真实 ak_sk 账号 + 长事务告警**（`-AlertId` 必填） | 只清 mock；会话与证据保留 | 权限不足显式失败；RDS IAM 三授权项 | 验收 §9.17 |

共享 fixture：`e2e-ai-mock-provider.ps1` 提供 `Invoke-AiApi`/`Start-AiMockProvider`/`Register-AiMockProvider`，mock 模型用 `scripts/tools/ai-mock-provider`（Go 编译，`MOCK_TOOL_*`/`MOCK_STREAM_*` 环境分支决定行为）。

## 生产运维脚本

| 脚本 | 用途 | 关键边界 |
| --- | --- | --- |
| `deploy-prod.ps1` | 生产发布总链路：备份 → migrate → verify → 建管理员 → up API → /readyz | `-DbMode container/host`、`-SkipUp/-SkipVerify/-SkipProvisionAdmin`；container 模式不支持 provision（bcrypt 需宿主 Go） |
| `backup-pre-migration.ps1` | 迁移前数据库备份（pg_dump） | host 模式需宿主 psql；连接参数经 `-PgHost/-PgPort/-PgPassword` 传入，不硬编码 |
| `verify-post-migration.ps1` | 迁移后结构/种子校验 | 与 backup 成对使用 |
| `verify-prod-version.ps1` | 校验生产镜像引用（digest/不可变 tag，禁 latest） | 配套 `tests/verify-prod-version.tests.ps1` |
| `provision-prod-admin.ps1` | 创建安全管理员（bcrypt cost 12） | `-Force` 才重置；生产 bootstrap 关闭后的唯一入口 |
| `tools/hash-password` | Go bcrypt 工具（provision 依赖） | 供 `go run ./scripts/tools/hash-password` |

## 工程检查

- `check_architecture.py`：文件规模基线检查（`architecture_baseline.json`）；`--tighten` 在缩短存量后收紧基线，CI 比较变更前基线禁止增行。
- `tests/test_architecture_guard.py`：基线文件自身的结构校验。
- `tests/verify-prod-version.tests.ps1`：镜像版本校验脚本的 Pester 测试。

## 边界

- E2E 脚本对同一环境**可重复执行**（种子/资源用 `ON CONFLICT` 或先查后建），但重复执行会累积业务数据；对外演示建议用 `deployments/README.demo.md` 的隔离环境。
- 新增 E2E 时同步：本表、`docs/acceptance-checklist.md` 对应节的前置说明、（若涉及契约）对应 `ops/*.md`。
- 脚本不承担 UI 验收；浏览器侧步骤见验收清单附录 A 与各模块验收节。
