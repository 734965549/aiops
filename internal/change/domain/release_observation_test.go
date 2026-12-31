package domain

import "testing"

func TestEvaluateReleaseObservationHealth(t *testing.T) {
	cases := []struct {
		name    string
		summary ReleaseObservationSummary
		want    string
	}{
		{name: "empty unknown", summary: ReleaseObservationSummary{}, want: ObservationHealthUnknown},
		{
			name: "crashloopbackoff exit 1 failed",
			summary: ReleaseObservationSummary{Desired: 1, Ready: 0, Unavailable: 1, Pods: []ReleaseObservedPod{{
				Name: "signoz-0", Phase: "Running", Ready: false, RestartCount: 3,
				Containers: []ReleaseObservedContainer{{
					Name: "signoz", WaitingReason: "CrashLoopBackOff",
					LastTerminated: &ReleaseObservedTerminated{ExitCode: 1, Reason: "Error"},
				}},
			}}},
			want: ObservationHealthFailed,
		},
		{
			name: "workload failed condition",
			summary: ReleaseObservationSummary{
				Desired: 1, Ready: 1, FailedReason: "ProgressDeadlineExceeded",
			},
			want: ObservationHealthFailed,
		},
		{
			name: "ready less than desired degraded",
			summary: ReleaseObservationSummary{
				Desired: 2, Ready: 1,
				Pods: []ReleaseObservedPod{{Name: "app-1", Ready: false}},
			},
			want: ObservationHealthDegraded,
		},
		{
			name: "restart with ready degraded",
			summary: ReleaseObservationSummary{
				Desired: 1, Ready: 1,
				Pods: []ReleaseObservedPod{{Name: "app-0", Ready: true, RestartCount: 1}},
			},
			want: ObservationHealthDegraded,
		},
		{
			name: "all ready healthy",
			summary: ReleaseObservationSummary{
				Desired: 1, Ready: 1,
				Pods: []ReleaseObservedPod{{Name: "app-0", Ready: true, Containers: []ReleaseObservedContainer{{Name: "app", Ready: true}}}},
			},
			want: ObservationHealthHealthy,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := EvaluateReleaseObservationHealth(tc.summary); got != tc.want {
				t.Fatalf("health = %s, want %s", got, tc.want)
			}
		})
	}
}
