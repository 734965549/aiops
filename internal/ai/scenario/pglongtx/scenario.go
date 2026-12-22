// Package pglongtx 实现 PostgreSQL 长事务诊断场景包（adr 决策 1 首个场景）。
// 阶段 4 迁移进行中：本包先承载匹配规则与证据计划（纯声明式部分），
// 事实推导/根因分类/建议模板从旧引擎 postgres_* 实现逐步迁入；
// 迁完前引擎内既有 PG 分支继续生效，两条路径经回放对比确认等价后删除旧分支。
package pglongtx

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

const (
	scenarioCode = "pglongtx"
	// longTransactionMetric 是 CES RDS 长事务指标代码（与旧引擎判定口径一致，
	// 迁移自 postgres_derive.go postgresLongTransactionMetric）。
	longTransactionMetric = "oldest_transaction_duration"
	matchScore            = 80 // 远高于 generic 的 10，确保命中即胜出
)

// Scenario 实现 engine.Scenario 的 PG 长事务场景。
type Scenario struct{}

// New 构造 pglongtx 场景。
func New() *Scenario { return &Scenario{} }

// Code 返回场景代码。
func (s *Scenario) Code() string { return scenarioCode }

// Match 按指标代码与资源类型打分（迁移自 isPostgresLongTransaction 判定口径）：
// SYS.RDS/long_transaction 指标或 rds 资源类型加分；完全不相关返回 0。
func (s *Scenario) Match(subject engine.DiagnosisSubject) int {
	score := 0
	metric := strings.ToLower(subject.MetricCode)
	if strings.Contains(metric, "sys.rds") && strings.Contains(metric, longTransactionMetric) {
		score += matchScore
	}
	// 标签口径与旧引擎一致：ces_namespace/ces_metric_name 标签判定。
	if subject.Labels != nil {
		ns := strings.ToLower(strings.TrimSpace(subject.Labels["ces_namespace"]))
		m := strings.ToLower(strings.TrimSpace(subject.Labels["metric_name"]))
		if m == "" {
			m = strings.ToLower(strings.TrimSpace(subject.Labels["ces_metric_name"]))
		}
		if ns == "sys.rds" && m == longTransactionMetric {
			score += matchScore
		}
	}
	if strings.EqualFold(subject.ResourceType, "rds") && score > 0 {
		score += 10
	}
	return score
}

// 缺口→工具映射的工具代码字面量（证据完备性 design §7.2 计划 v2）：
// 场景包不能 import application（依赖方向倒置），此处以字面量声明，
// 由 application 层测试机械校验每个声明值在只读工具注册表真实存在。
const (
	gapToolSessionLifecycle  = "postgres.session.lifecycle"
	gapToolDBLogQuery        = "postgres.db_log.query"
	gapToolWorkloadResolve   = "workload.resolve"
	gapToolTraceQuery        = "trace.query"
	gapToolLogsQuery         = "logs.query"
	gapToolChangesQuery      = "changes.query"
	gapToolMetricsQuery      = "metrics.query"
	gapToolRDSParametersQuery = "rds.parameters.query"
	gapToolAppMetricsQuery    = "app.metrics.query"
)

// EvidencePlan 返回 PG 长事务证据计划 v2（迁移自旧引擎覆盖度模型的需求分级；
// 证据完备性 P1-5：补齐 recent_changes 声明关闭 D9 声明缺口——采集链本就对
// 全部诊断路径执行变更证据采集，计划不声明是声明与行为漂移；
// 各项声明缺口可由哪个登记工具补查，覆盖度输出据此附补查提示）。
func (s *Scenario) EvidencePlan(engine.DiagnosisSubject) []engine.EvidenceRequirement {
	return []engine.EvidenceRequirement{
		{Type: "postgres_activity", Required: true, Reason: "会话活动快照是长事务诊断的核心证据", GapTool: gapToolSessionLifecycle},
		{Type: "postgres_lock", Required: false, Reason: "锁阻塞证据支撑阻塞链分析", GapTool: gapToolSessionLifecycle},
		{Type: "postgres_db_log", Required: false, Reason: "数据库日志佐证错误与慢查询", GapTool: gapToolDBLogQuery},
		{Type: "workload_resolution", Required: false, Reason: "把连接来源解析到集群/命名空间/工作负载（网络与编排层事实，非客户端自报名）", GapTool: gapToolWorkloadResolve},
		{Type: "application_log", Required: false, Reason: "应用日志提供应用侧佐证", GapTool: gapToolLogsQuery},
		{Type: "trace", Required: false, Reason: "调用链 db span 佐证事务开启时刻的应用行为（与应用日志二选一组）", GapTool: gapToolTraceQuery},
		{Type: "metrics", Required: false, Reason: "实例级指标反映资源压力", GapTool: gapToolMetricsQuery},
		{Type: "resource_saturation", Required: false, Reason: "伴随 CPU/内存/连接/IO 指标支撑资源压力与饱和对比分析（3.7b 声明补全：采集本就存在）", GapTool: gapToolMetricsQuery},
		{Type: "recent_changes", Required: false, Reason: "告警前窗口内的变更帮助识别变更引入的问题（应用维度采集；工作负载维度查询属 P1-6）", GapTool: gapToolChangesQuery},
		{Type: "k8s_workload_events", Required: false, Reason: "工作负载的 K8s 事件与 rollout 时间线回答告警前是否重启/OOM/发布/回滚（change_events K8s 侧；确定性链随连接来源解析采集，无补查工具——缺失时整改方向在 RBAC/解析链）"},
		{Type: "rds_parameters", Required: false, Reason: "实例参数真实值（log_disconnections/超时参数）是判断会话断开与超时行为的一手证据（P1-6）", GapTool: gapToolRDSParametersQuery},
		{Type: "application_metrics", Required: false, Reason: "连接池/JVM 线程等应用指标回答应用是否被池/线程打满（P1-6 L8）", GapTool: gapToolAppMetricsQuery},
		{Type: "metric_periodicity", Required: false, Reason: "同指标 7-30 天长窗画像回答是否周期性发生（P1-6 L10）", GapTool: gapToolMetricsQuery},
		{Type: "cmdb_topology", Required: false, Reason: "CMDB 织网资源关系提供告警资源的依赖上下游与可信度溯源"},
	}
}

// 覆盖度条目键 → 计划证据类型：覆盖度评估器的条目粒度比计划类型细
//（如 session_end 由 db log 证据派生、call_chain_trace 对应计划的 trace），
// 缺口工具提示按条目所属计划类型解析。映射是场景知识，归属场景包。
var coverageItemPlanType = map[string]string{
	"postgres_activity":           "postgres_activity",
	"postgres_lock":               "postgres_lock",
	"postgres_db_logs":            "postgres_db_log",
	"session_end":                 "postgres_db_log",
	"client_workload_resolution":  "workload_resolution",
	"call_chain_trace":            "trace",
	"application_logs":            "application_log",
	"ces_metric_points":           "metrics",
	"resource_saturation_metrics": "resource_saturation",
	"recent_changes":              "recent_changes",
	"k8s_workload_events":         "k8s_workload_events",
	"rds_parameters":              "rds_parameters",
	"application_metrics":          "application_metrics",
	"metric_periodicity":           "metric_periodicity",
}

// GapToolForCoverageItem 返回覆盖度条目缺口可由哪个登记工具补查；
// 无映射或计划未声明工具时返回空。subject 无关——计划声明当前不随对象变化。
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

// Classify 实现见 classify.go（迁移自 classifyPostgresRootCause）。

// PromptAppendix 返回 PG 长事务场景知识段（迁移自旧引擎系统提示词的 PG 规则）。
func (s *Scenario) PromptAppendix() string {
	return "PostgreSQL 长事务诊断约束：idle in transaction 会话是重点关注对象；" +
		"锁阻塞证据只证明 blocked/blocking 会话关系，阻塞链根因需人工复核，不得建议直接终止会话；" +
		"application_name 是连接自报名称，作为应用身份时必须标注为自报并说明可信度。"
}
