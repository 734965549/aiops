package huawei

import (
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
)

// evsNativeAliasKeys 派生 EVS 原生资源的 CES disk_name 真实格式匹配键（H1 修复）。
// CES SYS.EVS dim disk_name 的两种真实格式：
//
//	格式 A「服务器ID-盘符」：        如 6f3axxxx-xxxx-vda
//	格式 B「服务器ID-volume-卷ID」： 如 6f3axxxx-xxxx-volume-0b1f…
//
// 原生 VolumeDetail 的 attached_to（服务器ID）+ device（盘符）/ volume_id
// 可分别重构两种格式；卷未挂载时 CES 无 disk_name 维度，无需匹配键。
func evsNativeAliasKeys(res domain.CloudResource) []string {
	if res.Labels == nil {
		return nil
	}
	serverID := strings.TrimSpace(res.Labels["attached_to"])
	if serverID == "" {
		return nil
	}
	out := make([]string, 0, 2)
	if device := strings.TrimSpace(res.Labels["device"]); device != "" {
		// 批次 X10：EVS API 真实 device 带 /dev/ 前缀（/dev/vda），CES disk_name 无前缀（服务器ID-vda）——
		// 原样拼接永不匹配（活体验收实测 608 条 0 命中；旧 fixture 用无前缀值掩盖）。归一化去前缀。
		device = strings.TrimPrefix(device, "/dev/")
		out = append(out, serverID+"-"+device)
	}
	if volumeID := strings.TrimSpace(res.Labels["volume_id"]); volumeID != "" {
		out = append(out, serverID+"-volume-"+volumeID)
	}
	return out
}
