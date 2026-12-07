package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/inspection/domain"
)

type transitionRunRepo struct {
	run *domain.InspectionRun
}

func (r *transitionRunRepo) Create(context.Context, *domain.InspectionRun) error { return nil }
func (r *transitionRunRepo) Update(context.Context, *domain.InspectionRun) error { return nil }
func (r *transitionRunRepo) UpdateInFlight(context.Context, *domain.InspectionRun) error {
	return nil
}
func (r *transitionRunRepo) GetByID(_ context.Context, runID string) (*domain.InspectionRun, error) {
	if r.run == nil || r.run.RunID != runID {
		return nil, domain.ErrNotFound
	}
	return r.run, nil
}
func (r *transitionRunRepo) List(context.Context, domain.RunFilter) ([]domain.InspectionRun, error) {
	return nil, nil
}
func (r *transitionRunRepo) Count(context.Context, domain.RunFilter) (int64, error) { return 0, nil }

type errNotifier struct{ err error }

func (n errNotifier) SendNotification(context.Context, NotificationSendCommand) error { return n.err }

func transitionFixture() (*writebackRecRepo, *spyNotifier, *RecommendationService) {
	repo := &writebackRecRepo{rec: &domain.Recommendation{
		RecommendationID: "rec-1", FindingID: "f-1", RunID: "run-1", Title: "磁盘巡检建议",
		Status: domain.RecommendationOpen, RiskLevel: domain.RiskHigh,
	}}
	notifier := &spyNotifier{}
	svc := NewRecommendationService(repo, nil, nil)
	svc.SetTransitionNotifier(notifier, &transitionRunRepo{run: &domain.InspectionRun{
		RunID: "run-1", PolicyID: "pol-1", CreatedAt: time.Now().UTC(),
	}}, &testPolicyRepo{policy: notifyEnabledTestPolicy()})
	return repo, notifier, svc
}

func TestTransitionAcceptSendsNotification(t *testing.T) {
	_, notifier, svc := transitionFixture()
	if _, err := svc.TransitionRecommendationStatus(context.Background(), Actor{UserID: "u1", DisplayName: "张三"}, "rec-1", "accepted"); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if len(notifier.cmds) != 1 {
		t.Fatalf("expected exactly one notification, got %d", len(notifier.cmds))
	}
	cmd := notifier.cmds[0]
	if cmd.SourceType != SourceTypeInspectionRecAccepted {
		t.Fatalf("wrong source_type: %s", cmd.SourceType)
	}
	if cmd.SourceID != "rec-1" || cmd.ChannelID != "ch-1" {
		t.Fatalf("wrong source/channel: %s %s", cmd.SourceID, cmd.ChannelID)
	}
	if cmd.Vars["actor"] != "张三" || cmd.Vars["action"] != "accepted" {
		t.Fatalf("vars not populated: %v", cmd.Vars)
	}
	if cmd.Title == "" || cmd.Content == "" {
		t.Fatal("title/content must be populated")
	}
}

func TestTransitionDismissSendsNotification(t *testing.T) {
	_, notifier, svc := transitionFixture()
	if _, err := svc.TransitionRecommendationStatus(context.Background(), Actor{UserID: "u1"}, "rec-1", "dismissed"); err != nil {
		t.Fatalf("dismiss: %v", err)
	}
	if len(notifier.cmds) != 1 {
		t.Fatalf("expected exactly one notification, got %d", len(notifier.cmds))
	}
	cmd := notifier.cmds[0]
	if cmd.SourceType != SourceTypeInspectionRecDismissed {
		t.Fatalf("wrong source_type: %s", cmd.SourceType)
	}
	// DisplayName 缺失时回退 UserID。
	if cmd.Vars["actor"] != "u1" {
		t.Fatalf("actor fallback mismatch: %q", cmd.Vars["actor"])
	}
}

func TestTransitionIdempotentRepeatDoesNotNotify(t *testing.T) {
	repo, notifier, svc := transitionFixture()
	if _, err := svc.TransitionRecommendationStatus(context.Background(), Actor{UserID: "u1"}, "rec-1", "accepted"); err != nil {
		t.Fatalf("first accept: %v", err)
	}
	before := len(notifier.cmds)
	if _, err := svc.TransitionRecommendationStatus(context.Background(), Actor{UserID: "u1"}, "rec-1", "accepted"); err != nil {
		t.Fatalf("repeat accept must be idempotent: %v", err)
	}
	if len(notifier.cmds) != before {
		t.Fatalf("idempotent repeat must not notify again: %d -> %d", before, len(notifier.cmds))
	}
	_ = repo
}

func TestTransitionSkipsNotificationWhenPolicyDisabled(t *testing.T) {
	repo := &writebackRecRepo{rec: &domain.Recommendation{
		RecommendationID: "rec-1", RunID: "run-1", Title: "t", Status: domain.RecommendationOpen,
	}}
	notifier := &spyNotifier{}
	svc := NewRecommendationService(repo, nil, nil)
	svc.SetTransitionNotifier(notifier, &transitionRunRepo{run: &domain.InspectionRun{
		RunID: "run-1", PolicyID: "pol-1",
	}}, &testPolicyRepo{policy: enabledTestPolicy()}) // enabledTestPolicy 未启用 notify 绑定
	if _, err := svc.TransitionRecommendationStatus(context.Background(), Actor{UserID: "u1"}, "rec-1", "accepted"); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if len(notifier.cmds) != 0 {
		t.Fatalf("notify-disabled policy must not notify, got %d", len(notifier.cmds))
	}
}

func TestTransitionNotifyFailureDoesNotBlock(t *testing.T) {
	repo := &writebackRecRepo{rec: &domain.Recommendation{
		RecommendationID: "rec-1", RunID: "run-1", Title: "t", Status: domain.RecommendationOpen,
	}}
	svc := NewRecommendationService(repo, nil, nil)
	svc.SetTransitionNotifier(errNotifier{err: errors.New("channel down")}, &transitionRunRepo{run: &domain.InspectionRun{
		RunID: "run-1", PolicyID: "pol-1",
	}}, &testPolicyRepo{policy: notifyEnabledTestPolicy()})
	rec, err := svc.TransitionRecommendationStatus(context.Background(), Actor{UserID: "u1"}, "rec-1", "accepted")
	if err != nil {
		t.Fatalf("notify failure must not block transition: %v", err)
	}
	if rec.Status != domain.RecommendationAccepted {
		t.Fatalf("expected accepted, got %q", rec.Status)
	}
}

func TestTransitionWithoutNotifierAssemblyStillWorks(t *testing.T) {
	repo := &writebackRecRepo{rec: &domain.Recommendation{
		RecommendationID: "rec-1", RunID: "run-1", Title: "t", Status: domain.RecommendationOpen,
	}}
	svc := NewRecommendationService(repo, nil, nil) // 未装配 notifier
	rec, err := svc.TransitionRecommendationStatus(context.Background(), Actor{UserID: "u1"}, "rec-1", "dismissed")
	if err != nil {
		t.Fatalf("unassembled notifier must not break transition: %v", err)
	}
	if rec.Status != domain.RecommendationDismissed {
		t.Fatalf("expected dismissed, got %q", rec.Status)
	}
}
