package huawei

import (
	"testing"

	"github.com/734965549/aiops/internal/observability/domain"
)

func TestEVSNativeAliasKeys(t *testing.T) {
	res := domain.CloudResource{Labels: map[string]string{
		"attached_to": "6f3a1234-xxxx-yyyy", "device": "vda", "volume_id": "vol-9",
	}}
	keys := evsNativeAliasKeys(res)
	if len(keys) != 2 {
		t.Fatalf("keys = %+v, want 2", keys)
	}
	// 格式 A：服务器ID-盘符；格式 B：服务器ID-volume-卷ID。
	if keys[0] != "6f3a1234-xxxx-yyyy-vda" {
		t.Fatalf("format A key = %q", keys[0])
	}
	if keys[1] != "6f3a1234-xxxx-yyyy-volume-vol-9" {
		t.Fatalf("format B key = %q", keys[1])
	}
}

// TestEVSNativeAliasKeysDevPrefixNormalized 批次 X10 活体验收回归：
// EVS API 真实 device 带 /dev/ 前缀（/dev/sdak），CES disk_name 无前缀（服务器ID-sdak）——
// 不归一化则格式 A 键永不匹配（608 条 0 命中实测）。
func TestEVSNativeAliasKeysDevPrefixNormalized(t *testing.T) {
	res := domain.CloudResource{Labels: map[string]string{
		"attached_to": "fe7004e8-xxxx-yyyy", "device": "/dev/sdak", "volume_id": "vol-9",
	}}
	keys := evsNativeAliasKeys(res)
	if len(keys) != 2 {
		t.Fatalf("keys = %+v, want 2", keys)
	}
	if keys[0] != "fe7004e8-xxxx-yyyy-sdak" {
		t.Fatalf("normalized format A key = %q, want fe7004e8-xxxx-yyyy-sdak", keys[0])
	}
}

func TestEVSNativeAliasKeysUnattachedEmpty(t *testing.T) {
	// 未挂载卷无 attached_to——CES 不产出 disk_name 维度，无需匹配键。
	res := domain.CloudResource{Labels: map[string]string{"volume_id": "vol-9", "device": "vda"}}
	if keys := evsNativeAliasKeys(res); keys != nil {
		t.Fatalf("unattached volume must derive no keys, got %+v", keys)
	}
	if keys := evsNativeAliasKeys(domain.CloudResource{}); keys != nil {
		t.Fatalf("nil labels must derive no keys, got %+v", keys)
	}
}

func TestEVSNativeAliasKeysPartial(t *testing.T) {
	// 仅 volume_id 无 device 时只出格式 B 键。
	res := domain.CloudResource{Labels: map[string]string{"attached_to": "srv-1", "volume_id": "vol-1"}}
	keys := evsNativeAliasKeys(res)
	if len(keys) != 1 || keys[0] != "srv-1-volume-vol-1" {
		t.Fatalf("partial keys = %+v", keys)
	}
}
