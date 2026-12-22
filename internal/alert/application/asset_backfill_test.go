package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/alert/domain"
)

type fakeAssetBackfillRepo struct {
	rows    []domain.Alert
	links   []domain.AssetBackfillLink
	updates int
	err     error
}

func (f *fakeAssetBackfillRepo) ListMissingAssetLinks(_ context.Context, limit int) ([]domain.Alert, error) {
	if f.err != nil {
		return nil, f.err
	}
	if limit > 0 && len(f.rows) > limit {
		return f.rows[:limit], nil
	}
	return f.rows, nil
}

func (f *fakeAssetBackfillRepo) UpdateAssetLinks(_ context.Context, link domain.AssetBackfillLink, _ time.Time) error {
	f.links = append(f.links, link)
	f.updates++
	return nil
}

type fakeAssetBackfillMatcher struct {
	results map[string]AssetMatchResult
	err     error
	calls   int
}

func (f *fakeAssetBackfillMatcher) Match(_ context.Context, in AssetMatchInput) (AssetMatchResult, error) {
	f.calls++
	if f.err != nil {
		return AssetMatchResult{}, f.err
	}
	if in.Labels != nil {
		if r, ok := f.results[in.Labels["cloud_resource_id"]]; ok {
			return r, nil
		}
	}
	return AssetMatchResult{}, nil
}

type fakeAssetBackfillAudit struct {
	records []AuditRecord
}

func (f *fakeAssetBackfillAudit) Record(_ context.Context, rec AuditRecord) error {
	f.records = append(f.records, rec)
	return nil
}

func TestAlertAssetBackfillPersistsLinksAndMarksAttempted(t *testing.T) {
	repo := &fakeAssetBackfillRepo{rows: []domain.Alert{
		{
			ID: "a-evs", Source: "huawei_ces", ResourceType: "evs", ResourceName: "pvc-1",
			ResourceID: "vol-1", ApplicationID: "",
			Labels: map[string]string{"cloud_resource_id": "vol-1", "account_id": "acc-1"},
		},
		{
			ID: "a-unmatched", Source: "huawei_ces", ResourceType: "evs", ResourceName: "pvc-2",
			Labels: map[string]string{"cloud_resource_id": "vol-2", "account_id": "acc-1"},
		},
	}}
	matcher := &fakeAssetBackfillMatcher{results: map[string]AssetMatchResult{
		"vol-1": {ApplicationID: "app-pay", ApplicationName: "payment", ResourceID: "res-evs-1", ResourceName: "pvc-1"},
	}}
	audit := &fakeAssetBackfillAudit{}
	svc := NewAlertAssetBackfillService(repo, matcher, audit)
	res, err := svc.RunOnce(context.Background(), 10)
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if res.Scanned != 2 || res.Updated != 1 || res.Marked != 1 || res.Failed != 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(repo.links) != 2 {
		t.Fatalf("expected both rows persisted (link + marker): %+v", repo.links)
	}
	first := repo.links[0]
	if first.AlertID != "a-evs" || first.ApplicationID != "app-pay" || first.ResourceID != "res-evs-1" || first.ResourceName != "pvc-1" {
		t.Fatalf("links not persisted: %+v", first)
	}
	second := repo.links[1]
	if second.AlertID != "a-unmatched" || second.ApplicationID != "" || second.ResourceID != "" {
		t.Fatalf("unmatched row must only be marked attempted: %+v", second)
	}
	if len(audit.records) != 1 || audit.records[0].Action != AuditAssetBackfill {
		t.Fatalf("audit summary missing: %+v", audit.records)
	}
}

func TestAlertAssetBackfillPreservesConfirmedLinksAndHandlesMatchErrors(t *testing.T) {
	repo := &fakeAssetBackfillRepo{rows: []domain.Alert{{
		ID: "a-1", Source: "huawei_ces", ResourceType: "rds",
		ApplicationID: "existing-app", ApplicationName: "existing", ResourceID: "raw-cloud",
		Labels: map[string]string{"cloud_resource_id": "raw-cloud"},
	}}}
	matcher := &fakeAssetBackfillMatcher{results: map[string]AssetMatchResult{
		"raw-cloud": {ApplicationID: "other-app", ApplicationName: "other", ResourceID: "cmdb-res", ResourceName: "db-1"},
	}}
	svc := NewAlertAssetBackfillService(repo, matcher, NoopAuditRecorder{})
	res, err := svc.RunOnce(context.Background(), 10)
	if err != nil || res.Updated != 1 {
		t.Fatalf("run once: %+v err=%v", res, err)
	}
	link := repo.links[0]
	if link.ApplicationID != "" || link.ApplicationName != "" {
		t.Fatalf("existing application link must not be overwritten: %+v", link)
	}
	if link.ResourceID != "cmdb-res" {
		t.Fatalf("raw cloud resource id must be upgraded to CMDB id: %+v", link)
	}

	repo2 := &fakeAssetBackfillRepo{rows: []domain.Alert{{ID: "a-2"}}}
	failing := &fakeAssetBackfillMatcher{err: errors.New("matcher down")}
	svc2 := NewAlertAssetBackfillService(repo2, failing, NoopAuditRecorder{})
	res2, err := svc2.RunOnce(context.Background(), 10)
	if err != nil || res2.Failed != 1 || res2.Updated != 0 || len(repo2.links) != 0 {
		t.Fatalf("failed match must not mark or persist: %+v links=%+v err=%v", res2, repo2.links, err)
	}
}
