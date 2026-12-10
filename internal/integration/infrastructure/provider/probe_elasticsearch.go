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

var elasticsearchProbeHTTPClient = &http.Client{Timeout: 10 * time.Second}

// ElasticsearchChecker Elasticsearch/OpenSearch 连通性探测（批次 7d）。
type ElasticsearchChecker struct{ baseChecker }

func NewElasticsearchChecker() *ElasticsearchChecker {
	return &ElasticsearchChecker{baseChecker{provider: domain.ProviderElasticsearch}}
}

func (c *ElasticsearchChecker) CheckConnectivity(_ context.Context, account domain.IntegrationAccount, material domain.CredentialMaterial) (*domain.ConnectivityCheck, error) {
	switch account.AuthType {
	case domain.AuthAPIToken:
		// 双键语义（决策）：api_key 原生 ApiKey 头，api_token/access_token Bearer——任一即可。
		if material["api_key"] == "" && material["api_token"] == "" && material["access_token"] == "" {
			return nil, domain.ErrCredentialRequired
		}
	case domain.AuthAKSK:
		// ak_sk 复用为 basic auth 用户名/密码（同 loki，契约 §4.1）。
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
		return okCheck(account, domain.DefaultCapabilitiesForProvider(domain.ProviderElasticsearch), "ok"), nil
	}
	return probeElasticsearchRoot(account, material, baseURL), nil
}

// probeElasticsearchRoot 真实访问 ES GET / 根端点验证连通性。
// 根端点返回集群 version 块，轻量不依赖任何索引数据；托管 serverless 形态行为差异如实返回。
func probeElasticsearchRoot(account domain.IntegrationAccount, material domain.CredentialMaterial, baseURL string) *domain.ConnectivityCheck {
	caps := domain.DefaultCapabilitiesForProvider(domain.ProviderElasticsearch)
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String()+"/", nil)
	if err != nil {
		return fail("build probe request failed")
	}
	// 鉴权头优先级与查询客户端一致：ApiKey > Bearer > basic。
	apiKey := strings.TrimSpace(material["api_key"])
	token := strings.TrimSpace(material["api_token"])
	if token == "" {
		token = strings.TrimSpace(material["access_token"])
	}
	switch {
	case apiKey != "":
		req.Header.Set("Authorization", "ApiKey "+apiKey)
	case token != "":
		req.Header.Set("Authorization", "Bearer "+token)
	case strings.TrimSpace(material["access_key"]) != "":
		req.SetBasicAuth(strings.TrimSpace(material["access_key"]), material["secret_key"])
	}
	resp, err := elasticsearchProbeHTTPClient.Do(req)
	if err != nil {
		return fail("elasticsearch unreachable: " + sanitizeProbeError(err))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fail("elasticsearch credential rejected")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fail(fmt.Sprintf("elasticsearch root probe returned status %d", resp.StatusCode))
	}
	return okCheck(account, caps, "ok")
}
