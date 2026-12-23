package huawei

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const kubeRSJSON = `{"metadata":{"continue":""},"items":[
 {"metadata":{"name":"usage-7d9f","namespace":"prod","ownerReferences":[{"kind":"Deployment","name":"usage","controller":true}]}},
 {"metadata":{"name":"orphan-rs","namespace":"prod"}}
]}`

func kubePodsPage(token string) string {
	if token == "" {
		return `{"metadata":{"continue":"page2"},"items":[
 {"metadata":{"name":"usage-7d9f-abcde","namespace":"prod","uid":"uid-1","creationTimestamp":"2026-12-09T10:00:00Z","ownerReferences":[{"kind":"ReplicaSet","name":"usage-7d9f","controller":true}]},
  "spec":{"nodeName":"node-1"},"status":{"phase":"Running","podIP":"10.51.12.7","startTime":"2026-12-09T10:00:05Z"}},
 {"metadata":{"name":"billing-0","namespace":"prod","uid":"uid-2","ownerReferences":[{"kind":"StatefulSet","name":"billing","controller":true}]},
  "spec":{"nodeName":"node-2"},"status":{"phase":"Running","podIP":"10.51.12.8"}}
]}`
	}
	return `{"metadata":{"continue":""},"items":[
 {"metadata":{"name":"node-exporter-x","namespace":"kube-system","uid":"uid-3","ownerReferences":[{"kind":"DaemonSet","name":"node-exporter","controller":true}]},
  "spec":{"nodeName":"node-1","hostNetwork":true},"status":{"phase":"Running","podIP":"192.168.1.10"}},
 {"metadata":{"name":"bare","namespace":"prod","uid":"uid-4"},"spec":{},"status":{"phase":"Pending"}},
 {"metadata":{"name":"orphan-rs-pod","namespace":"prod","uid":"uid-5","ownerReferences":[{"kind":"ReplicaSet","name":"orphan-rs","controller":true}]},
  "spec":{"nodeName":"node-3"},"status":{"phase":"Running","podIP":"10.51.12.9"}}
]}`
}

func newKubeTestServer(t *testing.T, status int, seen *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			*seen = append(*seen, r.Method+" "+r.URL.RequestURI()+" auth="+r.Header.Get("Authorization"))
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis/apps/v1/replicasets":
			_, _ = w.Write([]byte(kubeRSJSON))
		case "/api/v1/pods":
			_, _ = w.Write([]byte(kubePodsPage(r.URL.Query().Get("continue"))))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func kubeTestClient() *cceKubeClient {
	return &cceKubeClient{httpClient: http.DefaultClient, allowAnyEndpoint: true}
}

func TestCCEKubeClientListPodsResolvesWorkloadsAndPages(t *testing.T) {
	var seen []string
	server := newKubeTestServer(t, http.StatusOK, &seen)
	defer server.Close()

	pods, err := kubeTestClient().ListPods(context.Background(), AKSKCredential{AccessKey: "AK", SecretKey: "SK"},
		CCEKubeTarget{ClusterID: "cluster-1", Region: "cn-north-4", EndpointTemplate: server.URL})
	if err != nil {
		t.Fatalf("list pods: %v (seen: %v)", err, seen)
	}
	if len(pods) != 5 {
		t.Fatalf("expected both pages: %+v", pods)
	}
	byName := map[string]K8sPod{}
	for _, pod := range pods {
		byName[pod.Name] = pod
	}
	if pod := byName["usage-7d9f-abcde"]; pod.WorkloadKind != "Deployment" || pod.WorkloadName != "usage" || pod.PodIP != "10.51.12.7" || pod.NodeName != "node-1" || pod.StartedAt.IsZero() || pod.StartedAt.Format("15:04:05") != "10:00:05" {
		t.Fatalf("replicaset must resolve to its deployment and prefer status.startTime: %+v", pod)
	}
	if pod := byName["billing-0"]; pod.WorkloadKind != "StatefulSet" || pod.WorkloadName != "billing" {
		t.Fatalf("statefulset owner: %+v", pod)
	}
	if pod := byName["orphan-rs-pod"]; pod.WorkloadKind != "ReplicaSet" || pod.WorkloadName != "orphan-rs" {
		t.Fatalf("a replicaset without a deployment owner stays a replicaset: %+v", pod)
	}
	if pod := byName["bare"]; pod.WorkloadKind != "Pod" || pod.WorkloadName != "bare" || pod.PodIP != "" {
		t.Fatalf("bare pod: %+v", pod)
	}
	if !byName["node-exporter-x"].HostNetwork {
		t.Fatalf("hostNetwork must be surfaced so the inventory can skip node IPs: %+v", byName["node-exporter-x"])
	}
	joined := strings.Join(seen, "\n")
	if !strings.Contains(joined, "limit=500") || !strings.Contains(joined, "continue=page2") {
		t.Fatalf("requests must paginate with limit/continue: %s", joined)
	}
	for _, line := range seen {
		if !strings.HasPrefix(line, "GET ") {
			t.Fatalf("only GET is allowed: %s", line)
		}
		if !strings.Contains(line, "auth=SDK-HMAC-SHA256 Access=AK") {
			t.Fatalf("requests must carry the AK/SK signature: %s", line)
		}
		if strings.Contains(line, "SK,") || strings.Contains(line, "Signature=SK") {
			t.Fatalf("secret key must never be sent: %s", line)
		}
	}
}

func TestCCEKubeClientMapsForbiddenAndServerErrors(t *testing.T) {
	forbidden := newKubeTestServer(t, http.StatusForbidden, nil)
	defer forbidden.Close()
	_, err := kubeTestClient().ListPods(context.Background(), AKSKCredential{AccessKey: "AK", SecretKey: "SK"},
		CCEKubeTarget{ClusterID: "c1", Region: "cn-north-4", EndpointTemplate: forbidden.URL})
	if !errors.Is(err, ErrCCEKubeForbidden) {
		t.Fatalf("403 must map to ErrCCEKubeForbidden: %v", err)
	}
	broken := newKubeTestServer(t, http.StatusBadGateway, nil)
	defer broken.Close()
	_, err = kubeTestClient().ListPods(context.Background(), AKSKCredential{AccessKey: "AK", SecretKey: "SK"},
		CCEKubeTarget{ClusterID: "c1", Region: "cn-north-4", EndpointTemplate: broken.URL})
	if err == nil || errors.Is(err, ErrCCEKubeForbidden) {
		t.Fatalf("5xx is an availability error, not an RBAC denial: %v", err)
	}
}

func TestCCEKubeClientEndpointValidation(t *testing.T) {
	prod := &cceKubeClient{httpClient: http.DefaultClient}
	cred := AKSKCredential{AccessKey: "AK", SecretKey: "SK"}
	cases := []CCEKubeTarget{
		{ClusterID: "c1", Region: "cn-north-4", EndpointTemplate: "http://{cluster_id}.cce.{region}.myhuaweicloud.com"},
		{ClusterID: "c1", Region: "cn-north-4", EndpointTemplate: "https://169.254.169.254"},
		{ClusterID: "c1", Region: "cn-north-4", EndpointTemplate: "https://evil.example.com"},
		{ClusterID: "c1/../x", Region: "cn-north-4"},
		{ClusterID: "c1", Region: "cn north"},
		{ClusterID: "", Region: "cn-north-4"},
	}
	for _, target := range cases {
		if _, err := prod.ListPods(context.Background(), cred, target); err == nil {
			t.Errorf("target %+v must be rejected before any request is made", target)
		}
	}
	base, err := prod.resolveBase(CCEKubeTarget{ClusterID: "abc-123", Region: "cn-north-4"})
	if err != nil || base != "https://abc-123.cce.cn-north-4.myhuaweicloud.com" {
		t.Fatalf("default template: %q %v", base, err)
	}
}

func TestCCEKubeClientRetriesRateLimit(t *testing.T) {
	var mu sync.Mutex
	counts := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		counts[r.URL.Path]++
		call := counts[r.URL.Path]
		mu.Unlock()
		if call == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis/apps/v1/replicasets":
			_, _ = w.Write([]byte(kubeRSJSON))
		case "/api/v1/pods":
			_, _ = w.Write([]byte(kubePodsPage(r.URL.Query().Get("continue"))))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := &cceKubeClient{httpClient: http.DefaultClient, allowAnyEndpoint: true, rateLimitBaseDelay: time.Millisecond}
	pods, err := client.ListPods(context.Background(), AKSKCredential{AccessKey: "AK", SecretKey: "SK"},
		CCEKubeTarget{ClusterID: "cluster-1", Region: "cn-north-4", EndpointTemplate: server.URL})
	if err != nil {
		t.Fatalf("429 should be retried transparently: %v", err)
	}
	if len(pods) != 5 {
		t.Fatalf("expected both pages after retry: %+v", pods)
	}
	mu.Lock()
	defer mu.Unlock()
	if counts["/apis/apps/v1/replicasets"] != 2 || counts["/api/v1/pods"] != 3 {
		t.Fatalf("each throttled request must be retried once: %+v", counts)
	}
}

func TestCCEKubeClientCheckPodsReadonlyUsesLightweightRequest(t *testing.T) {
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"metadata":{"continue":""},"items":[]}`))
	}))
	defer server.Close()
	err := kubeTestClient().CheckPodsReadonly(context.Background(), AKSKCredential{AccessKey: "AK", SecretKey: "SK"},
		CCEKubeTarget{ClusterID: "cluster-1", Region: "cn-north-4", EndpointTemplate: server.URL})
	if err != nil {
		t.Fatalf("check pods readonly: %v", err)
	}
	if len(seen) != 1 || seen[0] != "GET /api/v1/pods?limit=1" {
		t.Fatalf("access probe must be a single limit=1 pods request: %v", seen)
	}
}

func TestCCEKubeClientRateLimitExhaustedIsAvailabilityError(t *testing.T) {
	var seen []string
	server := newKubeTestServer(t, http.StatusTooManyRequests, &seen)
	defer server.Close()
	client := &cceKubeClient{httpClient: http.DefaultClient, allowAnyEndpoint: true, rateLimitBaseDelay: time.Millisecond}
	_, err := client.ListPods(context.Background(), AKSKCredential{AccessKey: "AK", SecretKey: "SK"},
		CCEKubeTarget{ClusterID: "cluster-1", Region: "cn-north-4", EndpointTemplate: server.URL})
	if err == nil || errors.Is(err, ErrCCEKubeForbidden) {
		t.Fatalf("persistent 429 is an availability error, not RBAC: %v", err)
	}
	if !strings.Contains(err.Error(), "429") {
		t.Fatalf("error should carry status 429: %v", err)
	}
	if len(seen) != cceKubeMaxAttempts {
		t.Fatalf("expected %d attempts, got %d", cceKubeMaxAttempts, len(seen))
	}
}
