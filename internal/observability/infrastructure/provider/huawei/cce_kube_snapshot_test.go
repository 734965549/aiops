package huawei

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestListClusterSnapshotParsesWorkloadsPodsAndDigests(t *testing.T) {
	var mu sync.Mutex
	seen := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/apis/apps/v1/replicasets":
			_, _ = w.Write([]byte(`{"metadata":{},"items":[
				{"metadata":{"name":"order-rs-11","namespace":"prod","creationTimestamp":"2026-12-02T09:00:00Z","annotations":{"deployment.kubernetes.io/revision":"11"},"ownerReferences":[{"kind":"Deployment","name":"order","controller":true}]},
				 "spec":{"replicas":2,"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":"2026-12-02T08:59:00Z"}},"spec":{"containers":[{"image":"repo/app:v2"}]}}},
				 "status":{"readyReplicas":1}},
				{"metadata":{"name":"order-rs-10","namespace":"prod","creationTimestamp":"2026-12-01T09:00:00Z","annotations":{"deployment.kubernetes.io/revision":"10"},"ownerReferences":[{"kind":"Deployment","name":"order","controller":true}]},
				 "spec":{"replicas":0,"template":{"spec":{"containers":[{"image":"repo/app:v1"}]}}},
				 "status":{"readyReplicas":0}}
			]}`))
		case "/api/v1/pods":
			_, _ = w.Write([]byte(`{"metadata":{},"items":[
				{"metadata":{"name":"order-rs-11-abc","namespace":"prod","uid":"uid-1","ownerReferences":[{"kind":"ReplicaSet","name":"order-rs-11","controller":true}]},
				 "spec":{"nodeName":"node-1","hostNetwork":false,"containers":[{"image":"repo/app:v2"}]},
				 "status":{"phase":"Running","podIP":"10.0.0.5","startTime":"2026-12-02T09:01:00Z","containerStatuses":[{"imageID":"docker-pullable://repo/app@sha256:bbb"}]}}
			]}`))
		case "/apis/apps/v1/deployments":
			_, _ = w.Write([]byte(`{"metadata":{},"items":[
				{"metadata":{"name":"order","namespace":"prod","creationTimestamp":"2026-11-01T00:00:00Z"},
				 "spec":{"replicas":2,"template":{"spec":{"containers":[{"image":"repo/app:v2"}]}}},
				 "status":{"replicas":2,"readyReplicas":1,"conditions":[{"type":"Progressing","status":"False","reason":"ProgressDeadlineExceeded"}]}}
			]}`))
		case "/apis/apps/v1/statefulsets":
			_, _ = w.Write([]byte(`{"metadata":{},"items":[
				{"metadata":{"name":"mysql","namespace":"prod","creationTimestamp":"2026-11-02T00:00:00Z"},
				 "spec":{"replicas":2,"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":"2026-12-02T08:00:00Z"}},"spec":{"containers":[{"image":"repo/mysql:8.0"}]}}},
				 "status":{"readyReplicas":2}}
			]}`))
		case "/apis/apps/v1/daemonsets":
			_, _ = w.Write([]byte(`{"metadata":{},"items":[
				{"metadata":{"name":"agent","namespace":"kube-system","creationTimestamp":"2026-11-03T00:00:00Z"},
				 "spec":{"template":{"spec":{"containers":[{"image":"repo/agent:1"}]}}},
				 "status":{"desiredNumberScheduled":3,"numberReady":2}}
			]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := &cceKubeClient{httpClient: http.DefaultClient, allowAnyEndpoint: true}
	target := CCEKubeTarget{ClusterID: "cluster-1", Region: "cn-southwest-2", EndpointTemplate: server.URL}
	snapshot, err := client.ListClusterSnapshot(context.Background(), AKSKCredential{AccessKey: "ak", SecretKey: "sk"}, target)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snapshot.ReplicaSets) != 2 {
		t.Fatalf("replicasets = %d, want 2", len(snapshot.ReplicaSets))
	}
	rs := snapshot.ReplicaSets[0]
	if rs.Deployment != "order" || rs.Revision != "11" || rs.Images[0] != "repo/app:v2" || rs.RestartedAt == "" || rs.CreatedAtUnix == 0 {
		t.Fatalf("replicaset = %+v", rs)
	}
	if len(snapshot.Pods) != 1 {
		t.Fatalf("pods = %d, want 1", len(snapshot.Pods))
	}
	pod := snapshot.Pods[0]
	if pod.WorkloadKind != "Deployment" || pod.WorkloadName != "order" {
		t.Fatalf("pod workload = %s/%s", pod.WorkloadKind, pod.WorkloadName)
	}
	if len(pod.Images) != 1 || pod.Images[0] != "repo/app:v2" || len(pod.ImageDigests) != 1 || !strings.Contains(pod.ImageDigests[0], "sha256:bbb") {
		t.Fatalf("pod images/digests = %+v / %+v", pod.Images, pod.ImageDigests)
	}
	if len(snapshot.Deployments) != 1 {
		t.Fatalf("deployments = %d, want 1", len(snapshot.Deployments))
	}
	dep := snapshot.Deployments[0]
	if dep.Kind != "Deployment" || dep.Name != "order" || dep.Desired != 2 || dep.Ready != 1 || dep.FailedReason != "ProgressDeadlineExceeded" || dep.CreatedAt.IsZero() {
		t.Fatalf("deployment = %+v", dep)
	}
	if len(snapshot.StatefulSets) != 1 || snapshot.StatefulSets[0].Desired != 2 || snapshot.StatefulSets[0].Ready != 2 || snapshot.StatefulSets[0].RestartedAt == "" {
		t.Fatalf("statefulsets = %+v", snapshot.StatefulSets)
	}
	if len(snapshot.DaemonSets) != 1 || snapshot.DaemonSets[0].Desired != 3 || snapshot.DaemonSets[0].Ready != 2 || snapshot.DaemonSets[0].Images[0] != "repo/agent:1" {
		t.Fatalf("daemonsets = %+v", snapshot.DaemonSets)
	}
	mu.Lock()
	gotSeen := append([]string(nil), seen...)
	mu.Unlock()
	if len(gotSeen) != 5 {
		t.Fatalf("requests = %v, want 5 GETs", gotSeen)
	}
	for _, entry := range gotSeen {
		if !strings.HasPrefix(entry, "GET ") {
			t.Fatalf("non-GET request: %s", entry)
		}
	}
}

func TestListClusterSnapshotPagination(t *testing.T) {
	page := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apis/apps/v1/replicasets", "/apis/apps/v1/deployments", "/apis/apps/v1/statefulsets", "/apis/apps/v1/daemonsets":
			_, _ = w.Write([]byte(`{"metadata":{},"items":[]}`))
		case "/api/v1/pods":
			if r.URL.Query().Get("continue") == "" {
				page++
				_, _ = w.Write([]byte(`{"metadata":{"continue":"page-2"},"items":[{"metadata":{"name":"p1","namespace":"ns"}}]}`))
				return
			}
			page++
			_, _ = w.Write([]byte(`{"metadata":{},"items":[{"metadata":{"name":"p2","namespace":"ns"}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := &cceKubeClient{httpClient: http.DefaultClient, allowAnyEndpoint: true}
	snapshot, err := client.ListClusterSnapshot(context.Background(), AKSKCredential{AccessKey: "ak", SecretKey: "sk"},
		CCEKubeTarget{ClusterID: "cluster-1", Region: "cn-southwest-2", EndpointTemplate: server.URL})
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snapshot.Pods) != 2 || page != 2 {
		t.Fatalf("pods=%d pages=%d, want 2/2", len(snapshot.Pods), page)
	}
}

func TestListClusterSnapshotForbidden(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	client := &cceKubeClient{httpClient: http.DefaultClient, allowAnyEndpoint: true}
	_, err := client.ListClusterSnapshot(context.Background(), AKSKCredential{AccessKey: "ak", SecretKey: "sk"},
		CCEKubeTarget{ClusterID: "cluster-1", Region: "cn-southwest-2", EndpointTemplate: server.URL})
	if err == nil || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("err = %v, want forbidden", err)
	}
}
