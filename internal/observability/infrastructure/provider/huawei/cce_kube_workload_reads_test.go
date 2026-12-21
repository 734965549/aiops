package huawei

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// workloadReadsServer 按路径返回事件/ReplicaSet/Pod 三类最小响应。
func workloadReadsServer(t *testing.T, seen *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			*seen = append(*seen, r.Method+" "+r.URL.RequestURI())
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces/prod/events":
			if r.URL.Query().Get("continue") == "" {
				_, _ = w.Write([]byte(`{"metadata":{"continue":"ev2"},"items":[
 {"metadata":{"name":"ev-1","namespace":"prod","creationTimestamp":"2026-12-09T15:00:00Z"},
  "involvedObject":{"kind":"Pod","name":"usage-7d9f-abcde","namespace":"prod"},
  "type":"Warning","reason":"BackOff","message":"Back-off restarting failed container\nvery long detail line","count":7,
  "firstTimestamp":"2026-12-09T14:30:00Z","lastTimestamp":"2026-12-09T15:20:00Z"}
]}`))
				return
			}
			_, _ = w.Write([]byte(`{"metadata":{"continue":""},"items":[
 {"metadata":{"name":"ev-2","namespace":"prod"},
  "involvedObject":{"kind":"Deployment","name":"usage","namespace":"prod"},
  "type":"Normal","reason":"ScalingReplicaSet","message":"Scaled up replica set usage-7d9f to 3",
  "eventTime":"2026-12-09T14:00:00Z","series":{"count":2,"lastObservedTime":"2026-12-09T14:05:00Z"}}
]}`))
		case "/apis/apps/v1/namespaces/prod/replicasets":
			_, _ = w.Write([]byte(`{"metadata":{"continue":""},"items":[
 {"metadata":{"name":"usage-7d9f","namespace":"prod","creationTimestamp":"2026-12-09T14:00:00Z",
   "annotations":{"deployment.kubernetes.io/revision":"7"},
   "ownerReferences":[{"kind":"Deployment","name":"usage","controller":true}]},
  "spec":{"replicas":3,"template":{"spec":{"containers":[{"image":"registry.local/usage:1.4.0"},{"image":"registry.local/usage:1.4.0"},{"image":"registry.local/sidecar:0.2"}]}}},
  "status":{"readyReplicas":3}},
 {"metadata":{"name":"usage-6c8e","namespace":"prod","creationTimestamp":"2026-12-05T09:00:00Z",
   "annotations":{"deployment.kubernetes.io/revision":"6"},
   "ownerReferences":[{"kind":"Deployment","name":"usage","controller":true}]},
  "spec":{"replicas":0,"template":{"spec":{"containers":[{"image":"registry.local/usage:1.3.2"}]}}},
  "status":{"readyReplicas":0}}
]}`))
		case "/apis/apps/v1/replicasets":
			_, _ = w.Write([]byte(kubeRSJSON))
		case "/api/v1/namespaces/prod/pods":
			_, _ = w.Write([]byte(`{"metadata":{"continue":""},"items":[
 {"metadata":{"name":"usage-7d9f-abcde","namespace":"prod","uid":"uid-1","ownerReferences":[{"kind":"ReplicaSet","name":"usage-7d9f","controller":true}]},
  "spec":{"nodeName":"node-1"},"status":{"phase":"Running","podIP":"10.51.12.7"}}
]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestListNamespaceEventsParsesSeriesAndLegacyForms(t *testing.T) {
	var seen []string
	server := workloadReadsServer(t, &seen)
	defer server.Close()

	events, err := kubeTestClient().ListNamespaceEvents(context.Background(), AKSKCredential{AccessKey: "AK", SecretKey: "SK"},
		CCEKubeTarget{ClusterID: "c1", Region: "cn-north-4", EndpointTemplate: server.URL}, "prod")
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("expected both event pages: %+v", events)
	}
	legacy := events[0]
	if legacy.InvolvedKind != "Pod" || legacy.InvolvedName != "usage-7d9f-abcde" || legacy.Type != "Warning" || legacy.Reason != "BackOff" || legacy.Count != 7 {
		t.Fatalf("legacy event fields: %+v", legacy)
	}
	if legacy.FirstSeenUnix == 0 || legacy.FirstSeenUnix >= legacy.LastSeenUnix {
		t.Fatalf("first<=last required: %+v", legacy)
	}
	if strings.Contains(legacy.Message, "\n") || strings.Contains(legacy.Message, "very long detail") {
		t.Fatalf("message must be first line only: %q", legacy.Message)
	}
	if legacy.Message != "Back-off restarting failed container" {
		t.Fatalf("message first line: %q", legacy.Message)
	}
	series := events[1]
	if series.Count != 2 || series.Reason != "ScalingReplicaSet" || series.InvolvedKind != "Deployment" {
		t.Fatalf("series form must override count: %+v", series)
	}
	if series.LastSeenUnix <= series.FirstSeenUnix {
		t.Fatalf("series lastObservedTime must win: %+v", series)
	}
	joined := strings.Join(seen, "\n")
	if !strings.Contains(joined, "/api/v1/namespaces/prod/events") || !strings.Contains(joined, "continue=ev2") {
		t.Fatalf("events must paginate within the namespace path: %s", joined)
	}
}

func TestListNamespaceEventsRejectsInvalidNamespace(t *testing.T) {
	client := kubeTestClient()
	cred := AKSKCredential{AccessKey: "AK", SecretKey: "SK"}
	for _, ns := range []string{"", "Prod", "../x", "a/b", "bad ns", "-lead", strings.Repeat("a", 64)} {
		if _, err := client.ListNamespaceEvents(context.Background(), cred,
			CCEKubeTarget{ClusterID: "c1", Region: "cn-north-4", EndpointTemplate: "http://127.0.0.1:1"}, ns); err == nil {
			t.Errorf("namespace %q must be rejected before any request", ns)
		}
	}
}

func TestListNamespaceReplicaSetsParsesRolloutFields(t *testing.T) {
	server := workloadReadsServer(t, nil)
	defer server.Close()

	sets, err := kubeTestClient().ListNamespaceReplicaSets(context.Background(), AKSKCredential{AccessKey: "AK", SecretKey: "SK"},
		CCEKubeTarget{ClusterID: "c1", Region: "cn-north-4", EndpointTemplate: server.URL}, "prod")
	if err != nil {
		t.Fatalf("list replicasets: %v", err)
	}
	if len(sets) != 2 {
		t.Fatalf("expected two replicasets: %+v", sets)
	}
	active := sets[0]
	if active.Deployment != "usage" || active.Revision != "7" || active.Desired != 3 || active.Ready != 3 || active.CreatedAtUnix == 0 {
		t.Fatalf("active replicaset: %+v", active)
	}
	if len(active.Images) != 2 || active.Images[0] != "registry.local/usage:1.4.0" {
		t.Fatalf("images must dedupe: %+v", active.Images)
	}
	retired := sets[1]
	if retired.Revision != "6" || retired.Desired != 0 {
		t.Fatalf("retired revision keeps zero desired: %+v", retired)
	}
}

func TestListNamespacePodsStaysInNamespace(t *testing.T) {
	var seen []string
	server := workloadReadsServer(t, &seen)
	defer server.Close()

	pods, err := kubeTestClient().ListNamespacePods(context.Background(), AKSKCredential{AccessKey: "AK", SecretKey: "SK"},
		CCEKubeTarget{ClusterID: "c1", Region: "cn-north-4", EndpointTemplate: server.URL}, "prod")
	if err != nil {
		t.Fatalf("list namespace pods: %v", err)
	}
	if len(pods) != 1 || pods[0].WorkloadKind != "Deployment" || pods[0].WorkloadName != "usage" {
		t.Fatalf("namespace pods with workload resolution: %+v", pods)
	}
	joined := strings.Join(seen, "\n")
	if !strings.Contains(joined, "/api/v1/namespaces/prod/pods") {
		t.Fatalf("pods must be read within the namespace path: %s", joined)
	}
}

func TestKubeTimeUnixZeroSafe(t *testing.T) {
	if got := kubeTimeUnix(""); got != 0 {
		t.Fatalf("empty time must be zero: %d", got)
	}
	if got := kubeTimeUnix("not-a-time"); got != 0 {
		t.Fatalf("garbage time must be zero: %d", got)
	}
	if got := kubeTimeUnix("2026-12-09T15:00:00Z"); got <= 0 {
		t.Fatalf("valid time must parse positive: %d", got)
	}
}
