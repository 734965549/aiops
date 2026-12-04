package provider

import (
	"context"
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
func probeHuaweiCES(ctx context.Context, account domain.IntegrationAccount, material domain.CredentialMaterial) *domain.ConnectivityCheck {
	caps := domain.DefaultCapabilitiesForProvider(domain.ProviderHuaweiCloud)
	fail := func(msg string) *domain.ConnectivityCheck {
		return &domain.ConnectivityCheck{
			CheckID: "chk-" + uuid.NewString(), AccountID: account.AccountID,
			Status: domain.ConnectivityFailed, Provider: account.Provider,
			Capabilities: caps, Message: msg, CheckedAt: time.Now(),
		}
	}
	region := strings.TrimSpace(account.Regions[0])
	projectID := strings.TrimSpace(account.ProjectID)
	if projectID == "" {
		projectID = strings.TrimSpace(material["project_id"])
	}
	if projectID == "" {
		return fail("project_id is required for huawei cloud connectivity probe")
	}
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
	return okCheck(account, caps, "ok")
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
