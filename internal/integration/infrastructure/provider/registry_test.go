package provider

import (
	"context"
	"errors"
	"testing"

	"github.com/734965549/aiops/internal/integration/domain"
)

func TestHuaweiCloudCheckerFieldValidationAKSK(t *testing.T) {
	checker := NewHuaweiCloudChecker()
	account := domain.IntegrationAccount{
		AccountID: "acc-1",
		Provider:  domain.ProviderHuaweiCloud,
		AuthType:  domain.AuthAKSK,
		Regions:   []string{"cn-north-4"},
		ProjectID: "proj-1",
	}
	// 缺 secret_key：仍走材料校验，不触发网络探测。
	if _, err := checker.CheckConnectivity(context.Background(), account, domain.CredentialMaterial{
		"access_key": "AKTEST",
	}); err != domain.ErrCredentialRequired {
		t.Fatalf("missing sk err=%v", err)
	}
	// 缺 regions：ErrConnectivityFailed。
	noRegion := account
	noRegion.Regions = nil
	if _, err := checker.CheckConnectivity(context.Background(), noRegion, domain.CredentialMaterial{
		"access_key": "AKTEST", "secret_key": "SKTEST",
	}); err != domain.ErrConnectivityFailed {
		t.Fatalf("missing regions err=%v", err)
	}
	// 2026-12-04 起 AKSK 材料齐全即触发真实只读探测（CES ListMetrics），
	// 网络依赖的真实云验证留手动验收，单测不命中外部端点。
}

func TestSanitizeHuaweiError(t *testing.T) {
	for input, want := range map[string]string{
		"status code 401 unauthorized":      "credential rejected (401)",
		"status code 403 forbidden access":  "credential lacks permission (403)",
		"dial tcp timeout exceeded":         "endpoint unreachable (timeout)",
		"dial tcp: no such host":            "endpoint unreachable (network)",
		"something unexpected happened x12": "probe error",
	} {
		if got := sanitizeHuaweiError(errors.New(input)); got != want {
			t.Fatalf("sanitize(%q)=%q want %q", input, got, want)
		}
	}
}

func TestHuaweiCloudCheckerRequiresCredentialFields(t *testing.T) {
	checker := NewHuaweiCloudChecker()
	_, err := checker.CheckConnectivity(context.Background(), domain.IntegrationAccount{
		AccountID: "acc-2",
		Provider:  domain.ProviderHuaweiCloud,
		AuthType:  domain.AuthAKSK,
		Regions:   []string{"cn-north-4"},
	}, domain.CredentialMaterial{"access_key": "AKONLY"})
	if !errors.Is(err, domain.ErrCredentialRequired) {
		t.Fatalf("expected ErrCredentialRequired, got %v", err)
	}
}

func TestHuaweiCloudCheckerRequiresRegionsForRealAuth(t *testing.T) {
	checker := NewHuaweiCloudChecker()
	_, err := checker.CheckConnectivity(context.Background(), domain.IntegrationAccount{
		AccountID: "acc-3",
		Provider:  domain.ProviderHuaweiCloud,
		AuthType:  domain.AuthAKSK,
	}, domain.CredentialMaterial{
		"access_key": "AKTEST",
		"secret_key": "SKTEST",
	})
	if !errors.Is(err, domain.ErrConnectivityFailed) {
		t.Fatalf("expected ErrConnectivityFailed, got %v", err)
	}
}
