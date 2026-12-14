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

func zabbixAccount() domain.IntegrationAccount {
	return domain.IntegrationAccount{
		AccountID: "acc-z", Provider: domain.ProviderZabbix, AuthType: domain.AuthAPIToken, Enabled: true,
	}
}

func TestZabbixChecker_ProbeSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(raw, &req)
		switch req.Method {
		case "apiinfo.version":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","result":"7.0.5","id":1}`))
		case "event.get":
			if r.Header.Get("Authorization") != "Bearer tok-1" {
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","error":{"code":-32602,"message":"Not authorized"},"id":1}`))
				return
			}
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","result":[],"id":1}`))
		default:
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","error":{"code":-32601,"message":"Method not found"},"id":1}`))
		}
	}))
	defer server.Close()

	checker := NewZabbixChecker()
	out, err := checker.CheckConnectivity(context.Background(), zabbixAccount(), domain.CredentialMaterial{
		"base_url": server.URL, "api_token": "tok-1",
	})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if out.Status != domain.ConnectivityOK {
		t.Fatalf("expected ok probe, got %+v", out)
	}
}

func TestZabbixChecker_CredentialRejected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(raw, &req)
		if req.Method == "apiinfo.version" {
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","result":"7.0.5","id":1}`))
			return
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","error":{"code":-32602,"message":"Not authorized"},"id":1}`))
	}))
	defer server.Close()

	checker := NewZabbixChecker()
	out, err := checker.CheckConnectivity(context.Background(), zabbixAccount(), domain.CredentialMaterial{
		"base_url": server.URL, "api_token": "bad-tok",
	})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if out.Status != domain.ConnectivityFailed {
		t.Fatalf("rejected credential must be failed probe: %+v", out)
	}
	if !strings.Contains(out.Message, "rejected") {
		t.Fatalf("message should indicate rejection: %q", out.Message)
	}
	// token 不得出现在失败消息中。
	if strings.Contains(out.Message, "bad-tok") {
		t.Fatalf("token leaked into probe message: %q", out.Message)
	}
}

func TestZabbixChecker_UnreachableEndpoint(t *testing.T) {
	checker := NewZabbixChecker()
	out, err := checker.CheckConnectivity(context.Background(), zabbixAccount(), domain.CredentialMaterial{
		"base_url": "http://127.0.0.1:1", "api_token": "tok",
	})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if out.Status != domain.ConnectivityFailed || !strings.Contains(out.Message, "unreachable") {
		t.Fatalf("unreachable must be failed probe: %+v", out)
	}
}

func TestZabbixChecker_RejectsNonTokenAuth(t *testing.T) {
	checker := NewZabbixChecker()
	acc := zabbixAccount()
	acc.AuthType = domain.AuthAKSK
	_, err := checker.CheckConnectivity(context.Background(), acc, domain.CredentialMaterial{"base_url": "http://x"})
	if err != domain.ErrInvalidAuthType {
		t.Fatalf("ak_sk must be rejected for zabbix: %v", err)
	}
}

func TestZabbixChecker_MissingMaterial(t *testing.T) {
	checker := NewZabbixChecker()
	_, err := checker.CheckConnectivity(context.Background(), zabbixAccount(), domain.CredentialMaterial{"api_token": "t"})
	if err != domain.ErrCredentialRequired {
		t.Fatalf("missing base_url must be credential-required: %v", err)
	}
}
