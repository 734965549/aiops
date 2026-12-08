package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/incident/domain"
)

type memRepo struct {
	incidents map[string]*domain.Incident
	links     []domain.Link
	events    []domain.Event
}

func newMemRepo() *memRepo {
	return &memRepo{incidents: map[string]*domain.Incident{}}
}

func (r *memRepo) Create(_ context.Context, i *domain.Incident) error {
	cp := *i
	r.incidents[i.IncidentID] = &cp
	return nil
}

func (r *memRepo) Update(_ context.Context, i *domain.Incident) error {
	if _, ok := r.incidents[i.IncidentID]; !ok {
		return domain.ErrNotFound
	}
	cp := *i
	r.incidents[i.IncidentID] = &cp
	return nil
}

func (r *memRepo) GetByID(_ context.Context, id string) (*domain.Incident, error) {
	if i, ok := r.incidents[id]; ok {
		cp := *i
		return &cp, nil
	}
	return nil, domain.ErrNotFound
}

func (r *memRepo) List(context.Context, domain.Filter) ([]domain.Incident, error) {
	out := []domain.Incident{}
	for _, i := range r.incidents {
		out = append(out, *i)
	}
	return out, nil
}

func (r *memRepo) Count(context.Context, domain.Filter) (int64, error) {
	return int64(len(r.incidents)), nil
}

func (r *memRepo) AddLink(_ context.Context, l *domain.Link) error {
	for _, existing := range r.links {
		if existing.IncidentID == l.IncidentID && existing.ObjectType == l.ObjectType && existing.ObjectID == l.ObjectID {
			return nil
		}
	}
	r.links = append(r.links, *l)
	return nil
}

func (r *memRepo) RemoveLink(_ context.Context, incidentID string, objectType domain.LinkObjectType, objectID string) error {
	out := r.links[:0]
	removed := false
	for _, l := range r.links {
		if l.IncidentID == incidentID && l.ObjectType == objectType && l.ObjectID == objectID {
			removed = true
			continue
		}
		out = append(out, l)
	}
	r.links = out
	if !removed {
		return domain.ErrNotFound
	}
	return nil
}

func (r *memRepo) ListLinks(_ context.Context, incidentID string) ([]domain.Link, error) {
	out := []domain.Link{}
	for _, l := range r.links {
		if l.IncidentID == incidentID {
			out = append(out, l)
		}
	}
	return out, nil
}

func (r *memRepo) AddEvent(_ context.Context, e *domain.Event) error {
	r.events = append(r.events, *e)
	return nil
}

func (r *memRepo) ListEvents(_ context.Context, incidentID string) ([]domain.Event, error) {
	out := []domain.Event{}
	for _, e := range r.events {
		if e.IncidentID == incidentID {
			out = append(out, e)
		}
	}
	return out, nil
}

type memAudit struct{ entries []AuditEntry }

func (a *memAudit) Record(_ context.Context, entry AuditEntry) {
	a.entries = append(a.entries, entry)
}

type fakeAlertReader struct {
	entries map[string][]AlertTimelineEntry
}

func (f *fakeAlertReader) ListAlertEvents(_ context.Context, alertID string) ([]AlertTimelineEntry, error) {
	return f.entries[alertID], nil
}

type fakeKnowledge struct {
	docID     string
	lastTitle string
	lastMD    string
}

func (f *fakeKnowledge) CreateDraft(_ context.Context, _ Actor, title, contentMD string, _ []KnowledgeEntity) (string, error) {
	f.lastTitle = title
	f.lastMD = contentMD
	return f.docID, nil
}

func testActor() Actor {
	return Actor{UserID: "u-1", DisplayName: "ops"}
}

func createTestIncident(t *testing.T, svc *Service) *domain.Incident {
	t.Helper()
	incident, err := svc.Create(context.Background(), testActor(), IncidentInput{Title: "支付网关超时", Severity: "p1"})
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	return incident
}

func TestCreateDefaultsAndEvent(t *testing.T) {
	repo := newMemRepo()
	audit := &memAudit{}
	svc := NewService(repo)
	svc.SetAuditRecorder(audit)
	incident := createTestIncident(t, svc)
	if incident.Status != domain.StatusOpen || incident.Severity != domain.SeverityP1 {
		t.Fatalf("initial state wrong: %+v", incident)
	}
	if len(repo.events) != 1 || repo.events[0].EventType != domain.EventCreated {
		t.Fatalf("created event missing: %+v", repo.events)
	}
	if len(audit.entries) != 1 || audit.entries[0].Action != "create" {
		t.Fatalf("create audit missing")
	}
}

func TestEscalateAlertAutoLinks(t *testing.T) {
	svc := NewService(newMemRepo())
	incident, err := svc.EscalateAlert(context.Background(), testActor(), "al-1", "CPU 打满", "p0")
	if err != nil {
		t.Fatalf("escalate failed: %v", err)
	}
	if incident.Severity != domain.SeverityP0 {
		t.Fatalf("severity must inherit alert: %s", incident.Severity)
	}
	links, _ := svc.Links(context.Background(), incident.IncidentID)
	if len(links) != 1 || links[0].ObjectType != domain.LinkAlert || links[0].ObjectID != "al-1" {
		t.Fatalf("alert link missing: %+v", links)
	}
	if _, err := svc.EscalateAlert(context.Background(), testActor(), "  ", "x", "p1"); err == nil {
		t.Fatal("empty alert id must be rejected")
	}
}

func TestTransitionLifecycle(t *testing.T) {
	svc := NewService(newMemRepo())
	incident := createTestIncident(t, svc)
	ctx := context.Background()

	if _, err := svc.Transition(ctx, testActor(), incident.IncidentID, "resolved"); err == nil {
		t.Fatal("open -> resolved must be rejected")
	}
	if _, err := svc.Transition(ctx, testActor(), incident.IncidentID, "postmortem"); err == nil {
		t.Fatal("postmortem must go through publish endpoint")
	}
	if _, err := svc.Transition(ctx, testActor(), incident.IncidentID, "mitigating"); err != nil {
		t.Fatalf("open -> mitigating must pass: %v", err)
	}
	got, err := svc.Transition(ctx, testActor(), incident.IncidentID, "resolved")
	if err != nil {
		t.Fatalf("mitigating -> resolved must pass: %v", err)
	}
	if got.ResolvedAt == nil {
		t.Fatal("resolved_at must be stamped")
	}
	reopened, err := svc.Transition(ctx, testActor(), incident.IncidentID, "mitigating")
	if err != nil {
		t.Fatalf("reopen must pass: %v", err)
	}
	if reopened.ResolvedAt != nil {
		t.Fatal("reopen must clear resolved_at")
	}
}

func TestPublishPostmortemRequiresResolved(t *testing.T) {
	svc := NewService(newMemRepo())
	incident := createTestIncident(t, svc)
	ctx := context.Background()
	if _, err := svc.PublishPostmortem(ctx, testActor(), incident.IncidentID, "结论", ""); err == nil {
		t.Fatal("open incident postmortem must be rejected")
	}
	_, _ = svc.Transition(ctx, testActor(), incident.IncidentID, "mitigating")
	_, _ = svc.Transition(ctx, testActor(), incident.IncidentID, "resolved")
	got, err := svc.PublishPostmortem(ctx, testActor(), incident.IncidentID, "根因为连接池配置过小，已扩容并补监控", "- 连接池上限评审\n- 增补告警")
	if err != nil {
		t.Fatalf("publish failed: %v", err)
	}
	if got.Status != domain.StatusPostmortem || got.PostmortemAt == nil {
		t.Fatalf("postmortem state wrong: %+v", got)
	}
	// 终态不可变。
	if _, err := svc.Update(ctx, testActor(), incident.IncidentID, IncidentInput{Title: "new"}); err == nil {
		t.Fatal("postmortem incident update must be rejected")
	}
	if _, err := svc.RecordRootCause(ctx, testActor(), incident.IncidentID, "x"); err == nil {
		t.Fatal("postmortem root cause record must be rejected")
	}
}

func TestPostmortemEmptyConclusionRejected(t *testing.T) {
	svc := NewService(newMemRepo())
	incident := createTestIncident(t, svc)
	ctx := context.Background()
	_, _ = svc.Transition(ctx, testActor(), incident.IncidentID, "mitigating")
	_, _ = svc.Transition(ctx, testActor(), incident.IncidentID, "resolved")
	if _, err := svc.PublishPostmortem(ctx, testActor(), incident.IncidentID, "  ", ""); err == nil {
		t.Fatal("empty conclusion must be rejected")
	}
}

func TestTimelineMergesAlertEvents(t *testing.T) {
	repo := newMemRepo()
	svc := NewService(repo)
	base := time.Now().UTC()
	svc.now = func() time.Time { return base }
	svc.SetAlertTimelineReader(&fakeAlertReader{entries: map[string][]AlertTimelineEntry{
		"al-1": {
			{AlertID: "al-1", EventType: "firing", Message: "告警触发", CreatedAt: base.Add(-time.Hour)},
			{AlertID: "al-1", EventType: "acknowledged", Message: "认领", CreatedAt: base.Add(-30 * time.Minute)},
		},
	}})
	incident, err := svc.EscalateAlert(context.Background(), testActor(), "al-1", "CPU 打满", "p0")
	if err != nil {
		t.Fatalf("escalate failed: %v", err)
	}
	timeline, err := svc.Timeline(context.Background(), incident.IncidentID)
	if err != nil {
		t.Fatalf("timeline failed: %v", err)
	}
	// 事件自身（created+link_added+escalate audit 不产生事件 => 2）+ 告警 2 条。
	if len(timeline) < 4 {
		t.Fatalf("merged timeline too short: %d", len(timeline))
	}
	// 升序校验：最早的应是告警 firing（1 小时前）。
	if timeline[0].Source != "alert" || timeline[0].EventType != "firing" {
		t.Fatalf("timeline not sorted ascending: %+v", timeline[0])
	}
}

func TestKnowledgeDraftRequiresPostmortem(t *testing.T) {
	repo := newMemRepo()
	svc := NewService(repo)
	kb := &fakeKnowledge{docID: "doc-1"}
	svc.SetKnowledgeDraftCreator(kb)
	incident := createTestIncident(t, svc)
	ctx := context.Background()
	if _, err := svc.CreateKnowledgeDraft(ctx, testActor(), incident.IncidentID); err == nil {
		t.Fatal("non-postmortem draft must be rejected")
	}
	_, _ = svc.Transition(ctx, testActor(), incident.IncidentID, "mitigating")
	_, _ = svc.Transition(ctx, testActor(), incident.IncidentID, "resolved")
	_, _ = svc.RecordRootCause(ctx, testActor(), incident.IncidentID, "连接池配置过小")
	_, _ = svc.PublishPostmortem(ctx, testActor(), incident.IncidentID, "已扩容", "- 评审")
	docID, err := svc.CreateKnowledgeDraft(ctx, testActor(), incident.IncidentID)
	if err != nil {
		t.Fatalf("draft failed: %v", err)
	}
	if docID != "doc-1" {
		t.Fatalf("doc id mismatch: %s", docID)
	}
	if kb.lastMD == "" || len(kb.lastMD) < 50 {
		t.Fatalf("markdown must assemble incident facts: %q", kb.lastMD)
	}
}
