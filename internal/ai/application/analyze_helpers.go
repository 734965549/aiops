package application

import (
	"encoding/json"
	"fmt"
	"strings"
)

// alertSnapshot 将告警上下文整体序列化为 provider 可读快照，避免逐字段挑选再次漏掉新字段。
func alertSnapshot(alert *AlertContext) map[string]any {
	if alert == nil {
		return map[string]any{}
	}
	raw, err := json.Marshal(alert)
	if err != nil {
		return map[string]any{"id": alert.ID, "name": alert.Name}
	}
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{"id": alert.ID, "name": alert.Name}
	}
	return out
}

// buildLocalSummary 无 provider 时也给出资源/指标/阈值级别摘要，优先使用更完整的 description。
func buildLocalSummary(alert *AlertContext) string {
	if alert == nil {
		return ""
	}
	for _, detail := range []string{alert.Description, alert.Summary} {
		if detail = strings.TrimSpace(detail); detail != "" {
			return fmt.Sprintf("%s: %s", alert.Name, detail)
		}
	}
	return fmt.Sprintf("告警 %s（级别 %s）待进一步分析", alert.Name, alert.Severity)
}

func severityToRisk(severity string) string {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "p0", "p1":
		return "high"
	case "p2":
		return "medium"
	case "p3":
		return "low"
	default:
		return "info"
	}
}

func mergeToolResponse(out *AnalyzeAlertResult, data map[string]any) {
	if v, ok := data["summary"].(string); ok && strings.TrimSpace(v) != "" {
		out.Summary = v
	}
	if v, ok := data["risk_level"].(string); ok && strings.TrimSpace(v) != "" {
		out.RiskLevel = v
	}
	if v, ok := data["conversation_id"].(string); ok && strings.TrimSpace(v) != "" {
		out.ConversationID = v
	}
	if raw, err := json.Marshal(data["inferences"]); err == nil {
		var items []ChatInference
		if json.Unmarshal(raw, &items) == nil {
			out.Inferences = items
		}
	}
	out.Recommendations = appendStrings(data["recommendations"], out.Recommendations)
	out.References = appendStrings(data["references"], out.References)
}

func appendStrings(raw any, fallback []string) []string {
	switch v := raw.(type) {
	case []string:
		if len(v) > 0 {
			return v
		}
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if fallback == nil {
		return []string{}
	}
	return fallback
}
