package application

// cloudrun_helpers.go 批次 9：cloudrun worker 的纯函数助手（脚本命名/超时钳制/
// 厂商执行簿记解析/日志截断）。状态与编排逻辑见 cloudrun_submit/cloudrun_poll。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// cloudrunScriptName deterministic 脚本名：aiops_<step_id sha256 前16hex>。
// COC 脚本名租户内唯一且仅允许中文/字母/数字/下划线——hex 天然合规；重提同名复用。
func cloudrunScriptName(stepID string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(stepID)))
	return "aiops_" + hex.EncodeToString(sum[:8])
}

// clampCOCTimeout 对齐 COC 约束 5<timeout<1800；未配置走默认 600s。
func clampCOCTimeout(timeoutSec int) int {
	if timeoutSec <= 0 {
		return 600
	}
	if timeoutSec <= 5 {
		return 6
	}
	if timeoutSec >= 1800 {
		return 1799
	}
	return timeoutSec
}

func vendorAttempts(output map[string]any) int {
	return vendorExecutionOf(output).attempts
}

func vendorExecutionOf(output map[string]any) vendorExecutionInfo {
	info := vendorExecutionInfo{}
	if output == nil {
		return info
	}
	raw, ok := output["vendor_execution"].(map[string]any)
	if !ok {
		return info
	}
	info.executeUUID = stringValue(raw["execute_uuid"])
	info.instanceID = stringValue(raw["instance_id"])
	info.region = stringValue(raw["region"])
	switch v := raw["timeout_sec"].(type) {
	case float64:
		info.timeoutSec = int(v)
	case int:
		info.timeoutSec = v
	}
	switch v := raw["attempts"].(type) {
	case float64:
		info.attempts = int(v)
	case int:
		info.attempts = v
	}
	if s, ok := raw["submitted_at"].(string); ok {
		if ts, err := time.Parse(time.RFC3339, s); err == nil {
			info.submittedAt = ts
		}
	}
	return info
}

func summarizeInstanceMessage(inst CloudRunInstanceResult, orderStatus string) string {
	msg := strings.TrimSpace(inst.Message)
	if msg == "" {
		return fmt.Sprintf("coc order %s, instance %s", orderStatus, inst.Status)
	}
	return truncateLog(msg, 200)
}

// stringValue 从 JSONB 回读的 any 中安全提取字符串（缺失/非字符串一律空串）。
func stringValue(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func truncateLog(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return s[:max] + "...(truncated)"
}
