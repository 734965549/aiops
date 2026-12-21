package application

import (
	"context"
	"errors"
	"strings"

	"github.com/734965549/aiops/internal/ai/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	httpx "github.com/734965549/aiops/pkg/transport/http"
)

const recollectCollectorPostgresActivity = "postgres_activity"

// RecollectEvidenceInput 是用户在回答页主动发起的一次补充采集。
type RecollectEvidenceInput struct {
	UserID    string
	SessionID string
	MessageID string
	Collector string
}

// RecollectEvidenceResult 返回采集状态和可用证据锚点；采集结果是 AI 查询补采，
// 只代表执行时刻附近的历史窗口，不能冒充告警发生时现场。
type RecollectEvidenceResult struct {
	Collector                    string   `json:"collector"`
	Status                       string   `json:"status"`
	Reason                       string   `json:"reason,omitempty"`
	EvidenceIDs                  []string `json:"evidence_ids,omitempty"`
	ActivityEvidenceID           string   `json:"activity_evidence_id,omitempty"`
	LockEvidenceID               string   `json:"lock_evidence_id,omitempty"`
	TopSQLEvidenceID             string   `json:"top_sql_evidence_id,omitempty"`
	WaitEventsEvidenceID         string   `json:"wait_events_evidence_id,omitempty"`
	DBLogEvidenceID              string   `json:"db_log_evidence_id,omitempty"`
	ApplicationLogEvidenceID     string   `json:"application_log_evidence_id,omitempty"`
	WorkloadResolutionEvidenceID string   `json:"workload_resolution_evidence_id,omitempty"`
	TraceEvidenceID              string   `json:"trace_evidence_id,omitempty"`
	K8sWorkloadEventsEvidenceID  string   `json:"k8s_workload_events_evidence_id,omitempty"`
	CollectedAt                  int64    `json:"collected_at,omitempty"`
	TraceID                      string   `json:"trace_id,omitempty"`
	CollectionTiming             string   `json:"collection_timing"`
	CurrentStateWarning          string   `json:"current_state_warning"`
}

// RecollectEvidence 执行服务端登记只读采集器的手动补采。v1 只开放
// postgres_activity；不允许客户端传 SQL、命令、连接地址或任意实例。
func (s *ChatService) RecollectEvidence(ctx context.Context, in RecollectEvidenceInput) (*RecollectEvidenceResult, error) {
	if s == nil || s.sessions == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "ai chat service is not enabled")
	}
	collector := strings.TrimSpace(in.Collector)
	if collector == "" {
		collector = recollectCollectorPostgresActivity
	}
	if collector != recollectCollectorPostgresActivity {
		return nil, apperr.New(apperr.CodeInvalidArgument, "unsupported evidence collector")
	}
	session, err := s.loadOwnedSession(ctx, in.UserID, in.SessionID)
	if err != nil {
		return nil, err
	}
	if session.Status == domain.SessionStatusArchived {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "session is archived")
	}
	messageID := strings.TrimSpace(in.MessageID)
	if messageID != "" {
		message, err := s.sessions.GetMessage(ctx, session.SessionID, messageID)
		if err != nil {
			if errors.Is(err, domain.ErrMessageNotFound) {
				return nil, apperr.New(apperr.CodeNotFound, "message not found")
			}
			return nil, apperr.Wrap(err, apperr.CodeInternal, "load ai chat message failed")
		}
		if message == nil || message.Role != domain.RoleAssistant {
			return nil, apperr.New(apperr.CodeInvalidArgument, "message_id must reference an assistant answer")
		}
	}
	alertID := strings.TrimSpace(session.Context.AlertID)
	if alertID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "session has no alert context")
	}
	if s.alerts == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "alert reader is not configured")
	}
	alert, err := s.alerts.GetForAnalysis(ctx, strings.TrimSpace(in.UserID), alertID)
	if err != nil {
		return nil, err
	}
	if !scenarioDeclaresEvidenceType(alert, "postgres_activity") {
		return nil, apperr.New(apperr.CodeInvalidArgument, "collector is not applicable to this alert")
	}

	obs, evidence := s.collectPostgresObservation(ctx, strings.TrimSpace(in.UserID), alert, nil)
	if obs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "postgres evidence collector is not configured")
	}
	result := &RecollectEvidenceResult{
		Collector: collector, Status: obs.Status, Reason: obs.Reason,
		CollectionTiming:    EvidenceCollectTimingAIQuery,
		CurrentStateWarning: "本次为 AI 查询补采，代表补采执行时刻附近的历史窗口，不能冒充告警发生时现场。",
		TraceID:             httpx.TraceIDFromCtx(ctx),
	}
	if evidence != nil {
		if evidence.CollectedAt > 0 {
			result.CollectedAt = evidence.CollectedAt
		}
		result.ActivityEvidenceID = evidence.EvidenceID
		if evidence.LockEvidence != nil {
			result.LockEvidenceID = evidence.LockEvidence.EvidenceID
		}
		if evidence.TopSQLEvidence != nil {
			result.TopSQLEvidenceID = evidence.TopSQLEvidence.EvidenceID
		}
		if evidence.WaitEventEvidence != nil {
			result.WaitEventsEvidenceID = evidence.WaitEventEvidence.EvidenceID
		}
		if evidence.DBLogEvidence != nil {
			result.DBLogEvidenceID = evidence.DBLogEvidence.EvidenceID
		}
		if evidence.ApplicationLogEvidence != nil {
			result.ApplicationLogEvidenceID = evidence.ApplicationLogEvidence.EvidenceID
		}
		if evidence.WorkloadResolutionEvidence != nil {
			result.WorkloadResolutionEvidenceID = evidence.WorkloadResolutionEvidence.EvidenceID
		}
		if evidence.TraceEvidence != nil {
			result.TraceEvidenceID = evidence.TraceEvidence.EvidenceID
		}
		if evidence.K8sWorkloadEventsEvidence != nil {
			result.K8sWorkloadEventsEvidenceID = evidence.K8sWorkloadEventsEvidence.EvidenceID
		}
	}
	for _, anchor := range postgresEvidenceAnchors(evidence) {
		result.EvidenceIDs = append(result.EvidenceIDs, anchor.ID)
	}
	if result.CollectedAt <= 0 {
		result.CollectedAt = s.now().Unix()
	}

	s.recordAudit(ctx, strings.TrimSpace(in.UserID), "ai", session.SessionID, AuditToolInvoke, map[string]any{
		"tool_code":        chatToolPostgresActivity,
		"collector":        collector,
		"manual_recollect": true,
		"timing":           EvidenceCollectTimingAIQuery,
		"session_id":       session.SessionID,
		"message_id":       messageID,
		"status":           result.Status,
		"reason":           result.Reason,
		"evidence_ids":     result.EvidenceIDs,
		"result":           toolAuditResult(*obs),
	})
	if !obs.Allowed {
		return nil, apperr.New(apperr.CodePermissionDenied, firstNonEmptyValue(obs.Reason, "tool permission denied"))
	}

	if s.evidenceLinks != nil {
		subjects := []evidenceSubject{{Type: EvidenceSubjectAlert, ID: alert.ID}, {Type: EvidenceSubjectAISession, ID: session.SessionID}}
		if messageID != "" {
			subjects = append(subjects, evidenceSubject{Type: EvidenceSubjectAIMessage, ID: messageID})
		}
		for _, evidenceID := range result.EvidenceIDs {
			for _, subject := range subjects {
				_ = s.evidenceLinks.Link(ctx, evidenceID, subject.Type, subject.ID, EvidenceRelationContext)
			}
		}
	}
	return result, nil
}
