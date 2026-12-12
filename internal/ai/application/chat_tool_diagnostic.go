package application

import "context"

// PostgresTargetedQueryPort 是 P1-5 定点补查端口（design §7.2）：
// 与 PostgresEvidencePort 的全量确定性链采集不同，定点方法只执行
// 工具语义所需的最小数据面拉取，供 Agent 循环内按溯源参数补查。
// 实现方负责账号解析、数据范围校验、超时与降级，语义与全量采集一致。
type PostgresTargetedQueryPort interface {
	// CollectSessionActivity 只拉取会话/等待事件/Top SQL（不触发日志/调用链子链），
	// 供 postgres.session.lifecycle 按 pid 重新审视现场。
	CollectSessionActivity(ctx context.Context, userID string, q PostgresEvidenceQuery) (*PostgresEvidenceResult, error)
	// CollectDBLogsTargeted 在窄窗口内重查慢日志/错误日志（postgres.db_log.query）。
	CollectDBLogsTargeted(ctx context.Context, userID string, q PostgresEvidenceQuery) (*PostgresDBLogEvidenceResult, error)
	// ResolveSessionWorkloads 重拉会话并在内存中为指定 pid 完成 IP→工作负载匹配
	//（workload.resolve）；完整 IP 只活在本次内存，绝不落库。
	ResolveSessionWorkloads(ctx context.Context, userID string, q PostgresEvidenceQuery, pids []int32) (*WorkloadResolutionEvidenceResult, error)
}

// P1-5 新增只读诊断工具码（证据完备性 design §7.2）。
// 与既有 9 工具同为循环内只读工具：工具权限/数据范围/参数溯源三重校验，
// 执行结果定稿落库为证据并进覆盖度重估。
// 执行器实现按工具分文件承载（chat_tool_diagnostic_*.go），注册在 chat_tool_registry.go。
const (
	// chatToolSessionLifecycle 按 pid 重查会话生命周期（pid 须在 activity 证据中）。
	chatToolSessionLifecycle = "postgres.session.lifecycle"
	// chatToolDBLogQuery 按时间锚点 ±窗口（≤10 分钟）重查数据库日志。
	chatToolDBLogQuery = "postgres.db_log.query"
	// chatToolWorkloadResolve 服务端重拉会话内存匹配，重新解析连接来源工作负载。
	chatToolWorkloadResolve = "workload.resolve"
	// chatToolTraceQuery 按工作负载与时间锚点查询调用链 db span。
	chatToolTraceQuery = "trace.query"
	// chatToolLogsQuery 按工作负载与时间锚点查询应用日志（关键字仅场景白名单）。
	chatToolLogsQuery = "logs.query"
	// chatToolChangesQuery 按锚点前 24h 窗口查询应用变更（应用维度；工作负载维度属 P1-6）。
	chatToolChangesQuery = "changes.query"
)
