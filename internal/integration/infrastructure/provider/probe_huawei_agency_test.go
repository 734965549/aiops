package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/integration/domain"
)

func agencyAccount() domain.IntegrationAccount {
	return domain.IntegrationAccount{
		AccountID: "acc-1", Provider: domain.ProviderHuaweiCloud,
		AuthType: domain.AuthAgency, Regions: []string{"cn-north-4"},
	}
}

func TestProbeHuaweiAgencySuccessShape(t *testing.T) {
	var gotBody map[string]any
	var gotToken string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v3/auth/tokens" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		gotToken = r.Header.Get("X-Auth-Token")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	material := domain.CredentialMaterial{
		"agency_name": "ops-agency", "domain_name": "example-corp",
		"security_token": "base-token", "iam_endpoint": server.URL,
	}
	check := probeHuaweiAgency(context.Background(), agencyAccount(), material)
	if check.Status != domain.ConnectivityOK {
		t.Fatalf("expected ok, got %s: %s", check.Status, check.Message)
	}
	if gotToken != "base-token" {
		t.Fatalf("expected X-Auth-Token forwarded, got %q", gotToken)
	}
	// 验证 assume_agency 请求形状。
	auth, _ := gotBody["auth"].(map[string]any)
	identity, _ := auth["identity"].(map[string]any)
	methods, _ := identity["methods"].([]any)
	if len(methods) != 1 || methods[0] != "assume_agency" {
		t.Fatalf("wrong methods: %+v", methods)
	}
	agency, _ := identity["assume_agency"].(map[string]any)
	if agency["agency_name"] != "ops-agency" || agency["domain_name"] != "example-corp" {
		t.Fatalf("wrong assume_agency body: %+v", agency)
	}
}

func TestProbeHuaweiAgencyUnauthorizedHonest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	material := domain.CredentialMaterial{
		"agency_name": "ops-agency", "domain_name": "example-corp", "iam_endpoint": server.URL,
	}
	check := probeHuaweiAgency(context.Background(), agencyAccount(), material)
	if check.Status != domain.ConnectivityFailed {
		t.Fatalf("expected failed, got %s", check.Status)
	}
	if !strings.Contains(check.Message, "401") {
		t.Fatalf("expected honest 401 semantics, got %q", check.Message)
	}
}

func TestProbeHuaweiAgencyForbidden(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	material := domain.CredentialMaterial{
		"agency_name": "ops-agency", "domain_name": "example-corp", "iam_endpoint": server.URL,
	}
	check := probeHuaweiAgency(context.Background(), agencyAccount(), material)
	if check.Status != domain.ConnectivityFailed || !strings.Contains(check.Message, "403") {
		t.Fatalf("expected 403 semantics, got %s %q", check.Status, check.Message)
	}
}

func TestProbeHuaweiAgencyMissingMaterial(t *testing.T) {
	check := probeHuaweiAgency(context.Background(), agencyAccount(), domain.CredentialMaterial{})
	if check.Status != domain.ConnectivityFailed {
		t.Fatalf("expected failed on empty material, got %s", check.Status)
	}
}
