package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
)

type rcMemRepo struct {
	rows map[string]*domain.RootCauseConfirmation
}

func newRCMemRepo() *rcMemRepo { return &rcMemRepo{rows: map[string]*domain.RootCauseConfirmation{}} }

func (m *rcMemRepo) Create(_ context.Context, c *domain.RootCauseConfirmation) error {
	m.rows[c.ConfirmationID] = c
	return nil
}

func (m *rcMemRepo) ListByAlert(_ context.Context, alertID string, includeRevoked bool) ([]domain.RootCauseConfirmation, error) {
	out := []domain.RootCauseConfirmation{}
	for _, c := range m.rows {
		if c.AlertID != alertID {
			continue
		}
		if !includeRevoked && c.Status == domain.RCConfirmationRevoked {
			continue
		}
		out = append(out, *c)
	}
	return out, nil
}

func (m *rcMemRepo) GetByID(_ context.Context, id string) (*domain.RootCauseConfirmation, error) {
	c, ok := m.rows[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return c, nil
}

func (m *rcMemRepo) Revoke(_ context.Context, id, revokedBy string, at time.Time) error {
	c, ok := m.rows[id]
	if !ok || c.Status != domain.RCConfirmationActive {
		return domain.ErrNotFound
	}
	c.Status = domain.RCConfirmationRevoked
	c.RevokedBy = revokedBy
	c.RevokedAt = &at
	return nil
}

type rcStubAlerts struct {
	visible map[string]bool
}

func (s *rcStubAlerts) GetForAnalysis(_ context.Context, userID, alertID string) (*AlertContext, error) {
	if !s.visible[alertID] {
		return nil, errors.New("not found or no permission")
	}
	return &AlertContext{}, nil
}

func newRCService(alerts *rcStubAlerts) (*RootCauseConfirmationService, *rcMemRepo) {
	repo := newRCMemRepo()
	svc := NewRootCauseConfirmationService(repo, alerts, NoopAuditRecorder{})
	fixed := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return fixed }
	seq := 0
	svc.newID = func() string { seq++; return "rc-c-" + string(rune('0'+seq)) }
	return svc, repo
}

func TestRCConfirm_HappyPath(t *testing.T) {
	svc, repo := newRCService(&rcStubAlerts{visible: map[string]bool{"a-1": true}})
	out, err := svc.Confirm(context.Background(), "u-1", "ops", "a-1", RCConfirmInput{
		RootCauseCode: "idle_in_transaction", RootCauseStatement: " 空闲长事务 ", EvidenceRefs: []string{"ev-1", " ", "ev-2"}, Note: "确认",
	})
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if out.Status != domain.RCConfirmationActive || out.ConfirmedBy != "u-1" || out.ConfirmedByName != "ops" {
		t.Fatalf("confirmation = %+v", out)
	}
	if len(out.EvidenceRefs) != 2 || out.EvidenceRefs[0] != "ev-1" {
		t.Fatalf("evidence refs normalize = %+v", out.EvidenceRefs)
	}
	if out.ConfirmedAt.IsZero() {
		t.Fatal("confirmed_at must be set")
	}
	if len(repo.rows) != 1 {
		t.Fatal("repo must hold one record")
	}
}

func TestRCConfirm_AlertInvisibleDenied(t *testing.T) {
	svc, _ := newRCService(&rcStubAlerts{visible: map[string]bool{}})
	if _, err := svc.Confirm(context.Background(), "u-1", "ops", "a-x", RCConfirmInput{RootCauseCode: "c"}); err == nil {
		t.Fatal("invisible alert must reject confirm")
	}
}

func TestRCConfirm_EmptySnapshotRejected(t *testing.T) {
	svc, _ := newRCService(&rcStubAlerts{visible: map[string]bool{"a-1": true}})
	if _, err := svc.Confirm(context.Background(), "u-1", "ops", "a-1", RCConfirmInput{}); err == nil {
		t.Fatal("empty root cause snapshot must reject")
	}
}

func TestRCConfirm_UndeterminedIsValid(t *testing.T) {
	// 语义锁定：人工确认"根因未定"是有效治理结论（code=undetermined）。
	svc, _ := newRCService(&rcStubAlerts{visible: map[string]bool{"a-1": true}})
	if _, err := svc.Confirm(context.Background(), "u-1", "ops", "a-1", RCConfirmInput{RootCauseCode: "undetermined", Note: "排查后仍无法定位"}); err != nil {
		t.Fatalf("undetermined confirm must pass: %v", err)
	}
}

func TestRCConfirm_NoteTruncation(t *testing.T) {
	svc, repo := newRCService(&rcStubAlerts{visible: map[string]bool{"a-1": true}})
	long := strings.Repeat("长", 600)
	if _, err := svc.Confirm(context.Background(), "u-1", "ops", "a-1", RCConfirmInput{RootCauseCode: "c", Note: long}); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	for _, c := range repo.rows {
		if got := len([]rune(c.Note)); got != 512 {
			t.Fatalf("note truncation = %d runes, want 512", got)
		}
	}
}

func TestRCRevoke_Lifecycle(t *testing.T) {
	svc, _ := newRCService(&rcStubAlerts{visible: map[string]bool{"a-1": true}})
	out, err := svc.Confirm(context.Background(), "u-1", "ops", "a-1", RCConfirmInput{RootCauseCode: "c"})
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if err := svc.Revoke(context.Background(), "u-1", out.ConfirmationID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	// 幂等：重复撤销成功
	if err := svc.Revoke(context.Background(), "u-1", out.ConfirmationID); err != nil {
		t.Fatalf("idempotent revoke: %v", err)
	}
	// 默认列表不含 revoked
	rows, err := svc.List(context.Background(), "u-1", "a-1", false)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("active list after revoke = %d", len(rows))
	}
	rows, _ = svc.List(context.Background(), "u-1", "a-1", true)
	if len(rows) != 1 || rows[0].Status != domain.RCConfirmationRevoked {
		t.Fatalf("include_revoked list = %+v", rows)
	}
}

func TestRCRevoke_NotFound(t *testing.T) {
	svc, _ := newRCService(&rcStubAlerts{visible: map[string]bool{"a-1": true}})
	if err := svc.Revoke(context.Background(), "u-1", "rc-c-x"); err == nil {
		t.Fatal("unknown confirmation must fail")
	}
}

func TestRCList_InvisibleAlertDenied(t *testing.T) {
	svc, _ := newRCService(&rcStubAlerts{visible: map[string]bool{}})
	if _, err := svc.List(context.Background(), "u-1", "a-x", false); err == nil {
		t.Fatal("invisible alert must reject list")
	}
}
