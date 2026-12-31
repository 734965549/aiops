package huawei

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestListPodLogsReadsPreviousWithSanitization(t *testing.T) {
	var gotQuery url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/namespaces/signoz-test/pods/signoz-0/log" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		gotQuery = r.URL.Query()
		_, _ = w.Write([]byte("starting signoz\npassword=super-secret\ntoken: abc123\nAuthorization: Bearer eyJhbGci.payload.sig\nconnect postgres://user:pass@db:5432/app\nexec user process caused: no such file or directory\n"))
	}))
	defer server.Close()

	client := &cceKubeClient{httpClient: http.DefaultClient, allowAnyEndpoint: true}
	result, err := client.ListPodLogs(context.Background(), AKSKCredential{AccessKey: "ak", SecretKey: "sk"},
		CCEKubeTarget{ClusterID: "cluster-1", Region: "cn-south-1", EndpointTemplate: server.URL},
		PodLogRequest{Namespace: "signoz-test", Pod: "signoz-0", Container: "signoz", Previous: true, TailLines: 50})
	if err != nil {
		t.Fatalf("list pod logs: %v", err)
	}
	if gotQuery.Get("previous") != "true" || gotQuery.Get("container") != "signoz" || gotQuery.Get("tailLines") != "50" {
		t.Fatalf("query = %v", gotQuery)
	}
	if !strings.Contains(result.Content, "no such file or directory") {
		t.Fatalf("content missing failure line: %q", result.Content)
	}
	for _, secret := range []string{"super-secret", "abc123", "eyJhbGci", "user:pass"} {
		if strings.Contains(result.Content, secret) {
			t.Fatalf("content leaked %q: %q", secret, result.Content)
		}
	}
	if result.Truncated {
		t.Fatalf("short log should not be truncated")
	}
}

func TestListPodLogsMapsUnavailableAndForbidden(t *testing.T) {
	status := http.StatusBadRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
	}))
	defer server.Close()
	client := &cceKubeClient{httpClient: http.DefaultClient, allowAnyEndpoint: true}
	target := CCEKubeTarget{ClusterID: "cluster-1", Region: "cn-south-1", EndpointTemplate: server.URL}
	_, err := client.ListPodLogs(context.Background(), AKSKCredential{AccessKey: "ak", SecretKey: "sk"}, target,
		PodLogRequest{Namespace: "ns", Pod: "pod-0", Container: "app", Previous: true})
	if !errors.Is(err, ErrPodLogsUnavailable) {
		t.Fatalf("400 err = %v, want unavailable", err)
	}
	status = http.StatusForbidden
	_, err = client.ListPodLogs(context.Background(), AKSKCredential{AccessKey: "ak", SecretKey: "sk"}, target,
		PodLogRequest{Namespace: "ns", Pod: "pod-0", Container: "app"})
	if !errors.Is(err, ErrCCEKubeForbidden) {
		t.Fatalf("403 err = %v, want forbidden", err)
	}
}

func TestSanitizeAndTrimPodLogsKeepsTail(t *testing.T) {
	content := strings.Repeat("line\n", 100) + "secret=last-line-secret\ntail-marker\n"
	trimmed, truncated := SanitizeAndTrimPodLogs(content, 80)
	if !truncated || len(trimmed) > 80 || !strings.Contains(trimmed, "tail-marker") {
		t.Fatalf("trimmed=%q truncated=%v", trimmed, truncated)
	}
	if strings.Contains(trimmed, "last-line-secret") {
		t.Fatalf("secret leaked: %q", trimmed)
	}
}

func TestListPodLogsRejectsInvalidNames(t *testing.T) {
	client := &cceKubeClient{httpClient: http.DefaultClient, allowAnyEndpoint: true}
	target := CCEKubeTarget{ClusterID: "cluster-1", Region: "cn-south-1", EndpointTemplate: "https://127.0.0.1"}
	for _, in := range []PodLogRequest{
		{Namespace: "../etc", Pod: "pod-0"},
		{Namespace: "ns", Pod: "pod/0"},
		{Namespace: "ns", Pod: "pod-0", Container: "bad container"},
	} {
		if _, err := client.ListPodLogs(context.Background(), AKSKCredential{}, target, in); err == nil {
			t.Fatalf("expected invalid argument for %+v", in)
		}
	}
}
