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

var prometheusProbeHTTPClient = &http.Client{Timeout: 10 * time.Second}

// probePrometheusBuildinfo 真实访问 Prometheus /api/v1/status/buildinfo 验证连通性。
// 该端点轻量、不依赖 TSDB 数据，最适合凭据与网络可达性探测。
// token 只进请求头；错误信息脱敏（不回显 URL 查询串与 token）。
func probePrometheusBuildinfo(account domain.IntegrationAccount, baseURL, token string) *domain.ConnectivityCheck {
	caps := domain.DefaultCapabilitiesForProvider(domain.ProviderPrometheus)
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String()+"/api/v1/status/buildinfo", nil)
	if err != nil {
		return fail("build probe request failed")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := prometheusProbeHTTPClient.Do(req)
	if err != nil {
		return fail("prometheus unreachable: " + sanitizeProbeError(err))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fail("prometheus api token rejected")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fail(fmt.Sprintf("prometheus buildinfo probe returned status %d", resp.StatusCode))
	}
	return okCheck(account, caps, "ok")
}
