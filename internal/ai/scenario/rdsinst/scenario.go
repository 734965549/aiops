// Package rdsinst 实现 RDS 实例通用告警诊断场景（非长事务、非连接使用率）。
// 场景知识：磁盘使用率、慢查询、复制延迟、实例重启/磁盘满/故障/恢复等告警
// 只确认告警状态或事件存在；驱动因必须由 PostgreSQL 会话现场、数据库日志、
// 参数、伴随指标、日志/trace 与变更证据确认，平台只做保守确定性分类。
package rdsinst

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

const (
	scenarioCode   = "rdsinst"
	matchBaseScore = 60 // 低于 pglongtx/rdsconn（80+），仅兜底被专项场景排除的 SYS.RDS 告警
)

// 缺口→工具映射的工具代码字面量。场景包不能 import application，
// 由 application 层测试机械校验每个声明值在只读工具注册表真实存在。
const (
	gapToolSessionLifecycle   = "postgres.session.lifecycle"
	gapToolDBLogQuery         = "postgres.db_log.query"
	gapToolWorkloadResolve    = "workload.resolve"
	gapToolMetricsQuery       = "metrics.query"
	gapToolChangesQuery       = "changes.query"
	gapToolLogsQuery          = "logs.query"
	gapToolTraceQuery         = "trace.query"
	gapToolRDSParametersQuery = "rds.parameters.query"
	gapToolAppMetricsQuery    = "app.metrics.query"
)

type metricSpec struct {
	Code  string
	Label string
}

// metricRootCauses 是已知资源类指标的保守分类映射（全部按高水位语义判定）。
var metricRootCauses = map[string]metricSpec{
	"rds001_cpu_util":              {"rds_cpu_saturation", "RDS 实例 CPU 使用率"},
	"rds002_mem_util":              {"rds_memory_saturation", "RDS 实例内存使用率"},
	"rds039_disk_util":             {"rds_disk_saturation", "RDS 实例磁盘使用率"},
	"rds074_slow_queries":          {"rds_slow_query_high", "RDS 慢查询数"},
	"slow_sql_five_second":         {"rds_slow_query_high", "RDS 慢 SQL"},
	"rds073_replication_delay":     {"rds_replication_lag_high", "RDS 主备复制延迟"},
	"rds046_replication_lag":       {"rds_replication_lag_high", "RDS 主备复制延迟"},
	"rds046_replication_delay":     {"rds_replication_lag_high", "RDS 主备复制延迟"},
	"rds076_avg_disk_ms_per_write": {"rds_disk_latency_high", "RDS 磁盘写时延"},
	"rds_mdl_lock_count":           {"rds_lock_count_high", "RDS MDL 锁数量"},
}

type eventSpec struct {
	Code  string
	Label string
}

// eventMetrics 登记 CES SYS.RDS 事件型指标（大小写不敏感）。
var eventMetrics = map[string]eventSpec{
	"databaseprocessrestarted":  {"rds_instance_restarted_event", "RDS 实例进程重启事件"},
	"instancediskfull":          {"rds_disk_full_event", "RDS 实例磁盘满事件"},
	"instancediskfullrecovered": {"rds_disk_full_recovered_event", "RDS 实例磁盘满恢复事件"},
	"dbinstancerecovered":       {"rds_instance_recovered_event", "RDS 实例恢复事件"},
	"faultydbinstance":          {"rds_instance_faulty_event", "RDS 实例故障事件"},
	"failover":                  {"rds_instance_failover_event", "RDS 实例主备切换事件"},
	"switchover":                {"rds_instance_failover_event", "RDS 实例主备切换事件"},
}

// Scenario 实现 engine.Scenario 的 RDS 通用告警场景。
type Scenario struct{}

// New 构造 RDS 通用场景。
func New() *Scenario { return &Scenario{} }

// Code 返回场景代码。
func (s *Scenario) Code() string { return scenarioCode }

// Match 匹配所有 SYS.RDS 告警作为兜底；长事务与连接使用率由专项场景高分优先。
func (s *Scenario) Match(subject engine.DiagnosisSubject) int {
	namespace, _ := splitMetricCode(subject.MetricCode)
	if namespace == "" && subject.Labels != nil {
		namespace = strings.TrimSpace(subject.Labels["ces_namespace"])
	}
	if !strings.EqualFold(namespace, "SYS.RDS") {
		return 0
	}
	score := matchBaseScore
	if strings.EqualFold(strings.TrimSpace(subject.ResourceType), "rds") {
		score += 10
	}
	return score
}

func splitMetricCode(code string) (string, string) {
	parts := strings.SplitN(strings.TrimSpace(code), "/", 2)
	if len(parts) != 2 {
		return "", ""
	}
	return parts[0], parts[1]
}

func normalizedMetric(metric string) string {
	return strings.ToLower(strings.TrimSpace(metric))
}

func eventSpecOf(metric string) (eventSpec, bool) {
	spec, ok := eventMetrics[normalizedMetric(metric)]
	return spec, ok
}

func metricSpecOf(metric string) (metricSpec, bool) {
	spec, ok := metricRootCauses[normalizedMetric(metric)]
	return spec, ok
}

// EvidencePlan 返回 RDS 通用告警证据计划。metrics 为必需；PostgreSQL 会话族、
// 数据库日志、参数、应用指标、伴随指标、周期画像、日志/trace/变更按可选声明，
// 未覆盖必须进入 diagnosis.missing_evidence，不得伪造。
func (s *Scenario) EvidencePlan(engine.DiagnosisSubject) []engine.EvidenceRequirement {
	return []engine.EvidenceRequirement{
		{Type: "metrics", Required: true, Reason: "RDS 告警主指标或事件状态是确认告警状态的基础", GapTool: gapToolMetricsQuery},
		{Type: "postgres_activity", Required: false, Reason: "相关时段的 PostgreSQL 历史会话现场帮助判断慢查询、锁与连接行为", GapTool: gapToolSessionLifecycle},
		{Type: "postgres_lock", Required: false, Reason: "锁阻塞证据支撑锁等待与慢查询分析", GapTool: gapToolSessionLifecycle},
		{Type: "postgres_wait_events", Required: false, Reason: "等待事件帮助区分 IO、锁与客户端等待", GapTool: gapToolSessionLifecycle},
		{Type: "postgres_top_sql", Required: false, Reason: "Top SQL 帮助核对慢查询与资源消耗来源", GapTool: gapToolSessionLifecycle},
		{Type: "postgres_db_log", Required: false, Reason: "数据库慢日志/错误日志佐证重启、磁盘满、错误与慢查询", GapTool: gapToolDBLogQuery},
		{Type: "workload_resolution", Required: false, Reason: "把连接来源解析到集群/命名空间/工作负载", GapTool: gapToolWorkloadResolve},
		{Type: "resource_saturation", Required: false, Reason: "伴随 CPU/内存/磁盘/IO/连接指标帮助区分实例资源瓶颈", GapTool: gapToolMetricsQuery},
		{Type: "metric_periodicity", Required: false, Reason: "同指标 14 天逐小时画像回答磁盘/慢查询/复制延迟是否周期性发生", GapTool: gapToolMetricsQuery},
		{Type: "recent_changes", Required: false, Reason: "近期变更帮助识别发布、参数或规格调整引入的 RDS 异常", GapTool: gapToolChangesQuery},
		{Type: "application_log", Required: false, Reason: "应用日志佐证连接失败、慢查询、超时与主备切换影响", GapTool: gapToolLogsQuery},
		{Type: "trace", Required: false, Reason: "调用链佐证告警时刻应用与数据库交互异常", GapTool: gapToolTraceQuery},
		{Type: "k8s_workload_events", Required: false, Reason: "工作负载事件与 rollout 时间线回答告警前是否重启、发布或回滚"},
		{Type: "rds_parameters", Required: false, Reason: "实例参数真实值帮助解释连接、超时与日志行为", GapTool: gapToolRDSParametersQuery},
		{Type: "application_metrics", Required: false, Reason: "连接池/JVM 指标是判断应用侧瓶颈的直接证据", GapTool: gapToolAppMetricsQuery},
		{Type: "cmdb_topology", Required: false, Reason: "CMDB 织网资源关系提供告警资源的依赖上下游与可信度溯源"},
	}
}

// PromptAppendix 返回 RDS 通用场景知识段。
func (s *Scenario) PromptAppendix() string {
	return "RDS 实例诊断约束：磁盘使用率、慢查询、复制延迟等指标越限只确认状态，不得臆造未取到的磁盘占用来源、慢 SQL 或复制中断原因；" +
		"DatabaseProcessRestarted/instanceDiskFull/DBInstanceRecovered/faultyDBInstance 等是事件型指标，窗口内可能没有样本点，只能确认告警事件存在，不得臆造重启原因、持续时长或影响范围；" +
		"实例重启、磁盘满、故障与恢复事件必须结合数据库日志、会话现场、参数、日志/trace 与变更记录判断；" +
		"不得建议直接重启实例、删除数据或修改参数，任何变更只能生成待人工确认的处置计划。"
}
