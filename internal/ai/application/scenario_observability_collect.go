package application

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/pkg/logger"
)

// 场景化应用观测证据自动预采：按场景 EvidencePlan 声明，为非 RDS 场景
// （以及未由 PostgreSQL 采集链产出的场景）统一采集应用日志、调用链与拓扑。
// 采集失败/未配置/无候选均如实落缺失证据，不伪造。

type scenarioObservabilityInputs struct {
	AppLogs         ApplicationLogEvidencePort
	Traces          TraceEvidencePort
	Topology        TopologyGetPort
	ServiceResolver ApplicationLogServiceResolver
	Store           PostgresEvidenceStore
	MaxBytes        int
	WorkloadScopes  []ApplicationLogWorkloadScope
	From            int64
	To              int64
	Timezone        string
	SkipAppLog      bool
	SkipTrace       bool
	// LogsNotSelected 表示用户未选择“包含日志”（analyze-alert include_logs=false）：
	// 跳过应用日志与调用链采集，但拓扑仍按场景计划采集。
	LogsNotSelected bool
	AuthorizeTool   func(ctx context.Context, toolCode string) (allowed bool, mode, reason string)
}

type scenarioObservabilityResult struct {
	AppLog       *ApplicationLogEvidenceResult
	Trace        *TraceEvidenceResult
	Topology     *TopologyGetResult
	Observations []ChatObservation
	Envelopes    []EvidenceEnvelope
}

func collectScenarioObservabilityEvidence(
	ctx context.Context,
	userID string,
	alert *AlertContext,
	inputs scenarioObservabilityInputs,
) scenarioObservabilityResult {
	var out scenarioObservabilityResult
	if alert == nil {
		return out
	}
	wantLog := !inputs.LogsNotSelected && !inputs.SkipAppLog && inputs.AppLogs != nil && scenarioDeclaresEvidenceType(alert, "application_log")
	wantTrace := !inputs.LogsNotSelected && !inputs.SkipTrace && inputs.Traces != nil && scenarioDeclaresEvidenceType(alert, "trace")
	wantTopology := inputs.Topology != nil && scenarioDeclaresEvidenceType(alert, "topology")
	if !wantLog && !wantTrace && !wantTopology {
		return out
	}
	base := scenarioObservabilityBaseQuery(alert)
	if inputs.From > 0 && inputs.To > inputs.From {
		base.From, base.To = inputs.From, inputs.To
	}
	candidates, sources, trustLevels, resolutionLimitations := resolveScenarioServiceCandidates(ctx, userID, alert, inputs.ServiceResolver)
	scopes := append([]ApplicationLogWorkloadScope(nil), inputs.WorkloadScopes...)

	var (
		wg             sync.WaitGroup
		logResult      *ApplicationLogEvidenceResult
		traceResult    *TraceEvidenceResult
		topologyResult *TopologyGetResult
		logObs         *ChatObservation
		traceObs       *ChatObservation
		topologyObs    *ChatObservation
	)
	if wantLog {
		if allowed, mode, reason := authorizeScenarioObservabilityTool(ctx, inputs.AuthorizeTool, chatToolLogsQuery); !allowed {
			obs := ChatObservation{ToolCode: chatToolLogsQuery, Allowed: false, Mode: mode, Status: "denied", Reason: reason}
			logObs = &obs
			wantLog = false
		}
	}
	if wantTrace {
		if allowed, mode, reason := authorizeScenarioObservabilityTool(ctx, inputs.AuthorizeTool, chatToolTraceQuery); !allowed {
			obs := ChatObservation{ToolCode: chatToolTraceQuery, Allowed: false, Mode: mode, Status: "denied", Reason: reason}
			traceObs = &obs
			wantTrace = false
		}
	}
	if wantTopology {
		if allowed, mode, reason := authorizeScenarioObservabilityTool(ctx, inputs.AuthorizeTool, chatToolTopologyGet); !allowed {
			obs := ChatObservation{ToolCode: chatToolTopologyGet, Allowed: false, Mode: mode, Status: "denied", Reason: reason}
			topologyObs = &obs
			wantTopology = false
		}
	}
	if wantLog {
		wg.Add(1)
		go func() {
			defer wg.Done()
			logQuery := ApplicationLogCollectQuery{
				ServiceCandidates:           candidates,
				ServiceCandidateSources:     sources,
				ServiceCandidateTrustLevels: trustLevels,
				ResolutionLimitations:       resolutionLimitations,
				From:                        base.From, To: base.To,
				MinSeverity:    "WARN",
				WorkloadScopes: scopes,
			}
			var result *ApplicationLogEvidenceResult
			if len(candidates) == 0 && !scenarioHasUsableWorkloadScope(scopes) {
				result = &ApplicationLogEvidenceResult{
					Status:      EvidenceStatusSkipped,
					Reason:      "no_service_candidates_or_workload_scopes",
					Limitations: append([]string(nil), resolutionLimitations...),
				}
			} else {
				var err error
				result, err = inputs.AppLogs.CollectApplicationLogs(ctx, userID, logQuery)
				if err != nil {
					logger.From(ctx).Warn("scenario application log evidence failed", logger.Error(err))
					result = &ApplicationLogEvidenceResult{Status: EvidenceStatusError, Reason: "application log collector failed"}
				}
			}
			result = finalizeApplicationLogEvidence(ctx, inputs.Store, base, result, inputs.MaxBytes)
			logResult = result
			obs := buildScenarioApplicationLogObservation(result)
			logObs = &obs
		}()
	}
	if wantTrace {
		wg.Add(1)
		go func() {
			defer wg.Done()
			traceQuery := TraceEvidenceCollectQuery{
				AccountID: base.AccountID, Region: base.Region,
				InstanceID: base.InstanceID, ResourceID: base.ResourceID,
				From: base.From, To: base.To,
				ServiceCandidates: candidates, ServiceCandidateSources: sources,
				WorkloadScopes: scopes, ResolutionLimitations: resolutionLimitations,
				ServiceScope: true,
			}
			var result *TraceEvidenceResult
			if len(candidates) == 0 && !scenarioHasUsableWorkloadScope(scopes) {
				result = &TraceEvidenceResult{
					Status:      EvidenceStatusSkipped,
					Reason:      "no_service_candidates_or_workload_scopes",
					Limitations: append([]string(nil), resolutionLimitations...),
				}
			} else {
				var err error
				result, err = inputs.Traces.CollectTraces(ctx, userID, traceQuery)
				if err != nil {
					logger.From(ctx).Warn("scenario trace evidence failed", logger.Error(err))
					result = &TraceEvidenceResult{Status: EvidenceStatusError, Reason: "trace collector failed"}
				}
			}
			result = finalizeTraceEvidence(ctx, inputs.Store, base, result, "", inputs.MaxBytes)
			traceResult = result
			obs := buildScenarioTraceObservation(result)
			traceObs = &obs
		}()
	}
	if wantTopology {
		wg.Add(1)
		go func() {
			defer wg.Done()
			minutes := int((base.To - base.From) / 60)
			if minutes < 1 {
				minutes = 1
			}
			if minutes > 1440 {
				minutes = 1440
			}
			appID := strings.TrimSpace(alert.ApplicationID)
			if strings.HasPrefix(appID, "cloud-") {
				appID = ""
			}
			var result *TopologyGetResult
			if base.AccountID == "" {
				result = &TopologyGetResult{Status: EvidenceStatusSkipped, Reason: "no_account"}
			} else {
				var err error
				result, err = inputs.Topology.Get(ctx, userID, TopologyGetQuery{
					AccountID: base.AccountID, ApplicationID: appID, Minutes: minutes,
				})
				if err != nil {
					logger.From(ctx).Warn("scenario topology evidence failed", logger.Error(err))
					result = &TopologyGetResult{Status: EvidenceStatusError, Reason: "topology query failed"}
				}
			}
			if result != nil && result.Status == "" {
				result.Status = EvidenceStatusOK
			}
			topologyResult = result
			obs := buildScenarioTopologyObservation(result, minutes, base.AccountID, appID)
			topologyObs = &obs
		}()
	}
	wg.Wait()

	out.AppLog, out.Trace, out.Topology = logResult, traceResult, topologyResult
	if logObs != nil {
		out.Observations = append(out.Observations, *logObs)
	}
	if traceObs != nil {
		out.Observations = append(out.Observations, *traceObs)
	}
	if topologyObs != nil {
		out.Observations = append(out.Observations, *topologyObs)
	}
	if logResult != nil && logResult.EvidenceID != "" {
		out.Envelopes = append(out.Envelopes, envelopesFromScenarioApplicationLog(logResult)...)
	}
	if traceResult != nil && traceResult.EvidenceID != "" {
		out.Envelopes = append(out.Envelopes, envelopesFromScenarioTrace(traceResult)...)
	}
	if topologyResult != nil && topologyResult.EvidenceID != "" && topologyResult.Status == EvidenceStatusOK {
		out.Envelopes = append(out.Envelopes, envelopesFromScenarioTopology(topologyResult, alert, base)...)
	}
	return out
}

func authorizeScenarioObservabilityTool(ctx context.Context, authorizer func(ctx context.Context, toolCode string) (bool, string, string), toolCode string) (bool, string, string) {
	if authorizer == nil {
		return true, "", ""
	}
	return authorizer(ctx, toolCode)
}

func scenarioObservabilityBaseQuery(alert *AlertContext) PostgresEvidenceQuery {
	if alert == nil {
		return PostgresEvidenceQuery{}
	}
	labels := alert.Labels
	accountID := strings.TrimSpace(labels["account_id"])
	region := strings.TrimSpace(labels["region"])
	projectID := strings.TrimSpace(labels["project_id"])
	cloudResourceID := strings.TrimSpace(labels["cloud_resource_id"])
	resourceID := strings.TrimSpace(alert.ResourceID)
	if resourceID == "" {
		resourceID = cloudResourceID
	}
	from, to := evidenceTimeWindow(alert)
	return PostgresEvidenceQuery{
		AccountID: accountID, Region: region, ProjectID: projectID,
		ResourceID: resourceID, InstanceID: cloudResourceID,
		From: from, To: to,
		AppLogHints: scenarioApplicationLogSearchHints(alert),
	}
}

func resolveScenarioServiceCandidates(
	ctx context.Context,
	userID string,
	alert *AlertContext,
	resolver ApplicationLogServiceResolver,
) ([]string, map[string]string, map[string]string, []string) {
	sources := map[string]string{}
	trust := map[string]string{}
	limitations := []string{}
	var candidates []string
	if resolver != nil && alert != nil {
		labels := alert.Labels
		q := ApplicationLogServiceResolveQuery{
			CloudResourceID:   strings.TrimSpace(labels["cloud_resource_id"]),
			AccountID:         strings.TrimSpace(labels["account_id"]),
			Region:            strings.TrimSpace(labels["region"]),
			CloudResourceType: strings.ToLower(strings.TrimSpace(alert.ResourceType)),
			ApplicationID:     strings.TrimSpace(alert.ApplicationID),
		}
		if q.ApplicationID == "" || strings.HasPrefix(q.ApplicationID, "cloud-") {
			q.ApplicationID = ""
		}
		if (q.CloudResourceID != "" && q.AccountID != "") || q.ApplicationID != "" {
			resolved, err := resolver.ResolveServiceCandidates(ctx, userID, q)
			if err != nil {
				limitations = append(limitations, "cmdb_service_resolution_unavailable")
			} else if resolved != nil {
				candidates = append(candidates, resolved.ServiceCandidates...)
				for name, source := range resolved.CandidateSources {
					sources[name] = source
				}
				for name, level := range resolved.CandidateTrustLevels {
					trust[name] = level
				}
				limitations = append(limitations, resolved.Limitations...)
			}
		}
	}
	if alert != nil {
		if appName := strings.TrimSpace(alert.ApplicationName); appName != "" {
			candidates = append(candidates, appName)
			if _, exists := sources[appName]; !exists {
				sources[appName] = "alert_application_name"
			}
			if _, exists := trust[appName]; !exists {
				trust[appName] = "T2"
			}
		}
	}
	// 精确去重并限长，保持确定性顺序。
	seen := map[string]bool{}
	merged := make([]string, 0, len(candidates))
	for _, raw := range candidates {
		name := strings.TrimSpace(raw)
		if name == "" || seen[name] {
			continue
		}
		if len(merged) >= 8 {
			limitations = append(limitations, "service_candidates_truncated")
			break
		}
		seen[name] = true
		merged = append(merged, name)
	}
	includedSources := map[string]string{}
	includedTrust := map[string]string{}
	for _, name := range merged {
		if source, ok := sources[name]; ok {
			includedSources[name] = source
		}
		if level, ok := trust[name]; ok {
			includedTrust[name] = level
		}
	}
	return merged, includedSources, includedTrust, limitations
}

func scenarioHasUsableWorkloadScope(scopes []ApplicationLogWorkloadScope) bool {
	for _, scope := range scopes {
		if len(scope.ResourceAttributes()) > 0 || len(scope.PodResourceAttributes()) > 0 {
			return true
		}
	}
	return false
}

func scenarioWorkloadScopesFromPostgres(pg *PostgresEvidenceResult) []ApplicationLogWorkloadScope {
	if pg == nil || pg.WorkloadResolutionEvidence == nil {
		return nil
	}
	resolution := pg.WorkloadResolutionEvidence
	if resolution.Status != EvidenceStatusOK {
		return nil
	}
	seen := map[string]bool{}
	out := make([]ApplicationLogWorkloadScope, 0, 2)
	for _, item := range resolution.Resolutions {
		if len(out) >= 2 {
			break
		}
		if item.Ambiguous || item.Granularity != evidence.WorkloadGranularityWorkload {
			continue
		}
		scope := ApplicationLogWorkloadScope{
			Namespace: item.Namespace, WorkloadKind: item.WorkloadKind,
			WorkloadName: item.WorkloadName, PodName: item.PodName,
		}
		if len(scope.ResourceAttributes()) == 0 && len(scope.PodResourceAttributes()) == 0 {
			continue
		}
		key := scope.Label()
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, scope)
	}
	return out
}

func buildScenarioApplicationLogObservation(result *ApplicationLogEvidenceResult) ChatObservation {
	status := result.Status
	if status == "" {
		status = EvidenceStatusOK
	}
	summary := fmt.Sprintf("应用日志证据 %s", status)
	if status == EvidenceStatusOK {
		summary = fmt.Sprintf("应用日志证据 ok（%d 条）", len(result.Entries))
	}
	obs := ChatObservation{
		ToolCode: chatToolLogsQuery, Allowed: true,
		Status: status, Reason: result.Reason, EvidenceID: result.EvidenceID,
		Summary: summary,
		Data: map[string]any{
			"status": status, "reason": result.Reason, "evidence_id": result.EvidenceID,
			"schema_version": result.SchemaVersion, "resource_id": result.ResourceID,
			"window_start": result.WindowStart, "window_end": result.WindowEnd,
			"collected_at": result.CollectedAt, "entries": result.Entries,
			"total": result.Total, "truncated": result.Truncated,
			"limitations": result.Limitations, "collection_errors": result.CollectionErrors,
			"query": result.Query, "purpose": "application_log",
		},
	}
	return obs
}

func buildScenarioTraceObservation(result *TraceEvidenceResult) ChatObservation {
	status := result.Status
	if status == "" {
		status = EvidenceStatusOK
	}
	summary := fmt.Sprintf("调用链证据 %s", status)
	if status == EvidenceStatusOK {
		summary = fmt.Sprintf("调用链证据 ok（%d 条 span）", len(result.Spans))
	}
	return ChatObservation{
		ToolCode: chatToolTraceQuery, Allowed: true,
		Status: status, Reason: result.Reason, EvidenceID: result.EvidenceID,
		Summary: summary,
		Data: map[string]any{
			"status": status, "reason": result.Reason, "evidence_id": result.EvidenceID,
			"schema_version": result.SchemaVersion, "resource_id": result.ResourceID,
			"window_start": result.WindowStart, "window_end": result.WindowEnd,
			"collected_at": result.CollectedAt, "spans": result.Spans,
			"truncated": result.Truncated, "limitations": result.Limitations,
			"collection_errors": result.CollectionErrors, "query": result.Query,
			"purpose": "trace",
		},
	}
}

func buildScenarioTopologyObservation(result *TopologyGetResult, minutes int, accountID, appID string) ChatObservation {
	status := EvidenceStatusOK
	reason := ""
	summary := "拓扑快照"
	data := map[string]any{"minutes": minutes, "account_id": accountID}
	if result != nil {
		if result.Status != "" {
			status = result.Status
		}
		reason = result.Reason
		data["nodes"] = result.Nodes
		data["edges"] = result.Edges
		data["truncated"] = result.Truncated
		if result.EvidenceID != "" {
			data["evidence_id"] = result.EvidenceID
		}
		if appID != "" {
			data["application_id"] = appID
		}
		if status == EvidenceStatusOK {
			summary = fmt.Sprintf("拓扑快照 %d 节点 %d 边", len(result.Nodes), len(result.Edges))
		} else {
			summary = "拓扑证据 " + status
		}
	} else {
		status = EvidenceStatusError
		reason = "empty topology result"
	}
	data["status"] = status
	data["reason"] = reason
	data["purpose"] = "topology"
	evidenceID := ""
	if result != nil {
		evidenceID = result.EvidenceID
	}
	return ChatObservation{
		ToolCode: chatToolTopologyGet, Allowed: true,
		Status: status, Reason: reason, EvidenceID: evidenceID,
		Summary: summary, Data: data,
	}
}

func envelopesFromScenarioApplicationLog(ev *ApplicationLogEvidenceResult) []EvidenceEnvelope {
	if ev == nil || ev.EvidenceID == "" {
		return nil
	}
	return []EvidenceEnvelope{{
		EvidenceID: ev.EvidenceID, Type: "application_log", Status: ev.Status,
		Subject: ev.ResourceID, WindowStart: ev.WindowStart, WindowEnd: ev.WindowEnd,
		CollectedAt: ev.CollectedAt, Payload: ev, Purpose: "application_log",
	}}
}

func envelopesFromScenarioTrace(ev *TraceEvidenceResult) []EvidenceEnvelope {
	if ev == nil || ev.EvidenceID == "" {
		return nil
	}
	return []EvidenceEnvelope{{
		EvidenceID: ev.EvidenceID, Type: "trace", Status: ev.Status,
		Subject: ev.ResourceID, WindowStart: ev.WindowStart, WindowEnd: ev.WindowEnd,
		CollectedAt: ev.CollectedAt, Payload: ev, Purpose: "trace",
	}}
}

func envelopesFromScenarioTopology(ev *TopologyGetResult, alert *AlertContext, base PostgresEvidenceQuery) []EvidenceEnvelope {
	if ev == nil || ev.EvidenceID == "" || ev.Status != EvidenceStatusOK {
		return nil
	}
	subject := ""
	if alert != nil {
		subject = alert.ResourceID
	}
	if subject == "" {
		subject = base.ResourceID
	}
	return []EvidenceEnvelope{{
		EvidenceID: ev.EvidenceID, Type: "topology", Status: ev.Status,
		Subject: subject, WindowStart: base.From, WindowEnd: base.To,
		Payload: ev, Purpose: "topology",
	}}
}
