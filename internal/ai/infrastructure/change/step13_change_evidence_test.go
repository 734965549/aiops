package change

import (
	"context"
	"errors"
	"testing"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	changeapp "github.com/734965549/aiops/internal/change/application"
	changedomain "github.com/734965549/aiops/internal/change/domain"
)

type fakeReleaseLister struct {
	rows  []changedomain.ReleaseEvent
	stale bool
	last  *time.Time
	err   error
	got   changeapp.ReleaseEventFilter
}

func (f *fakeReleaseLister) ListReleaseEvents(_ context.Context, filter changeapp.ReleaseEventFilter) (*changeapp.ReleaseEventListResult, error) {
	f.got = filter
	if f.err != nil {
		return nil, f.err
	}
	return &changeapp.ReleaseEventListResult{Items: f.rows, Stale: f.stale, LastSuccessAt: f.last}, nil
}

type fakeContextResolver struct {
	ctx *aiapp.RecentChangesContext
	err error
}

func (f *fakeContextResolver) ResolveRecentChangesContext(context.Context, string, string) (*aiapp.RecentChangesContext, error) {
	return f.ctx, f.err
}

type fakeReleaseResolver struct {
	services map[string]*aiapp.RecentChangesReleaseService
	deps     map[string]bool
}

func (f *fakeReleaseResolver) ResolveReleaseService(_ context.Context, serviceName, _, _ string) (*aiapp.RecentChangesReleaseService, error) {
	return f.services[serviceName], nil
}

func (f *fakeReleaseResolver) ReleaseDependsOnResource(_ context.Context, serviceResourceID, targetResourceID string) (bool, error) {
	return f.deps[serviceResourceID+"|"+targetResourceID], nil
}

type fakeChangeScope struct {
	denied map[string]bool
	err    error
}

func (f *fakeChangeScope) AuthorizeChangeScope(_ context.Context, _ string, ref aiapp.ChangeScopeRef) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	if f.denied[ref.OwnerID] {
		return false, nil
	}
	for _, tag := range ref.Tags {
		if f.denied[tag] {
			return false, nil
		}
	}
	return true, nil
}

func step13Query() aiapp.RecentChangesQuery {
	return aiapp.RecentChangesQuery{
		ApplicationID: "app-alert", ResourceID: "res-db", Environment: "prod",
		WindowStart: 1000, WindowEnd: 10000, Limit: 20,
	}
}

func step13Context() *aiapp.RecentChangesContext {
	return &aiapp.RecentChangesContext{
		ApplicationID: "app-alert", ApplicationName: "orders", Environment: "prod",
		ResourceID: "res-db", ResourceName: "orders-db",
		RelatedApplicationIDs:   []string{"app-up"},
		RelatedApplicationNames: map[string]string{"app-up": "order-service"},
	}
}

func TestStep13ChangeEvidenceFourAssociationModes(t *testing.T) {
	changes := &fakeChangeLister{rows: []changedomain.Change{
		{ChangeID: "chg-same-app", ApplicationID: "app-alert", Title: "同应用变更", Status: changedomain.StatusDone, FinishedAt: ts(1500), CreatedAt: time.Unix(1400, 0)},
		{ChangeID: "chg-same-res", ApplicationID: "app-x", ResourceIDs: "res-x, res-db", Title: "同资源变更", Status: changedomain.StatusDone, FinishedAt: ts(1600), CreatedAt: time.Unix(1500, 0)},
		{ChangeID: "chg-dep", ApplicationID: "app-up", Title: "上下游变更", Status: changedomain.StatusDone, FinishedAt: ts(1700), CreatedAt: time.Unix(1600, 0)},
		{ChangeID: "chg-unrelated", ApplicationID: "app-other", Title: "无关变更", Status: changedomain.StatusDone, FinishedAt: ts(1800), CreatedAt: time.Unix(1700, 0)},
	}}
	releases := &fakeReleaseLister{rows: []changedomain.ReleaseEvent{
		{EventID: "ev-same-app", ApplicationID: "app-alert", ServiceName: "orders", Environment: "prod", Kind: changedomain.ReleaseKindRelease, Status: changedomain.ReleaseStatusSuccess, StartedAt: time.Unix(1500, 0)},
		{EventID: "ev-dep-app", ServiceName: "order-svc", Environment: "prod", Kind: changedomain.ReleaseKindRelease, Status: changedomain.ReleaseStatusSuccess, StartedAt: time.Unix(1600, 0)},
		{EventID: "ev-dep-rel", ServiceName: "other-svc", Environment: "prod", Kind: changedomain.ReleaseKindRelease, Status: changedomain.ReleaseStatusSuccess, StartedAt: time.Unix(1700, 0)},
		{EventID: "ev-time-only", ServiceName: "unrelated-svc", Environment: "prod", Kind: changedomain.ReleaseKindRelease, Status: changedomain.ReleaseStatusSuccess, StartedAt: time.Unix(1800, 0)},
		{EventID: "ev-other-env", ServiceName: "unrelated-svc2", Environment: "test", Kind: changedomain.ReleaseKindRelease, Status: changedomain.ReleaseStatusSuccess, StartedAt: time.Unix(1900, 0)},
	}}
	a := NewRecentChangesAdapter(changes)
	a.SetReleaseEvents(releases)
	a.SetContextResolver(&fakeContextResolver{ctx: step13Context()})
	a.SetReleaseResolver(&fakeReleaseResolver{
		services: map[string]*aiapp.RecentChangesReleaseService{
			"order-svc":     {ResourceID: "res-order", ApplicationID: "app-up", ApplicationName: "order-service"},
			"other-svc":     {ResourceID: "res-other", ApplicationID: "app-other", ApplicationName: "other"},
			"unrelated-svc": {ResourceID: "res-unrelated", ApplicationID: "app-other2", ApplicationName: "other2"},
		},
		deps: map[string]bool{"res-other|res-db": true},
	})
	got, err := a.CollectRecentChanges(context.Background(), "u-1", step13Query())
	if err != nil || got.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("collect: status=%s reason=%s err=%v", got.Status, got.Reason, err)
	}
	byID := map[string]aiapp.RecentChangeItem{}
	for _, item := range got.Items {
		id := item.ChangeID
		if id == "" {
			id = item.EventID
		}
		byID[id] = item
	}
	want := map[string]string{
		"chg-same-app": aiapp.ChangeAssociationSameApplication,
		"chg-same-res": aiapp.ChangeAssociationSameResource,
		"chg-dep":      aiapp.ChangeAssociationDependency,
		"ev-same-app":  aiapp.ChangeAssociationSameApplication,
		"ev-dep-app":   aiapp.ChangeAssociationDependency,
		"ev-dep-rel":   aiapp.ChangeAssociationDependency,
		"ev-time-only": aiapp.ChangeAssociationTimeOnly,
	}
	for id, association := range want {
		item, ok := byID[id]
		if !ok {
			t.Fatalf("expected item %s in %+v", id, byID)
		}
		if item.Association != association {
			t.Fatalf("%s association = %q, want %q", id, item.Association, association)
		}
	}
	if _, ok := byID["chg-unrelated"]; ok {
		t.Fatalf("unrelated change must be excluded")
	}
	if _, ok := byID["ev-other-env"]; ok {
		t.Fatalf("other-environment release must be excluded")
	}
	if byID["ev-dep-app"].RelatedApplicationID != "app-up" || byID["ev-dep-app"].RelatedApplicationName != "order-service" {
		t.Fatalf("dependency related app missing: %+v", byID["ev-dep-app"])
	}
	if byID["ev-time-only"].Environment != "prod" || byID["ev-time-only"].ServiceName != "unrelated-svc" {
		t.Fatalf("time_only release fields wrong: %+v", byID["ev-time-only"])
	}
}

func TestStep13TimeOnlyMaxTen(t *testing.T) {
	changes := &fakeChangeLister{}
	releases := &fakeReleaseLister{}
	for i := 0; i < 12; i++ {
		releases.rows = append(releases.rows, changedomain.ReleaseEvent{
			EventID: "ev-" + string(rune('a'+i)), ServiceName: "svc", Environment: "prod",
			Kind: changedomain.ReleaseKindRelease, Status: changedomain.ReleaseStatusSuccess,
			StartedAt: time.Unix(int64(1500+i), 0),
		})
	}
	a := NewRecentChangesAdapter(changes)
	a.SetReleaseEvents(releases)
	a.SetContextResolver(&fakeContextResolver{ctx: step13Context()})
	q := step13Query()
	q.ApplicationID = ""
	q.ResourceID = ""
	got, _ := a.CollectRecentChanges(context.Background(), "u-1", q)
	if got.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("status = %s", got.Status)
	}
	timeOnly := 0
	for _, item := range got.Items {
		if item.Association == aiapp.ChangeAssociationTimeOnly {
			timeOnly++
		}
	}
	if timeOnly != 10 {
		t.Fatalf("time_only count = %d, want 10", timeOnly)
	}
}

func TestStep13NoApplicationStillReturnsTimeOnly(t *testing.T) {
	releases := &fakeReleaseLister{rows: []changedomain.ReleaseEvent{
		{EventID: "ev-1", ServiceName: "svc", Environment: "prod", Kind: changedomain.ReleaseKindRelease, Status: changedomain.ReleaseStatusSuccess, StartedAt: time.Unix(1500, 0)},
	}}
	a := NewRecentChangesAdapter(&fakeChangeLister{})
	a.SetReleaseEvents(releases)
	// 告警无应用/资源，只有环境。
	got, _ := a.CollectRecentChanges(context.Background(), "u-1", aiapp.RecentChangesQuery{
		Environment: "prod", WindowStart: 1000, WindowEnd: 10000, Limit: 20,
	})
	if got.Status != aiapp.EvidenceStatusOK || len(got.Items) != 1 || got.Items[0].Association != aiapp.ChangeAssociationTimeOnly {
		t.Fatalf("expected one time_only release, got %+v", got)
	}
}

func TestStep13MergeByChangeIDAndStaleNote(t *testing.T) {
	changes := &fakeChangeLister{rows: []changedomain.Change{
		{ChangeID: "chg-1", ApplicationID: "app-alert", Title: "发布 v2", Status: changedomain.StatusDone, FinishedAt: ts(1500), CreatedAt: time.Unix(1400, 0)},
	}}
	last := time.Unix(9000, 0).UTC()
	releases := &fakeReleaseLister{
		stale: true, last: &last,
		rows: []changedomain.ReleaseEvent{
			{EventID: "ev-1", ChangeID: "chg-1", ApplicationID: "app-alert", ServiceName: "orders", Environment: "prod",
				Kind: changedomain.ReleaseKindRelease, Status: changedomain.ReleaseStatusSuccess,
				ImagesBefore: []string{"repo/orders:v1"}, ImagesAfter: []string{"repo/orders:v2"}, StartedAt: time.Unix(1450, 0)},
		},
	}
	a := NewRecentChangesAdapter(changes)
	a.SetReleaseEvents(releases)
	a.SetContextResolver(&fakeContextResolver{ctx: step13Context()})
	got, _ := a.CollectRecentChanges(context.Background(), "u-1", step13Query())
	if got.Status != aiapp.EvidenceStatusOK || len(got.Items) != 1 {
		t.Fatalf("merge must keep single item: %+v", got)
	}
	item := got.Items[0]
	if item.Source != aiapp.ChangeSourceChangeOrder+"+"+aiapp.ChangeSourceReleaseEvent || item.ServiceName != "orders" || len(item.ImagesAfter) != 1 {
		t.Fatalf("merged item wrong: %+v", item)
	}
	if !got.ReleaseStale || len(got.Notes) == 0 {
		t.Fatalf("stale release must be flagged: %+v", got)
	}
}

func TestStep13ScopeFiltersSilently(t *testing.T) {
	changes := &fakeChangeLister{rows: []changedomain.Change{
		{ChangeID: "chg-visible", ApplicationID: "app-alert", OwnerID: "u1", Title: "可见", Status: changedomain.StatusDone, FinishedAt: ts(1500), CreatedAt: time.Unix(1400, 0)},
		{ChangeID: "chg-hidden", ApplicationID: "app-alert", OwnerID: "u-secret", Title: "隐藏", Status: changedomain.StatusDone, FinishedAt: ts(1600), CreatedAt: time.Unix(1500, 0)},
	}}
	a := NewRecentChangesAdapter(changes)
	a.SetContextResolver(&fakeContextResolver{ctx: step13Context()})
	a.SetScopeAuthorizer(&fakeChangeScope{denied: map[string]bool{"u-secret": true, "secret-env": true}})
	got, err := a.CollectRecentChanges(context.Background(), "u-1", step13Query())
	if err != nil || got.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("collect: %+v err=%v", got, err)
	}
	if len(got.Items) != 1 || got.Items[0].ChangeID != "chg-visible" {
		t.Fatalf("scope filter must hide unauthorized item silently: %+v", got.Items)
	}
	a.SetScopeAuthorizer(&fakeChangeScope{err: errors.New("authz down")})
	got, _ = a.CollectRecentChanges(context.Background(), "u-1", step13Query())
	if got.Status != aiapp.EvidenceStatusError {
		t.Fatalf("scope error must be error status: %+v", got)
	}
}

func TestStep13QueryFailureIsErrorNotZero(t *testing.T) {
	a := NewRecentChangesAdapter(&fakeChangeLister{err: errors.New("db down")})
	a.SetContextResolver(&fakeContextResolver{ctx: step13Context()})
	got, _ := a.CollectRecentChanges(context.Background(), "u-1", step13Query())
	if got.Status != aiapp.EvidenceStatusError || got.Reason != "change list query failed" {
		t.Fatalf("change failure must be error: %+v", got)
	}
	a2 := NewRecentChangesAdapter(&fakeChangeLister{})
	a2.SetReleaseEvents(&fakeReleaseLister{err: errors.New("db down")})
	a2.SetContextResolver(&fakeContextResolver{ctx: step13Context()})
	got, _ = a2.CollectRecentChanges(context.Background(), "u-1", step13Query())
	if got.Status != aiapp.EvidenceStatusError || got.Reason != "release event query failed" {
		t.Fatalf("release failure must be error: %+v", got)
	}
}

func TestStep13ChangesAfterFaultStartExcluded(t *testing.T) {
	changes := &fakeChangeLister{rows: []changedomain.Change{
		{ChangeID: "chg-after", ApplicationID: "app-alert", Title: "故障后变更", Status: changedomain.StatusDone, FinishedAt: ts(12000), CreatedAt: time.Unix(11000, 0)},
		{ChangeID: "chg-before", ApplicationID: "app-alert", Title: "故障前变更", Status: changedomain.StatusDone, FinishedAt: ts(9000), CreatedAt: time.Unix(8000, 0)},
	}}
	releases := &fakeReleaseLister{rows: []changedomain.ReleaseEvent{
		{EventID: "ev-after", ApplicationID: "app-alert", ServiceName: "orders", Kind: changedomain.ReleaseKindRelease, Status: changedomain.ReleaseStatusSuccess, StartedAt: time.Unix(12000, 0)},
	}}
	a := NewRecentChangesAdapter(changes)
	a.SetReleaseEvents(releases)
	a.SetContextResolver(&fakeContextResolver{ctx: step13Context()})
	got, _ := a.CollectRecentChanges(context.Background(), "u-1", step13Query())
	if got.Status != aiapp.EvidenceStatusOK || len(got.Items) != 1 || got.Items[0].ChangeID != "chg-before" {
		t.Fatalf("changes after fault start must be excluded: %+v", got.Items)
	}
}

func TestStep13ListAdapterIncludesReleaseEventsAndScope(t *testing.T) {
	changes := &fakeChangeLister{rows: []changedomain.Change{
		{ChangeID: "chg-1", Title: "变更", Status: changedomain.StatusDone, OwnerID: "u1", CreatedAt: time.Unix(1400, 0)},
		{ChangeID: "chg-hidden", Title: "隐藏", Status: changedomain.StatusDone, OwnerID: "u-secret", CreatedAt: time.Unix(1400, 0)},
	}}
	releases := &fakeReleaseLister{rows: []changedomain.ReleaseEvent{
		{EventID: "ev-1", ServiceName: "orders", Environment: "prod", Kind: changedomain.ReleaseKindRelease, Status: changedomain.ReleaseStatusSuccess, StartedAt: time.Unix(1500, 0)},
		{EventID: "ev-hidden", ServiceName: "secret-svc", Environment: "secret-env", Kind: changedomain.ReleaseKindRelease, Status: changedomain.ReleaseStatusSuccess, StartedAt: time.Unix(1600, 0)},
	}}
	adapter := NewListAdapter(changes, 0)
	adapter.SetReleaseEvents(releases)
	adapter.SetScopeAuthorizer(&fakeChangeScope{denied: map[string]bool{"u-secret": true, "secret-env": true}})
	got, err := adapter.List(context.Background(), "u-1", aiapp.ChangeListQuery{From: 1000, To: 10000, Limit: 10})
	if err != nil || got.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("list: %+v err=%v", got, err)
	}
	if len(got.Changes) != 1 || got.Changes[0].ChangeID != "chg-1" {
		t.Fatalf("change scope filter wrong: %+v", got.Changes)
	}
	if len(got.ReleaseEvents) != 1 || got.ReleaseEvents[0].EventID != "ev-1" {
		t.Fatalf("release events/scope wrong: %+v", got.ReleaseEvents)
	}
}
