package application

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
