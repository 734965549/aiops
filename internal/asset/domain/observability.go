package domain

import "strings"

const maxObservabilityServiceNames = 20

// NormalizeObservabilityServiceNames 去除空白与重复项，保持显式配置顺序。
func NormalizeObservabilityServiceNames(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
		if len(out) >= maxObservabilityServiceNames {
			break
		}
	}
	return out
}

// ValidObservabilityServiceName 只限制长度与空白，不臆造各后端 service.name 字符集。
func ValidObservabilityServiceName(value string) bool {
	value = strings.TrimSpace(value)
	return value != "" && len([]rune(value)) <= 128
}
