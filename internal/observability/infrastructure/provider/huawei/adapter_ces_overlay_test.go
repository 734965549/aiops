package huawei

import (
	"context"
	"strings"
	"testing"

	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// N4a 覆盖层测试矩阵：索引构建/匹配键/合并纪律/端到端接线/失败降级。
// 见 docs/adr-huawei-native-first-sync.md N4 与 ops/huawei-ces-sync-contract.md。

func TestBuildCESOverlayIndex(t *testing.T) {
	rows := []domain.CloudResource{
		{Type: "ecs", ProviderRef: "i-1", Labels: map[string]string{"ces_status": "alarm"}},
		// 同资源跨组重复：first-wins（重复行 ces_status/tag.* 同源一致，resource_group 归属固有二义如实接受）。
		{Type: "ecs", ProviderRef: "i-1", Labels: map[string]string{"ces_status": "ok"}},
		{Type: "ecs", ProviderRef: "  ", Labels: map[string]string{}}, // 空 ref 不入索引
		{Type: "  ", ProviderRef: "i-2", Labels: map[string]string{}}, // 空 type 不入索引
		{Type: "evs", ProviderRef: "srv1-vda", Labels: map[string]string{"ces_status": "ok"}},
	}
	index := buildCESOverlayIndex(rows)
	if len(index) != 2 {
		t.Fatalf("index types = %d, want 2", len(index))
	}
	if got := index["ecs"]["i-1"].Labels["ces_status"]; got != "alarm" {
		t.Fatalf("first-wins dedupe broken: ces_status = %q, want alarm", got)
	}
	if _, ok := index["ecs"]["  "]; ok {
		t.Fatal("empty ref must not be indexed")
	}
	if _, ok := index["evs"]["srv1-vda"]; !ok {
		t.Fatal("evs composite key missing")
	}
}

func TestCESOverlayLookupKeys(t *testing.T) {
	plain := domain.CloudResource{Type: "ecs", ProviderRef: "i-1"}
	keys := cesOverlayLookupKeys(plain)
	if len(keys) != 1 || keys[0] != "i-1" {
		t.Fatalf("plain keys = %v, want [i-1]", keys)
	}
	evs := domain.CloudResource{
		Type: "evs", ProviderRef: "vol-uuid-1",
		Labels: map[string]string{"attached_to": "srv-1", "device": "/dev/vda", "volume_id": "vol-uuid-1"},
	}
	keys = cesOverlayLookupKeys(evs)
	want := map[string]bool{"vol-uuid-1": true, "srv-1-vda": true, "srv-1-volume-vol-uuid-1": true}
	if len(keys) != 3 {
		t.Fatalf("evs keys = %v, want 3 entries", keys)
	}
	for _, k := range keys {
		if !want[k] {
			t.Fatalf("unexpected key %q in %v", k, keys)
		}
	}
	// 未挂载卷无别名键（CES 无 disk_name 维度），只剩主键。
	unattached := domain.CloudResource{Type: "evs", ProviderRef: "vol-2", Labels: map[string]string{}}
	if keys := cesOverlayLookupKeys(unattached); len(keys) != 1 {
		t.Fatalf("unattached evs keys = %v, want [vol-2]", keys)
	}
}

func TestMergeCESOverlayLabels(t *testing.T) {
	ces := domain.CloudResource{Labels: map[string]string{
		"ces_status":            "alarm",
		"ces_event_status":      "active",
		"resource_group_id":     "rg-1",
		"resource_group_name":   "生产组",
		"enterprise_project_id": "ep-ces",
		"tag.app":               "payment",
		"tag.empty":             "  ",
		// namespace/dim_name 是 CES 内部元数据，不在登记丢失清单，不得转移。
		"namespace": "SYS.ECS",
		"dim_name":  "instance_id",
		// CES 行的其他键同样不得转移——键空间白名单制。
		"private_ip": "10.0.0.1",
	}}
	native := &domain.CloudResource{Labels: map[string]string{
		"enterprise_project_id": "ep-native", // 碰撞：native 为准
		"vpc_id":                "vpc-1",
	}}
	merged := mergeCESOverlayLabels(native, ces)
	if merged != 5 {
		t.Fatalf("merged count = %d, want 5 (ces_status/event/group_id/group_name/tag.app)", merged)
	}
	checks := map[string]string{
		"ces_status":          "alarm",
		"ces_event_status":    "active",
		"resource_group_id":   "rg-1",
		"resource_group_name": "生产组",
		"tag.app":             "payment",
	}
	for k, want := range checks {
		if got := native.Labels[k]; got != want {
			t.Fatalf("labels[%q] = %q, want %q", k, got, want)
		}
	}
	if got := native.Labels["enterprise_project_id"]; got != "ep-native" {
		t.Fatalf("EP collision must keep native: got %q", got)
	}
	for _, banned := range []string{"namespace", "dim_name", "private_ip", "tag.empty"} {
		if _, ok := native.Labels[banned]; ok {
			t.Fatalf("key %q must not be merged", banned)
		}
	}
	if got := native.Labels["vpc_id"]; got != "vpc-1" {
		t.Fatal("native keys must survive merge")
	}

	// nil labels map 初始化路径。
	empty := &domain.CloudResource{}
	if mergeCESOverlayLabels(empty, ces) == 0 || empty.Labels["ces_status"] != "alarm" {
		t.Fatal("nil labels map must be initialized and merged")
	}
}

// TestAdapterNativeCESOverlayEndToEnd 端到端接线：native 模式 + ces_overlay=true，
// 覆盖发现行按键序匹配进 native 行，summary 观测字段正确。
func TestAdapterNativeCESOverlayEndToEnd(t *testing.T) {
	provider, repo, vault := newTestCredentialProvider(t)
	const accountID = "acc-overlay"
	seedAKSKCredential(t, provider, repo, vault, accountID)

	resMock := &mockResourceDiscoveryByType{byType: map[string][]domain.CloudResource{
		"ecs": {{
			ResourceID: "ecs-1", Type: "ecs", Region: "cn-south-1", ProviderRef: "i-1",
			Labels: map[string]string{"vpc_id": "vpc-1", "enterprise_project_id": "ep-native"},
		}},
		"evs": {{
			ResourceID: "evs-1", Type: "evs", Region: "cn-south-1", ProviderRef: "vol-uuid-1",
			Labels: map[string]string{"attached_to": "srv-1", "device": "/dev/vdb", "volume_id": "vol-uuid-1"},
		}},
	}}
	cesMock := &mockCESDiscovery{result: &CESResourceDiscoveryResult{
		Resources: []domain.CloudResource{
			{Type: "ecs", ProviderRef: "i-1", Labels: map[string]string{
				"ces_status": "alarm", "tag.app": "payment", "resource_group_name": "生产组",
				"enterprise_project_id": "ep-ces", "namespace": "SYS.ECS",
			}},
			// EVS CES 行 ProviderRef 为 disk_name 真实格式 A——经别名键命中。
			{Type: "evs", ProviderRef: "srv-1-vdb", Labels: map[string]string{"ces_status": "ok"}},
			// 无 native 对应的 CES 行不构成任何合并。
			{Type: "rds", ProviderRef: "rds-x", Labels: map[string]string{"ces_status": "ok"}},
		},
		Summary: CESResourceDiscoverySummary{ResourceGroupSelection: "explicit"},
	}}
	adapter := NewAdapter(provider, nil, resMock).WithCESResourceDiscovery(cesMock)

	resources, summary, err := adapter.ListAllResources(context.Background(), domain.ProviderContext{
		Account: domain.AccountSnapshot{
			AccountID: accountID, AuthType: "ak_sk", ProjectID: "p1", Regions: []string{"cn-south-1"},
			CredentialRefID: "ref-overlay",
			ExtraConfig:     []byte(`{"sync_mode":"native","ces_overlay":true,"resource_group_name":"生产组"}`),
		},
	}, obsapp.AssetFullSyncQuery{AccountID: accountID, Provider: "huawei_cloud", Region: "cn-south-1"})
	if err != nil {
		t.Fatalf("ListAllResources: %v", err)
	}
	if !cesMock.called {
		t.Fatal("ces_overlay=true must trigger CES discovery pass")
	}
	if cesMock.req.ResourceGroupName != "生产组" {
		t.Fatalf("overlay must reuse account group selection, got %q", cesMock.req.ResourceGroupName)
	}
	if summary.CESOverlayMatched != 2 {
		t.Fatalf("CESOverlayMatched = %d, want 2", summary.CESOverlayMatched)
	}
	if summary.CESOverlayError != "" {
		t.Fatalf("unexpected overlay error: %q", summary.CESOverlayError)
	}

	byType := map[string]domain.CloudResource{}
	for _, r := range resources {
		byType[r.Type] = r
	}
	ecs := byType["ecs"]
	if ecs.Labels["ces_status"] != "alarm" || ecs.Labels["tag.app"] != "payment" || ecs.Labels["resource_group_name"] != "生产组" {
		t.Fatalf("ecs overlay merge incomplete: %v", ecs.Labels)
	}
	if ecs.Labels["enterprise_project_id"] != "ep-native" {
		t.Fatal("EP collision must keep native value")
	}
	if _, ok := ecs.Labels["namespace"]; ok {
		t.Fatal("namespace must not leak into native labels")
	}
	if ecs.Labels["vpc_id"] != "vpc-1" {
		t.Fatal("native keys must survive overlay")
	}
	evs := byType["evs"]
	if evs.Labels["ces_status"] != "ok" {
		t.Fatalf("evs alias-key match failed: %v", evs.Labels)
	}
}

// TestAdapterNativeCESOverlayDefaultOff opt-in 语义钉扎：未配置 ces_overlay 时
// 不得发起任何 CES 调用——native-first 账号可能刻意无 CES 资源组读权限。
func TestAdapterNativeCESOverlayDefaultOff(t *testing.T) {
	provider, repo, vault := newTestCredentialProvider(t)
	const accountID = "acc-overlay-off"
	seedAKSKCredential(t, provider, repo, vault, accountID)
	resMock := &mockResourceDiscoveryByType{byType: map[string][]domain.CloudResource{
		"ecs": {{ResourceID: "ecs-1", Type: "ecs", Region: "cn-south-1", ProviderRef: "i-1"}},
	}}
	cesMock := &mockCESDiscovery{result: &CESResourceDiscoveryResult{}}
	adapter := NewAdapter(provider, nil, resMock).WithCESResourceDiscovery(cesMock)

	_, summary, err := adapter.ListAllResources(context.Background(), domain.ProviderContext{
		Account: domain.AccountSnapshot{
			AccountID: accountID, AuthType: "ak_sk", ProjectID: "p1", Regions: []string{"cn-south-1"},
			CredentialRefID: "ref-off",
			ExtraConfig:     []byte(`{"sync_mode":"native"}`),
		},
	}, obsapp.AssetFullSyncQuery{AccountID: accountID, Provider: "huawei_cloud", Region: "cn-south-1"})
	if err != nil {
		t.Fatalf("ListAllResources: %v", err)
	}
	if cesMock.called {
		t.Fatal("ces_overlay absent must not trigger CES discovery (opt-in)")
	}
	if summary.CESOverlayMatched != 0 || summary.CESOverlayError != "" {
		t.Fatal("overlay fields must stay zero when disabled")
	}
}

// TestAdapterNativeCESOverlayFailureDegrades 覆盖发现失败降级钉扎：
// CES 故障只登记 ces_overlay_error，native 资源与发现权威不受任何污染。
func TestAdapterNativeCESOverlayFailureDegrades(t *testing.T) {
	provider, repo, vault := newTestCredentialProvider(t)
	const accountID = "acc-overlay-fail"
	seedAKSKCredential(t, provider, repo, vault, accountID)
	resMock := &mockResourceDiscoveryByType{byType: map[string][]domain.CloudResource{
		"ecs": {{ResourceID: "ecs-1", Type: "ecs", Region: "cn-south-1", ProviderRef: "i-1",
			Labels: map[string]string{"vpc_id": "vpc-1"}}},
	}}
	cesMock := &mockCESDiscovery{err: apperr.New(apperr.CodePermissionDenied, "huawei ces group read forbidden")}
	adapter := NewAdapter(provider, nil, resMock).WithCESResourceDiscovery(cesMock)

	resources, summary, err := adapter.ListAllResources(context.Background(), domain.ProviderContext{
		Account: domain.AccountSnapshot{
			AccountID: accountID, AuthType: "ak_sk", ProjectID: "p1", Regions: []string{"cn-south-1"},
			CredentialRefID: "ref-fail",
			ExtraConfig:     []byte(`{"sync_mode":"native","ces_overlay":true}`),
		},
	}, obsapp.AssetFullSyncQuery{AccountID: accountID, Provider: "huawei_cloud", Region: "cn-south-1"})
	if err != nil {
		t.Fatalf("overlay failure must not fail native sync: %v", err)
	}
	if len(resources) != 1 {
		t.Fatalf("native resources must survive overlay failure, got %d", len(resources))
	}
	if _, ok := resources[0].Labels["ces_status"]; ok {
		t.Fatal("failed overlay must not write any ces keys")
	}
	if resources[0].Labels["vpc_id"] != "vpc-1" {
		t.Fatal("native labels must be intact")
	}
	if !strings.Contains(summary.CESOverlayError, "forbidden") {
		t.Fatalf("CESOverlayError must record cause, got %q", summary.CESOverlayError)
	}
	if summary.CESOverlayMatched != 0 {
		t.Fatal("matched must be zero on failure")
	}
	// 发现权威不受污染：ecs 仍在 SuccessfulTypes（stale 语义不覆盖增强故障）。
	found := false
	for _, st := range summary.SuccessfulTypes {
		if st == "ecs" {
			found = true
		}
	}
	if !found {
		t.Fatal("overlay failure must not affect SuccessfulTypes authority")
	}
}
