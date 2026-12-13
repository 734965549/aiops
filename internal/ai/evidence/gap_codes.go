package evidence

import "sort"

// 缺口码（证据完备性 design §9）：每个覆盖度非 ok 项带一个结构化原因码，
// 供跨告警聚合成数据源整改清单。码是稳定的机器可读标识，不是面向用户的文案。
//
// 分四类：配置类、数据源类、拓扑类、平台类。后续切片会启用尚未被产出的码，
// 因此这里先登记完整闭集，避免各处自造字符串导致无法聚合。
const (
	// 配置类：接入存在但缺少必要配置。
	GapLTSNotConfigured          = "lts_not_configured"
	GapSyncModeCESNoPrivateIP    = "sync_mode_ces_no_private_ip"
	GapCCERBACDenied             = "cce_rbac_denied"
	GapDBDirectCredentialMissing = "db_direct_credential_missing"
	GapSigNozK8sAttributesAbsent = "signoz_k8s_attributes_missing"
	GapCICDNotConfigured         = "cicd_not_configured"

	// 数据源类：数据源本身没有提供所需数据。
	GapServiceWithoutOTel        = "service_without_otel"
	GapRDSLogDisconnectionsOff   = "rds_log_disconnections_off"
	GapDBAccountShared           = "db_account_shared"
	GapErrorLogPIDUnparsed       = "error_log_pid_unparsed"
	GapSessionEndLogAbsent       = "session_end_log_absent"
	GapApplicationLogNoEntries   = "application_log_no_entries"
	GapNoServiceCandidates       = "no_service_candidates"
	GapLockEdgeMissing           = "lock_edge_missing"
	GapMetricEvidenceUnavail     = "metric_evidence_unavailable"
	GapResourceMetricsPartial    = "resource_metrics_partial"
	GapResourceMetricsUnavail    = "resource_metrics_unavailable"
	GapNoRDSInstance             = "no_rds_instance"
	GapAlertContextUnavailable   = "alert_context_unavailable"
	GapPostgresActivityUnavail   = "postgres_activity_unavailable"
	GapWorkloadResolutionUnavail = "workload_resolution_unavailable"
	GapCallChainTraceUnavail     = "call_chain_trace_unavailable"

	// 拓扑类：网络/编排层无法给出无歧义归属。
	GapOverlaySNATNodeOnly       = "overlay_snat_node_only"
	GapProxyInPath               = "proxy_in_path"
	GapPodInventoryGap           = "pod_inventory_gap"
	GapCCENetworkMetadataMissing = "cce_network_metadata_missing"
	GapClientIPUnclassified      = "client_ip_unclassified"
	GapPodIPAmbiguous            = "pod_ip_ambiguous"

	// 平台类：平台自身限制造成的缺口。
	GapEvidenceTruncated  = "evidence_truncated"
	GapCollectorTimeout   = "collector_timeout"
	GapCollectorFailed    = "collector_failed"
	GapEvidenceNotCollect = "evidence_not_collected"
)

// 采集器附带在证据 limitations 里的稳定标识，覆盖度评估据此映射缺口码。
const LimitationLTSNotConfigured = GapLTSNotConfigured

var knownGapCodes = map[string]struct{}{
	GapLTSNotConfigured: {}, GapSyncModeCESNoPrivateIP: {}, GapCCERBACDenied: {}, GapSigNozK8sAttributesAbsent: {}, GapCICDNotConfigured: {}, GapDBDirectCredentialMissing: {},
	GapServiceWithoutOTel: {}, GapRDSLogDisconnectionsOff: {}, GapDBAccountShared: {}, GapErrorLogPIDUnparsed: {}, GapSessionEndLogAbsent: {},
	GapApplicationLogNoEntries: {}, GapNoServiceCandidates: {}, GapLockEdgeMissing: {}, GapMetricEvidenceUnavail: {}, GapResourceMetricsPartial: {},
	GapResourceMetricsUnavail: {}, GapNoRDSInstance: {}, GapAlertContextUnavailable: {}, GapPostgresActivityUnavail: {}, GapWorkloadResolutionUnavail: {},
	GapCallChainTraceUnavail: {}, GapOverlaySNATNodeOnly: {}, GapProxyInPath: {}, GapPodInventoryGap: {}, GapCCENetworkMetadataMissing: {}, GapClientIPUnclassified: {}, GapPodIPAmbiguous: {}, GapEvidenceTruncated: {},
	GapCollectorTimeout: {}, GapCollectorFailed: {}, GapEvidenceNotCollect: {},
}

// IsKnownGapCode 判断缺口码是否在登记闭集内。
func IsKnownGapCode(code string) bool {
	_, ok := knownGapCodes[code]
	return ok
}

// KnownGapCodes 返回排序后的登记闭集（用于契约文档与测试）。
func KnownGapCodes() []string {
	out := make([]string, 0, len(knownGapCodes))
	for code := range knownGapCodes {
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}
