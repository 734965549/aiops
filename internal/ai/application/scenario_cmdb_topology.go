package application

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/pkg/logger"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/google/uuid"
)

type scenarioCMDBTopologyInputs struct {
	Port     CMDBTopologyPort
	Store    CMDBTopologyEvidenceStore
	MaxBytes int
}

type scenarioCMDBTopologyResult struct {
	Topology    *CMDBTopologyResult
	Observation *ChatObservation
	Envelope    *EvidenceEnvelope
}

// collectScenarioCMDBTopologyEvidence 按场景 EvidencePlan 声明注入 CMDB 资源关系证据。
// 所有场景共用同一读取面：告警锚点资源/应用 → 一跳 CMDB 关系（T1+，排除 T0）。
func collectScenarioCMDBTopologyEvidence(ctx context.Context, userID string, alert *AlertContext, inputs scenarioCMDBTopologyInputs) scenarioCMDBTopologyResult {
	var out scenarioCMDBTopologyResult
	if alert == nil || inputs.Port == nil || !scenarioDeclaresEvidenceType(alert, EvidenceTypeCMDBTopology) {
		return out
	}
	query := cmdbTopologyQueryFromAlert(alert)
	result, err := inputs.Port.Get(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("scenario cmdb topology evidence failed", logger.String("alert_id", alert.ID), logger.Error(err))
		result = &CMDBTopologyResult{Status: EvidenceStatusError, Reason: "cmdb topology query failed"}
	}
	result = finalizeCMDBTopologyEvidence(ctx, inputs.Store, query, result, inputs.MaxBytes)
	out.Topology = result
	obs := buildScenarioCMDBTopologyObservation(result)
	out.Observation = &obs
	env := EvidenceEnvelope{
		Type: EvidenceTypeCMDBTopology, Purpose: EvidenceTypeCMDBTopology,
		Subject: result.AnchorResourceID, Status: result.Status, Payload: result,
		CollectedAt: result.CollectedAt,
	}
	if result.EvidenceID != "" {
		env.EvidenceID = result.EvidenceID
	}
	out.Envelope = &env
	return out
}

func cmdbTopologyQueryFromAlert(alert *AlertContext) CMDBTopologyQuery {
	labels := alert.Labels
	cloudResourceID := strings.TrimSpace(labels["cloud_resource_id"])
	accountID := strings.TrimSpace(labels["account_id"])
	region := strings.TrimSpace(labels["region"])
	cloudType := strings.TrimSpace(labels["cloud_resource_type"])
	if cloudType == "" {
		cloudType = strings.TrimSpace(alert.ResourceType)
	}
	appID := strings.TrimSpace(alert.ApplicationID)
	if strings.HasPrefix(appID, "cloud-") {
		appID = ""
	}
	return CMDBTopologyQuery{
		ResourceID:      strings.TrimSpace(alert.ResourceID),
		CloudResourceID: cloudResourceID, AccountID: accountID, Region: region,
		CloudResourceType: strings.ToLower(cloudType), ApplicationID: appID,
		MaxNodes: cmdbTopologyDefaultMaxNodes, MaxEdges: cmdbTopologyDefaultMaxEdges,
	}
}

func finalizeCMDBTopologyEvidence(ctx context.Context, store CMDBTopologyEvidenceStore, query CMDBTopologyQuery, in *CMDBTopologyResult, maxBytes int) *CMDBTopologyResult {
	if in == nil {
		return &CMDBTopologyResult{Status: EvidenceStatusError, Reason: "empty cmdb topology result", Nodes: []CMDBTopologyNode{}, Edges: []CMDBTopologyEdge{}}
	}
	out := *in
	out.Nodes = append([]CMDBTopologyNode(nil), in.Nodes...)
	out.Edges = append([]CMDBTopologyEdge(nil), in.Edges...)
	out.Limitations = append([]string(nil), in.Limitations...)
	if out.SchemaVersion == "" {
		out.SchemaVersion = CMDBTopologyEvidenceSchemaV1
	}
	if out.TraceID == "" {
		out.TraceID = httpx.TraceIDFromCtx(ctx)
	}
	if out.Status == "" {
		out.Status = EvidenceStatusOK
	}
	if out.CollectedAt == 0 {
		out.CollectedAt = time.Now().Unix()
	}
	if out.Status != EvidenceStatusOK {
		out.EvidenceID, out.Nodes, out.Edges = "", []CMDBTopologyNode{}, []CMDBTopologyEdge{}
		return &out
	}
	out.EvidenceID = "ev-" + uuid.NewString()
	out = capCMDBTopologyEvidence(&out, maxBytes)
	if store == nil {
		return failCMDBTopologyEvidence(&out, "cmdb_topology_snapshot_store_disabled")
	}
	if err := store.SaveCMDBTopology(ctx, query, &out); err != nil {
		logger.From(ctx).Warn("cmdb topology evidence snapshot persist failed",
			logger.String("evidence_id", out.EvidenceID), logger.Error(err))
		return failCMDBTopologyEvidence(&out, "cmdb_topology_snapshot_persist_failed")
	}
	return &out
}

func capCMDBTopologyEvidence(evidence *CMDBTopologyResult, maxBytes int) CMDBTopologyResult {
	if maxBytes <= 0 {
		maxBytes = maxEvidencePayloadBytes
	}
	if raw, err := json.Marshal(evidence); err == nil && len(raw) <= maxBytes {
		return *evidence
	}
	trimmed := *evidence
	trimmed.Truncated = true
	trimmed.Limitations = append(trimmed.Limitations, "cmdb_topology_truncated")
	for len(trimmed.Edges) > 0 {
		trimmed.Edges = trimmed.Edges[:len(trimmed.Edges)-1]
		if raw, err := json.Marshal(&trimmed); err == nil && len(raw) <= maxBytes {
			return trimmed
		}
	}
	for len(trimmed.Nodes) > 1 {
		trimmed.Nodes = trimmed.Nodes[:len(trimmed.Nodes)-1]
		if raw, err := json.Marshal(&trimmed); err == nil && len(raw) <= maxBytes {
			return trimmed
		}
	}
	return trimmed
}

func failCMDBTopologyEvidence(evidence *CMDBTopologyResult, reason string) *CMDBTopologyResult {
	evidence.Status, evidence.Reason = EvidenceStatusError, reason
	evidence.EvidenceID = ""
	evidence.Nodes, evidence.Edges = []CMDBTopologyNode{}, []CMDBTopologyEdge{}
	return evidence
}

func buildScenarioCMDBTopologyObservation(result *CMDBTopologyResult) ChatObservation {
	if result == nil {
		return ChatObservation{ToolCode: evidenceToolCMDBTopology, Allowed: true, Status: EvidenceStatusError, Reason: "empty cmdb topology result", Summary: "CMDB 拓扑证据为空"}
	}
	status := result.Status
	if status == "" {
		status = EvidenceStatusOK
	}
	summary := fmt.Sprintf("CMDB 拓扑证据 %s", status)
	if status == EvidenceStatusOK {
		summary = fmt.Sprintf("CMDB 拓扑证据 ok（%d 节点 %d 边）", len(result.Nodes), len(result.Edges))
	}
	data := map[string]any{
		"status": status, "reason": result.Reason, "evidence_id": result.EvidenceID,
		"schema_version": result.SchemaVersion, "anchor_resource_id": result.AnchorResourceID,
		"anchor_application_id": result.AnchorApplicationID, "nodes": result.Nodes,
		"edges": result.Edges, "truncated": result.Truncated, "limitations": result.Limitations,
		"excluded_hypothesis_edges": result.ExcludedHypothesisEdges,
		"collected_at":              result.CollectedAt, "resource_id": result.AnchorResourceID,
		"purpose": EvidenceTypeCMDBTopology,
	}
	return ChatObservation{
		ToolCode: evidenceToolCMDBTopology, Allowed: true, Status: status,
		Reason: result.Reason, EvidenceID: result.EvidenceID, Summary: summary, Data: data,
	}
}
