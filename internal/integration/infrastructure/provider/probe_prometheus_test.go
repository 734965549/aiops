package provider

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/734965549/aiops/internal/integration/domain"
)

func testPromAccount() domain.IntegrationAccount {
	return domain.IntegrationAccount{
		AccountID: "acc-test",
		Provider:  domain.ProviderPrometheus,
		AuthType:  domain.AuthAPIToken,
	}
}

func TestPrometheusProbeOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/status/buildinfo" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"success"}`))
	}))
	defer srv.Close()
	res := probePrometheusBuildinfo(testPromAccount(), srv.URL, "tok")
	if res.Status != domain.ConnectivityOK {
		t.Fatalf("status=%s msg=%s", res.Status, res.Message)
	}
}

func TestPrometheusProbeTokenRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	res := probePrometheusBuildinfo(testPromAccount(), srv.URL, "bad")
	if res.Status != domain.ConnectivityFailed {
		t.Fatalf("status=%s", res.Status)
	}
	if res.Message != "prometheus api token rejected" {
		t.Fatalf("msg=%s", res.Message)
	}
}

func TestPrometheusProbeServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	res := probePrometheusBuildinfo(testPromAccount(), srv.URL, "")
	if res.Status != domain.ConnectivityFailed {
		t.Fatalf("status=%s", res.Status)
	}
}

func TestPrometheusProbeUnreachable(t *testing.T) {
	res := probePrometheusBuildinfo(testPromAccount(), "http://127.0.0.1:1", "")
	if res.Status != domain.ConnectivityFailed {
		t.Fatalf("status=%s", res.Status)
	}
}

func TestPrometheusProbeInvalidBaseURL(t *testing.T) {
	res := probePrometheusBuildinfo(testPromAccount(), "not-a-url", "")
	if res.Status != domain.ConnectivityFailed {
		t.Fatalf("status=%s", res.Status)
	}
}
