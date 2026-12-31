package huawei

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSnapshotParsesPodHealthAndWorkloadConditions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apis/apps/v1/replicasets":
			_, _ = w.Write([]byte(`{"metadata":{},"items":[]}`))
		case "/api/v1/pods":
			_, _ = w.Write([]byte(`{"metadata":{},"items":[
				{"metadata":{"name":"signoz-0","namespace":"signoz-test","uid":"uid-1","creationTimestamp":"2026-12-31T10:16:26Z"},
				 "spec":{"nodeName":"node-1","containers":[{"image":"swr.cn-south-1.myhuaweicloud.com/codearts_test/signoz:1.0.37"}]},
				 "status":{"phase":"Running","podIP":"10.0.2.67","startTime":"2026-12-31T10:16:26Z",
				   "conditions":[{"type":"Ready","status":"False","reason":"ContainersNotReady","message":"containers with unready status: [signoz]"}],
				   "containerStatuses":[{"name":"signoz","imageID":"docker-pullable://signoz@sha256:aaa","ready":false,"restartCount":3,
				     "state":{"waiting":{"reason":"CrashLoopBackOff","message":"back-off 20s restarting failed container"}},
				     "lastState":{"terminated":{"exitCode":1,"reason":"Error","message":"exec user process caused: no such file or directory","finishedAt":"2026-12-31T10:18:00Z"}}}]}}
			]}`))
		case "/apis/apps/v1/deployments", "/apis/apps/v1/daemonsets":
			_, _ = w.Write([]byte(`{"metadata":{},"items":[]}`))
		case "/apis/apps/v1/statefulsets":
			_, _ = w.Write([]byte(`{"metadata":{},"items":[
				{"metadata":{"name":"signoz","namespace":"signoz-test"},
				 "spec":{"replicas":1,"template":{"spec":{"containers":[{"image":"repo/signoz:1.0.37"}]}}},
				 "status":{"replicas":1,"readyReplicas":0,"updatedReplicas":1,"currentRevision":"signoz-old","updateRevision":"signoz-new","unavailableReplicas":1,
				   "conditions":[{"type":"Progressing","status":"False","reason":"ProgressDeadlineExceeded","message":"rolling update timed out"}]}}
			]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := &cceKubeClient{httpClient: http.DefaultClient, allowAnyEndpoint: true}
	snapshot, err := client.ListClusterSnapshot(context.Background(), AKSKCredential{AccessKey: "ak", SecretKey: "sk"},
		CCEKubeTarget{ClusterID: "cluster-1", Region: "cn-south-1", EndpointTemplate: server.URL})
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snapshot.Pods) != 1 || len(snapshot.StatefulSets) != 1 {
		t.Fatalf("pods=%d statefulsets=%d", len(snapshot.Pods), len(snapshot.StatefulSets))
	}
	pod := snapshot.Pods[0]
	if pod.Ready || pod.RestartCount != 3 || len(pod.Conditions) != 1 || pod.Conditions[0].Reason != "ContainersNotReady" {
		t.Fatalf("pod health = ready:%v restarts:%d conditions:%+v", pod.Ready, pod.RestartCount, pod.Conditions)
	}
	if len(pod.Containers) != 1 {
		t.Fatalf("containers = %+v", pod.Containers)
	}
	container := pod.Containers[0]
	if container.Name != "signoz" || container.Ready || container.RestartCount != 3 ||
		container.WaitingReason != "CrashLoopBackOff" || container.LastTerminated == nil ||
		container.LastTerminated.ExitCode != 1 || !strings.Contains(container.LastTerminated.Message, "no such file or directory") {
		t.Fatalf("container = %+v last=%+v", container, container.LastTerminated)
	}
	wl := snapshot.StatefulSets[0]
	if wl.Ready != 0 || wl.Desired != 1 || wl.Updated != 1 || wl.Unavailable != 1 ||
		wl.CurrentRevision != "signoz-old" || wl.UpdateRevision != "signoz-new" ||
		wl.FailedReason != "ProgressDeadlineExceeded" || len(wl.Conditions) != 1 {
		t.Fatalf("statefulset = %+v", wl)
	}
}
