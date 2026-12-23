package application

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/pkg/logger"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/google/uuid"
)

// ELB 后端健康明细证据（ELB 场景）：
// 读取云侧 ELB listener/pool/member 的 operating_status 与 reason，并由装配层结合 CMDB
// 补齐后端 ECS 的存在性/名称/用途；用于把“哪台后端异常、资源是否还在、用途是什么”
// 从推断变成有证据锚点的确定性事实。
const (
	EvidenceTypeELBBackendHealth    = "elb_backend_health"
	evidenceToolELBBackendHealth    = "evidence.elb_backend_health"
	elbBackendHealthDefaultMaxBytes = 32768
)

type ELBBackendHealthQuery struct {
	AlertID         string `json:"alert_id,omitempty"`
	ResourceID      string `json:"resource_id,omitempty"`
	CloudResourceID string `json:"cloud_resource_id,omitempty"`
	AccountID       string `json:"account_id,omitempty"`
	Region          string `json:"region,omitempty"`
	ProjectID       string `json:"project_id,omitempty"`
	PoolID          string `json:"pool_id,omitempty"`
}

type ELBBackendHealthPort interface {
	Collect(ctx context.Context, userID string, q ELBBackendHealthQuery) (*evidence.ELBBackendHealthResult, error)
}

type ELBBackendHealthEvidenceStore interface {
	SaveELBBackendHealth(ctx context.Context, query ELBBackendHealthQuery, result *evidence.ELBBackendHealthResult) error
}

type scenarioELBBackendHealthInputs struct {
	Port     ELBBackendHealthPort
	Store    ELBBackendHealthEvidenceStore
	MaxBytes int
}

type scenarioELBBackendHealthResult struct {
	Health      *evidence.ELBBackendHealthResult
	Observation *ChatObservation
	Envelope    *EvidenceEnvelope
}

func elbBackendHealthQueryFromAlert(alert *AlertContext) ELBBackendHealthQuery {
	if alert == nil {
		return ELBBackendHealthQuery{}
	}
	labels := alert.Labels
	cloudResourceID := firstNonEmptyString(
		strings.TrimSpace(labels["cloud_resource_id"]),
		strings.TrimSpace(labels["lbaas_instance_id"]),
	)
	poolID := firstNonEmptyString(strings.TrimSpace(labels["lbaas_pool_id"]), strings.TrimSpace(labels["pool_id"]))
	return ELBBackendHealthQuery{
		AlertID: alert.ID, ResourceID: strings.TrimSpace(alert.ResourceID),
		CloudResourceID: cloudResourceID,
		AccountID:       strings.TrimSpace(labels["account_id"]),
		Region:          strings.TrimSpace(labels["region"]),
		ProjectID:       strings.TrimSpace(labels["project_id"]),
		PoolID:          poolID,
	}
}

func collectScenarioELBBackendHealthEvidence(ctx context.Context, userID string, alert *AlertContext, inputs scenarioELBBackendHealthInputs) scenarioELBBackendHealthResult {
	var out scenarioELBBackendHealthResult
	if alert == nil || inputs.Port == nil || !scenarioDeclaresEvidenceType(alert, EvidenceTypeELBBackendHealth) {
		return out
	}
	query := elbBackendHealthQueryFromAlert(alert)
	result, err := inputs.Port.Collect(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("scenario elb backend health evidence failed", logger.String("alert_id", alert.ID), logger.Error(err))
		result = &evidence.ELBBackendHealthResult{Status: EvidenceStatusError, Reason: "elb backend health query failed"}
	}
	result = finalizeELBBackendHealthEvidence(ctx, inputs.Store, query, result, inputs.MaxBytes)
	out.Health = result
	obs := buildELBBackendHealthObservation(result)
	out.Observation = &obs
	env := EvidenceEnvelope{
		Type: EvidenceTypeELBBackendHealth, Purpose: EvidenceTypeELBBackendHealth,
		Subject: result.ResourceID, Status: result.Status, Payload: result, CollectedAt: result.CollectedAt,
	}
	if result.EvidenceID != "" {
		env.EvidenceID = result.EvidenceID
	}
	out.Envelope = &env
	return out
}

func finalizeELBBackendHealthEvidence(ctx context.Context, store ELBBackendHealthEvidenceStore, query ELBBackendHealthQuery, in *evidence.ELBBackendHealthResult, maxBytes int) *evidence.ELBBackendHealthResult {
	if in == nil {
		return &evidence.ELBBackendHealthResult{Status: EvidenceStatusError, Reason: "empty elb backend health result", Backends: []evidence.ELBBackendHealthMember{}}
	}
	out := *in
	out.Backends = append([]evidence.ELBBackendHealthMember(nil), in.Backends...)
	out.Limitations = append([]string(nil), in.Limitations...)
	if out.SchemaVersion == "" {
		out.SchemaVersion = evidence.ELBBackendHealthSchemaV1
	}
	if out.Status == "" {
		out.Status = EvidenceStatusOK
	}
	if out.CollectedAt == 0 {
		out.CollectedAt = time.Now().Unix()
	}
	if out.TraceID == "" {
		out.TraceID = httpx.TraceIDFromCtx(ctx)
	}
	if out.ResourceID == "" {
		out.ResourceID = query.ResourceID
	}
	if out.CloudResourceID == "" {
		out.CloudResourceID = query.CloudResourceID
	}
	if out.Status != EvidenceStatusOK {
		out.EvidenceID = ""
		out.Backends = []evidence.ELBBackendHealthMember{}
		return &out
	}
	out.EvidenceID = "ev-" + uuid.NewString()
	if maxBytes <= 0 {
		maxBytes = elbBackendHealthDefaultMaxBytes
	}
	// 后端数量受 ELB 主机组规模约束；超长时保留异常后端并截断标注。
	if len(out.Backends) > 200 {
		out.Truncated = true
		out.Backends = out.Backends[:200]
		out.Limitations = append(out.Limitations, "elb_backend_list_truncated")
	}
	if store == nil {
		out.Status, out.Reason, out.EvidenceID = EvidenceStatusError, "elb_backend_health_snapshot_store_disabled", ""
		out.Backends = []evidence.ELBBackendHealthMember{}
		return &out
	}
	if err := store.SaveELBBackendHealth(ctx, query, &out); err != nil {
		logger.From(ctx).Warn("elb backend health evidence snapshot persist failed",
			logger.String("evidence_id", out.EvidenceID), logger.Error(err))
		out.Status, out.Reason, out.EvidenceID = EvidenceStatusError, "elb_backend_health_snapshot_persist_failed", ""
		out.Backends = []evidence.ELBBackendHealthMember{}
		return &out
	}
	return &out
}

func buildELBBackendHealthObservation(result *evidence.ELBBackendHealthResult) ChatObservation {
	if result == nil {
		return ChatObservation{ToolCode: evidenceToolELBBackendHealth, Allowed: true, Status: EvidenceStatusError, Reason: "empty elb backend health result", Summary: "ELB 后端健康证据为空"}
	}
	status := result.Status
	if status == "" {
		status = EvidenceStatusOK
	}
	summary := fmt.Sprintf("ELB 后端健康证据 %s", status)
	if status == EvidenceStatusOK {
		summary = fmt.Sprintf("ELB 后端健康证据 ok：主机组 %s 共 %d 个后端（正常 %d / 异常 %d / 未监控 %d / 未知 %d）",
			firstNonEmptyString(result.PoolName, result.PoolID, "未知主机组"), len(result.Backends),
			result.HealthyCount, result.UnhealthyCount, result.NoMonitorCount, result.UnknownCount)
		for _, b := range result.Backends {
			if b.Healthy {
				continue
			}
			target := firstNonEmptyString(b.ResourceName, b.InstanceID, b.Address, b.Name)
			summary += fmt.Sprintf("；异常后端 %s（%s:%d，状态 %s，原因 %s，资源状态 %s）",
				target, b.Address, b.ProtocolPort, firstNonEmptyString(b.OperatingStatus, "UNKNOWN"),
				firstNonEmptyString(b.ReasonCode, "未返回原因"), firstNonEmptyString(b.ResourceStatus, "未知"))
			break
		}
	}
	data := map[string]any{
		"status": status, "reason": result.Reason, "evidence_id": result.EvidenceID,
		"schema_version": result.SchemaVersion, "resource_id": result.ResourceID,
		"cloud_resource_id": result.CloudResourceID, "load_balancer_name": result.LoadBalancerName,
		"pool_id": result.PoolID, "pool_name": result.PoolName, "pool_protocol": result.PoolProtocol,
		"listener_id": result.ListenerID, "listener_name": result.ListenerName,
		"listener_protocol": result.ListenerProtocol, "listener_port": result.ListenerPort,
		"cluster_id": result.ClusterID, "service_id": result.ServiceID,
		"k8s_namespace": result.K8sNamespace, "k8s_service": result.K8sService,
		"backends": result.Backends, "healthy_count": result.HealthyCount,
		"unhealthy_count": result.UnhealthyCount, "no_monitor_count": result.NoMonitorCount,
		"unknown_count": result.UnknownCount, "truncated": result.Truncated,
		"limitations": result.Limitations, "collected_at": result.CollectedAt,
		"purpose": EvidenceTypeELBBackendHealth,
	}
	return ChatObservation{
		ToolCode: evidenceToolELBBackendHealth, Allowed: true, Status: status,
		Reason: result.Reason, EvidenceID: result.EvidenceID, Summary: summary, Data: data,
	}
}
