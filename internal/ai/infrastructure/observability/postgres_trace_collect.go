package observability

import (
	"context"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
)

// appEvidenceRetrievalInputs 是应用侧证据（日志 P1-4a / 调用链 P1-4b）共享的检索输入：
// 服务候选（CMDB + 会话自报合并）、工作负载锚定范围与时间锚点在一次诊断内只派生一次，
// 两个采集器按同一口径检索，避免 CMDB 重复解析与口径漂移。
type appEvidenceRetrievalInputs struct {
	candidates            []string
	candidateSources      map[string]string
	candidateTrustLevels  map[string]string
	resolutionLimitations []string
	anchors               []aiapp.ApplicationLogAnchor
	anchorWindowSeconds   int
	scopes                []aiapp.ApplicationLogWorkloadScope
}

// deriveAppEvidenceRetrievalInputs 派生应用侧检索输入：候选合并/来源/信任级别标注口径与
// 原应用日志链路逐字节一致；锚点只在场景给出检索提示时派生（无提示保持旧整窗行为）。
func (c *PostgresCollector) deriveAppEvidenceRetrievalInputs(queryCtx context.Context, userID string, out *aiapp.PostgresEvidenceResult, q aiapp.PostgresEvidenceQuery) appEvidenceRetrievalInputs {
	inputs := appEvidenceRetrievalInputs{}
	sessionCandidates := deriveApplicationLogServiceCandidates(out)
	resolvedCandidates, candidateSources, candidateTrustLevels, resolutionLimitations := c.resolveApplicationLogServiceCandidates(queryCtx, userID, q)
	candidates, truncated := mergeApplicationLogCandidates(resolvedCandidates, sessionCandidates, applicationLogMaxCandidates)
	if truncated {
		resolutionLimitations = append(resolutionLimitations, "service_candidates_truncated")
	}
	for _, name := range sessionCandidates {
		if _, exists := candidateSources[name]; !exists {
			candidateSources[name] = "session_application_name"
		}
	}
	includedSources := make(map[string]string, len(candidates))
	for _, name := range candidates {
		if source, exists := candidateSources[name]; exists {
			includedSources[name] = source
		}
	}
	inputs.candidateSources = includedSources
	// 会话自报候选（session_application_name）没有 CMDB 边，按决策 1 属 T1 单源自报。
	includedTrust := make(map[string]string, len(candidates))
	for _, name := range candidates {
		if level, exists := candidateTrustLevels[name]; exists {
			includedTrust[name] = level
		} else {
			includedTrust[name] = "T1"
		}
	}
	inputs.candidates = candidates
	inputs.candidateTrustLevels = includedTrust
	inputs.resolutionLimitations = resolutionLimitations
	anchors, hints := applicationLogSearchPlan(out, q)
	inputs.anchors = anchors
	inputs.anchorWindowSeconds = hints.AnchorWindowSeconds
	inputs.scopes = deriveApplicationLogWorkloadScopes(out.WorkloadResolutionEvidence)
	return inputs
}

// collectTraceEvidence 采集事务开启时刻的调用链证据（证据完备性 P1-4b，厂商中立）。
// 与日志同一可选证据语义：端口未配置时证据缺席（nil），由覆盖度评估统一表达；
// 无候选且无可用工作负载范围时 skipped 并如实记录原因。
func (c *PostgresCollector) collectTraceEvidence(queryCtx context.Context, userID string, q aiapp.PostgresEvidenceQuery, inputs appEvidenceRetrievalInputs) *aiapp.TraceEvidenceResult {
	if c.traces == nil {
		return nil
	}
	if len(inputs.candidates) == 0 && !hasUsableWorkloadScope(inputs.scopes) {
		return &aiapp.TraceEvidenceResult{
			Status: aiapp.EvidenceStatusSkipped, SchemaVersion: aiapp.TraceEvidenceSchemaV1,
			Reason:           "no service candidates or workload scopes from cmdb or history sessions",
			Limitations:      append([]string(nil), inputs.resolutionLimitations...),
			CollectionSource: traceCollectionSource,
		}
	}
	result, err := c.traces.CollectTraces(queryCtx, userID, aiapp.TraceEvidenceCollectQuery{
		AccountID: q.AccountID, Region: q.Region, InstanceID: q.InstanceID, ResourceID: q.ResourceID,
		From: q.From, To: q.To,
		Anchors: inputs.anchors, AnchorWindowSeconds: inputs.anchorWindowSeconds,
		ServiceCandidates: inputs.candidates, ServiceCandidateSources: inputs.candidateSources,
		WorkloadScopes: inputs.scopes, ResolutionLimitations: inputs.resolutionLimitations,
	})
	if err != nil {
		return &aiapp.TraceEvidenceResult{
			Status: aiapp.EvidenceStatusError, SchemaVersion: aiapp.TraceEvidenceSchemaV1,
			Reason:           "trace collector failed",
			CollectionSource: traceCollectionSource,
		}
	}
	if result == nil {
		return nil
	}
	enrichTraceEvidenceMetadata(result, q)
	return result
}

// enrichTraceEvidenceMetadata 回填快照元数据；evidence_id 由 finalizer 统一分配。
func enrichTraceEvidenceMetadata(result *aiapp.TraceEvidenceResult, q aiapp.PostgresEvidenceQuery) {
	if result.SchemaVersion == "" {
		result.SchemaVersion = aiapp.TraceEvidenceSchemaV1
	}
	if result.WindowStart == 0 {
		result.WindowStart = q.From
	}
	if result.WindowEnd == 0 {
		result.WindowEnd = q.To
	}
	if result.CollectedAt == 0 {
		result.CollectedAt = time.Now().Unix()
	}
	if result.ResourceID == "" {
		result.ResourceID = q.ResourceID
	}
	if result.InstanceID == "" {
		result.InstanceID = q.InstanceID
	}
	if result.CollectionSource == "" {
		result.CollectionSource = traceCollectionSource
	}
	if result.OriginalCount == 0 {
		result.OriginalCount = len(result.Spans)
	}
	result.RetainedCount = len(result.Spans)
}
