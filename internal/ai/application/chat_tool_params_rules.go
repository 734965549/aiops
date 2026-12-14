package application

import (
	"strings"
	"unicode/utf8"
)

type chatAlertRulesParams struct {
	AccountID string `json:"account_id"`
	Region    string `json:"region"`
	Namespace string `json:"namespace"`
	Keyword   string `json:"keyword"`
	Limit     int    `json:"limit"`
}

// buildAlertRuleQuery 合并模型参数、告警标签与资源上下文；namespace 必须显式提供或可推导。
// 优先级：模型参数 > 告警标签 > 资源上下文。
func buildAlertRuleQuery(alert *AlertContext, resource *AssetContext, raw map[string]any) (AlertRuleQuery, string, string) {
	params := chatAlertRulesParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		return AlertRuleQuery{}, chatObservationStatusInvalidArgument, "invalid alert.rules.list params"
	}
	query := AlertRuleQuery{
		AccountID: strings.TrimSpace(params.AccountID),
		Region:    strings.TrimSpace(params.Region),
		Namespace: strings.TrimSpace(params.Namespace),
		Keyword:   strings.TrimSpace(params.Keyword),
		Limit:     params.Limit,
	}
	fallback := AlertRuleQuery{}
	if resource != nil {
		selector := deriveResourceCloudSelector(resource)
		fallback.AccountID = strings.TrimSpace(resource.AccountID)
		fallback.Region = strings.TrimSpace(resource.Region)
		fallback.Namespace = selector.Namespace
	}
	if alert != nil {
		labels := alert.Labels
		if labels == nil {
			labels = map[string]string{}
		}
		if v := strings.TrimSpace(labels["account_id"]); v != "" {
			fallback.AccountID = v
		}
		if v := strings.TrimSpace(labels["region"]); v != "" {
			fallback.Region = v
		}
		namespace := strings.TrimSpace(labels["ces_namespace"])
		if namespace == "" {
			namespace = evidenceAnnotationString(alert.Annotations, "ces_namespace")
		}
		if namespace != "" {
			fallback.Namespace = namespace
		}
	}
	if query.AccountID == "" {
		query.AccountID = fallback.AccountID
	}
	if query.Region == "" {
		query.Region = fallback.Region
	}
	if query.Namespace == "" {
		query.Namespace = fallback.Namespace
	}
	if query.AccountID == "" {
		return AlertRuleQuery{}, "skipped", "no_account"
	}
	if query.Namespace == "" {
		return AlertRuleQuery{}, "skipped", "no_namespace"
	}
	if utf8.RuneCountInString(query.AccountID) > chatMetricMaxIdentityRunes ||
		utf8.RuneCountInString(query.Region) > chatMetricMaxIdentityRunes {
		return AlertRuleQuery{}, chatObservationStatusInvalidArgument, "account_id or region is too long"
	}
	if !chatNamespacePattern.MatchString(query.Namespace) {
		return AlertRuleQuery{}, chatObservationStatusInvalidArgument, "invalid namespace"
	}
	if utf8.RuneCountInString(query.Keyword) > chatRulesMaxKeywordRune {
		return AlertRuleQuery{}, chatObservationStatusInvalidArgument, "keyword exceeds 100 characters"
	}
	if query.Limit <= 0 {
		query.Limit = chatRulesDefaultLimit
	}
	if query.Limit > chatRulesMaxLimit {
		return AlertRuleQuery{}, chatObservationStatusInvalidArgument, "limit must be at most 50"
	}
	return query, "", ""
}

// capAlertRulesForObservation 控制单次规则观测体积：描述/标签/资源样本截断。
func capAlertRulesForObservation(rules []AlertRuleSummary) []AlertRuleSummary {
	out := make([]AlertRuleSummary, 0, len(rules))
	for _, rule := range rules {
		rule.Description = truncateRunes(rule.Description, chatRuleDescriptionRune)
		rule.Labels = sanitizeRuleLabels(rule.Labels)
		rule.MetricLabel = chatMetricLabel(rule.Metric)
		rule.Unit = truncateRunes(strings.TrimSpace(rule.Unit), 32)
		rule.Resources = sanitizeRuleResources(rule.Resources)
		out = append(out, rule)
	}
	return out
}

// sanitizeRuleResources 限制资源维度样本数量与长度；空资源返回 nil。
func sanitizeRuleResources(resources []map[string]string) []map[string]string {
	if len(resources) == 0 {
		return nil
	}
	out := make([]map[string]string, 0, min(len(resources), chatRuleMaxResourceSamples))
	for _, dims := range resources {
		clean := make(map[string]string, len(dims))
		for key, value := range dims {
			key = truncateRunes(strings.TrimSpace(key), chatMetricMaxDimensionKeyRunes)
			value = truncateRunes(strings.TrimSpace(value), chatMetricMaxDimensionValueRunes)
			if key == "" || value == "" {
				continue
			}
			clean[key] = value
			if len(clean) >= chatMetricMaxDimensions {
				break
			}
		}
		if len(clean) > 0 {
			out = append(out, clean)
		}
		if len(out) >= chatRuleMaxResourceSamples {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sanitizeRuleLabels(labels map[string]string) map[string]string {
	if len(labels) == 0 {
		return nil
	}
	out := make(map[string]string, min(len(labels), chatRuleMaxLabels))
	for key, value := range labels {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || value == "" {
			continue
		}
		out[key] = value
		if len(out) >= chatRuleMaxLabels {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
