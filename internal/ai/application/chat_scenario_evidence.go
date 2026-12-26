package application

import "context"

// Chat 首轮场景化自动预采：应用日志/调用链/拓扑，以及 rds_parameters/application_metrics。
// 采集门控统一由场景 EvidencePlan 判定；采集结果以观测 + 完整信封双写进入上下文。

func (s *ChatService) appendScenarioObservabilityEvidence(ctx context.Context, userID, sessionID, messageID string, alert *AlertContext, data *chatContextData) {
	if s == nil || alert == nil || data == nil {
		return
	}
	skipLog, skipTrace := false, false
	if pg := data.Postgres; pg != nil {
		skipLog = pg.ApplicationLogEvidence != nil
		skipTrace = pg.TraceEvidence != nil
	}
	result := collectScenarioObservabilityEvidence(ctx, userID, alert, scenarioObservabilityInputs{
		AppLogs: s.diagnosticAppLogs, Traces: s.diagnosticTraces, Topology: s.topologyGet,
		ServiceResolver: s.serviceResolver, Store: s.postgresStore, MaxBytes: s.postgresPayloadMaxBytes,
		WorkloadScopes: scenarioWorkloadScopesFromPostgres(data.Postgres),
		From:           data.AnalysisWindow.From, To: data.AnalysisWindow.To, Timezone: s.timezone,
		SkipAppLog: skipLog, SkipTrace: skipTrace,
		AuthorizeTool: func(ctx context.Context, toolCode string) (bool, string, string) {
			obs := s.checkTool(ctx, userID, toolCode)
			return obs.Allowed, obs.Mode, obs.Reason
		},
	})
	for _, env := range result.Envelopes {
		appendEvidenceEnvelope(data, env)
		appendObservabilityEvidenceReference(data, env.EvidenceID, scenarioEvidenceReferenceLabel(env.Type))
	}
	for _, obs := range result.Observations {
		s.appendToolResult(ctx, userID, sessionID, messageID, data, obs)
	}
}

func (s *ChatService) appendScenarioParameterEvidence(ctx context.Context, userID, sessionID, messageID string, alert *AlertContext, data *chatContextData) {
	if s == nil || alert == nil || data == nil {
		return
	}
	result := collectScenarioParameterEvidence(ctx, userID, alert, data.Postgres, scenarioParameterInputs{
		RDSParameters: s.rdsParameters, AppMetrics: s.diagnosticAppMetrics,
		Store: s.postgresStore, MaxBytes: s.postgresPayloadMaxBytes,
		From: data.AnalysisWindow.From, To: data.AnalysisWindow.To, Timezone: s.timezone,
		AuthorizeTool: func(ctx context.Context, toolCode string) (bool, string, string) {
			obs := s.checkTool(ctx, userID, toolCode)
			return obs.Allowed, obs.Mode, obs.Reason
		},
	})
	for _, env := range result.Envelopes {
		appendEvidenceEnvelope(data, env)
		appendObservabilityEvidenceReference(data, env.EvidenceID, scenarioEvidenceReferenceLabel(env.Type))
	}
	for _, obs := range result.Observations {
		s.appendToolResult(ctx, userID, sessionID, messageID, data, obs)
	}
}

func (s *ChatService) appendScenarioCMDBTopologyEvidence(ctx context.Context, userID, sessionID, messageID string, alert *AlertContext, data *chatContextData) {
	if s == nil || alert == nil || data == nil {
		return
	}
	result := collectScenarioCMDBTopologyEvidence(ctx, userID, alert, scenarioCMDBTopologyInputs{
		Port: s.cmdbTopology, Store: s.cmdbTopologyStore, MaxBytes: s.evidencePayloadMaxBytes,
	})
	if result.Envelope != nil {
		appendEvidenceEnvelope(data, *result.Envelope)
		if result.Envelope.EvidenceID != "" {
			appendObservabilityEvidenceReference(data, result.Envelope.EvidenceID, scenarioEvidenceReferenceLabel(result.Envelope.Type))
		}
	}
	if result.Observation != nil {
		s.appendToolResult(ctx, userID, sessionID, messageID, data, *result.Observation)
	}
}

func (s *ChatService) appendScenarioELBBackendHealthEvidence(ctx context.Context, userID, sessionID, messageID string, alert *AlertContext, data *chatContextData) {
	if s == nil || alert == nil || data == nil {
		return
	}
	result := collectScenarioELBBackendHealthEvidence(ctx, userID, alert, scenarioELBBackendHealthInputs{
		Port: s.elbBackendHealth, Store: s.elbBackendHealthStore, MaxBytes: s.evidencePayloadMaxBytes,
	})
	if result.Envelope != nil {
		appendEvidenceEnvelope(data, *result.Envelope)
		if result.Envelope.EvidenceID != "" {
			appendObservabilityEvidenceReference(data, result.Envelope.EvidenceID, scenarioEvidenceReferenceLabel(result.Envelope.Type))
		}
	}
	if result.Observation != nil {
		s.appendToolResult(ctx, userID, sessionID, messageID, data, *result.Observation)
	}
}

func observationEvidenceType(toolCode string) string {
	if toolCode == evidenceToolCMDBTopology {
		return EvidenceTypeCMDBTopology
	}
	if toolCode == evidenceToolELBBackendHealth {
		return EvidenceTypeELBBackendHealth
	}
	if spec, ok := lookupChatTool(toolCode); ok && spec.EvidenceType != "" {
		return spec.EvidenceType
	}
	return toolCode
}

func scenarioEvidenceReferenceLabel(envType string) string {
	switch envType {
	case "application_log":
		return "应用日志证据"
	case "trace":
		return "调用链证据"
	case "topology":
		return "拓扑证据"
	case "cmdb_topology":
		return "CMDB 资源关系证据"
	case "elb_backend_health":
		return "ELB 后端健康明细证据"
	case "rds_parameters":
		return "RDS 参数证据"
	case "application_metrics":
		return "应用指标证据"
	default:
		return "观测证据"
	}
}
