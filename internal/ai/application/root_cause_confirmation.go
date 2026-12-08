package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
)

// 批次 W10c：根因人工确认通道（P0-3 遗留）。
// 语义边界：confirmed/suspected 状态机分类仍属证据自动判定，人工确认是独立治理维度——
// 确认记录快照确认时的根因内容，不回写诊断结构，不影响后续分析的自动分类。

// RCConfirmInput 确认输入：根因快照 + 可选证据引用 + 备注。
type RCConfirmInput struct {
	RootCauseCode      string
	RootCauseStatement string
	EvidenceRefs       []string
	Note               string
}

type RootCauseConfirmationService struct {
	repo   domain.RootCauseConfirmationRepository
	alerts AlertReader
	audit  AuditRecorder
	now    func() time.Time
	newID  func() string
}

func NewRootCauseConfirmationService(repo domain.RootCauseConfirmationRepository, alerts AlertReader, audit AuditRecorder) *RootCauseConfirmationService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	return &RootCauseConfirmationService{repo: repo, alerts: alerts, audit: audit, now: time.Now, newID: uuid.NewString}
}

func (s *RootCauseConfirmationService) ready() error {
	if s == nil || s.repo == nil {
		return apperr.New(apperr.CodeUnavailable, "root cause confirmation is not enabled")
	}
	return nil
}

// authorizeAlert 复用分析读取口的数据范围校验——只能确认自己可见告警的根因。
func (s *RootCauseConfirmationService) authorizeAlert(ctx context.Context, userID, alertID string) error {
	if s.alerts == nil {
		return apperr.New(apperr.CodeUnavailable, "alert reader is not configured")
	}
	if _, err := s.alerts.GetForAnalysis(ctx, userID, alertID); err != nil {
		return err
	}
	return nil
}

func (s *RootCauseConfirmationService) Confirm(ctx context.Context, userID, userName, alertID string, in RCConfirmInput) (*domain.RootCauseConfirmation, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	alertID = strings.TrimSpace(alertID)
	if err := s.authorizeAlert(ctx, userID, alertID); err != nil {
		return nil, err
	}
	now := s.now().UTC()
	c := &domain.RootCauseConfirmation{
		ConfirmationID:     s.newID(),
		AlertID:            alertID,
		RootCauseCode:      strings.TrimSpace(in.RootCauseCode),
		RootCauseStatement: strings.TrimSpace(in.RootCauseStatement),
		EvidenceRefs:       normalizeRCEvidenceRefs(in.EvidenceRefs),
		Note:               truncateRCNote(in.Note),
		Status:             domain.RCConfirmationActive,
		ConfirmedBy:        userID, ConfirmedByName: strings.TrimSpace(userName),
		ConfirmedAt: now,
	}
	if err := c.Validate(); err != nil {
		return nil, apperr.New(apperr.CodeInvalidArgument, err.Error())
	}
	if err := s.repo.Create(ctx, c); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "create root cause confirmation failed")
	}
	s.recordAudit(ctx, c.ConfirmationID, userID, "confirm", map[string]any{
		"alert_id": alertID, "root_cause_code": c.RootCauseCode,
	})
	return c, nil
}

func (s *RootCauseConfirmationService) List(ctx context.Context, userID, alertID string, includeRevoked bool) ([]domain.RootCauseConfirmation, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if err := s.authorizeAlert(ctx, userID, strings.TrimSpace(alertID)); err != nil {
		return nil, err
	}
	rows, err := s.repo.ListByAlert(ctx, strings.TrimSpace(alertID), includeRevoked)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "list root cause confirmations failed")
	}
	return rows, nil
}

func (s *RootCauseConfirmationService) Revoke(ctx context.Context, userID, confirmationID string) error {
	if err := s.ready(); err != nil {
		return err
	}
	c, err := s.repo.GetByID(ctx, strings.TrimSpace(confirmationID))
	if err != nil {
		return apperr.Wrap(err, apperr.CodeNotFound, "root cause confirmation not found")
	}
	if err := s.authorizeAlert(ctx, userID, c.AlertID); err != nil {
		return err
	}
	if c.Status == domain.RCConfirmationRevoked {
		return nil // 幂等：重复撤销按成功
	}
	if err := s.repo.Revoke(ctx, c.ConfirmationID, userID, s.now().UTC()); err != nil {
		return apperr.Wrap(err, apperr.CodeInternal, "revoke root cause confirmation failed")
	}
	s.recordAudit(ctx, c.ConfirmationID, userID, "revoke", map[string]any{"alert_id": c.AlertID})
	return nil
}

func (s *RootCauseConfirmationService) recordAudit(ctx context.Context, id, userID, action string, payload map[string]any) {
	if s.audit == nil {
		return
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "ai", ResourceID: id, Action: AuditAction("rc_confirmation_" + action), UserID: userID, Payload: payload,
	})
}

func normalizeRCEvidenceRefs(refs []string) []string {
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		if trimmed := strings.TrimSpace(ref); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func truncateRCNote(note string) string {
	runes := []rune(strings.TrimSpace(note))
	if len(runes) > 512 {
		return string(runes[:512])
	}
	return string(runes)
}
