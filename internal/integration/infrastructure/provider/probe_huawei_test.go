package provider

import (
	"testing"

	"github.com/734965549/aiops/internal/integration/domain"
)

func TestResolveProbeProjectIDPrefersRegionMapping(t *testing.T) {
	extra := []byte(`{"region_projects":[{"region":"cn-south-1","project_id":"pid-south"},{"region":"cn-north-4","project_id":"pid-north"}]}`)
	material := domain.CredentialMaterial{"project_id": "pid-material"}
	got := resolveProbeProjectID(extra, "cn-north-4", "pid-top", material)
	if got != "pid-north" {
		t.Fatalf("region mapping must win, got %q", got)
	}
}

func TestResolveProbeProjectIDFallbackChain(t *testing.T) {
	extra := []byte(`{"region_projects":[{"region":"cn-south-1","project_id":"pid-south"}]}`)
	material := domain.CredentialMaterial{"project_id": "pid-material"}
	// 未命中映射 -> 顶层 project_id
	if got := resolveProbeProjectID(extra, "cn-north-4", "pid-top", material); got != "pid-top" {
		t.Fatalf("top-level project_id fallback expected, got %q", got)
	}
	// 顶层为空 -> 凭据材料
	if got := resolveProbeProjectID(extra, "cn-north-4", "", material); got != "pid-material" {
		t.Fatalf("material project_id fallback expected, got %q", got)
	}
	// 全部缺失 -> 空串（探测按缺失处理）
	if got := resolveProbeProjectID(extra, "cn-north-4", "", domain.CredentialMaterial{}); got != "" {
		t.Fatalf("expected empty project_id, got %q", got)
	}
}

func TestResolveProbeProjectIDCaseInsensitiveRegion(t *testing.T) {
	extra := []byte(`{"region_projects":[{"region":"CN-South-1","project_id":"pid-south"}]}`)
	if got := resolveProbeProjectID(extra, "cn-south-1", "", domain.CredentialMaterial{}); got != "pid-south" {
		t.Fatalf("region match must be case-insensitive, got %q", got)
	}
}

func multiRegionAccount() domain.IntegrationAccount {
	return domain.IntegrationAccount{
		AccountID: "acc-1", Provider: domain.ProviderHuaweiCloud,
		AuthType: domain.AuthAKSK, Regions: []string{"cn-south-1", "cn-north-4"},
	}
}

func TestAggregateRegionProbeOutcomesAllOK(t *testing.T) {
	caps := domain.DefaultCapabilitiesForProvider(domain.ProviderHuaweiCloud)
	check := aggregateRegionProbeOutcomes(multiRegionAccount(), caps, []regionProbeOutcome{
		{region: "cn-south-1"}, {region: "cn-north-4"},
	})
	if check.Status != domain.ConnectivityOK {
		t.Fatalf("all pass must be ok, got %s", check.Status)
	}
	if check.Message != "cn-south-1: ok; cn-north-4: ok" {
		t.Fatalf("multi-region message must carry per-region detail, got %q", check.Message)
	}
}

func TestAggregateRegionProbeOutcomesPartialDegraded(t *testing.T) {
	caps := domain.DefaultCapabilitiesForProvider(domain.ProviderHuaweiCloud)
	check := aggregateRegionProbeOutcomes(multiRegionAccount(), caps, []regionProbeOutcome{
		{region: "cn-south-1"}, {region: "cn-north-4", detail: "credential rejected (401)"},
	})
	if check.Status != domain.ConnectivityDegraded {
		t.Fatalf("partial pass must be degraded, got %s", check.Status)
	}
	want := "cn-south-1: ok; cn-north-4: credential rejected (401)"
	if check.Message != want {
		t.Fatalf("message = %q, want %q", check.Message, want)
	}
}

func TestAggregateRegionProbeOutcomesAllFailed(t *testing.T) {
	caps := domain.DefaultCapabilitiesForProvider(domain.ProviderHuaweiCloud)
	check := aggregateRegionProbeOutcomes(multiRegionAccount(), caps, []regionProbeOutcome{
		{region: "cn-south-1", detail: "endpoint unreachable (timeout)"},
		{region: "cn-north-4", detail: "credential rejected (401)"},
	})
	if check.Status != domain.ConnectivityFailed {
		t.Fatalf("all failed must be failed, got %s", check.Status)
	}
}

func TestAggregateRegionProbeOutcomesSingleRegionLegacyShape(t *testing.T) {
	caps := domain.DefaultCapabilitiesForProvider(domain.ProviderHuaweiCloud)
	acc := domain.IntegrationAccount{AccountID: "acc-1", Provider: domain.ProviderHuaweiCloud, Regions: []string{"cn-south-1"}}
	okCheckResult := aggregateRegionProbeOutcomes(acc, caps, []regionProbeOutcome{{region: "cn-south-1"}})
	if okCheckResult.Status != domain.ConnectivityOK || okCheckResult.Message != "ok" {
		t.Fatalf("single region success keeps legacy ok message, got %s %q", okCheckResult.Status, okCheckResult.Message)
	}
	failCheck := aggregateRegionProbeOutcomes(acc, caps, []regionProbeOutcome{{region: "cn-south-1", detail: "credential rejected (401)"}})
	if failCheck.Message != "credential rejected (401)" {
		t.Fatalf("single region failure keeps legacy bare detail, got %q", failCheck.Message)
	}
}

func TestProbeRegionsDedupTrimsKeepsOrder(t *testing.T) {
	got := probeRegions([]string{" cn-south-1 ", "", "cn-north-4", "CN-South-1"})
	if len(got) != 2 || got[0] != "cn-south-1" || got[1] != "cn-north-4" {
		t.Fatalf("probeRegions = %v", got)
	}
}
