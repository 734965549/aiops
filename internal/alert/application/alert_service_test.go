package application

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/alert/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeAlertRepo struct {
	mu       sync.Mutex
	byID     map[string]*domain.Alert
	active   map[string]*domain.Alert
	listErr  error
	countErr error
}

func newFakeAlertRepo() *fakeAlertRepo {
	return &fakeAlertRepo{
		byID:   map[string]*domain.Alert{},
		active: map[string]*domain.Alert{},
	}
}

func (r *fakeAlertRepo) key(sourceID, dedupKey string) string { return sourceID + "\x00" + dedupKey }

func (r *fakeAlertRepo) Create(_ context.Context, alert *domain.Alert) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.byID {
		if a.DedupKey == alert.DedupKey && a.LifecycleSeq == alert.LifecycleSeq {
			return domain.ErrAlreadyExists
		}
	}
	if alert.Status != domain.StatusClosed {
		if _, ok := r.active[r.key(alert.SourceID, alert.DedupKey)]; ok {
			return domain.ErrAlreadyExists
		}
	}
	cp := *alert
	r.byID[alert.ID] = &cp
	if alert.Status != domain.StatusClosed {
		r.active[r.key(alert.SourceID, alert.DedupKey)] = &cp
	}
	return nil
}

func (r *fakeAlertRepo) Update(_ context.Context, alert *domain.Alert) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.byID[alert.ID]; !ok {
		return domain.ErrNotFound
	}
	cp := *alert
	r.byID[alert.ID] = &cp
	if alert.Status == domain.StatusClosed {
		delete(r.active, r.key(alert.SourceID, alert.DedupKey))
	} else {
		r.active[r.key(alert.SourceID, alert.DedupKey)] = &cp
	}
	return nil
}

func (r *fakeAlertRepo) GetByID(_ context.Context, alertID string) (*domain.Alert, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.byID[alertID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *a
	return &cp, nil
}

func (r *fakeAlertRepo) FindActiveByDedupKey(_ context.Context, sourceID, dedupKey string) (*domain.Alert, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.active[r.key(sourceID, dedupKey)]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *a
	return &cp, nil
}

func (r *fakeAlertRepo) FindLatestByDedupKey(_ context.Context, sourceID, dedupKey string) (*domain.Alert, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var latest *domain.Alert
	for _, a := range r.byID {
		if a.SourceID == sourceID && a.DedupKey == dedupKey && (latest == nil || a.LifecycleSeq > latest.LifecycleSeq || (a.LifecycleSeq == latest.LifecycleSeq && a.ID > latest.ID)) {
			cp := *a
			latest = &cp
		}
	}
	if latest == nil {
		return nil, domain.ErrNotFound
	}
	return latest, nil
}

func (r *fakeAlertRepo) MaxLifecycleSeq(_ context.Context, dedupKey string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	max := 0
	for _, a := range r.byID {
		if a.DedupKey == dedupKey && a.LifecycleSeq > max {
			max = a.LifecycleSeq
		}
	}
	return max, nil
}

func (r *fakeAlertRepo) List(_ context.Context, _ domain.AlertFilter) ([]domain.Alert, error) {
	if r.listErr != nil {
		return nil, r.listErr
	}
	return nil, nil
}

func (r *fakeAlertRepo) ListExpiredSilenced(_ context.Context, now time.Time, limit int) ([]domain.Alert, error) {
	out := []domain.Alert{}
	for _, a := range r.byID {
		if a.Status == domain.StatusSilenced && a.SilencedUntil != nil && a.SilencedUntil.Before(now) {
			out = append(out, *a)
		}
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (r *fakeAlertRepo) Count(_ context.Context, _ domain.AlertFilter) (int64, error) {
	if r.countErr != nil {
		return 0, r.countErr
	}
	return 0, nil
}

type fakeEventRepo struct {
	mu   sync.Mutex
	rows []domain.AlertEvent
}

func (r *fakeEventRepo) Create(_ context.Context, event *domain.AlertEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *event
	cp.CreatedAt = time.Now()
	r.rows = append(r.rows, cp)
	return nil
}

func (r *fakeEventRepo) ListByAlertID(_ context.Context, alertID string) ([]domain.AlertEvent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.AlertEvent, 0)
	for _, e := range r.rows {
		if e.AlertID == alertID {
			out = append(out, e)
		}
	}
	return out, nil
}

func (r *fakeEventRepo) ListRecentByAlertID(_ context.Context, alertID string, limit int) ([]domain.AlertEvent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	all := make([]domain.AlertEvent, 0)
	for _, e := range r.rows {
		if e.AlertID == alertID {
			all = append(all, e)
		}
	}
	if limit <= 0 || len(all) <= limit {
		return all, nil
	}
	return all[len(all)-limit:], nil
}

func (r *fakeEventRepo) CountByAlertID(_ context.Context, alertID string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var total int64
	for _, e := range r.rows {
		if e.AlertID == alertID {
			total++
		}
	}
	return total, nil
}

func TestAlertService_AcknowledgeAndStartProcessing(t *testing.T) {
	alerts := newFakeAlertRepo()
	events := &fakeEventRepo{}
	now := time.Now()
	alert := &domain.Alert{
		ID:              "a1",
		SourceID:        "src1",
		DedupKey:        "dk1",
		Name:            "HighCPU",
		Severity:        domain.SeverityP1,
		Status:          domain.StatusNew,
		Labels:          map[string]string{},
		Annotations:     map[string]string{},
		OccurrenceCount: 1,
		FirstSeenAt:     now,
		LastSeenAt:      now,
	}
	_ = alerts.Create(context.Background(), alert)

	svc := NewAlertService(alerts, events, nil, NoopAuditRecorder{})
	actor := Actor{UserID: "u1", DisplayName: "alice"}

	out, err := svc.Acknowledge(context.Background(), "a1", actor, "")
	if err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	if out.Status != string(domain.StatusAcknowledged) {
		t.Fatalf("expected acknowledged, got %s", out.Status)
	}

	out, err = svc.StartProcessing(context.Background(), "a1", actor)
	if err != nil {
		t.Fatalf("start processing: %v", err)
	}
	if out.Status != string(domain.StatusProcessing) {
		t.Fatalf("expected processing, got %s", out.Status)
	}
	if len(events.rows) < 2 {
		t.Fatalf("expected events recorded")
	}
}

func TestAlertService_InvalidTransition(t *testing.T) {
	alerts := newFakeAlertRepo()
	now := time.Now()
	alert := &domain.Alert{
		ID: "a1", SourceID: "src1", DedupKey: "dk1", Name: "x",
		Severity: domain.SeverityP1, Status: domain.StatusClosed,
		Labels: map[string]string{}, Annotations: map[string]string{},
		OccurrenceCount: 1, FirstSeenAt: now, LastSeenAt: now,
	}
	_ = alerts.Create(context.Background(), alert)
	svc := NewAlertService(alerts, &fakeEventRepo{}, nil, NoopAuditRecorder{})
	_, err := svc.Acknowledge(context.Background(), "a1", Actor{UserID: "u1"}, "")
	if err == nil {
		t.Fatal("expected error")
	}
	if apperr.FromError(err).Code != apperr.CodeInvalidArgument {
		t.Fatalf("expected invalid argument, got %v", apperr.FromError(err).Code)
	}
}

func TestAlertService_GetDetailWithEventLimitTruncatesTimeline(t *testing.T) {
	alerts := newFakeAlertRepo()
	events := &fakeEventRepo{}
	now := time.Now()
	alert := &domain.Alert{
		ID: "a1", SourceID: "src1", DedupKey: "dk1", Name: "HighCPU",
		Severity: domain.SeverityP1, Status: domain.StatusNew,
		Labels: map[string]string{}, Annotations: map[string]string{},
		OccurrenceCount: 1, FirstSeenAt: now, LastSeenAt: now,
	}
	_ = alerts.Create(context.Background(), alert)
	for _, id := range []string{"e0", "e1", "e2", "e3", "e4"} {
		events.rows = append(events.rows, domain.AlertEvent{
			ID: id, AlertID: "a1", EventType: domain.EventUpdated,
			ActorType: domain.ActorIntegration, CreatedAt: now,
		})
	}

	svc := NewAlertService(alerts, events, nil, NoopAuditRecorder{})
	detail, err := svc.GetDetailWithEventLimit(context.Background(), "a1", "", 3)
	if err != nil {
		t.Fatalf("get detail: %v", err)
	}
	if detail.EventsTotal != 5 || !detail.EventsTruncated || detail.EventLimit != 3 {
		t.Fatalf("expected total=5 truncated=true limit=3, got total=%d truncated=%v limit=%d",
			detail.EventsTotal, detail.EventsTruncated, detail.EventLimit)
	}
	if len(detail.Events) != 3 {
		t.Fatalf("expected 3 recent events, got %d", len(detail.Events))
	}
	if detail.Events[0].ID != "e2" || detail.Events[2].ID != "e4" {
		t.Fatalf("expected recent events e2..e4 in ascending order, got %s..%s",
			detail.Events[0].ID, detail.Events[2].ID)
	}
}

func TestAlertService_GetDetailDefaultsAndClampsEventLimit(t *testing.T) {
	alerts := newFakeAlertRepo()
	events := &fakeEventRepo{}
	now := time.Now()
	alert := &domain.Alert{
		ID: "a1", SourceID: "src1", DedupKey: "dk1", Name: "HighCPU",
		Severity: domain.SeverityP1, Status: domain.StatusNew,
		Labels: map[string]string{}, Annotations: map[string]string{},
		OccurrenceCount: 1, FirstSeenAt: now, LastSeenAt: now,
	}
	_ = alerts.Create(context.Background(), alert)
	for i := 0; i < 1200; i++ {
		events.rows = append(events.rows, domain.AlertEvent{
			ID: fmt.Sprintf("e%d", i), AlertID: "a1", EventType: domain.EventUpdated,
			ActorType: domain.ActorIntegration, CreatedAt: now,
		})
	}

	svc := NewAlertService(alerts, events, nil, NoopAuditRecorder{})
	detail, err := svc.GetDetail(context.Background(), "a1", "")
	if err != nil {
		t.Fatalf("get detail: %v", err)
	}
	if detail.EventLimit != defaultDetailEventLimit || len(detail.Events) != defaultDetailEventLimit {
		t.Fatalf("expected default limit %d, got limit=%d events=%d",
			defaultDetailEventLimit, detail.EventLimit, len(detail.Events))
	}
	if detail.EventsTotal != 1200 || !detail.EventsTruncated {
		t.Fatalf("expected total=1200 truncated=true, got total=%d truncated=%v",
			detail.EventsTotal, detail.EventsTruncated)
	}

	clamped, err := svc.GetDetailWithEventLimit(context.Background(), "a1", "", 5000)
	if err != nil {
		t.Fatalf("get detail with high limit: %v", err)
	}
	if clamped.EventLimit != maxDetailEventLimit || len(clamped.Events) != maxDetailEventLimit {
		t.Fatalf("expected clamped limit %d, got limit=%d events=%d",
			maxDetailEventLimit, clamped.EventLimit, len(clamped.Events))
	}
}

func TestAlertService_GetDetailWithNilEventRepoReturnsEmptyTimeline(t *testing.T) {
	alerts := newFakeAlertRepo()
	now := time.Now()
	alert := &domain.Alert{
		ID: "a1", SourceID: "src1", DedupKey: "dk1", Name: "HighCPU",
		Severity: domain.SeverityP1, Status: domain.StatusNew,
		Labels: map[string]string{}, Annotations: map[string]string{},
		OccurrenceCount: 1, FirstSeenAt: now, LastSeenAt: now,
	}
	_ = alerts.Create(context.Background(), alert)

	svc := NewAlertService(alerts, nil, nil, NoopAuditRecorder{})
	detail, err := svc.GetDetail(context.Background(), "a1", "")
	if err != nil {
		t.Fatalf("get detail: %v", err)
	}
	if detail.Alert.ID != "a1" {
		t.Fatalf("expected alert a1, got %s", detail.Alert.ID)
	}
	if len(detail.Events) != 0 {
		t.Fatalf("expected empty timeline, got %d events", len(detail.Events))
	}
}

func TestAlertService_CommentWithNilEventRepoReturnsUnavailable(t *testing.T) {
	alerts := newFakeAlertRepo()
	now := time.Now()
	alert := &domain.Alert{
		ID: "a1", SourceID: "src1", DedupKey: "dk1", Name: "HighCPU",
		Severity: domain.SeverityP1, Status: domain.StatusNew,
		Labels: map[string]string{}, Annotations: map[string]string{},
		OccurrenceCount: 1, FirstSeenAt: now, LastSeenAt: now,
	}
	_ = alerts.Create(context.Background(), alert)

	svc := NewAlertService(alerts, nil, nil, NoopAuditRecorder{})
	_, err := svc.Comment(context.Background(), "a1", Actor{UserID: "u1", DisplayName: "alice"}, "note")
	if err == nil {
		t.Fatal("expected error")
	}
	if apperr.FromError(err).Code != apperr.CodeUnavailable {
		t.Fatalf("expected unavailable, got %v", apperr.FromError(err).Code)
	}
}

func TestAlertService_ListInvalidStatusFilter(t *testing.T) {
	svc := NewAlertService(newFakeAlertRepo(), &fakeEventRepo{}, nil, NoopAuditRecorder{})
	_, _, err := svc.List(context.Background(), AlertListQuery{Status: "bogus"})
	if err == nil {
		t.Fatal("expected error")
	}
	if apperr.FromError(err).Code != apperr.CodeInvalidArgument {
		t.Fatalf("expected invalid argument, got %v", apperr.FromError(err).Code)
	}
}

func TestAlertService_ListSeverityFilterCaseInsensitive(t *testing.T) {
	alerts := newFakeAlertRepo()
	svc := NewAlertService(alerts, &fakeEventRepo{}, nil, NoopAuditRecorder{})
	_, _, err := svc.List(context.Background(), AlertListQuery{Severity: "P1,p2"})
	if err != nil {
		t.Fatalf("expected valid severity filter, got %v", err)
	}
	_, _, err = svc.List(context.Background(), AlertListQuery{Severity: "critical"})
	if err == nil {
		t.Fatal("expected error for non-platform severity filter")
	}
	if apperr.FromError(err).Code != apperr.CodeInvalidArgument {
		t.Fatalf("expected invalid argument, got %v", apperr.FromError(err).Code)
	}
}

func TestAlertService_ListWrapsRepositoryErrorWithOperation(t *testing.T) {
	alerts := newFakeAlertRepo()
	alerts.listErr = domain.ErrAlreadyExists
	svc := NewAlertService(alerts, &fakeEventRepo{}, nil, NoopAuditRecorder{})
	_, _, err := svc.List(context.Background(), AlertListQuery{})
	if apperr.FromError(err).Code != apperr.CodeAlreadyExists {
		t.Fatalf("expected already exists, got %v", err)
	}

	alerts.listErr = assertErr("database offline")
	_, _, err = svc.List(context.Background(), AlertListQuery{})
	app := apperr.FromError(err)
	if app.Code != apperr.CodeInternal || app.Message != "list alerts failed" {
		t.Fatalf("expected list operation internal error, got code=%s message=%q", app.Code, app.Message)
	}
}

type assertErr string

func (e assertErr) Error() string { return string(e) }

func TestAlertService_RequestAIAnalysis(t *testing.T) {
	alerts := newFakeAlertRepo()
	events := &fakeEventRepo{}
	now := time.Now()
	alert := &domain.Alert{
		ID: "a1", SourceID: "src1", DedupKey: "dk1", Name: "HighCPU",
		Severity: domain.SeverityP1, Status: domain.StatusNew,
		Labels: map[string]string{}, Annotations: map[string]string{},
		OccurrenceCount: 1, FirstSeenAt: now, LastSeenAt: now,
	}
	_ = alerts.Create(context.Background(), alert)
	svc := NewAlertService(alerts, events, nil, NoopAuditRecorder{})
	actor := Actor{UserID: "u1", DisplayName: "alice"}

	ev, err := svc.RequestAIAnalysis(context.Background(), "a1", actor, AIAnalysisInput{
		TimeRange:      "30m",
		IncludeLogs:    true,
		IncludeMetrics: true,
		IncludeChanges: true,
	})
	if err != nil {
		t.Fatalf("request ai analysis: %v", err)
	}
	if ev.EventType != string(domain.EventAIAnalysisRequested) {
		t.Fatalf("expected ai_analysis_requested, got %s", ev.EventType)
	}
	if ev.Payload["time_range"] != "30m" {
		t.Fatalf("unexpected payload: %#v", ev.Payload)
	}

	alert.Status = domain.StatusClosed
	_ = alerts.Update(context.Background(), alert)
	_, err = svc.RequestAIAnalysis(context.Background(), "a1", actor, AIAnalysisInput{})
	if err == nil {
		t.Fatal("expected error for closed alert")
	}
	if apperr.FromError(err).Code != apperr.CodeInvalidArgument {
		t.Fatalf("expected invalid argument, got %v", apperr.FromError(err).Code)
	}
}

type recordingRecoveryHook struct {
	alerts []*domain.Alert
}

func (h *recordingRecoveryHook) OnAlertRecovered(_ context.Context, alert *domain.Alert) {
	h.alerts = append(h.alerts, alert)
}

type panicRecoveryHook struct{}

func (h *panicRecoveryHook) OnAlertRecovered(_ context.Context, alert *domain.Alert) {
	panic("recovery hook exploded")
}

func manualRecoveryTestSetup(t *testing.T) (*AlertService, *fakeAlertRepo) {
	t.Helper()
	alerts := newFakeAlertRepo()
	now := time.Now()
	_ = alerts.Create(context.Background(), &domain.Alert{
		ID: "a-recover", SourceID: "src1", DedupKey: "dk-recover", Name: "LongTx",
		Severity: domain.SeverityP1, Status: domain.StatusProcessing,
		Labels: map[string]string{}, Annotations: map[string]string{},
		OccurrenceCount: 1, LifecycleSeq: 1, FirstSeenAt: now, LastSeenAt: now,
	})
	return NewAlertService(alerts, &fakeEventRepo{}, nil, NoopAuditRecorder{}), alerts
}

func TestAlertService_ManualRecoverTriggersRecoveryHook(t *testing.T) {
	svc, alerts := manualRecoveryTestSetup(t)
	hook := &recordingRecoveryHook{}
	svc.AddRecoveryHook(hook)

	out, err := svc.Recover(context.Background(), "a-recover", Actor{UserID: "u1", DisplayName: "alice"}, "人工确认恢复")
	if err != nil {
		t.Fatalf("manual recover: %v", err)
	}
	if out.Status != string(domain.StatusRecovered) {
		t.Fatalf("expected recovered, got %s", out.Status)
	}
	if len(hook.alerts) != 1 {
		t.Fatalf("expected exactly one recovery hook call, got %d", len(hook.alerts))
	}
	hooked := hook.alerts[0]
	if hooked.ID != "a-recover" || hooked.Status != domain.StatusRecovered || hooked.RecoveredAt == nil {
		t.Fatalf("hook must receive recovered alert snapshot, got %+v", hooked)
	}
	persisted, err := alerts.GetByID(context.Background(), "a-recover")
	if err != nil {
		t.Fatalf("load persisted alert: %v", err)
	}
	if persisted.Status != domain.StatusRecovered || persisted.RecoveredAt == nil {
		t.Fatalf("manual recovery must persist before hook, got %+v", persisted)
	}

	_, err = svc.Recover(context.Background(), "a-recover", Actor{UserID: "u1"}, "")
	if err == nil {
		t.Fatal("expected invalid transition on second manual recover")
	}
	if len(hook.alerts) != 1 {
		t.Fatalf("failed transition must not enqueue duplicate recovery, got %d", len(hook.alerts))
	}
}

func TestAlertService_ManualRecoverHookPanicDoesNotBreakTransition(t *testing.T) {
	svc, _ := manualRecoveryTestSetup(t)
	svc.AddRecoveryHook(&panicRecoveryHook{})
	out, err := svc.Recover(context.Background(), "a-recover", Actor{UserID: "u1"}, "")
	if err != nil {
		t.Fatalf("hook panic must not break manual recover: %v", err)
	}
	if out.Status != string(domain.StatusRecovered) {
		t.Fatalf("expected recovered despite panic, got %s", out.Status)
	}
}

func (r *fakeAlertRepo) VisibleInOwnerTeams(context.Context, string, []string) (bool, error) {
	return true, nil
}
