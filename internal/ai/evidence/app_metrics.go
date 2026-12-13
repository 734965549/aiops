package evidence

import "strings"

// 应用指标证据（证据完备性 P1-6，design L8/§7.2 app.metrics.query）：
// 连接池（hikaricp/druid）与 JVM 线程等工作负载级指标，经 OTel 管道入 SigNoz。
// 这些指标回答“应用是不是被连接池/线程打满而挂起”，是长事务应用侧原因的关键佐证。
const ApplicationMetricsEvidenceSchemaV1 = "ai.application_metrics.v1"

// ApplicationMetricsWhitelist 是 app.metrics.query 允许的指标名白名单（design §7.2：
// 指标名只能取白名单）。命名按 Micrometer/Prometheus 导出口径；
// OTel 管道在真实实例上的最终形态未经校准（E13 同类实测债务），
// 查询无数据时以 limitation 如实呈现，不得臆造数值。
var ApplicationMetricsWhitelist = []string{
	// HikariCP 连接池：active/idle/pending 是池耗尽判定的核心。
	"hikaricp_connections_active",
	"hikaricp_connections_idle",
	"hikaricp_connections_pending",
	"hikaricp_connections_max",
	"hikaricp_connections_min",
	"hikaricp_connections_timeout_total",
	"hikaricp_connections_acquire_seconds_count",
	"hikaricp_connections_acquire_seconds_sum",
	// Druid 连接池。
	"druid_connections_active",
	"druid_connections_pooling",
	"druid_connections_wait_count",
	// JVM 线程：线程数飙升/打满佐证应用层阻塞。
	"jvm_threads_live_threads",
	"jvm_threads_daemon_threads",
	"jvm_threads_peak_threads",
	"jvm_threads_states_threads",
}

// ApplicationMetricsWhitelisted 报告指标名是否在白名单内（大小写不敏感）。
func ApplicationMetricsWhitelisted(name string) bool {
	for _, allowed := range ApplicationMetricsWhitelist {
		if strings.EqualFold(strings.TrimSpace(name), allowed) {
			return true
		}
	}
	return false
}

// ApplicationMetricSeriesStat 是一条序列的窗口统计（不输出原始点列——
// 诊断需要的是水位与峰值形态，点列体量无意义且膨胀快照）。
type ApplicationMetricSeriesStat struct {
	Metric     string            `json:"metric"`
	Labels     map[string]string `json:"labels,omitempty"`
	First      float64           `json:"first"`
	Last       float64           `json:"last"`
	Peak       float64           `json:"peak"`
	PeakAt     int64             `json:"peak_at,omitempty"`
	Avg        float64           `json:"avg"`
	PointCount int               `json:"point_count"`
}

// ApplicationMetricsEvidenceResult 是应用指标证据快照；status 非 ok 时 reason 说明原因。
type ApplicationMetricsEvidenceResult struct {
	Status           string `json:"status"`
	Reason           string `json:"reason,omitempty"`
	SchemaVersion    string `json:"schema_version"`
	EvidenceID       string `json:"evidence_id,omitempty"`
	SourceEvidenceID string `json:"source_evidence_id,omitempty"`
	Provider         string `json:"provider,omitempty"`
	TraceID          string `json:"trace_id,omitempty"`
	ResourceID       string `json:"resource_id,omitempty"`
	InstanceID       string `json:"instance_id,omitempty"`
	// Workload 是查询锚定的工作负载（来自 workload_resolution 证据）。
	WorkloadNamespace string `json:"workload_namespace,omitempty"`
	WorkloadKind      string `json:"workload_kind,omitempty"`
	WorkloadName      string `json:"workload_name,omitempty"`
	// Metric 是本次查询的白名单指标名。
	Metric           string                        `json:"metric,omitempty"`
	Series           []ApplicationMetricSeriesStat `json:"series,omitempty"`
	WindowStart      int64                         `json:"window_start,omitempty"`
	WindowEnd        int64                         `json:"window_end,omitempty"`
	CollectedAt      int64                         `json:"collected_at,omitempty"`
	OriginalCount    int                           `json:"original_count,omitempty"`
	RetainedCount    int                           `json:"retained_count,omitempty"`
	Truncated        bool                          `json:"truncated,omitempty"`
	CollectionSource string                        `json:"collection_source,omitempty"`
	Limitations      []string                      `json:"limitations,omitempty"`
	CollectionErrors []string                      `json:"collection_errors,omitempty"`
}
