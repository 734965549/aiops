package asset

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	integdomain "github.com/734965549/aiops/internal/integration/domain"
	"github.com/734965549/aiops/internal/observability/infrastructure/provider/signoz"
)

// service_workload_scanner_test.go 批次 G6：扫描完整性统计钉值——
// 账号解析失败、数据源失败必须如实计数，供证据缺口探测区分"扫描失败"与"确实无数据"。

type fakeScannerAccounts struct {
	accounts []integdomain.IntegrationAccount
}

func (f *fakeScannerAccounts) Create(ctx context.Context, account *integdomain.IntegrationAccount) error {
	return nil
}
func (f *fakeScannerAccounts) Update(ctx context.Context, account *integdomain.IntegrationAccount) error {
	return nil
}
func (f *fakeScannerAccounts) GetByID(ctx context.Context, accountID string) (*integdomain.IntegrationAccount, error) {
	return nil, nil
}
func (f *fakeScannerAccounts) List(ctx context.Context, filter integdomain.AccountFilter) ([]integdomain.IntegrationAccount, error) {
	return f.accounts, nil
}
func (f *fakeScannerAccounts) Count(ctx context.Context, filter integdomain.AccountFilter) (int64, error) {
	return int64(len(f.accounts)), nil
}
func (f *fakeScannerAccounts) SoftDelete(ctx context.Context, accountID string) error { return nil }

type fakeScannerCredentials struct {
	byAccount map[string]*integdomain.CredentialRef
}

func (f *fakeScannerCredentials) Create(ctx context.Context, ref *integdomain.CredentialRef) error {
	return nil
}
func (f *fakeScannerCredentials) Update(ctx context.Context, ref *integdomain.CredentialRef) error {
	return nil
}
func (f *fakeScannerCredentials) GetByAccountID(ctx context.Context, accountID string) (*integdomain.CredentialRef, error) {
	return f.byAccount[accountID], nil
}
func (f *fakeScannerCredentials) DeleteByAccountID(ctx context.Context, accountID string) error {
	return nil
}

type fakeScannerVault struct {
	baseURL string
}

func (f *fakeScannerVault) Encrypt(material integdomain.CredentialMaterial) ([]byte, string, error) {
	return nil, "", nil
}
func (f *fakeScannerVault) Decrypt(ciphertext []byte) (integdomain.CredentialMaterial, error) {
	return integdomain.CredentialMaterial{"base_url": f.baseURL, "api_token": "tok"}, nil
}
func (f *fakeScannerVault) Fingerprint(material integdomain.CredentialMaterial) string { return "" }

func TestScanServiceWorkloadsWithStatsCountsFailures(t *testing.T) {
	// 账号一：logs 成功返回一条观测、traces 500 失败 → sources_failed=1；
	// 账号二：无凭据引用（端点解析跳过）→ accounts_failed=1。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		raw := string(body)
		if strings.Contains(raw, `"traces"`) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if !strings.Contains(raw, `"k8s.deployment.name"`) {
			_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"queryName":"A","series":[]}]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"queryName":"A","series":[
			{"labels":{"service.name":"svc","k8s.deployment.name":"dep"},"points":[{"timestamp":1,"value":"2"}]}
		]}]}}`))
	}))
	defer server.Close()

	accounts := &fakeScannerAccounts{accounts: []integdomain.IntegrationAccount{
		{AccountID: "acc-ok", Provider: integdomain.ProviderSigNoz, CredentialRefID: "ref-1"},
		{AccountID: "acc-no-cred", Provider: integdomain.ProviderSigNoz},
	}}
	credentials := &fakeScannerCredentials{byAccount: map[string]*integdomain.CredentialRef{
		"acc-ok": {CredentialRefID: "ref-1", Ciphertext: []byte("cipher")},
	}}
	resolver := signoz.NewEndpointResolver(credentials, &fakeScannerVault{baseURL: server.URL})
	scanner := NewServiceWorkloadSigNozScanner(accounts, resolver)

	observations, stats, err := scanner.ScanServiceWorkloadsWithStats(context.Background(), time.Hour)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if stats.AccountsTotal != 2 || stats.AccountsResolved != 1 || stats.AccountsFailed != 1 {
		t.Fatalf("account stats wrong: %+v", stats)
	}
	if stats.SourcesTotal != 2 || stats.SourcesFailed != 1 {
		t.Fatalf("source stats wrong: %+v", stats)
	}
	if len(observations) != 1 || observations[0].ServiceName != "svc" {
		t.Fatalf("observations wrong: %+v", observations)
	}
}

func TestScanServiceWorkloadsAdaptiveWindowDegradesOnServerLimit(t *testing.T) {
	var failedLarge int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var envelope struct {
			Start int64 `json:"start"`
			End   int64 `json:"end"`
		}
		_ = json.Unmarshal(body, &envelope)
		if envelope.End-envelope.Start > 10*60*1000 {
			failedLarge++
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if !strings.Contains(string(body), `"k8s.deployment.name"`) {
			_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"queryName":"A","series":[]}]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"queryName":"A","series":[
			{"labels":{"service.name":"svc","k8s.deployment.name":"dep"},"values":[{"timestamp":1,"value":4}]}
		]}]}}`))
	}))
	defer server.Close()

	accounts := &fakeScannerAccounts{accounts: []integdomain.IntegrationAccount{
		{AccountID: "acc-ok", Provider: integdomain.ProviderSigNoz, CredentialRefID: "ref-1"},
	}}
	credentials := &fakeScannerCredentials{byAccount: map[string]*integdomain.CredentialRef{
		"acc-ok": {CredentialRefID: "ref-1", Ciphertext: []byte("cipher")},
	}}
	resolver := signoz.NewEndpointResolver(credentials, &fakeScannerVault{baseURL: server.URL})
	scanner := NewServiceWorkloadSigNozScanner(accounts, resolver)

	observations, stats, err := scanner.ScanServiceWorkloadsWithStats(context.Background(), time.Hour)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if stats.EffectiveWindowSeconds != 600 {
		t.Fatalf("effective window should degrade to 10m: %+v", stats)
	}
	if stats.SourcesFailed != 0 || failedLarge == 0 {
		t.Fatalf("expected adaptive retries to recover from 5xx: stats=%+v failed_large=%d", stats, failedLarge)
	}
	if len(observations) != 2 {
		t.Fatalf("expected logs+traces observations after degradation: %+v", observations)
	}
}
