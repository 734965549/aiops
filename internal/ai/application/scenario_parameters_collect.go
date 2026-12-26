package application

import (
	"context"
	"fmt"
	"sync"

	"github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/pkg/logger"
)

// 场景化参数/应用指标自动预采：rds_parameters 与 application_metrics 在场景
// EvidencePlan 声明时由 analyze-alert 一次性链路与 Chat 首轮同源采集。
// 应用指标必须锚定已落库/已解析的无歧义工作负载（workload_resolution 证据），
// 无工作负载范围时保持缺失，不猜测工作负载或指标。

var scenarioAutoApplicationMetrics = []string{
	"hikaricp_connections_active",
	"hikaricp_connections_pending",
	"hikaricp_connections_max",
	"druid_connections_active",
	"jvm_threads_live_threads",
}

type scenarioParameterInputs struct {
	RDSParameters RDSParametersPort
	AppMetrics    ApplicationMetricsEvidencePort
	Store         PostgresEvidenceStore
	MaxBytes      int
	From          int64
	To            int64
	Timezone      string
	AuthorizeTool func(ctx context.Context, toolCode string) (allowed bool, mode, reason string)
}

type scenarioParameterResult struct {
	RDSParameters *RDSParametersEvidenceResult
	AppMetrics    []*ApplicationMetricsEvidenceResult
	Observations  []ChatObservation
	Envelopes     []EvidenceEnvelope
}

func collectScenarioParameterEvidence(
	ctx context.Context,
	userID string,
	alert *AlertContext,
	postgres *PostgresEvidenceResult,
	inputs scenarioParameterInputs,
) scenarioParameterResult {
	var out scenarioParameterResult
	if alert == nil {
		return out
	}
	base := scenarioObservabilityBaseQuery(alert)
	if inputs.From > 0 && inputs.To > inputs.From {
		base.From, base.To = inputs.From, inputs.To
	}
	wantParams := inputs.RDSParameters != nil && scenarioDeclaresEvidenceType(alert, "rds_parameters")
	wantAppMetrics := inputs.AppMetrics != nil && scenarioDeclaresEvidenceType(alert, "application_metrics")

	if wantParams {
		if allowed, mode, reason := authorizeScenarioObservabilityTool(ctx, inputs.AuthorizeTool, chatToolRDSParametersQuery); !allowed {
			out.Observations = append(out.Observations, ChatObservation{
				ToolCode: chatToolRDSParametersQuery, Allowed: false, Mode: mode, Status: "denied", Reason: reason,
			})
		} else {
			query, status, reason := buildRDSParametersQuery(alert, nil, map[string]any{}, inputs.Timezone)
			var result *RDSParametersEvidenceResult
			if status != "" {
				result = &RDSParametersEvidenceResult{Status: status, Reason: reason}
			} else {
				var err error
				result, err = inputs.RDSParameters.Query(ctx, userID, query)
				if err != nil {
					logger.From(ctx).Warn("scenario rds parameters evidence failed", logger.Error(err))
					result = &RDSParametersEvidenceResult{Status: EvidenceStatusError, Reason: "rds parameters query failed"}
				}
			}
			result = finalizeRDSParametersEvidence(ctx, inputs.Store, base, result, inputs.MaxBytes)
			out.RDSParameters = result
			obs := buildScenarioRDSParametersObservation(result)
			out.Observations = append(out.Observations, obs)
			if result != nil && result.EvidenceID != "" {
				out.Envelopes = append(out.Envelopes, EvidenceEnvelope{
					EvidenceID: result.EvidenceID, Type: "rds_parameters", Status: result.Status,
					Subject: result.ResourceID, WindowStart: result.WindowStart, WindowEnd: result.WindowEnd,
					CollectedAt: result.CollectedAt, Payload: result, Purpose: "rds_parameters",
				})
			}
		}
	}
	if wantAppMetrics {
		if allowed, mode, reason := authorizeScenarioObservabilityTool(ctx, inputs.AuthorizeTool, chatToolAppMetricsQuery); !allowed {
			out.Observations = append(out.Observations, ChatObservation{
				ToolCode: chatToolAppMetricsQuery, Allowed: false, Mode: mode, Status: "denied", Reason: reason,
			})
		} else if scope, ok := scenarioWorkloadScopeForMetrics(postgres); ok {
			from, to := base.From, base.To
			if postgres != nil && postgres.WindowStart > 0 && postgres.WindowEnd > postgres.WindowStart {
				from, to = postgres.WindowStart, postgres.WindowEnd
			}
			results := make([]*ApplicationMetricsEvidenceResult, len(scenarioAutoApplicationMetrics))
			var wg sync.WaitGroup
			for i, metric := range scenarioAutoApplicationMetrics {
				wg.Add(1)
				go func(index int, metric string) {
					defer wg.Done()
					result, err := inputs.AppMetrics.CollectApplicationMetrics(ctx, userID, ApplicationMetricsCollectQuery{
						Metric: metric, WorkloadScope: scope, From: from, To: to, Aggregator: "average",
					})
					if err != nil {
						logger.From(ctx).Warn("scenario application metrics evidence failed",
							logger.String("metric", metric), logger.Error(err))
						result = &ApplicationMetricsEvidenceResult{Status: EvidenceStatusError, Reason: "application metrics query failed"}
					}
					results[index] = finalizeApplicationMetricsEvidence(ctx, inputs.Store, base, result, inputs.MaxBytes)
				}(i, metric)
			}
			wg.Wait()
			for _, result := range results {
				if result == nil {
					continue
				}
				out.AppMetrics = append(out.AppMetrics, result)
				out.Observations = append(out.Observations, buildScenarioApplicationMetricsObservation(result))
				if result.EvidenceID != "" {
					out.Envelopes = append(out.Envelopes, EvidenceEnvelope{
						EvidenceID: result.EvidenceID, Type: "application_metrics", Status: result.Status,
						Subject: result.ResourceID, WindowStart: result.WindowStart, WindowEnd: result.WindowEnd,
						CollectedAt: result.CollectedAt, Payload: result, Purpose: "application_metrics",
					})
				}
			}
		}
	}
	return out
}

func scenarioWorkloadScopeForMetrics(pg *PostgresEvidenceResult) (ApplicationLogWorkloadScope, bool) {
	if pg == nil || pg.WorkloadResolutionEvidence == nil || pg.WorkloadResolutionEvidence.Status != EvidenceStatusOK {
		return ApplicationLogWorkloadScope{}, false
	}
	for _, item := range pg.WorkloadResolutionEvidence.Resolutions {
		if item.Ambiguous || item.Granularity != evidence.WorkloadGranularityWorkload {
			continue
		}
		scope := ApplicationLogWorkloadScope{
			Namespace: item.Namespace, WorkloadKind: item.WorkloadKind,
			WorkloadName: item.WorkloadName, PodName: item.PodName,
		}
		if len(scope.ResourceAttributes()) == 0 {
			continue
		}
		return scope, true
	}
	return ApplicationLogWorkloadScope{}, false
}

func buildScenarioRDSParametersObservation(result *RDSParametersEvidenceResult) ChatObservation {
	if result == nil {
		return ChatObservation{ToolCode: chatToolRDSParametersQuery, Allowed: true, Status: EvidenceStatusError, Reason: "empty rds parameters result", Summary: "RDS 参数证据为空"}
	}
	status := result.Status
	if status == "" {
		status = EvidenceStatusOK
	}
	return ChatObservation{
		ToolCode: chatToolRDSParametersQuery, Allowed: true,
		Status: status, Reason: result.Reason, EvidenceID: result.EvidenceID,
		Summary: rdsParametersSummary(result),
		Data: map[string]any{
			"status": status, "reason": result.Reason, "evidence_id": result.EvidenceID,
			"schema_version": result.SchemaVersion, "instance_id": result.InstanceID,
			"collected_at":    result.CollectedAt,
			"requested_names": result.RequestedNames, "missing_names": result.MissingNames,
			"parameters": result.Parameters, "limitations": result.Limitations,
			"purpose": "rds_parameters",
		},
	}
}

func buildScenarioApplicationMetricsObservation(result *ApplicationMetricsEvidenceResult) ChatObservation {
	if result == nil {
		return ChatObservation{ToolCode: chatToolAppMetricsQuery, Allowed: true, Status: EvidenceStatusError, Reason: "empty application metrics result", Summary: "应用指标证据为空"}
	}
	status := result.Status
	if status == "" {
		status = EvidenceStatusOK
	}
	summary := fmt.Sprintf("应用指标证据 %s（指标 %s）", status, result.Metric)
	if status == EvidenceStatusOK {
		summary = fmt.Sprintf("应用指标证据 ok（指标 %s，%d 条序列）", result.Metric, len(result.Series))
	}
	return ChatObservation{
		ToolCode: chatToolAppMetricsQuery, Allowed: true,
		Status: status, Reason: result.Reason, EvidenceID: result.EvidenceID,
		Summary: summary,
		Data: map[string]any{
			"status": status, "reason": result.Reason, "evidence_id": result.EvidenceID,
			"schema_version": result.SchemaVersion, "resource_id": result.ResourceID,
			"window_start": result.WindowStart, "window_end": result.WindowEnd,
			"collected_at": result.CollectedAt, "metric": result.Metric,
			"series": result.Series, "limitations": result.Limitations,
			"truncated": result.Truncated, "matched_workload": workloadScopeLabel(result),
			"purpose": "application_metrics",
		},
	}
}

func workloadScopeLabel(result *ApplicationMetricsEvidenceResult) string {
	if result == nil {
		return ""
	}
	parts := []string{result.WorkloadNamespace, result.WorkloadKind, result.WorkloadName}
	out := ""
	for _, part := range parts {
		if part == "" {
			continue
		}
		if out != "" {
			out += "/"
		}
		out += part
	}
	return out
}
