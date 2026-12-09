package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/integration/domain"
	"github.com/google/uuid"
)

var lokiProbeHTTPClient = &http.Client{Timeout: 10 * time.Second}

// LokiChecker Loki 连通性探测（批次 7c）。
type LokiChecker struct{ baseChecker }

func NewLokiChecker() *LokiChecker {
	return &LokiChecker{baseChecker{provider: domain.ProviderLoki}}
}

func (c *LokiChecker) CheckConnectivity(_ context.Context, account domain.IntegrationAccount, material domain.CredentialMaterial) (*domain.ConnectivityCheck, error) {
	switch account.AuthType {
	case domain.AuthAPIToken:
		if material["api_token"] == "" && material["access_token"] == "" {
			return nil, domain.ErrCredentialRequired
		}
	case domain.AuthAKSK:
		// ak_sk 在 Loki 语义为 basic auth 用户名/密码（前置代理形态，契约 §4.1）。
		if material["access_key"] == "" || material["secret_key"] == "" {
			return nil, domain.ErrCredentialRequired
		}
	case domain.AuthNone:
	default:
		return nil, domain.ErrInvalidAuthType
	}
	baseURL := strings.TrimSpace(material["base_url"])
	if baseURL == "" && account.AuthType != domain.AuthNone {
		return nil, domain.ErrConnectivityFailed
	}
	if baseURL == "" {
		return okCheck(account, domain.DefaultCapabilitiesForProvider(domain.ProviderLoki), "ok"), nil
	}
	token := strings.TrimSpace(material["api_token"])
	if token == "" {
		token = strings.TrimSpace(material["access_token"])
	}
	return probeLokiReady(account, baseURL, token, strings.TrimSpace(material["access_key"]), material["secret_key"], strings.TrimSpace(material["org_id"])), nil
}

// probeLokiReady 真实访问 Loki /ready 验证连通性。
// /ready 是 Loki 标准健康端点，轻量且覆盖网关路径；鉴权材料只进请求头。
func probeLokiReady(account domain.IntegrationAccount, baseURL, token, username, password, orgID string) *domain.ConnectivityCheck {
	caps := domain.DefaultCapabilitiesForProvider(domain.ProviderLoki)
	fail := func(msg string) *domain.ConnectivityCheck {
		return &domain.ConnectivityCheck{
			CheckID: "chk-" + uuid.NewString(), AccountID: account.AccountID,
			Status: domain.ConnectivityFailed, Provider: account.Provider,
			Capabilities: caps, Message: msg, CheckedAt: time.Now(),
		}
	}
	parsed, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fail("base_url must be a valid http/https URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String()+"/ready", nil)
	if err != nil {
		return fail("build probe request failed")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if username != "" {
		req.SetBasicAuth(username, password)
	}
	if orgID != "" {
		req.Header.Set("X-Scope-OrgID", orgID)
	}
	resp, err := lokiProbeHTTPClient.Do(req)
	if err != nil {
		return fail("loki unreachable: " + sanitizeProbeError(err))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fail("loki credential rejected")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fail(fmt.Sprintf("loki ready probe returned status %d", resp.StatusCode))
	}
	return okCheck(account, caps, "ok")
}
