package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/change/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type captureReleaseAudit struct{ entries []AuditEntry }

func (c *captureReleaseAudit) Record(_ context.Context, entry AuditEntry) {
	c.entries = append(c.entries, entry)
}

type fakeReleaseEventRepo struct {
	rows      map[string]*domain.ReleaseEvent
	createErr error
	upsertErr error
}

func newFakeReleaseEventRepo() *fakeReleaseEventRepo {
	return &fakeReleaseEventRepo{rows: map[string]*domain.ReleaseEvent{}}
}

func releaseRepoKey(sourceID, externalID string) string { return sourceID + "\x00" + externalID }

func (r *fakeReleaseEventRepo) CreateManual(_ context.Context, event *domain.ReleaseEvent) error {
	if r.createErr != nil {
		return r.createErr
	}
	for _, row := range r.rows {
		if row.EventID == event.EventID || (row.SourceID == event.SourceID && row.ExternalID == event.ExternalID) {
			return domain.ErrReleaseEventExists
		}
	}
	copied := *event
	r.rows[releaseRepoKey(event.SourceID, event.ExternalID)] = &copied
	return nil
}

func (r *fakeReleaseEventRepo) UpsertDetected(_ context.Context, event *domain.ReleaseEvent) (bool, error) {
	if r.upsertErr != nil {
		return false, r.upsertErr
	}
	key := releaseRepoKey(event.SourceID, event.ExternalID)
	existing, ok := r.rows[key]
	if !ok {
		copied := *event
		r.rows[key] = &copied
		return true, nil
	}
	if existing.Status != event.Status && domain.ReleaseStatusCanAdvance(existing.Status, event.Status) {
		existing.Status = event.Status
		existing.FinishedAt = event.FinishedAt
		existing.UpdatedAt = event.UpdatedAt
	}
	return false, nil
}

func (r *fakeReleaseEventRepo) AdvanceStatus(_ context.Context, sourceID, externalID string, status domain.ReleaseStatus, finishedAt *time.Time, at time.Time) (bool, error) {
	existing, ok := r.rows[releaseRepoKey(sourceID, externalID)]
	if !ok || existing.Status == status {
		return false, nil
	}
	if !domain.ReleaseStatusCanAdvance(existing.Status, status) {
		return false, nil
	}
	existing.Status = status
	existing.FinishedAt = finishedAt
	existing.UpdatedAt = at
	return true, nil
}

func (r *fakeReleaseEventRepo) UpdateEnrichment(_ context.Context, eventID, operatorName, commitID, changeURL string, at time.Time) (bool, error) {
	for _, row := range r.rows {
		if row.EventID != eventID {
			continue
		}
		changed := false
		if row.OperatorName == "" && operatorName != "" {
			row.OperatorName = operatorName
			changed = true
		}
		if row.CommitID == "" && commitID != "" {
			row.CommitID = commitID
			changed = true
		}
		if row.ChangeURL == "" && changeURL != "" {
			row.ChangeURL = changeURL
			changed = true
		}
		if changed {
			row.UpdatedAt = at
		}
		return changed, nil
	}
	return false, nil
}

func (r *fakeReleaseEventRepo) List(_ context.Context, filter ReleaseEventFilter) ([]domain.ReleaseEvent, int64, error) {
	out := []domain.ReleaseEvent{}
	for _, row := range r.rows {
		if filter.ServiceName != "" && row.ServiceName != filter.ServiceName {
			continue
		}
		if filter.Environment != "" && row.Environment != filter.Environment {
			continue
		}
		if filter.Kind != "" && string(row.Kind) != filter.Kind {
			continue
		}
		if filter.Status != "" && string(row.Status) != filter.Status {
			continue
		}
		if filter.Origin != "" && string(row.Origin) != filter.Origin {
			continue
		}
		if filter.StartedFrom != nil && row.StartedAt.Before(*filter.StartedFrom) {
			continue
		}
		if filter.StartedTo != nil && row.StartedAt.After(*filter.StartedTo) {
			continue
		}
		out = append(out, *row)
	}
	total := int64(len(out))
	if filter.Offset >= len(out) {
		return []domain.ReleaseEvent{}, total, nil
	}
	out = out[filter.Offset:]
	if filter.Limit > 0 && filter.Limit < len(out) {
		out = out[:filter.Limit]
	}
	return out, total, nil
}

type fakeReleaseStateRepo struct {
	rows map[string]domain.ReleaseWorkloadState
}

func newFakeReleaseStateRepo() *fakeReleaseStateRepo {
	return &fakeReleaseStateRepo{rows: map[string]domain.ReleaseWorkloadState{}}
}

func releaseStateKey(s domain.ReleaseWorkloadState) string {
	return strings.Join([]string{s.IntegrationAccountID, s.Region, s.CloudClusterID, s.Namespace, s.WorkloadKind, s.WorkloadName}, "|")
}

func (r *fakeReleaseStateRepo) ListByCluster(_ context.Context, accountID, region, cloudClusterID string) ([]domain.ReleaseWorkloadState, error) {
	out := []domain.ReleaseWorkloadState{}
	for _, row := range r.rows {
		if row.IntegrationAccountID == accountID && row.Region == region && row.CloudClusterID == cloudClusterID {
			out = append(out, row)
		}
	}
	return out, nil
}

func (r *fakeReleaseStateRepo) UpsertStates(_ context.Context, states []domain.ReleaseWorkloadState) error {
	for _, st := range states {
		if st.CreatedAt.IsZero() {
			st.CreatedAt = st.ObservedAt
		}
		st.UpdatedAt = st.ObservedAt
		r.rows[releaseStateKey(st)] = st
	}
	return nil
}

type fakeReleaseLeaseStore struct {
	owner     string
	until     time.Time
	lastOK    *time.Time
	lastError string
	now       func() time.Time
}

func newFakeReleaseLeaseStore(now func() time.Time) *fakeReleaseLeaseStore {
	return &fakeReleaseLeaseStore{now: now}
}

func (s *fakeReleaseLeaseStore) Acquire(_ context.Context, _, ownerID string, ttl time.Duration) (bool, error) {
	now := s.now()
	if s.owner != "" && s.owner != ownerID && s.until.After(now) {
		return false, nil
	}
	s.owner = ownerID
	s.until = now.Add(ttl)
	return true, nil
}

func (s *fakeReleaseLeaseStore) Renew(_ context.Context, _, ownerID string, ttl time.Duration) (bool, error) {
	now := s.now()
	if s.owner != ownerID || !s.until.After(now) {
		return false, nil
	}
	s.until = now.Add(ttl)
	return true, nil
}

func (s *fakeReleaseLeaseStore) Release(_ context.Context, _, ownerID string) error {
	if s.owner == ownerID {
		s.owner = ""
		s.until = time.Time{}
	}
	return nil
}

func (s *fakeReleaseLeaseStore) MarkResult(_ context.Context, _, ownerID string, at time.Time, success bool, detail string) (bool, error) {
	if s.owner != ownerID || !s.until.After(s.now()) {
		return false, nil
	}
	if success {
		t := at
		s.lastOK = &t
		s.lastError = ""
	} else {
		s.lastError = detail
	}
	return true, nil
}

func (s *fakeReleaseLeaseStore) Freshness(_ context.Context, _ string) (*ReleaseSyncFreshness, error) {
	var last *time.Time
	if s.lastOK != nil {
		t := *s.lastOK
		last = &t
	}
	return &ReleaseSyncFreshness{LastSuccessAt: last, LastError: s.lastError}, nil
}

type fakeReleaseSource struct {
	targets    []ReleaseEventTarget
	snapshots  map[string]*ReleaseClusterSnapshot
	errs       map[string]error
	listErr    error
	fetchCalls int
}

func (s *fakeReleaseSource) ListTargets(_ context.Context) ([]ReleaseEventTarget, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.targets, nil
}

func (s *fakeReleaseSource) FetchSnapshot(_ context.Context, target ReleaseEventTarget) (*ReleaseClusterSnapshot, error) {
	s.fetchCalls++
	if err := s.errs[target.CloudClusterID]; err != nil {
		return nil, err
	}
	return s.snapshots[target.CloudClusterID], nil
}

type fakeWorkloadRegistrar struct {
	calls [][]ObservedWorkloadService
	err   error
}

func (r *fakeWorkloadRegistrar) EnsureWorkloadServices(_ context.Context, workloads []ObservedWorkloadService) error {
	r.calls = append(r.calls, workloads)
	return r.err
}

func newReleaseEventServiceFixture(now time.Time) (*ReleaseEventService, *fakeReleaseEventRepo, *fakeReleaseStateRepo, *fakeReleaseLeaseStore, *fakeReleaseSource, *fakeWorkloadRegistrar, *captureReleaseAudit) {
	repo := newFakeReleaseEventRepo()
	states := newFakeReleaseStateRepo()
	leases := newFakeReleaseLeaseStore(func() time.Time { return now })
	source := &fakeReleaseSource{snapshots: map[string]*ReleaseClusterSnapshot{}, errs: map[string]error{}}
	registrar := &fakeWorkloadRegistrar{}
	audit := &captureReleaseAudit{}
	svc := NewReleaseEventService(repo)
	svc.now = func() time.Time { return now }
	svc.SetStateRepository(states)
	svc.SetLeaseStore(leases)
	svc.SetSource(source)
	svc.SetWorkloadServiceRegistrar(registrar)
	svc.SetAuditRecorder(audit)
	svc.SetOwnerID("instance-1")
	return svc, repo, states, leases, source, registrar, audit
}

func TestCreateManualReleaseEventBackfillsPastTimeAndAudits(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	svc, repo, _, _, _, _, audit := newReleaseEventServiceFixture(now)
	past := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	event, err := svc.CreateManualReleaseEvent(context.Background(), Actor{UserID: "u-1", DisplayName: "alice"}, ManualReleaseEventInput{
		ServiceName: "legacy-billing", Environment: "prod", Kind: "release",
		StartedAt: past, ImagesBefore: []string{"repo/billing:v1"}, ImagesAfter: []string{"repo/billing:v2"},
		ExternalID: "manual-billing-001",
	})
	if err != nil {
		t.Fatalf("create manual: %v", err)
	}
	if event.EventID == "" || !strings.HasPrefix(event.EventID, "rel-") || event.SourceID != domain.ReleaseEventSourceManual || event.Origin != domain.ReleaseOriginManual {
		t.Fatalf("event identity/origin = %+v", event)
	}
	if event.Status != domain.ReleaseStatusSuccess || event.Kind != domain.ReleaseKindRelease || event.OperatorName != "alice" {
		t.Fatalf("defaults = %s/%s/%s", event.Status, event.Kind, event.OperatorName)
	}
	if !event.StartedAt.Equal(past) {
		t.Fatalf("started_at = %v, want past %v", event.StartedAt, past)
	}
	if len(repo.rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(repo.rows))
	}
	if len(audit.entries) != 1 || audit.entries[0].Action != "create_release_event" || audit.entries[0].ObjectID != event.EventID {
		t.Fatalf("audit = %+v", audit.entries)
	}
}

func TestCreateManualReleaseEventDuplicateAndValidation(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	svc, _, _, _, _, _, _ := newReleaseEventServiceFixture(now)
	in := ManualReleaseEventInput{
		ServiceName: "svc-a", StartedAt: now.Add(-time.Hour), ExternalID: "dup-1",
	}
	if _, err := svc.CreateManualReleaseEvent(context.Background(), Actor{UserID: "u-1"}, in); err != nil {
		t.Fatalf("first create: %v", err)
	}
	_, err := svc.CreateManualReleaseEvent(context.Background(), Actor{UserID: "u-1"}, in)
	if apperr.CodeOf(err) != apperr.CodeAlreadyExists {
		t.Fatalf("duplicate code = %s, err=%v", apperr.CodeOf(err), err)
	}
	_, err = svc.CreateManualReleaseEvent(context.Background(), Actor{UserID: "u-1"}, ManualReleaseEventInput{StartedAt: now})
	if apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("missing service code = %s, err=%v", apperr.CodeOf(err), err)
	}
	badFinished := now.Add(-2 * time.Hour)
	_, err = svc.CreateManualReleaseEvent(context.Background(), Actor{UserID: "u-1"}, ManualReleaseEventInput{
		ServiceName: "svc-a", StartedAt: now.Add(-time.Hour), FinishedAt: &badFinished,
	})
	if apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("finished before started code = %s, err=%v", apperr.CodeOf(err), err)
	}
	_, err = svc.CreateManualReleaseEvent(context.Background(), Actor{UserID: "u-1"}, ManualReleaseEventInput{
		ServiceName: "svc-a", StartedAt: now, Kind: "bad-kind",
	})
	if apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("bad kind code = %s, err=%v", apperr.CodeOf(err), err)
	}
	_, err = svc.CreateManualReleaseEvent(context.Background(), Actor{UserID: "u-1"}, ManualReleaseEventInput{
		ServiceName: strings.Repeat("x", 300), StartedAt: now,
	})
	if apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("too long service name code = %s, err=%v", apperr.CodeOf(err), err)
	}
}

func TestListReleaseEventsFreshnessAndFilterValidation(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	svc, _, _, leases, _, _, _ := newReleaseEventServiceFixture(now)
	recent := now.Add(-5 * time.Minute)
	leases.lastOK = &recent
	recentRes, err := svc.ListReleaseEvents(context.Background(), ReleaseEventFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if recentRes.Stale || recentRes.LastSuccessAt == nil || !recentRes.LastSuccessAt.Equal(recent) {
		t.Fatalf("recent freshness = %+v", recentRes)
	}
	old := now.Add(-11 * time.Minute)
	leases.lastOK = &old
	oldRes, err := svc.ListReleaseEvents(context.Background(), ReleaseEventFilter{})
	if err != nil {
		t.Fatalf("list old: %v", err)
	}
	if !oldRes.Stale {
		t.Fatalf("stale expected for 11 minute old success")
	}
	if _, err := svc.ListReleaseEvents(context.Background(), ReleaseEventFilter{Kind: "nope"}); apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("invalid kind filter err = %v", err)
	}
	from := now
	to := now.Add(-time.Hour)
	if _, err := svc.ListReleaseEvents(context.Background(), ReleaseEventFilter{StartedFrom: &from, StartedTo: &to}); apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("invalid range err = %v", err)
	}
}

func releaseCollectSnapshot(desired, ready int32) *ReleaseClusterSnapshot {
	return &ReleaseClusterSnapshot{
		Workloads: []ObservedWorkload{{Kind: workloadKindDeployment, Namespace: "prod", Name: "order", Images: []string{"repo/app:v2"}, Desired: desired, Ready: ready}},
		ReplicaSets: []ObservedReplicaSet{
			{Namespace: "prod", Name: "order-rs-11", Deployment: "order", Revision: "11", Images: []string{"repo/app:v2"}, CreatedAt: time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC), Desired: desired, Ready: ready},
			{Namespace: "prod", Name: "order-rs-10", Deployment: "order", Revision: "10", Images: []string{"repo/app:v1"}, CreatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
		},
	}
}

func TestCollectOnceBackfillsRegistersAndAdvancesFreshness(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	svc, repo, states, leases, source, registrar, _ := newReleaseEventServiceFixture(now)
	target := ReleaseEventTarget{AccountID: "acc-1", Region: "cn-southwest-2", ClusterResourceID: "res-1", CloudClusterID: "cluster-1"}
	source.targets = []ReleaseEventTarget{target}
	source.snapshots["cluster-1"] = releaseCollectSnapshot(1, 1)
	summary := svc.CollectOnce(context.Background())
	if summary.Targets != 1 || summary.Succeeded != 1 || summary.Created != 1 || summary.Failed != 0 {
		t.Fatalf("summary = %+v", summary)
	}
	if len(repo.rows) != 1 {
		t.Fatalf("events = %d, want 1", len(repo.rows))
	}
	if len(states.rows) != 1 {
		t.Fatalf("states = %d, want 1", len(states.rows))
	}
	if len(registrar.calls) != 1 || len(registrar.calls[0]) != 1 || registrar.calls[0][0].WorkloadName != "order" {
		t.Fatalf("registrar calls = %+v", registrar.calls)
	}
	if leases.lastOK == nil || !leases.lastOK.Equal(now) || leases.lastError != "" {
		t.Fatalf("freshness = %v/%q", leases.lastOK, leases.lastError)
	}

	// 重复采集同一快照：不产生第二条事件。
	second := svc.CollectOnce(context.Background())
	if second.Created != 0 || len(repo.rows) != 1 {
		t.Fatalf("second collect = %+v, rows=%d", second, len(repo.rows))
	}
}

func TestCollectOnceStatusAdvancesWhenReplicasReady(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	svc, repo, states, _, source, _, _ := newReleaseEventServiceFixture(now)
	// 上一轮已观测到 rev10（v1），本轮 rev11（v2）开始发布但副本尚未就绪。
	states.rows[releaseStateKey(domain.ReleaseWorkloadState{
		IntegrationAccountID: "acc-1", Region: "cn-southwest-2", CloudClusterID: "cluster-1",
		Namespace: "prod", WorkloadKind: workloadKindDeployment, WorkloadName: "order",
	})] = domain.ReleaseWorkloadState{
		IntegrationAccountID: "acc-1", Region: "cn-southwest-2", CloudClusterID: "cluster-1",
		Namespace: "prod", WorkloadKind: workloadKindDeployment, WorkloadName: "order",
		ActiveRevision: "10", ActiveReplicaSet: "order-rs-10", Images: []string{"repo/app:v1"},
		ObservedAt: now.Add(-2 * time.Minute),
	}
	target := ReleaseEventTarget{AccountID: "acc-1", Region: "cn-southwest-2", ClusterResourceID: "res-1", CloudClusterID: "cluster-1"}
	source.targets = []ReleaseEventTarget{target}
	source.snapshots["cluster-1"] = releaseCollectSnapshot(1, 0)
	first := svc.CollectOnce(context.Background())
	if first.Created != 1 {
		t.Fatalf("first = %+v", first)
	}
	var running *domain.ReleaseEvent
	for _, row := range repo.rows {
		running = row
	}
	if running == nil || running.Status != domain.ReleaseStatusRunning || running.FinishedAt != nil {
		t.Fatalf("initial event = %+v", running)
	}
	// 下一轮副本就绪：状态前进 running -> success 并写 finished_at。
	source.snapshots["cluster-1"] = releaseCollectSnapshot(1, 1)
	svc.now = func() time.Time { return now.Add(2 * time.Minute) }
	second := svc.CollectOnce(context.Background())
	if second.Created != 0 || second.StatusUpdated != 1 {
		t.Fatalf("second = %+v", second)
	}
	for _, row := range repo.rows {
		if row.Status != domain.ReleaseStatusSuccess || row.FinishedAt == nil {
			t.Fatalf("advanced event = %+v", row)
		}
	}
}

func TestCollectOnceLeaseHeldSkips(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	svc, _, _, leases, source, _, _ := newReleaseEventServiceFixture(now)
	leases.owner = "other-instance"
	leases.until = now.Add(time.Minute)
	target := ReleaseEventTarget{AccountID: "acc-1", Region: "cn-southwest-2", CloudClusterID: "cluster-1"}
	source.targets = []ReleaseEventTarget{target}
	source.snapshots["cluster-1"] = releaseCollectSnapshot(1, 1)
	summary := svc.CollectOnce(context.Background())
	if !summary.LeaseSkipped || summary.Targets != 0 || source.fetchCalls != 0 {
		t.Fatalf("summary=%+v calls=%d", summary, source.fetchCalls)
	}
}

func TestCollectOnceFailureKeepsStateAndLastSuccess(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	svc, repo, states, leases, source, _, _ := newReleaseEventServiceFixture(now)
	target := ReleaseEventTarget{AccountID: "acc-1", Region: "cn-southwest-2", CloudClusterID: "cluster-1"}
	source.targets = []ReleaseEventTarget{target}
	source.snapshots["cluster-1"] = releaseCollectSnapshot(1, 1)
	if summary := svc.CollectOnce(context.Background()); summary.Created != 1 {
		t.Fatalf("initial = %+v", summary)
	}
	firstOK := *leases.lastOK
	firstObserved := states.rows[releaseStateKey(domain.ReleaseWorkloadState{IntegrationAccountID: "acc-1", Region: "cn-southwest-2", CloudClusterID: "cluster-1", Namespace: "prod", WorkloadKind: workloadKindDeployment, WorkloadName: "order"})].ObservedAt

	source.errs["cluster-1"] = errors.New("429 rate limited")
	svc.now = func() time.Time { return now.Add(2 * time.Minute) }
	failed := svc.CollectOnce(context.Background())
	if failed.Failed != 1 || failed.Succeeded != 0 || failed.Created != 0 {
		t.Fatalf("failed summary = %+v", failed)
	}
	if leases.lastOK == nil || !leases.lastOK.Equal(firstOK) {
		t.Fatalf("last_success_at changed on failure: %v", leases.lastOK)
	}
	if !strings.Contains(leases.lastError, "rate limited") {
		t.Fatalf("last_error = %q", leases.lastError)
	}
	stateKey := releaseStateKey(domain.ReleaseWorkloadState{IntegrationAccountID: "acc-1", Region: "cn-southwest-2", CloudClusterID: "cluster-1", Namespace: "prod", WorkloadKind: workloadKindDeployment, WorkloadName: "order"})
	if !states.rows[stateKey].ObservedAt.Equal(firstObserved) {
		t.Fatalf("state observed_at overwritten on failure")
	}
	if len(repo.rows) != 1 {
		t.Fatalf("events changed on failure: %d", len(repo.rows))
	}
}

func TestCollectOncePartialFailureDoesNotAdvanceLastSuccess(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	svc, _, _, leases, source, _, _ := newReleaseEventServiceFixture(now)
	source.targets = []ReleaseEventTarget{
		{AccountID: "acc-1", Region: "r1", CloudClusterID: "cluster-ok"},
		{AccountID: "acc-1", Region: "r1", CloudClusterID: "cluster-bad"},
	}
	source.snapshots["cluster-ok"] = releaseCollectSnapshot(1, 1)
	source.errs["cluster-bad"] = errors.New("forbidden")
	summary := svc.CollectOnce(context.Background())
	if summary.Targets != 2 || summary.Succeeded != 1 || summary.Failed != 1 || summary.Created != 1 {
		t.Fatalf("summary = %+v", summary)
	}
	if leases.lastOK != nil {
		t.Fatalf("last_success_at should stay nil on partial failure, got %v", leases.lastOK)
	}
	if !strings.Contains(leases.lastError, "forbidden") {
		t.Fatalf("last_error = %q", leases.lastError)
	}
}
