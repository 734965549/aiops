package application

import (
	"strings"
	"testing"
)

func TestBuildAlertRuleQueryUsesParamsAndFallback(t *testing.T) {
	query, status, reason := buildAlertRuleQuery(evidenceTestAlert(), nil, map[string]any{
		"namespace": "SYS.RDS", "keyword": "cpu", "limit": 10,
	})
	if status != "" || reason != "" {
		t.Fatalf("unexpected status=%q reason=%q", status, reason)
	}
	if query.AccountID != "acc-1" || query.Region != "cn-north-4" {
		t.Fatalf("account fallback = %+v", query)
	}
	if query.Namespace != "SYS.RDS" || query.Keyword != "cpu" || query.Limit != 10 {
		t.Fatalf("params not applied: %+v", query)
	}

	fallback, status, _ := buildAlertRuleQuery(evidenceTestAlert(), nil, nil)
	if status != "" || fallback.Namespace != "SYS.ECS" || fallback.Limit != chatRulesDefaultLimit {
		t.Fatalf("alert fallback = %+v status=%q", fallback, status)
	}
}

func TestBuildAlertRuleQueryValidates(t *testing.T) {
	alert := evidenceTestAlert()
	cases := []struct {
		name   string
		params map[string]any
		status string
		reason string
	}{
		{name: "no namespace", params: nil, status: "skipped", reason: "no_namespace"},
		{name: "limit too large", params: map[string]any{"namespace": "SYS.RDS", "limit": 51}, status: chatObservationStatusInvalidArgument},
		{name: "bad namespace", params: map[string]any{"namespace": "SYS RDS"}, status: chatObservationStatusInvalidArgument},
		{name: "long keyword", params: map[string]any{"namespace": "SYS.RDS", "keyword": strings.Repeat("x", chatRulesMaxKeywordRune+1)}, status: chatObservationStatusInvalidArgument},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := alert
			if tc.name == "no namespace" {
				a = &AlertContext{Labels: map[string]string{"account_id": "acc-1"}}
			}
			_, status, reason := buildAlertRuleQuery(a, nil, tc.params)
			if status != tc.status || (tc.reason != "" && reason != tc.reason) {
				t.Fatalf("status=%q reason=%q, want %q/%q", status, reason, tc.status, tc.reason)
			}
		})
	}
}

func TestCapAlertRulesForObservation(t *testing.T) {
	labels := map[string]string{}
	for i := 0; i < chatRuleMaxLabels+5; i++ {
		labels["k"+strings.Repeat("x", i+1)] = "v"
	}
	rules := capAlertRulesForObservation([]AlertRuleSummary{{
		RuleID: "rule-1", Metric: "rds002_mem_util",
		Description: strings.Repeat("描", chatRuleDescriptionRune+10), Labels: labels,
		Unit: "  %  ",
		Resources: []map[string]string{
			{"instance_id": "i-1"}, {"instance_id": "i-2"}, {"instance_id": "i-3"}, {"instance_id": "i-4"},
		},
	}})
	if len(rules) != 1 {
		t.Fatalf("rules = %+v", rules)
	}
	if got := len([]rune(rules[0].Description)); got != chatRuleDescriptionRune {
		t.Fatalf("description runes = %d", got)
	}
	if len(rules[0].Labels) != chatRuleMaxLabels {
		t.Fatalf("labels = %d", len(rules[0].Labels))
	}
	if rules[0].MetricLabel != "内存使用率" {
		t.Fatalf("metric_label = %q", rules[0].MetricLabel)
	}
	if rules[0].Unit != "%" {
		t.Fatalf("unit = %q", rules[0].Unit)
	}
	if len(rules[0].Resources) != chatRuleMaxResourceSamples {
		t.Fatalf("resource samples = %d", len(rules[0].Resources))
	}
}

func TestBuildAlertRuleQueryFallsBackToResource(t *testing.T) {
	query, status, reason := buildAlertRuleQuery(nil, resourceContextForTest(), nil)
	if status != "" || reason != "" {
		t.Fatalf("unexpected status=%q reason=%q", status, reason)
	}
	if query.AccountID != "acc-1" || query.Region != "cn-north-4" || query.Namespace != "SYS.RDS" {
		t.Fatalf("resource fallback = %+v", query)
	}
	if query.Limit != chatRulesDefaultLimit {
		t.Fatalf("limit = %d", query.Limit)
	}
}
