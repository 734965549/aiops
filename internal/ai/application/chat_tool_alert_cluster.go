package application

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/734965549/aiops/internal/ai/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// alert.cluster.analyze：多告警聚合与爆炸半径分析（只读）。
// 与 REST POST /api/ai/alert-cluster-analysis 复用同一 AlertClusterService：
// 按锚定告警聚合窗口内相关告警、产出确定性根因候选与 CMDB T1+ 拓扑爆炸半径。
// 告警锚点缺省取当前会话告警，显式 alert_id 仍经 AlertReader 数据范围校验。

// AlertClusterPort 是对话只读工具对多告警聚合能力的依赖端口。
type AlertClusterPort interface {
	AnalyzeCluster(ctx context.Context, userID string, in AlertClusterInput) (*AlertClusterResult, error)
}

type chatAlertClusterParams struct {
	AlertID       string `json:"alert_id"`
	WindowMinutes int    `json:"window_minutes"`
	MaxAlerts     int    `json:"max_alerts"`
}

func buildAlertClusterQuery(alert *AlertContext, raw map[string]any) (AlertClusterInput, string, string) {
	params := chatAlertClusterParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		return AlertClusterInput{}, chatObservationStatusInvalidArgument, "invalid alert.cluster.analyze params"
	}
	alertID := strings.TrimSpace(params.AlertID)
	if alertID == "" && alert != nil {
		alertID = strings.TrimSpace(alert.ID)
	}
	if alertID == "" {
		return AlertClusterInput{}, "skipped", "no_alert_anchor"
	}
	if utf8.RuneCountInString(alertID) > chatMetricMaxIdentityRunes {
		return AlertClusterInput{}, chatObservationStatusInvalidArgument, "alert_id is too long"
	}
	if params.WindowMinutes < 0 || params.WindowMinutes > AlertClusterMaxWindowMinutes {
		return AlertClusterInput{}, chatObservationStatusInvalidArgument,
			fmt.Sprintf("window_minutes must be between 1 and %d", AlertClusterMaxWindowMinutes)
	}
	if params.MaxAlerts < 0 || params.MaxAlerts > AlertClusterMaxAlerts {
		return AlertClusterInput{}, chatObservationStatusInvalidArgument,
			fmt.Sprintf("max_alerts must be between 1 and %d", AlertClusterMaxAlerts)
	}
	return AlertClusterInput{AlertID: alertID, WindowMinutes: params.WindowMinutes, MaxAlerts: params.MaxAlerts}, "", ""
}

// refreshAlertClusterObservation 执行多告警聚合分析并写入观测。
func (s *ChatService) refreshAlertClusterObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolAlertClusterAnalyze)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.alertCluster == nil {
		obs.Status = "skipped"
		obs.Reason = "alert cluster service is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	var alert *AlertContext
	if data != nil {
		alert = data.Alert
	}
	in, status, reason := buildAlertClusterQuery(alert, params)
	if status != "" {
		obs.Status = status
		obs.Reason = reason
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	result, err := s.alertCluster.AnalyzeCluster(ctx, userID, in)
	if err != nil {
		logger.From(ctx).Warn("ai chat alert cluster analysis failed", logger.Error(err))
		switch apperr.CodeOf(err) {
		case apperr.CodeInvalidArgument:
			obs.Status = chatObservationStatusInvalidArgument
			obs.Reason = "invalid alert cluster query"
		case apperr.CodeNotFound, apperr.CodePermissionDenied:
			obs.Status = "not_found"
			obs.Reason = "alert not found or not accessible"
		default:
			obs.Status = EvidenceStatusError
			obs.Reason = "alert cluster analysis failed"
		}
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if result == nil {
		obs.Status = EvidenceStatusError
		obs.Reason = "empty alert cluster result"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	obs.Status = EvidenceStatusOK
	obs.Summary = "多告警聚合分析：" + result.Summary
	obs.Data = map[string]any{
		"anchor_alert_id":       result.AnchorAlertID,
		"window_minutes":        result.WindowMinutes,
		"window_start":          result.WindowStart,
		"window_end":            result.WindowEnd,
		"summary":               result.Summary,
		"alerts":                result.Alerts,
		"groups":                result.Groups,
		"root_cause_candidates": result.RootCauseCandidates,
		"blast_radius":          result.BlastRadius,
		"timeline":              result.Timeline,
		"limitations":           result.Limitations,
	}
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	return true
}
