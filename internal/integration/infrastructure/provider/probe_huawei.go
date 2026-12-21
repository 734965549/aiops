package provider

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/integration/domain"
	"github.com/google/uuid"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	ces "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/ces/v1"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/services/ces/v1/model"
)

// probeHuaweiCES 用 AKSK 构造 CES client 并发起轻量只读 ListMetrics 调用，
// 验证凭据有效性与区域可达性。错误信息脱敏：不回显 AK/SK，只保留语义分类。
//
// 多区域语义（2026-12 多区域收口）：逐个配置 region 用 region_projects 解析后的
// project_id 独立探测——首区域成功不代表第二区域 project_id 配错/权限未开/endpoint
// 不通；聚合规则：全部区域通过 -> ok，部分通过 -> degraded，全部失败 -> failed，
// 逐区域结果编码进 Message（"region: outcome" 分号分隔）。
func probeHuaweiCES(ctx context.Context, account domain.IntegrationAccount, material domain.CredentialMaterial) *domain.ConnectivityCheck {
	caps := domain.DefaultCapabilitiesForProvider(domain.ProviderHuaweiCloud)
	fail := func(msg string) *domain.ConnectivityCheck {
		return &domain.ConnectivityCheck{
			CheckID: "chk-" + uuid.NewString(), AccountID: account.AccountID,
			Status: domain.ConnectivityFailed, Provider: account.Provider,
			Capabilities: caps, Message: msg, CheckedAt: time.Now(),
		}
	}
	regions := probeRegions(account.Regions)
	if len(regions) == 0 {
		return fail("at least one region is required for huawei cloud connectivity probe")
	}
	outcomes := make([]regionProbeOutcome, 0, len(regions))
	for _, region := range regions {
		projectID := resolveProbeProjectID(account.ExtraConfig, region, account.ProjectID, material)
		if projectID == "" {
			outcomes = append(outcomes, regionProbeOutcome{region: region, detail: "project_id is required for huawei cloud connectivity probe"})
			continue
		}
		outcomes = append(outcomes, probeHuaweiCESRegion(ctx, account, region, projectID, material))
	}
	return aggregateRegionProbeOutcomes(account, caps, outcomes)
}

// regionProbeOutcome 单区域探测结果；detail 为空表示通过。
type regionProbeOutcome struct {
	region string
	detail string
}

func (o regionProbeOutcome) ok() bool { return o.detail == "" }

// probeRegions 返回去重去空白后的账号区域列表，保持配置顺序。
func probeRegions(regions []string) []string {
	out := make([]string, 0, len(regions))
	seen := map[string]struct{}{}
	for _, r := range regions {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		key := strings.ToLower(r)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, r)
	}
	return out
}

// resolveProbeProjectID 按 region 解析探测用 project_id：
// extra_config.region_projects 命中优先，回落账号顶层 project_id，最后回落凭据材料
// 中的 project_id（与 sync 主路径 ResolveProjectID 同一语义顺序）。
func resolveProbeProjectID(extraConfig []byte, region, accountProjectID string, material domain.CredentialMaterial) string {
	region = strings.TrimSpace(region)
	if pid := lookupRegionProjectID(extraConfig, region); pid != "" {
		return pid
	}
	if pid := strings.TrimSpace(accountProjectID); pid != "" {
		return pid
	}
	return strings.TrimSpace(material["project_id"])
}

// lookupRegionProjectID 从 extra_config.region_projects 解析指定 region 的 project_id。
// 本地最小解析（只读 region/project_id 两个键），与 observability 层 SyncModeConfig
// 保持同一 JSON 形状；解析失败/未命中返回空串走回落。
func lookupRegionProjectID(extraConfig []byte, region string) string {
	trimmed := strings.TrimSpace(string(extraConfig))
	if trimmed == "" || trimmed == "{}" || region == "" {
		return ""
	}
	var parsed struct {
		RegionProjects []struct {
			Region    string `json:"region"`
			ProjectID string `json:"project_id"`
		} `json:"region_projects"`
	}
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return ""
	}
	for _, rp := range parsed.RegionProjects {
		if strings.EqualFold(strings.TrimSpace(rp.Region), region) {
			return strings.TrimSpace(rp.ProjectID)
		}
	}
	return ""
}

// probeHuaweiCESRegion 对单区域执行 CES ListMetrics 只读探测。
func probeHuaweiCESRegion(ctx context.Context, account domain.IntegrationAccount, region, projectID string, material domain.CredentialMaterial) regionProbeOutcome {
	fail := func(msg string) regionProbeOutcome { return regionProbeOutcome{region: region, detail: msg} }
	endpoint := "https://ces." + region + ".myhuaweicloud.com"
	auth := basic.NewCredentialsBuilder().
		WithAk(strings.TrimSpace(material["access_key"])).
		WithSk(strings.TrimSpace(material["secret_key"])).
		WithProjectId(projectID).
		Build()
	client := ces.NewCesClient(
		ces.CesClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(10 * time.Second)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return fail("create huawei ces client failed")
	}
	type probeResult struct {
		err error
	}
	done := make(chan probeResult, 1)
	go func() {
		// ListMetrics 全参数可选，空请求即返回首页指标列表，是权限要求最低的只读探测。
		_, err := client.ListMetrics(&model.ListMetricsRequest{})
		done <- probeResult{err: err}
	}()
	select {
	case <-ctx.Done():
		return fail("huawei ces probe timeout or canceled")
	case r := <-done:
		if r.err != nil {
			return fail("huawei ces probe failed: " + sanitizeHuaweiError(r.err))
		}
	}
	return regionProbeOutcome{region: region}
}

// aggregateRegionProbeOutcomes 聚合逐区域探测结果：全部通过 -> ok（单区域保持 "ok"
// 消息兼容旧契约），部分通过 -> degraded，全部失败 -> failed；多区域或失败场景把
// 逐区域明细编码进 Message（"region: outcome"，分号分隔），不回显凭据细节。
func aggregateRegionProbeOutcomes(account domain.IntegrationAccount, caps []domain.Capability, outcomes []regionProbeOutcome) *domain.ConnectivityCheck {
	passed := 0
	parts := make([]string, 0, len(outcomes))
	for _, o := range outcomes {
		if o.ok() {
			passed++
			parts = append(parts, o.region+": ok")
		} else {
			parts = append(parts, o.region+": "+o.detail)
		}
	}
	status := domain.ConnectivityFailed
	switch {
	case passed == len(outcomes):
		status = domain.ConnectivityOK
	case passed > 0:
		status = domain.ConnectivityDegraded
	}
	message := strings.Join(parts, "; ")
	if len(outcomes) == 1 {
		// 单区域账号保持旧消息形状：成功 "ok"，失败为脱敏详情本身。
		if outcomes[0].ok() {
			message = "ok"
		} else {
			message = outcomes[0].detail
		}
	}
	return &domain.ConnectivityCheck{
		CheckID: "chk-" + uuid.NewString(), AccountID: account.AccountID,
		Status: status, Provider: account.Provider,
		Capabilities: caps, Message: message, CheckedAt: time.Now(),
	}
}

// sanitizeHuaweiError 只保留 SDK 错误的状态语义，去掉可能回显凭据细节的消息体。
func sanitizeHuaweiError(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "401") || strings.Contains(strings.ToLower(msg), "unauthor"):
		return "credential rejected (401)"
	case strings.Contains(msg, "403") || strings.Contains(strings.ToLower(msg), "forbidden"):
		return "credential lacks permission (403)"
	case strings.Contains(strings.ToLower(msg), "timeout") || strings.Contains(strings.ToLower(msg), "deadline"):
		return "endpoint unreachable (timeout)"
	case strings.Contains(strings.ToLower(msg), "no such host") || strings.Contains(strings.ToLower(msg), "connection"):
		return "endpoint unreachable (network)"
	}
	if len(msg) > 80 {
		msg = msg[:80]
	}
	return "probe error"
}
