package application

import (
	"context"
	"fmt"

	"github.com/734965549/aiops/pkg/logger"
)

// 只读直连证据回流（P2-2）：诊断时读取告警触发链已落库的直连证据。
// 回流语义：证据是实例级告警时刻现场，按实例坐标取最新一条（跨告警复用与
// 实例频率闸门同一语义）；读取走 LoadEvidenceForInternalReuse 账号级数据范围校验。

// PostgresDirectEvidenceView 回流视图：证据缺席时携带凭据登记状态供覆盖度区分缺口原因。
type PostgresDirectEvidenceView struct {
	Evidence             *PostgresHeldLocksEvidenceResult
	CredentialRegistered bool
}

// PostgresDirectEvidenceLoader 直连证据读取端口（observability infra 实现）。
// instanceID 是云实例坐标（与快照 cloud_resource_id 一致）；未找到返回 Evidence=nil。
type PostgresDirectEvidenceLoader interface {
	LoadLatest(ctx context.Context, userID, accountID, instanceID string) (*PostgresDirectEvidenceView, error)
}

// appendPostgresHeldLocksContext 把直连证据接入诊断上下文（chat/analyze 共用）：
//   - 证据命中：信封 status=ok + evidence_id，payload 携带行数据；
//   - 证据缺席但凭据已登记：信封 status=skipped 内存信封（无 evidence_id），
//     limitation 如实记 evidence_not_collected（采集未发生/失败/频率受限无法区分时的诚实口径）；
//   - 凭据未登记：内存信封 limitation=db_direct_credential_not_configured——
//     缺口码驱动整改清单，不进 collection_errors 噪声；
//   - 加载器未装配（功能关闭）：什么都不追加，覆盖度如实 optional_missing。
//
// 返回是否找到真实证据（ok 且已落库）。
func appendPostgresHeldLocksContext(ctx context.Context, loader PostgresDirectEvidenceLoader, userID string, alert *AlertContext, data *chatContextData) bool {
	if loader == nil || data == nil || !scenarioDeclaresEvidenceType(alert, "postgres_activity") {
		return false
	}
	query, skip := derivePostgresEvidenceQuery(alert, nil)
	if skip != "" {
		return false
	}
	view, err := loader.LoadLatest(ctx, userID, query.AccountID, query.InstanceID)
	if err != nil {
		logger.From(ctx).Warn("postgres direct evidence loadback failed", logger.Error(err))
		return false
	}
	if view == nil {
		return false
	}
	if view.Evidence != nil && view.Evidence.Status == EvidenceStatusOK && view.Evidence.EvidenceID != "" {
		evidence := view.Evidence
		appendEvidenceEnvelope(data, EvidenceEnvelope{
			EvidenceID: evidence.EvidenceID, Type: "postgres_held_locks",
			Subject:     firstNonEmptyString(evidence.ResourceID, query.InstanceID),
			WindowStart: evidence.WindowStart, WindowEnd: evidence.WindowEnd,
			CollectedAt: evidence.CollectedAt, Status: evidence.Status, Payload: evidence,
		})
		appendObservabilityEvidenceReference(data, evidence.EvidenceID, "PostgreSQL 直连持锁证据 "+evidence.EvidenceID)
		return true
	}
	// 证据缺席：内存信封如实表达缺口原因（不伪装成已覆盖，也不进 collection_errors）。
	missing := &PostgresHeldLocksEvidenceResult{
		Status:        EvidenceStatusSkipped,
		SchemaVersion: PostgresHeldLocksSchemaV1,
		InstanceID:    query.InstanceID,
	}
	if view.CredentialRegistered {
		missing.Reason = "no collected direct evidence for instance"
		missing.Limitations = append(missing.Limitations, "evidence_not_collected")
	} else {
		missing.Reason = "no direct credential registered for instance"
		missing.Limitations = append(missing.Limitations, "db_direct_credential_not_configured")
	}
	appendEvidenceEnvelope(data, EvidenceEnvelope{
		Type: "postgres_held_locks", Subject: query.InstanceID,
		Status: missing.Status, Payload: missing,
	})
	return false
}

// buildPostgresHeldLocksObservation 直连证据观测（chat 路径模型可见性）：
// ok 证据携带行数据（已脱敏哈希/白名单对象名），缺席如实呈现缺口原因。
func buildPostgresHeldLocksObservation(data *chatContextData) *ChatObservation {
	if data == nil {
		return nil
	}
	for _, env := range data.EvidenceItems {
		if env.Type != "postgres_held_locks" {
			continue
		}
		result, ok := env.Payload.(*PostgresHeldLocksEvidenceResult)
		if !ok || result == nil {
			return nil
		}
		summary := fmt.Sprintf("PostgreSQL 直连持锁证据 %s（%d 持锁行 / %d xid 行 / %d 账号统计行）",
			result.Status, len(result.HeldLocks), len(result.XactXIDs), len(result.StatementsByUser))
		if result.Status != EvidenceStatusOK {
			summary = fmt.Sprintf("PostgreSQL 直连持锁证据 %s（%s）", result.Status, result.Reason)
		}
		return &ChatObservation{
			ToolCode: "postgres.held_locks.context", Allowed: true,
			Status: result.Status, Reason: result.Reason, EvidenceID: result.EvidenceID,
			Summary: summary,
			Data: map[string]any{
				"status": result.Status, "reason": result.Reason, "evidence_id": result.EvidenceID,
				"schema_version": result.SchemaVersion, "instance_id": result.InstanceID,
				"collected_at": result.CollectedAt, "templates_executed": result.TemplatesExecuted,
				"held_locks": result.HeldLocks, "xact_xids": result.XactXIDs,
				"statements_by_user": result.StatementsByUser,
				"limitations":        result.Limitations,
				"time_note":          "直连证据是告警触发时刻的实例内现场（采集时刻见 collected_at）；账号为 u: 前缀哈希、对象名按白名单脱敏，不含 SQL 文本。",
			},
		}
	}
	return nil
}

// postgresHeldLocksEnvelopePresent 判断上下文中是否已有直连证据信封（含内存缺口信封）。
func postgresHeldLocksEnvelopePresent(data *chatContextData) bool {
	if data == nil {
		return false
	}
	for _, env := range data.EvidenceItems {
		if env.Type == "postgres_held_locks" {
			return true
		}
	}
	return false
}
