package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/integration/domain"
	"github.com/google/uuid"
)

// probeHuaweiAgency 华为云 agency 真实探测（批次 N5a）：
// 向 IAM 发起 POST /v3/auth/tokens（assume_agency 结构）验证委托凭据可换 token。
//
// 请求形状遵循华为 IAM 文档：auth.identity.methods=["assume_agency"]，
// assume_agency 含 domain_name/agency_name/duration_seconds。
// 诚实边界（ops/cloud-observability-contract.md §4.5 登记）：
//   - assume_agency 语义上需要基础身份（X-Auth-Token 或实例附加委托）；
//     材料中可选 security_token 提供基础 token，缺省时 IAM 返回 401 属预期失败语义——
//     探测仍如实报告失败原因，不伪造占位绿。
//   - 实例元数据委托模式（ECS 附加 agency）v1 不支持，属上游设计决策项。
//   - 端到端 CES 数据面 agency 路径（observability ResolveAKSK）本批次不解锁，
//     探测通过不代表数据面可用。
//
// endpoint 可经 material["iam_endpoint"] 覆盖（测试/专有云场景），默认按区域拼接。
func probeHuaweiAgency(ctx context.Context, account domain.IntegrationAccount, material domain.CredentialMaterial) *domain.ConnectivityCheck {
	caps := domain.DefaultCapabilitiesForProvider(domain.ProviderHuaweiCloud)
	fail := func(msg string) *domain.ConnectivityCheck {
		return &domain.ConnectivityCheck{
			CheckID: "chk-" + uuid.NewString(), AccountID: account.AccountID,
			Status: domain.ConnectivityFailed, Provider: account.Provider,
			Capabilities: caps, Message: msg, CheckedAt: time.Now(),
		}
	}
	agencyName := strings.TrimSpace(material["agency_name"])
	domainName := strings.TrimSpace(material["domain_name"])
	if agencyName == "" || domainName == "" {
		return fail("agency_name and domain_name are required")
	}
	// 多区域语义（2026-12 多区域收口）：逐配置 region 的 IAM endpoint 独立探测——
	// assume_agency 换 token 逻辑上账号级，但区域 endpoint 可达性与区域委托配置
	// 是独立的；聚合规则与 AKSK CES 探测一致（全过 ok / 部分 degraded / 全败 failed）。
	// iam_endpoint 显式覆盖时（测试/专有云）只探测该端点，按单区域语义聚合。
	regions := probeRegions(account.Regions)
	if endpoint := strings.TrimSpace(material["iam_endpoint"]); endpoint != "" {
		region := ""
		if len(regions) > 0 {
			region = regions[0]
		}
		return aggregateRegionProbeOutcomes(account, caps, []regionProbeOutcome{
			probeHuaweiAgencyEndpoint(ctx, account, region, endpoint, material),
		})
	}
	if len(regions) == 0 {
		return fail("at least one region is required for huawei cloud agency probe")
	}
	outcomes := make([]regionProbeOutcome, 0, len(regions))
	for _, region := range regions {
		endpoint := "https://iam." + region + ".myhuaweicloud.com"
		outcomes = append(outcomes, probeHuaweiAgencyEndpoint(ctx, account, region, endpoint, material))
	}
	return aggregateRegionProbeOutcomes(account, caps, outcomes)
}

// probeHuaweiAgencyEndpoint 对单个 IAM endpoint 执行 assume_agency 换 token 探测。
func probeHuaweiAgencyEndpoint(ctx context.Context, account domain.IntegrationAccount, region, endpoint string, material domain.CredentialMaterial) regionProbeOutcome {
	fail := func(msg string) regionProbeOutcome { return regionProbeOutcome{region: region, detail: msg} }
	agencyName := strings.TrimSpace(material["agency_name"])
	domainName := strings.TrimSpace(material["domain_name"])

	body := map[string]any{
		"auth": map[string]any{
			"identity": map[string]any{
				"methods": []string{"assume_agency"},
				"assume_agency": map[string]any{
					"domain_name":      domainName,
					"agency_name":      agencyName,
					"duration_seconds": 900,
				},
			},
		},
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return fail("marshal token request failed")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(endpoint, "/")+"/v3/auth/tokens", bytes.NewReader(payload))
	if err != nil {
		return fail("build token request failed")
	}
	req.Header.Set("Content-Type", "application/json")
	if token := strings.TrimSpace(material["security_token"]); token != "" {
		req.Header.Set("X-Auth-Token", token)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fail("iam endpoint unreachable: " + sanitizeNetworkError(err))
	}
	defer resp.Body.Close()
	// 只读取小窗口判定语义，不解析 token 本体（token 不落库不日志）。
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	switch {
	case resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusOK:
		return regionProbeOutcome{region: region}
	case resp.StatusCode == http.StatusUnauthorized:
		return fail("iam rejected base identity (401): agency requires security_token or instance-attached base credential")
	case resp.StatusCode == http.StatusForbidden:
		return fail("agency assumption forbidden (403): check agency trust relationship")
	case resp.StatusCode == http.StatusNotFound:
		return fail("agency or domain not found (404)")
	default:
		return fail(fmt.Sprintf("iam token request failed (status %d)", resp.StatusCode))
	}
}

// sanitizeNetworkError 网络错误脱敏：只保留语义分类，不回显地址细节。
func sanitizeNetworkError(err error) string {
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline"):
		return "timeout"
	case strings.Contains(msg, "no such host"):
		return "dns resolution failed"
	case strings.Contains(msg, "connection refused"):
		return "connection refused"
	}
	return "network error"
}
