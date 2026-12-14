package provider

import (
	"net/http"
	"net/url"
	"fmt"
	"io"
	apperr "github.com/734965549/aiops/pkg/errors"
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/integration/domain"
	"github.com/google/uuid"
)

type baseChecker struct {
	provider domain.ProviderType
}

func (b baseChecker) Provider() domain.ProviderType { return b.provider }

func okCheck(account domain.IntegrationAccount, caps []domain.Capability, message string) *domain.ConnectivityCheck {
	return &domain.ConnectivityCheck{
		CheckID:      "chk-" + uuid.NewString(),
		AccountID:    account.AccountID,
		Status:       domain.ConnectivityOK,
		Provider:     account.Provider,
		Capabilities: caps,
		Message:      message,
		CheckedAt:    time.Now(),
	}
}

// HuaweiCloudChecker 华为云占位连通性探测。
type HuaweiCloudChecker struct{ baseChecker }

func NewHuaweiCloudChecker() *HuaweiCloudChecker {
	return &HuaweiCloudChecker{baseChecker{provider: domain.ProviderHuaweiCloud}}
}

func (c *HuaweiCloudChecker) CheckConnectivity(ctx context.Context, account domain.IntegrationAccount, material domain.CredentialMaterial) (*domain.ConnectivityCheck, error) {
	switch account.AuthType {
	case domain.AuthNone:
		// 无凭据无探测目标，保持材料校验后的占位绿（契约如实登记，本期不做真实探测）。
	case domain.AuthAKSK:
		if material["access_key"] == "" || material["secret_key"] == "" {
			return nil, domain.ErrCredentialRequired
		}
		if len(account.Regions) == 0 {
			return nil, domain.ErrConnectivityFailed
		}
		// AKSK 真实只读探测：CES ListMetrics 验证凭据有效性（2026-12-04 起）。
		return probeHuaweiCES(ctx, account, material), nil
	case domain.AuthAgency:
		if material["agency_name"] == "" || material["domain_name"] == "" {
			return nil, domain.ErrCredentialRequired
		}
		if len(account.Regions) == 0 {
			return nil, domain.ErrConnectivityFailed
		}
		// 批次 N5a：agency 真实探测——IAM assume_agency 换 token（HTTP 层）。
		return probeHuaweiAgency(ctx, account, material), nil
	default:
		return nil, domain.ErrInvalidAuthType
	}
	if len(account.Regions) == 0 && account.AuthType != domain.AuthNone {
		return nil, domain.ErrConnectivityFailed
	}
	return okCheck(account, domain.DefaultCapabilitiesForProvider(domain.ProviderHuaweiCloud), "ok"), nil
}


// SigNozChecker Signoz 占位连通性探测。
type SigNozChecker struct{ baseChecker }

func NewSigNozChecker() *SigNozChecker {
	return &SigNozChecker{baseChecker{provider: domain.ProviderSigNoz}}
}

func (c *SigNozChecker) CheckConnectivity(_ context.Context, account domain.IntegrationAccount, material domain.CredentialMaterial) (*domain.ConnectivityCheck, error) {
	if account.AuthType != domain.AuthAPIToken && account.AuthType != domain.AuthNone {
		return nil, domain.ErrInvalidAuthType
	}
	token := strings.TrimSpace(material["api_token"])
	if token == "" {
		token = strings.TrimSpace(material["access_token"])
	}
	if account.AuthType == domain.AuthAPIToken && token == "" {
		return nil, domain.ErrCredentialRequired
	}
	// 真实日志/链路查询依赖 base_url 定位 query-service；缺失时连接检查
	// 必须显式失败，避免账号看似可用但观测查询全部落空。
	baseURL := strings.TrimSpace(material["base_url"])
	if baseURL == "" {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "signoz base_url is required in credential material")
	}
	// 占位检查会误导"绿色即可用"：真实探测 /api/v1/version，失败如实返回 failed。
	return probeSigNozVersion(account, baseURL, token), nil
}

// probeSigNozVersion 真实访问 SigNoz query-service 的版本接口验证连通性。
// token 只进请求头；返回信息不含 token、不含完整 URL 以外的敏感信息。
func probeSigNozVersion(account domain.IntegrationAccount, baseURL, token string) *domain.ConnectivityCheck {
	caps := domain.DefaultCapabilitiesForProvider(domain.ProviderSigNoz)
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String()+"/api/v1/version", nil)
	if err != nil {
		return fail("build probe request failed")
	}
	if token != "" {
		req.Header.Set("SIGNOZ-API-KEY", token)
	}
	resp, err := signozProbeHTTPClient.Do(req)
	if err != nil {
		return fail("signoz unreachable: " + sanitizeProbeError(err))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fail("signoz api token rejected")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fail(fmt.Sprintf("signoz version probe returned status %d", resp.StatusCode))
	}
	return okCheck(account, caps, "ok")
}

var signozProbeHTTPClient = &http.Client{Timeout: 10 * time.Second}

// sanitizeProbeError 去掉网络错误中可能回显的 token/敏感串（保守只保留错误类型语义）。
func sanitizeProbeError(err error) string {
	msg := err.Error()
	if idx := strings.Index(msg, ":"); idx > 0 {
		return msg[:idx]
	}
	if len(msg) > 120 {
		return msg[:120]
	}
	return msg
}

// PrometheusChecker Prometheus 占位连通性探测。
type PrometheusChecker struct{ baseChecker }

func NewPrometheusChecker() *PrometheusChecker {
	return &PrometheusChecker{baseChecker{provider: domain.ProviderPrometheus}}
}

func (c *PrometheusChecker) CheckConnectivity(_ context.Context, account domain.IntegrationAccount, material domain.CredentialMaterial) (*domain.ConnectivityCheck, error) {
	if account.AuthType == domain.AuthAPIToken {
		if material["api_token"] == "" && material["access_token"] == "" {
			return nil, domain.ErrCredentialRequired
		}
	}
	baseURL := strings.TrimSpace(material["base_url"])
	if baseURL == "" && account.AuthType != domain.AuthNone {
		return nil, domain.ErrConnectivityFailed
	}
	if baseURL == "" {
		// AuthNone 且无 base_url：无探测目标，保持材料校验后的占位绿（契约如实登记）。
		return okCheck(account, domain.DefaultCapabilitiesForProvider(domain.ProviderPrometheus), "ok"), nil
	}
	token := strings.TrimSpace(material["api_token"])
	if token == "" {
		token = strings.TrimSpace(material["access_token"])
	}
	// 真实探测 /api/v1/status/buildinfo，失败如实返回 failed（2026-12-04 起不再是占位绿）。
	return probePrometheusBuildinfo(account, baseURL, token), nil
}


// AllCheckers 返回第一阶段占位 Provider checker 列表。
func AllCheckers() []domain.ProviderChecker {
	return []domain.ProviderChecker{
		NewHuaweiCloudChecker(),
		NewSigNozChecker(),
		NewPrometheusChecker(),
		NewLokiChecker(),
		NewElasticsearchChecker(),
		NewZabbixChecker(),
	}
}
