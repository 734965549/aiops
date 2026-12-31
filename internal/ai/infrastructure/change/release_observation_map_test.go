package change

import (
	"context"
	"testing"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	changedomain "github.com/734965549/aiops/internal/change/domain"
)

type fakeObservationReader struct {
	rows []changedomain.ReleaseObservation
	err  error
	got  []string
}

func (f *fakeObservationReader) ListReleaseObservations(_ context.Context, ids []string) ([]changedomain.ReleaseObservation, error) {
	f.got = ids
	if f.err != nil {
		return nil, f.err
	}
	return f.rows, nil
}

func TestRecentChangesAdapterAttachesReleaseObservation(t *testing.T) {
	changes := &fakeChangeLister{}
	releases := &fakeReleaseLister{rows: []changedomain.ReleaseEvent{
		{
			EventID: "ev-1", ServiceName: "signoz", Environment: "prod",
			Kind: changedomain.ReleaseKindRelease, Status: changedomain.ReleaseStatusRunning,
			StartedAt: time.Unix(1500, 0),
		},
	}}
	created := time.Unix(100, 0)
	finish := time.Unix(1700, 0)
	reader := &fakeObservationReader{rows: []changedomain.ReleaseObservation{{
		ObservationID: "obs-1", EventID: "ev-1", HealthStatus: changedomain.ObservationHealthFailed,
		ObservedAt: time.Unix(1600, 0),
		Summary: changedomain.ReleaseObservationSummary{
			Desired: 1, Ready: 0, Unavailable: 1, FailedReason: "ProgressDeadlineExceeded",
			Pods: []changedomain.ReleaseObservedPod{{
				Name: "signoz-0", Phase: "Running", Ready: false, RestartCount: 3,
				Containers: []changedomain.ReleaseObservedContainer{{
					Name: "signoz", WaitingReason: "CrashLoopBackOff",
					LastTerminated: &changedomain.ReleaseObservedTerminated{
						ExitCode: 1, Reason: "Error", Message: "exec user process caused: no such file or directory",
					},
				}},
			}},
		},
		Events: []changedomain.ReleaseObservedEvent{{
			Type: "Warning", Reason: "BackOff", Message: "Back-off restarting failed container",
			InvolvedKind: "Pod", InvolvedName: "signoz-0", Count: 6,
		}},
		Logs: []changedomain.ReleaseObservedLog{{
			Pod: "signoz-0", Container: "signoz", Previous: true, Content: "exec user process caused: no such file or directory",
		}},
		Images: []changedomain.ReleaseImageMetadata{{
			Image: "swr.cn-south-1.myhuaweicloud.com/codearts_test/signoz:1.0.37", Found: true,
			Tag: "1.0.37", Digest: "sha256:aaa", SizeBytes: 123, TagCreatedAt: &created,
			TagUpdatedAt: &finish, TagOverwritten: true, CheckedAt: time.Unix(1800, 0),
		}},
	}}}
	a := NewRecentChangesAdapter(changes)
	a.SetReleaseEvents(releases)
	a.SetReleaseObservations(reader)
	a.SetContextResolver(&fakeContextResolver{ctx: &aiapp.RecentChangesContext{
		ApplicationID: "app-alert", Environment: "prod",
		RelatedApplicationNames: map[string]string{},
	}})
	a.SetReleaseResolver(&fakeReleaseResolver{
		services: map[string]*aiapp.RecentChangesReleaseService{
			"signoz": {ResourceID: "res-signoz", ApplicationID: "app-alert", ApplicationName: "app"},
		},
	})
	got, err := a.CollectRecentChanges(context.Background(), "u-1", step13Query())
	if err != nil || got.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("collect: status=%s reason=%s err=%v", got.Status, got.Reason, err)
	}
	if len(got.Items) != 1 || got.Items[0].Observation == nil {
		t.Fatalf("items = %+v", got.Items)
	}
	obs := got.Items[0].Observation
	if obs.HealthStatus != changedomain.ObservationHealthFailed || len(obs.Pods) != 1 ||
		obs.Pods[0].Containers[0].LastExitCode == nil || *obs.Pods[0].Containers[0].LastExitCode != 1 ||
		len(obs.Events) != 1 || len(obs.Logs) != 1 || len(obs.Images) != 1 || !obs.Images[0].TagOverwritten {
		t.Fatalf("observation = %+v", obs)
	}
	if len(reader.got) != 1 || reader.got[0] != "ev-1" {
		t.Fatalf("reader ids = %v", reader.got)
	}
}

func TestRecentChangesAdapterIgnoresObservationReadFailure(t *testing.T) {
	changes := &fakeChangeLister{}
	releases := &fakeReleaseLister{rows: []changedomain.ReleaseEvent{{
		EventID: "ev-1", ServiceName: "signoz", Environment: "prod",
		Kind: changedomain.ReleaseKindRelease, Status: changedomain.ReleaseStatusSuccess,
		StartedAt: time.Unix(1500, 0),
	}}}
	a := NewRecentChangesAdapter(changes)
	a.SetReleaseEvents(releases)
	a.SetReleaseObservations(&fakeObservationReader{err: context.DeadlineExceeded})
	a.SetContextResolver(&fakeContextResolver{ctx: &aiapp.RecentChangesContext{ApplicationID: "app-alert", Environment: "prod", RelatedApplicationNames: map[string]string{}}})
	a.SetReleaseResolver(&fakeReleaseResolver{services: map[string]*aiapp.RecentChangesReleaseService{
		"signoz": {ResourceID: "res-signoz", ApplicationID: "app-alert", ApplicationName: "app"},
	}})
	got, err := a.CollectRecentChanges(context.Background(), "u-1", step13Query())
	if err != nil || got.Status != aiapp.EvidenceStatusOK || len(got.Items) != 1 || got.Items[0].Observation != nil {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}
