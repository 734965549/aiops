package application

import (
	"fmt"
	"strings"

	aievidence "github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/internal/ai/scenario/pglongtx"
)

// 参数溯源校验（证据完备性 P1-5，design §7.2，验收 9.30.8）：
// 受约束的新只读工具，参数值必须可溯源到本次会话已落库证据——
// pid 须出现在引用的 postgres_activity 证据中、时间锚点须贴近证据时间字段、
// 工作负载须来自 workload_resolution 证据、关键字须场景白名单。
// 自由文本与证据外的值一律拒绝：防止模型编造查询条件拉取与事件无关的数据。
//
// 校验在桥接层（engineToolExecutor.Execute）工具权限校验之后、执行器之前单点执行；
// 拒绝产出 denied 观测经 appendToolResult 落审计（reason 携带拒绝细节），不中断循环。
//
// 时间锚点容差：证据时间字段为文本采样时间（秒级精度截断）而模型以 Unix 秒回述，
// 90 秒容差吸收精度差与四舍五入；容差外的锚点视为证据外值拒绝。
const provenanceAnchorToleranceSeconds = 90

// dbLogQueryMaxWindowSeconds 是 postgres.db_log.query 的 ±窗口上限（design §7.2：≤10 分钟）。
const dbLogQueryMaxWindowSeconds = 600

// validateToolProvenance 校验工具参数的溯源约束；返回空串表示通过或工具不受约束。
// 拒绝原因面向模型可读（供其自我修正），同时进审计 reason。
func validateToolProvenance(toolCode string, params map[string]any, data *chatContextData) string {
	switch toolCode {
	case chatToolSessionLifecycle:
		return validatePidProvenance(toolCode, params, data, true)
	case chatToolWorkloadResolve:
		return validatePidProvenance(toolCode, params, data, true)
	case chatToolDBLogQuery:
		if reason := validatePidProvenance(toolCode, params, data, false); reason != "" {
			return reason
		}
		return validateDBLogQueryProvenance(params, data)
	case chatToolTraceQuery:
		return validateWorkloadAnchorProvenance(toolCode, params, data)
	case chatToolLogsQuery:
		if reason := validateWorkloadAnchorProvenance(toolCode, params, data); reason != "" {
			return reason
		}
		return validateKeywordsProvenance(params)
	case chatToolChangesQuery:
		return validateChangesQueryProvenance(params, data)
	case chatToolAppMetricsQuery:
		return validateAppMetricsQueryProvenance(params, data)
	}
	return ""
}

// evidenceEnvelopeByID 在会话证据信封集合中按 ID 查找；找不到即伪造/越界引用。
func evidenceEnvelopeByID(data *chatContextData, evidenceID string) *EvidenceEnvelope {
	if data == nil {
		return nil
	}
	for i := range data.EvidenceItems {
		if data.EvidenceItems[i].EvidenceID == evidenceID && evidenceID != "" {
			return &data.EvidenceItems[i]
		}
	}
	return nil
}

// provenanceEvidenceID 提取并校验 evidence_id 参数：必填时必须存在且引用
// 会话内指定类型的证据；类型不符/证据不存在均拒绝。
func provenanceEvidenceID(params map[string]any, data *chatContextData, wantType string, required bool) (string, *EvidenceEnvelope, string) {
	raw, _ := params["evidence_id"].(string)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if required {
			return "", nil, "evidence_id is required: parameters must reference evidence collected in this session"
		}
		return "", nil, ""
	}
	env := evidenceEnvelopeByID(data, raw)
	if env == nil {
		return "", nil, fmt.Sprintf("evidence_id %q not found in this session evidence: fabricated or out-of-session references are rejected", raw)
	}
	if wantType != "" && env.Type != wantType {
		return "", nil, fmt.Sprintf("evidence_id %q references %s evidence, but %s parameters must trace to %s evidence", raw, env.Type, wantType, wantType)
	}
	return raw, env, ""
}

// provenancePids 提取 pids 参数（JSON float64 宽容转换）；非法成员返回错误串。
func provenancePids(params map[string]any) ([]int32, string) {
	raw, ok := params["pids"]
	if !ok || raw == nil {
		return nil, ""
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, "pids must be an array of session ids"
	}
	out := make([]int32, 0, len(list))
	for _, item := range list {
		num, ok := item.(float64)
		if !ok || num != float64(int32(num)) || num <= 0 {
			return nil, fmt.Sprintf("pids member %v is not a valid positive session id", item)
		}
		out = append(out, int32(num))
	}
	return out, ""
}

// postgresActivityPids 提取 postgres_activity 证据中出现的全部 pid
// （生命周期记录 + v1 原始会话行 + 锁边双方）。
func postgresActivityPids(result *PostgresEvidenceResult) map[int32]bool {
	out := map[int32]bool{}
	if result == nil {
		return out
	}
	for _, lc := range result.SessionLifecycles {
		if lc.SessionID > 0 {
			out[lc.SessionID] = true
		}
	}
	for _, session := range result.Sessions {
		if session.SessionID > 0 {
			out[session.SessionID] = true
		}
	}
	if result.LockEvidence != nil {
		for _, edge := range result.LockEvidence.Edges {
			if edge.Blocked.PID > 0 {
				out[edge.Blocked.PID] = true
			}
			if edge.Blocking.PID > 0 {
				out[edge.Blocking.PID] = true
			}
		}
	}
	return out
}

// validatePidProvenance 校验 pids 成员全部出现在引用的 postgres_activity 证据中。
// requirePids 为 true 时 pids 必填（session.lifecycle/workload.resolve 的输入主体）；
// false 时缺省表示不过滤（db_log.query 允许纯时间锚点查询）。
func validatePidProvenance(toolCode string, params map[string]any, data *chatContextData, requirePids bool) string {
	_, env, reason := provenanceEvidenceID(params, data, "postgres_activity", true)
	if reason != "" {
		return reason
	}
	pids, badMember := provenancePids(params)
	if badMember != "" {
		return badMember
	}
	if len(pids) == 0 {
		if requirePids {
			return "pids is required: " + toolCode + " only re-examines sessions present in collected evidence"
		}
		return ""
	}
	result, _ := env.Payload.(*PostgresEvidenceResult)
	if result == nil {
		return "referenced evidence carries no postgres activity payload in this session"
	}
	known := postgresActivityPids(result)
	for _, pid := range pids {
		if !known[pid] {
			return fmt.Sprintf("pid %d does not appear in evidence %s: only pids observed in collected session evidence may be queried", pid, env.EvidenceID)
		}
	}
	return ""
}

// sessionEvidenceTimeAnchors 收集会话全部证据的时间锚点（Unix 秒）：
// 信封窗口边缘 + postgres 生命周期时间字段 + 告警发生/恢复时间。
// 锚点校验是"贴近任一证据时间字段"，不是精确相等——采样时间为秒级文本。
func sessionEvidenceTimeAnchors(data *chatContextData) []int64 {
	out := []int64{}
	if data == nil {
		return out
	}
	add := func(ts int64) {
		if ts > 0 {
			out = append(out, ts)
		}
	}
	for _, env := range data.EvidenceItems {
		add(env.WindowStart)
		add(env.WindowEnd)
		add(env.CollectedAt)
		if result, ok := env.Payload.(*PostgresEvidenceResult); ok && result != nil {
			for _, lc := range result.SessionLifecycles {
				for _, text := range appendLifecycleTimeFields(lc) {
					if ts, valid := aievidence.ParsePostgresSampleTimeUnix(text); valid {
						add(ts)
					}
				}
			}
		}
	}
	if data.Alert != nil {
		add(data.Alert.FirstSeenAt)
		add(data.Alert.LastSeenAt)
		add(data.Alert.RecoveredAt)
	}
	return out
}

// appendLifecycleTimeFields 展开生命周期记录的全部文本时间字段。
func appendLifecycleTimeFields(lc PostgresSessionLifecycle) []string {
	out := []string{lc.FirstSeen, lc.LastSeen}
	out = append(out, lc.TransactionStartTimes...)
	out = append(out, lc.QueryStartTimes...)
	out = append(out, lc.StateChangeTimes...)
	if lc.FirstSample.SampleTime != "" {
		out = append(out, lc.FirstSample.SampleTime)
	}
	if lc.LastSample.SampleTime != "" {
		out = append(out, lc.LastSample.SampleTime)
	}
	return out
}

// validateAnchorTime 校验时间锚点贴近任一证据时间字段（容差 90 秒）。
func validateAnchorTime(params map[string]any, data *chatContextData, required bool) string {
	raw, present := params["anchor_time"]
	if !present || raw == nil {
		if required {
			return "anchor_time is required: query windows must anchor at evidence time fields"
		}
		return ""
	}
	anchor, ok := raw.(float64)
	if !ok || anchor <= 0 {
		return "anchor_time must be a unix timestamp in seconds"
	}
	for _, candidate := range sessionEvidenceTimeAnchors(data) {
		diff := int64(anchor) - candidate
		if diff < 0 {
			diff = -diff
		}
		if diff <= provenanceAnchorToleranceSeconds {
			return ""
		}
	}
	return fmt.Sprintf("anchor_time %d is not near any evidence time field in this session: free-form times outside the evidence context are rejected", int64(anchor))
}

// validateDBLogQueryProvenance 校验 db_log.query 的锚点与窗口约束（±窗口 ≤10 分钟）。
func validateDBLogQueryProvenance(params map[string]any, data *chatContextData) string {
	if reason := validateAnchorTime(params, data, true); reason != "" {
		return reason
	}
	if raw, ok := params["window_seconds"]; ok && raw != nil {
		window, valid := raw.(float64)
		if !valid || window <= 0 {
			return "window_seconds must be a positive number"
		}
		if window > dbLogQueryMaxWindowSeconds {
			return fmt.Sprintf("window_seconds %d exceeds the 600s (±10 minute) limit", int64(window))
		}
	}
	return ""
}

// provenanceWorkload 提取工作负载参数对象。
func provenanceWorkload(params map[string]any) (cluster, namespace, name string, present bool, err string) {
	raw, ok := params["workload"]
	if !ok || raw == nil {
		return "", "", "", false, ""
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return "", "", "", false, "workload must be an object with cluster/namespace/name"
	}
	cluster, _ = obj["cluster"].(string)
	namespace, _ = obj["namespace"].(string)
	name, _ = obj["name"].(string)
	if strings.TrimSpace(name) == "" {
		return "", "", "", false, "workload.name is required when workload is provided"
	}
	return strings.TrimSpace(cluster), strings.TrimSpace(namespace), strings.TrimSpace(name), true, ""
}

// resolutionHasWorkload 判定 workload_resolution 证据中是否存在匹配的工作负载级解析。
func resolutionHasWorkload(data *chatContextData, cluster, namespace, name string) bool {
	if data == nil {
		return false
	}
	for _, env := range data.EvidenceItems {
		result, ok := env.Payload.(*WorkloadResolutionEvidenceResult)
		if !ok || result == nil {
			// 工作负载解析证据也可能作为 postgres 证据的子快照存在。
			if postgres, isPG := env.Payload.(*PostgresEvidenceResult); isPG && postgres != nil {
				result = postgres.WorkloadResolutionEvidence
			}
		}
		if result == nil {
			continue
		}
		for _, resolution := range result.Resolutions {
			if resolution.Granularity != aievidence.WorkloadGranularityWorkload || resolution.Ambiguous {
				continue
			}
			if strings.EqualFold(resolution.WorkloadName, name) &&
				(namespace == "" || strings.EqualFold(resolution.Namespace, namespace)) &&
				(cluster == "" || strings.EqualFold(resolution.ClusterName, cluster) || strings.EqualFold(resolution.ClusterResourceID, cluster)) {
				return true
			}
		}
	}
	return false
}

// validateWorkloadAnchorProvenance 校验 trace.query/logs.query 的共用约束：
// 工作负载来自 workload_resolution 证据 + 时间锚点贴近证据时间字段；
// logs.query 的关键字白名单由调用方在校验通过后单独执行。
func validateWorkloadAnchorProvenance(toolCode string, params map[string]any, data *chatContextData) string {
	// evidence_id 必填且引用 workload_resolution 证据——工作负载身份的溯源载体。
	_, _, reason := provenanceEvidenceID(params, data, "workload_resolution", true)
	if reason != "" {
		return reason
	}
	cluster, namespace, name, present, errText := provenanceWorkload(params)
	if errText != "" {
		return errText
	}
	if !present {
		return "workload is required: " + toolCode + " only queries workloads resolved in collected evidence"
	}
	if !resolutionHasWorkload(data, cluster, namespace, name) {
		return fmt.Sprintf("workload %q does not appear in this session workload_resolution evidence: only platform-resolved workloads may be queried", name)
	}
	return validateAnchorTime(params, data, true)
}

// validateKeywordsProvenance 校验关键字全部命中场景白名单（design §7.2：
// 关键字只能取场景白名单；白名单外关键字一律拒绝）。
func validateKeywordsProvenance(params map[string]any) string {
	raw, ok := params["keywords"]
	if !ok || raw == nil {
		return ""
	}
	list, ok := raw.([]any)
	if !ok {
		return "keywords must be an array of strings"
	}
	whitelist := map[string]bool{}
	for _, keyword := range pglongtx.ApplicationLogSearchHints().Keywords {
		whitelist[strings.ToLower(keyword)] = true
	}
	for _, item := range list {
		keyword, ok := item.(string)
		if !ok {
			return "keywords members must be strings"
		}
		if !whitelist[strings.ToLower(strings.TrimSpace(keyword))] {
			return fmt.Sprintf("keyword %q is not in the scenario whitelist: free-text log search keywords are rejected", keyword)
		}
	}
	return ""
}

// validateChangesQueryProvenance 校验 changes.query：锚点必填且贴近证据时间字段；
// 携带工作负载时同样须来自 workload_resolution 证据。
func validateChangesQueryProvenance(params map[string]any, data *chatContextData) string {
	if raw, ok := params["evidence_id"]; ok && raw != nil {
		if id, isString := raw.(string); isString && strings.TrimSpace(id) != "" {
			if _, _, reason := provenanceEvidenceID(params, data, "", false); reason != "" {
				return reason
			}
		}
	}
	cluster, namespace, name, present, errText := provenanceWorkload(params)
	if errText != "" {
		return errText
	}
	if present && !resolutionHasWorkload(data, cluster, namespace, name) {
		return fmt.Sprintf("workload %q does not appear in this session workload_resolution evidence", name)
	}
	return validateAnchorTime(params, data, true)
}

// validateAppMetricsQueryProvenance 校验 app.metrics.query（P1-6，design §7.2）：
// 工作负载必须来自 workload_resolution 证据；指标名只能取白名单；
// 锚点可选——携带时必须贴近证据时间字段。
func validateAppMetricsQueryProvenance(params map[string]any, data *chatContextData) string {
	_, _, reason := provenanceEvidenceID(params, data, "workload_resolution", true)
	if reason != "" {
		return reason
	}
	cluster, namespace, name, present, errText := provenanceWorkload(params)
	if errText != "" {
		return errText
	}
	if !present {
		return "workload is required: app.metrics.query only queries workloads resolved in collected evidence"
	}
	if !resolutionHasWorkload(data, cluster, namespace, name) {
		return fmt.Sprintf("workload %q does not appear in this session workload_resolution evidence: only platform-resolved workloads may be queried", name)
	}
	metric, _ := params["metric"].(string)
	if strings.TrimSpace(metric) == "" {
		return "metric is required: app.metrics.query only queries whitelisted application metrics"
	}
	if !ApplicationMetricsWhitelisted(metric) {
		return fmt.Sprintf("metric %q is not in the application metrics whitelist: free-form metric names are rejected", metric)
	}
	return validateAnchorTime(params, data, false)
}
