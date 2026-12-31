package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/change/domain"
)

type fakeObservationRepo struct {
	rows      map[string]*domain.ReleaseObservation
	upsertCnt int
}

func newFakeObservationRepo() *fakeObservationRepo {
	return &fakeObservationRepo{rows: map[string]*domain.ReleaseObservation{}}
}

func (r *fakeObservationRepo) Upsert(_ context.Context, obs *domain.ReleaseObservation) error {
	r.upsertCnt++
	copied := *obs
	r.rows[obs.EventID] = &copied
	return nil
}

func (r *fakeObservationRepo) GetByEventID(_ context.Context, eventID string) (*domain.ReleaseObservation, error) {
	row, ok := r.rows[eventID]
	if !ok {
		return nil, domain.ErrReleaseObservationNotFound
	}
	copied := *row
	return &copied, nil
}

func (r *fakeObservationRepo) ListByEventIDs(_ context.Context, eventIDs []string) ([]domain.ReleaseObservation, error) {
	out := make([]domain.ReleaseObservation, 0, len(eventIDs))
	for _, id := range eventIDs {
		if row, ok := r.rows[id]; ok {
			out = append(out, *row)
		}
	}
	return out, nil
}

type fakeReleaseDiagnostics struct {
	events       []ObservedK8sEvent
	eventsErr    error
	logs         map[string]*ObservedPodLog
	eventsCalls  int
	logsCalls    int
	eventsTarget string
	logsTarget   string
}

func (f *fakeReleaseDiagnostics) FetchNamespaceEvents(_ context.Context, _ ReleaseEventTarget, namespace string) ([]ObservedK8sEvent, error) {
	f.eventsCalls++
	f.eventsTarget = namespace
	if f.eventsErr != nil {
		return nil, f.eventsErr
	}
	return f.events, nil
}

func (f *fakeReleaseDiagnostics) FetchPodLogs(_ context.Context, _ ReleaseEventTarget, namespace, pod, container string, previous bool) (*ObservedPodLog, error) {
	f.logsCalls++
	f.logsTarget = namespace + "/" + pod + "/" + container
	key := pod + "|" + container + "|" + map[bool]string{true: "prev", false: "cur"}[previous]
	if log, ok := f.logs[key]; ok {
		return log, nil
	}
	return &ObservedPodLog{Available: false}, nil
}

type fakeImageMetadataSource struct {
	images []domain.ReleaseImageMetadata
	calls  int
}

func (f *fakeImageMetadataSource) LookupImageTags(_ context.Context, _ ReleaseEventTarget, _ []string) ([]domain.ReleaseImageMetadata, error) {
	f.calls++
	return f.images, nil
}

func observationTestEvent(now time.Time) *domain.ReleaseEvent {
	return &domain.ReleaseEvent{
		EventID: "rel-1", SourceID: "cce", ExternalID: "cce:c1:ns:ss:signoz",
		ServiceName: "signoz", ClusterID: "cluster-1", Namespace: "signoz-test",
		WorkloadKind: "StatefulSet", WorkloadName: "signoz",
		ImagesAfter: []string{"swr.cn-south-1.myhuaweicloud.com/codearts_test/signoz:1.0.37"},
		Kind:        domain.ReleaseKindRelease, Status: domain.ReleaseStatusRunning,
		StartedAt: now.Add(-2 * time.Minute), Origin: domain.ReleaseOriginCCE,
		CreatedAt: now.Add(-2 * time.Minute), UpdatedAt: now.Add(-2 * time.Minute),
	}
}

func observationTestSnapshot() *ReleaseClusterSnapshot {
	return &ReleaseClusterSnapshot{
		Workloads: []ObservedWorkload{{
			Kind: "StatefulSet", Namespace: "signoz-test", Name: "signoz",
			Images: []string{"repo/signoz:1.0.37"}, Desired: 1, Ready: 0, Updated: 1, Unavailable: 1,
			FailedReason: "ProgressDeadlineExceeded",
			Conditions:   []ObservedCondition{{Type: "Progressing", Status: "False", Reason: "ProgressDeadlineExceeded"}},
		}},
		Pods: []ObservedPodStatus{{
			Namespace: "signoz-test", Name: "signoz-0", NodeName: "node-1", Phase: "Running",
			Ready: false, RestartCount: 3, WorkloadKind: "StatefulSet", WorkloadName: "signoz",
			Containers: []ObservedContainerStatus{{
				Name: "signoz", Ready: false, RestartCount: 3, WaitingReason: "CrashLoopBackOff",
				LastTerminated: &ObservedTermination{ExitCode: 1, Reason: "Error", Message: "exec user process caused: no such file or directory"},
			}},
		}},
	}
}

func TestReleaseObservationCollectorPersistsHealthEventsLogsAndImages(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 20, 0, 0, time.UTC)
	events := newFakeReleaseEventRepo()
	event := observationTestEvent(now)
	events.rows[releaseRepoKey(event.SourceID, event.ExternalID)] = event
	observations := newFakeObservationRepo()
	diagnostics := &fakeReleaseDiagnostics{
		events: []ObservedK8sEvent{
			{Namespace: "signoz-test", InvolvedKind: "Pod", InvolvedName: "signoz-0", Type: "Warning", Reason: "BackOff", Message: "Back-off restarting failed container", Count: 6},
			{Namespace: "signoz-test", InvolvedKind: "Pod", InvolvedName: "other-0", Type: "Warning", Reason: "Unrelated"},
		},
		logs: map[string]*ObservedPodLog{
			"signoz-0|signoz|cur":  {Available: true, Content: "current log"},
			"signoz-0|signoz|prev": {Available: true, Content: "exec user process caused: no such file"},
		},
	}
	images := &fakeImageMetadataSource{images: []domain.ReleaseImageMetadata{{
		Image: event.ImagesAfter[0], Found: true, Tag: "1.0.37", Digest: "sha256:aaa",
	}}}
	collector := NewReleaseObservationCollector(events, observations)
	collector.SetDiagnostics(diagnostics)
	collector.SetImageMetadataSource(images)
	collector.now = func() time.Time { return now }

	target := ReleaseEventTarget{AccountID: "acc-1", Region: "cn-south-1", CloudClusterID: "cluster-1"}
	written, err := collector.CollectForTarget(context.Background(), target, observationTestSnapshot())
	if err != nil || written != 1 {
		t.Fatalf("written=%d err=%v, want 1/nil", written, err)
	}
	obs := observations.rows["rel-1"]
	if obs == nil {
		t.Fatal("observation not saved")
	}
	if obs.HealthStatus != domain.ObservationHealthFailed {
		t.Fatalf("health=%s, want failed", obs.HealthStatus)
	}
	if obs.Summary.Desired != 1 || len(obs.Summary.Pods) != 1 ||
		obs.Summary.Pods[0].Containers[0].LastTerminated == nil ||
		obs.Summary.Pods[0].Containers[0].LastTerminated.ExitCode != 1 {
		t.Fatalf("summary = %+v", obs.Summary)
	}
	if diagnostics.eventsCalls != 1 || diagnostics.eventsTarget != "signoz-test" || obs.EventsStatus != "ok" {
		t.Fatalf("events status=%s calls=%d target=%s", obs.EventsStatus, diagnostics.eventsCalls, diagnostics.eventsTarget)
	}
	if len(obs.Events) != 1 || obs.Events[0].Reason != "BackOff" {
		t.Fatalf("events = %+v", obs.Events)
	}
	if obs.LogsStatus != "ok" || len(obs.Logs) != 2 {
		t.Fatalf("logs status=%s logs=%+v", obs.LogsStatus, obs.Logs)
	}
	if images.calls != 1 || obs.ImagesStatus != "ok" || len(obs.Images) != 1 || !obs.Images[0].Found {
		t.Fatalf("images status=%s images=%+v calls=%d", obs.ImagesStatus, obs.Images, images.calls)
	}

	// 第二轮：快照未变化且补采已完成，不应重复写库或重复调用诊断源。
	written, err = collector.CollectForTarget(context.Background(), target, observationTestSnapshot())
	if err != nil || written != 0 || observations.upsertCnt != 1 || diagnostics.eventsCalls != 1 || images.calls != 1 {
		t.Fatalf("second run written=%d err=%v upserts=%d eventCalls=%d imageCalls=%d", written, err, observations.upsertCnt, diagnostics.eventsCalls, images.calls)
	}
}

func TestReleaseObservationCollectorToleratesDiagnosticsFailure(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 20, 0, 0, time.UTC)
	events := newFakeReleaseEventRepo()
	event := observationTestEvent(now)
	events.rows[releaseRepoKey(event.SourceID, event.ExternalID)] = event
	observations := newFakeObservationRepo()
	diagnostics := &fakeReleaseDiagnostics{eventsErr: errors.New("rate limited")}
	collector := NewReleaseObservationCollector(events, observations)
	collector.SetDiagnostics(diagnostics)
	collector.now = func() time.Time { return now }

	if _, err := collector.CollectForTarget(context.Background(), ReleaseEventTarget{CloudClusterID: "cluster-1"}, observationTestSnapshot()); err != nil {
		t.Fatalf("collect: %v", err)
	}
	obs := observations.rows["rel-1"]
	if obs == nil || obs.HealthStatus != domain.ObservationHealthFailed || obs.EventsStatus != "" {
		t.Fatalf("observation = %+v", obs)
	}
}
