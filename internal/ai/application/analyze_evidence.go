package application

import (
	"context"

	"github.com/734965549/aiops/internal/ai/toolgateway"
)

// searchSimilarCases 检索相似案例并转成 payload 结构；未装配或失败时返回 skipped/error。
func (s *AnalyzeService) searchSimilarCases(ctx context.Context, userID string, alert *AlertContext, evidence *MetricEvidenceResult) ([]chatMemoryCase, string) {
	if s.memory == nil {
		return nil, MemoryStatusSkipped
	}
	result := s.memory.SearchSimilar(ctx, MemorySearchInput{
		UserID:   userID,
		Alert:    alert,
		Evidence: evidence,
		Context:  domainContextOf(alert),
	})
	return memoryPromptCases(result.Cases), result.Status
}

// collectMetricEvidence 在预算内收集指标证据；任何失败都降级为 evidence status，不中断分析。
func (s *AnalyzeService) collectMetricEvidence(ctx context.Context, userID string, alert *AlertContext) *MetricEvidenceResult {
	if s == nil || s.evidence == nil {
		return &MetricEvidenceResult{Status: EvidenceStatusSkipped, Reason: "collector_disabled"}
	}
	query, skip := deriveMetricEvidenceQuery(alert)
	if skip != "" {
		return &MetricEvidenceResult{Status: EvidenceStatusSkipped, Reason: skip}
	}
	result, err := s.evidence.Collect(ctx, userID, query)
	if err != nil {
		result = &MetricEvidenceResult{Status: EvidenceStatusError, Reason: "evidence collector failed"}
	}
	if result != nil && result.Purpose == "" {
		result.Purpose = EvidencePurposeAlertMetric
	}
	return finalizeMetricEvidence(ctx, s.evidenceSnapshots, query, result, evidenceSnapshotOptions{
		MaxBytes: s.evidencePayloadMaxBytes,
		Timezone: s.timezone,
	})
}

func (s *AnalyzeService) authorizePostgresActivity(ctx context.Context, userID string) (bool, string) {
	validator, ok := s.tools.(ChatToolGateway)
	if !ok {
		return false, "postgres tool authorization unavailable"
	}
	resp, err := validator.Validate(ctx, toolgateway.ToolRequest{
		UserID: userID, ToolCode: chatToolPostgresActivity,
		RequiredPermission: "app:ai.analysis:analyze", SkipDataScope: true,
	})
	if err != nil {
		return false, "postgres tool authorization failed"
	}
	if resp == nil || !resp.Allowed {
		return false, "postgres tool permission denied"
	}
	return true, ""
}

func (s *AnalyzeService) collectPostgresEvidence(ctx context.Context, userID string, alert *AlertContext, metricEvidence *MetricEvidenceResult) *PostgresEvidenceResult {
	if !scenarioDeclaresEvidenceType(alert, "postgres_activity") {
		return nil
	}
	if allowed, reason := s.authorizePostgresActivity(ctx, userID); !allowed {
		return &PostgresEvidenceResult{Status: EvidenceStatusPermissionDenied, Reason: reason}
	}
	query, skip := derivePostgresEvidenceQuery(alert, nil)
	if s.postgres == nil {
		return &PostgresEvidenceResult{Status: EvidenceStatusSkipped, Reason: "collector_disabled"}
	}
	if skip != "" {
		return finalizePostgresEvidence(ctx, s.postgresStore, query, &PostgresEvidenceResult{Status: EvidenceStatusSkipped, Reason: skip}, s.postgresPayloadMaxBytes)
	}
	result, err := s.postgres.Collect(ctx, userID, query)
	if err != nil {
		result = &PostgresEvidenceResult{Status: EvidenceStatusError, Reason: "postgres evidence collector failed"}
	}
	finalized := finalizePostgresEvidenceWithMetric(ctx, s.postgresStore, query, result, s.postgresPayloadMaxBytes, metricEvidence)
	recordObservedNetworkDependencies(ctx, s.networkDeps, query, finalized)
	return finalized
}
