# 批次 3.4 细化子计划：Execution Agent 产品化

> 范围来源：ops/execution-agent-contract.md §1 状态表缺口登记。本批是批次 3 最大项，按切片递进，每片独立提交。

## 现状摘要（已核实）

已落地：Medium 创建/查询、Spec 查询（3 个种子只读规格）、Agent 注册/心跳（静态注册令牌+Agent Token）、单步/Runbook 展开创建、租约/日志/结果协议、顺序续约编排（3.3）。

缺口（契约登记）：
1. Agent 告警时间线未闭环（lease/result 不写 execution_started/finished；created 已写）
2. 无心跳超时自动 offline 的周期 worker（agent 掉线无感知）
3. 无租约过期回收/重派 worker（编排中任务卡死需人工处理，3.3 如实登记）
4. Medium 无 update/disable/delete 管理接口（0022 已种子权限但无路由）；Agent 无禁用接口
5. 无专门前端（Medium/Agent/Spec 管理、租约视图、日志流展示）
6. 无独立 Agent 可执行程序（E2E 靠 PowerShell 直接调协议，不在目标机器真实执行命令）
7. 无 mTLS（静态令牌）

## 切片设计

### 3.4a Agent 告警时间线闭环（小）
- dispatch Lease 成功且 `task.source_type=alert` → `RecordExecutionStarted`
- ReportResult 终态（非编排中间步）→ `RecordExecutionFinished`（含 status/exit_code）
- best-effort 语义与既有 created 一致；单测覆盖 alert/非 alert 两路
- 同步契约状态表"未闭环→已闭环"

### 3.4b 心跳超时 + 租约回收 worker（中）
- 配置：`execution.agent_offline_after_seconds`（默认 120）、`execution.lease_reaper_interval_seconds`（默认 60）、沿用 alert_sync 单实例启用模式（`enabled` 默认 false，dev/prod 显式开）
- worker1：心跳超时 online→offline（写审计 agent_offline）
- worker2：active 租约 expires_at 过期 → lease released + step 回 pending + task dispatch_status 回 pending（顺序续约语义下可重派）；agent RunningTasks/FreeSlots 回收；审计 lease_expired
- 终态任务/终态步骤不触碰；无 spec 影响的纯状态修复

### 3.4c Medium/Agent 管理接口（中）
- `PATCH /api/executions/media/:medium_id`（update：name/description/capabilities/allowed_command_ids/max_risk_level/network_zone；enabled 单独开关语义）
- `POST /api/executions/media/:medium_id/disable|enable`（disable 前有在线 agent 警告但允许，登记语义）
- `POST /api/executions/agents/:agent_id/disable|enable`（disabled=true 不可 lease 已有语义，仅暴露管理面）
- 权限用 0022 已种子的 media update/agent manage；审计 media_updated/agent_disabled 等
- 不做 delete（介体被任务引用，删除语义复杂，登记为非目标）

### 3.4d 前端管理 UI（大）
- 新菜单"执行介体"（executions 下子页或独立路由）：Medium 列表/创建/编辑/启停；Agent 列表（状态/心跳/版本）/禁用；Spec 只读列表
- 执行任务详情：步骤日志查看器（调既有 logs API，step_id 选择器，轮询非 SSE——契约登记非实时）
- 权限码驱动菜单显隐沿用既有模式

### 3.4e 独立 Agent 进程 cmd/agent（最大、安全关键）
- Go 二进制 `cmd/agent`：register（持久化 agent token 到本地文件 0600）→ heartbeat 循环 → lease 轮询 → 本地执行 argv → append 日志流（分批）→ report result
- 执行模型：`os/exec` 直接起进程（argv[0] 为可执行文件，不经过 shell——spec 模板渲染已禁元字符，此处不再 shell 解释）；超时 context kill；stdout/stderr 截断（沿用服务端 64KB 语义，客户端先截断再上传）
- 安全配置：工作目录白名单（默认空=进程 cwd）、`--dry-run` 本地演练模式（不真执行，回报模拟结果）
- 退出码/输出按协议上报；崩溃恢复：重启后不恢复执行中命令（lease 过期由 3.4b worker 回收重派，登记该语义）
- E2E：新增脚本或扩展既有 e2e-execution 覆盖真实二进制的 register→lease→execute→report 链路（本机回环命令如 echo/ping 自验证）

### 3.4f mTLS —— 建议本批降级
- 完整 mTLS 涉及 CA 签发/轮换/CSR 流程，体量接近独立 epic
- 建议：本批登记为"未来工作"，3.4e 二进制先用 Bearer Agent Token（与协议一致）；token 文件权限 0600 + 不日志输出作为本批安全底线

## 验证

- 每片：`go test ./internal/execution/...` + 全量 `go test ./cmd/... ./internal/... ./pkg/...`、`go build ./...`、架构检查
- 3.4d：`npm run build` + vitest + tsc
- 3.4e：agent 二进制本机自验（echo 类命令全链路）；真实目标机器验收留 dev/现场
- 契约同步：ops/execution-agent-contract.md 状态表逐片翻正、验收清单、复核记录

## 不做（本批非目标）

- mTLS/CA 体系（降级登记）；Medium 删除；kubernetes_pod/cloud_run_command/database_readonly 类型的真实执行适配（二进制先支持 jumpbox/target_host 语义的本机执行）；跨介体 DAG；实时 SSE 日志流
