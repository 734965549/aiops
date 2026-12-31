package application

import (
	"strings"
	"testing"
	"time"
)

func TestBuildReleaseHealthFactsFromObservation(t *testing.T) {
	exitCode := int32(1)
	updated := time.Date(2026, 12, 31, 10, 16, 8, 0, time.UTC)
	result := &RecentChangesResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-chg", ApplicationID: "app-1",
		Items: []RecentChangeItem{{
			EventID: "rel-1", ServiceName: "signoz", Kind: "release", Status: "running", StartedAt: 1798702560,
			Observation: &ReleaseObservationItem{
				HealthStatus: "failed", ObservedAt: 1798702600, Desired: 1, Ready: 0, Unavailable: 1,
				FailedReason: "ProgressDeadlineExceeded",
				Pods: []ReleaseObservationPod{{
					Name: "signoz-0", Phase: "Running", Ready: false, RestartCount: 3,
					Containers: []ReleaseObservationCont{{
						Name: "signoz", WaitingReason: "CrashLoopBackOff",
						LastExitCode: &exitCode, LastExitReason: "Error",
						LastExitMessage: "exec user process caused: no such file or directory",
					}},
				}},
				Events: []ReleaseObservationEvent{{
					Type: "Warning", Reason: "BackOff", Message: "Back-off restarting failed container",
					InvolvedKind: "Pod", InvolvedName: "signoz-0", Count: 6,
				}},
				Logs: []ReleaseObservationLog{{
					Pod: "signoz-0", Container: "signoz", Previous: true,
					Content: "starting signoz\npassword=***\nexec user process caused: no such file or directory\n",
				}},
				Images: []ReleaseObservationImage{{
					Image: "swr.cn-south-1.myhuaweicloud.com/codearts_test/signoz:1.0.37",
					Found: true, Tag: "1.0.37", Digest: "sha256:aaa",
					TagUpdatedAt: updated.Unix(), TagOverwritten: true,
				}},
			},
		}},
	}
	data := &chatContextData{
		EvidenceItems: []EvidenceEnvelope{{
			EvidenceID: "ev-chg", Type: "recent_changes", Status: EvidenceStatusOK, Payload: result,
		}},
	}
	loc := time.FixedZone("CST", 8*3600)
	facts := buildReleaseHealthFacts(data, loc)
	if len(facts) < 4 {
		t.Fatalf("facts = %+v", facts)
	}
	joined := ""
	for _, fact := range facts {
		if fact.EvidenceID != "ev-chg" || !strings.HasPrefix(fact.Pointer, "/items/0/observation") {
			t.Fatalf("fact anchor = %+v", fact)
		}
		joined += fact.Statement + "\n"
	}
	for _, want := range []string{
		"工作负载健康 failed", "ProgressDeadlineExceeded", "ready 0/1", "重启 3 次",
		"CrashLoopBackOff", "exit=1", "no such file or directory",
		"BackOff ×6", "容器日志摘录", "signoz-0/signoz(previous)",
		"tag 疑似被覆盖", "规则线索",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("facts missing %q:\n%s", want, joined)
		}
	}
}

func TestBuildReleaseHealthFactsFromK8sEventsEvidence(t *testing.T) {
	exitCode := int32(137)
	data := &chatContextData{
		EvidenceItems: []EvidenceEnvelope{{
			EvidenceID: "ev-k8s", Type: "k8s_workload_events", Status: EvidenceStatusOK,
			Payload: &K8sWorkloadEventsResult{
				Status: EvidenceStatusOK, EvidenceID: "ev-k8s",
				Workloads: []K8sWorkloadEventsWorkload{{
					Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "orders",
					Status: "ok",
					Pods: []K8sPodHealth{{
						Name: "orders-abc", Phase: "Running", Ready: false, RestartCount: 2,
						Containers: []K8sContainerHealth{{
							Name: "orders", WaitingReason: "CrashLoopBackOff",
							LastExitCode: &exitCode, LastTerminatedReason: "OOMKilled",
						}},
					}},
					Events: []K8sWorkloadEvent{{
						Type: "Warning", Reason: "BackOff", Message: "Back-off restarting failed container",
						InvolvedKind: "Pod", InvolvedName: "orders-abc", Count: 4,
					}},
				}},
			},
		}},
	}
	facts := buildReleaseHealthFacts(data, time.UTC)
	joined := ""
	for _, fact := range facts {
		joined += fact.Statement + "\n"
	}
	for _, want := range []string{
		"prod/Deployment/orders 当前 Pod 健康：ready 0/1", "CrashLoopBackOff", "OOMKilled", "BackOff ×4",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("facts missing %q:\n%s", want, joined)
		}
	}
}
