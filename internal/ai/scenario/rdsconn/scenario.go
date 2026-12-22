// Package rdsconn 实现 RDS for PostgreSQL 连接数使用率诊断场景。
// 场景知识：连接使用率升高是状态不是根因；确定性分类只确认指标越限状态，
// 连接泄漏、业务流量、连接池配置或实例参数等驱动因必须留作待验证。
package rdsconn

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

const (
	scenarioCode            = "rdsconn"
	connectionUsageMetric   = "rds083_conn_usage"
	connectionCountMetric   = "rds042_database_connections"
	activeConnectionsMetric = "active_connections"
	matchScore              = 80
)

// Scenario 实现 engine.Scenario 的 RDS 连接使用率场景。
type Scenario struct{}

// New 构造 rdsconn 场景。
func New() *Scenario { return &Scenario{} }

// Code 返回场景代码。
func (s *Scenario) Code() string { return scenarioCode }

// Match 匹配 SYS.RDS PostgreSQL 连接数使用率告警。conn_usage/connections
// 是采集层支持的别名，场景匹配与指标归一化保持同口径。
func (s *Scenario) Match(subject engine.DiagnosisSubject) int {
	namespace, metric := splitMetricCode(subject.MetricCode)
	if namespace == "" && subject.Labels != nil {
		namespace = strings.TrimSpace(subject.Labels["ces_namespace"])
		metric = strings.TrimSpace(subject.Labels["metric_name"])
		if metric == "" {
			metric = strings.TrimSpace(subject.Labels["ces_metric_name"])
		}
	}
	if !strings.EqualFold(namespace, "SYS.RDS") || !isConnectionUsageMetric(metric) {
		return 0
	}
	score := matchScore
	if strings.EqualFold(subject.ResourceType, "rds") {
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

func isConnectionUsageMetric(metric string) bool {
	switch strings.ToLower(strings.TrimSpace(metric)) {
	case connectionUsageMetric, "conn_usage", "connections", "connection_usage":
		return true
	default:
		return false
	}
}

// 缺口→工具映射的工具代码字面量。场景包不能 import application，
// 由 application 层测试机械校验每个声明值在只读工具注册表真实存在。
const (
	gapToolSessionLifecycle   = "postgres.session.lifecycle"
	gapToolDBLogQuery         = "postgres.db_log.query"
	gapToolWorkloadResolve    = "workload.resolve"
	gapToolTraceQuery         = "trace.query"
	gapToolLogsQuery          = "logs.query"
	gapToolChangesQuery       = "changes.query"
	gapToolMetricsQuery       = "metrics.query"
	gapToolRDSParametersQuery = "rds.parameters.query"
	gapToolAppMetricsQuery    = "app.metrics.query"
)

// EvidencePlan 返回连接使用率证据计划。postgres_activity 是驱动因分析的
// 核心证据；连接使用率状态本身仍可仅由指标证据保守确认，二者不能混淆。
func (s *Scenario) EvidencePlan(engine.DiagnosisSubject) []engine.EvidenceRequirement {
	return []engine.EvidenceRequirement{
		{Type: "metrics", Required: true, Reason: "连接使用率曲线与阈值比较是确认连接饱和状态的基础", GapTool: gapToolMetricsQuery},
		{Type: "postgres_activity", Required: true, Reason: "历史会话状态分布是区分空闲连接堆积、活跃连接增长与锁等待的核心证据", GapTool: gapToolSessionLifecycle},
		{Type: "postgres_lock", Required: false, Reason: "锁阻塞证据支撑 blocked/blocking 关系判断", GapTool: gapToolSessionLifecycle},
		{Type: "postgres_wait_events", Required: false, Reason: "等待事件帮助区分客户端等待、锁等待与实例内部瓶颈", GapTool: gapToolSessionLifecycle},
		{Type: "postgres_top_sql", Required: false, Reason: "Top SQL 帮助核对活跃连接是否集中在少数查询", GapTool: gapToolSessionLifecycle},
		{Type: "postgres_db_log", Required: false, Reason: "数据库错误/慢日志佐证连接断开、认证失败、慢查询与超时", GapTool: gapToolDBLogQuery},
		{Type: "workload_resolution", Required: false, Reason: "把连接来源解析到集群/命名空间/工作负载（网络与编排层事实，非客户端自报名）", GapTool: gapToolWorkloadResolve},
		{Type: "application_log", Required: false, Reason: "应用日志佐证连接池耗尽、重试风暴、超时与异常", GapTool: gapToolLogsQuery},
		{Type: "trace", Required: false, Reason: "调用链 db span 佐证连接增长时刻的应用入口与下游行为", GapTool: gapToolTraceQuery},
		{Type: "resource_saturation", Required: false, Reason: "伴随 CPU/内存/IO/连接数指标帮助区分实例资源瓶颈与连接分布问题", GapTool: gapToolMetricsQuery},
		{Type: "recent_changes", Required: false, Reason: "近期变更帮助识别发布、任务或配置调整引入的连接增长", GapTool: gapToolChangesQuery},
		{Type: "k8s_workload_events", Required: false, Reason: "工作负载事件与 rollout 时间线回答告警前是否重启、OOM、发布或回滚"},
		{Type: "rds_parameters", Required: false, Reason: "max_connections 与超时参数真实值是解释连接使用百分比和池配置的基数", GapTool: gapToolRDSParametersQuery},
		{Type: "application_metrics", Required: false, Reason: "连接池/JVM 指标是判断连接泄漏、池耗尽或线程堆积的直接应用侧证据", GapTool: gapToolAppMetricsQuery},
		{Type: "metric_periodicity", Required: false, Reason: "同指标 7-30 天长窗画像回答连接使用率是否周期性冲高", GapTool: gapToolMetricsQuery},
		{Type: "cmdb_topology", Required: false, Reason: "CMDB 织网资源关系提供告警资源的依赖上下游与可信度溯源"},
	}
}

// 覆盖度条目键 → 计划证据类型。条目粒度比计划类型细时，
// 缺口工具提示按条目所属计划类型解析。
var coverageItemPlanType = map[string]string{
	"ces_metric_points":           "metrics",
	"postgres_activity":           "postgres_activity",
	"postgres_lock":               "postgres_lock",
	"postgres_wait_events":        "postgres_wait_events",
	"postgres_top_sql":            "postgres_top_sql",
	"postgres_db_logs":            "postgres_db_log",
	"client_workload_resolution":  "workload_resolution",
	"application_logs":            "application_log",
	"call_chain_trace":            "trace",
	"resource_saturation_metrics": "resource_saturation",
	"recent_changes":              "recent_changes",
	"rds_parameters":              "rds_parameters",
	"application_metrics":         "application_metrics",
	"metric_periodicity":          "metric_periodicity",
	"k8s_workload_events":         "k8s_workload_events",
}

// GapToolForCoverageItem 返回覆盖度条目缺口可由哪个登记工具补查。
func GapToolForCoverageItem(itemKey string) string {
	planType, ok := coverageItemPlanType[itemKey]
	if !ok {
		return ""
	}
	for _, req := range New().EvidencePlan(engine.DiagnosisSubject{}) {
		if req.Type == planType {
			return req.GapTool
		}
	}
	return ""
}

// PromptAppendix 返回连接使用率场景知识段。
func (s *Scenario) PromptAppendix() string {
	return "RDS PostgreSQL 连接使用率诊断约束：连接使用率升高是状态不是根因；" +
		"空闲连接堆积、连接泄漏、业务流量增长、连接池配置和 max_connections 调整都必须由会话、参数或应用指标证据支撑；" +
		"application_name 是连接自报名称，只能作为线索；不得建议直接终止会话或重启数据库；" +
		"任何连接池、参数或容量变更只能生成待人工确认的处置计划。"
}
