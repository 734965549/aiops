package application

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/toolgateway"
)

func toolParamsFromJSON(t *testing.T, raw string) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	return out
}

func TestBuildMetricEvidenceQueryUsesModelParams(t *testing.T) {
	alert := evidenceTestAlert()
	params := toolParamsFromJSON(t, `{
		"namespace":"SYS.RDS",
		"metric":"mem_util",
		"dimensions":{"instance_id":"i-9"},
		"from":1700000000,
		"to":1700003600,
		"period":60
	}`)
	query, status, reason := buildMetricEvidenceQuery(alert, nil, params, 1700005000)
	if status != "" || reason != "" {
		t.Fatalf("unexpected status=%q reason=%q", status, reason)
	}
	if query.AccountID != "acc-1" || query.Region != "cn-north-4" {
		t.Fatalf("alert identity fallback missing: %+v", query)
	}
	if query.Namespace != "SYS.RDS" || query.Metric != "rds002_mem_util" {
		t.Fatalf("model params not applied: %+v", query)
	}
	if len(query.Dimensions) != 1 || query.Dimensions["instance_id"] != "i-9" {
		t.Fatalf("dimensions = %+v", query.Dimensions)
	}
	if query.From != 1700000000 || query.To != 1700003600 || query.Period != 60 {
		t.Fatalf("time params = %+v", query)
	}
	// 指标被模型覆盖后不再继承告警阈值，避免破限点误判。
	if query.Threshold != nil || query.Operator != "" {
		t.Fatalf("threshold must be dropped when metric changes: %+v", query)
	}
}

func TestBuildMetricEvidenceQueryFallsBackToAlert(t *testing.T) {
	query, status, reason := buildMetricEvidenceQuery(evidenceTestAlert(), nil, nil, 1700005000)
	if status != "" || reason != "" {
		t.Fatalf("unexpected status=%q reason=%q", status, reason)
	}
	if query.Namespace != "SYS.ECS" || query.Metric != "cpu_util" || query.Period != defaultEvidencePeriod {
		t.Fatalf("derived query = %+v", query)
	}
	if query.Threshold == nil || *query.Threshold != 90 || query.Operator != ">" {
		t.Fatalf("threshold fallback = %+v", query)
	}
	if len(query.Dimensions) != 1 || query.Dimensions["instance_id"] != "i-1" {
		t.Fatalf("dimensions = %+v", query.Dimensions)
	}
}

func TestBuildMetricEvidenceQueryWindowLimits(t *testing.T) {
	alert := evidenceTestAlert()
	from := int64(1700000000)
	cases := []struct {
		name   string
		params map[string]any
		status string
	}{
		{
			name: "8 days with minute period is rejected",
			params: map[string]any{
				"from": from, "to": from + 8*24*3600, "period": 300,
			},
			status: chatObservationStatusInvalidArgument,
		},
		{
			name: "8 days with daily period is allowed",
			params: map[string]any{
				"from": from, "to": from + 8*24*3600, "period": 86400,
			},
			status: "",
		},
		{
			name: "8 days with half-hour period is rejected",
			params: map[string]any{
				"from": from, "to": from + 8*24*3600, "period": 1800,
			},
			status: chatObservationStatusInvalidArgument,
		},
		{
			name: "30 days with hourly period is allowed",
			params: map[string]any{
				"from": from, "to": from + 30*24*3600, "period": 3600,
			},
			status: "",
		},
		{
			name: "30 days with daily period is allowed",
			params: map[string]any{
				"from": from, "to": from + 30*24*3600, "period": 86400,
			},
			status: "",
		},
		{
			name: "31 days with daily period is rejected",
			params: map[string]any{
				"from": from, "to": from + 31*24*3600, "period": 86400,
			},
			status: chatObservationStatusInvalidArgument,
		},
		{
			name: "too many points is rejected",
			params: map[string]any{
				"from": from, "to": from + 7*24*3600, "period": 10,
			},
			status: chatObservationStatusInvalidArgument,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, status, _ := buildMetricEvidenceQuery(alert, nil, tc.params, from)
			if status != tc.status {
				t.Fatalf("status = %q, want %q", status, tc.status)
			}
		})
	}
}

func TestBuildMetricEvidenceQueryValidatesShape(t *testing.T) {
	alert := evidenceTestAlert()
	badNamespace := map[string]any{"namespace": "SYS RDS", "metric": "cpu_util"}
	if _, status, _ := buildMetricEvidenceQuery(alert, nil, badNamespace, 1700005000); status != chatObservationStatusInvalidArgument {
		t.Fatalf("invalid namespace accepted: %q", status)
	}
	tooManyDims := map[string]any{"dimensions": map[string]string{}}
	for i := 0; i < chatMetricMaxDimensions+1; i++ {
		tooManyDims["dimensions"].(map[string]string)["k"+strings.Repeat("x", i)] = "v"
	}
	if _, status, _ := buildMetricEvidenceQuery(alert, nil, tooManyDims, 1700005000); status != chatObservationStatusInvalidArgument {
		t.Fatalf("too many dimensions accepted: %q", status)
	}
	halfRange := map[string]any{"from": int64(1700000000)}
	if _, status, _ := buildMetricEvidenceQuery(alert, nil, halfRange, 1700005000); status != chatObservationStatusInvalidArgument {
		t.Fatalf("half time range accepted: %q", status)
	}
	negativePeriod := map[string]any{"period": -5}
	if _, status, _ := buildMetricEvidenceQuery(alert, nil, negativePeriod, 1700005000); status != chatObservationStatusInvalidArgument {
		t.Fatalf("negative period accepted: %q", status)
	}
}

func TestBuildMetricEvidenceQuerySkipsMissingContext(t *testing.T) {
	cases := []struct {
		name   string
		alert  *AlertContext
		params map[string]any
		reason string
	}{
		{name: "no alert no params", alert: nil, params: nil, reason: "no_alert"},
		{
			name:  "no account",
			alert: nil,
			params: map[string]any{
				"namespace": "SYS.RDS", "metric": "cpu_util",
				"dimensions": map[string]string{"instance_id": "i-1"},
			},
			reason: "no_account",
		},
		{
			name:  "no dimensions",
			alert: nil,
			params: map[string]any{
				"account_id": "acc-1", "region": "cn-north-4", "namespace": "SYS.RDS", "metric": "cpu_util",
			},
			reason: "no_dimensions",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, status, reason := buildMetricEvidenceQuery(tc.alert, nil, tc.params, 1700005000)
			if status != "skipped" || reason != tc.reason {
				t.Fatalf("status=%q reason=%q, want skipped/%q", status, reason, tc.reason)
			}
		})
	}
}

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

func TestBuildMetricEvidenceQueryNormalizesRDSAliases(t *testing.T) {
	params := map[string]any{
		"account_id": "acc-1", "region": "cn-north-4", "namespace": "SYS.RDS",
		"metric": "mem_util", "dimensions": map[string]any{"rds_instance_id": "i-1"},
		"from": 1700000000, "to": 1700003600, "period": 300,
	}
	query, status, _ := buildMetricEvidenceQuery(nil, nil, params, 1700003600)
	if status != "" || query.Metric != "rds002_mem_util" {
		t.Fatalf("alias not normalized: status=%q query=%+v", status, query)
	}
	params["namespace"] = "SYS.ECS"
	params["metric"] = "cpu_util"
	query, status, _ = buildMetricEvidenceQuery(nil, nil, params, 1700003600)
	if status != "" || query.Metric != "cpu_util" {
		t.Fatalf("non-RDS namespace must not normalize: status=%q query=%+v", status, query)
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

func TestBuildRuleHealthQueryDefaults(t *testing.T) {
	now := int64(1700000000)
	query, status, reason := buildRuleHealthQuery(evidenceTestAlert(), nil, nil, now, "Asia/Shanghai")
	if status != "" || reason != "" {
		t.Fatalf("unexpected status=%q reason=%q", status, reason)
	}
	if query.Timezone != "Asia/Shanghai" {
		t.Fatalf("timezone = %q", query.Timezone)
	}
	if query.AccountID != "acc-1" || query.Region != "cn-north-4" || query.Namespace != "SYS.ECS" {
		t.Fatalf("identity fallback = %+v", query)
	}
	if query.Limit != ruleHealthDefaultLimit || query.Period != ruleHealthDefaultPeriod || query.Aggregator != "max" {
		t.Fatalf("defaults = %+v", query)
	}
	if query.From != now-ruleHealthDefaultWindowSeconds || query.To != now {
		t.Fatalf("window = %d..%d", query.From, query.To)
	}
}

func TestBuildRDSBackupQueryDefaults(t *testing.T) {
	query, status, reason := buildRDSBackupQuery(evidenceTestAlert(), nil, nil, "Asia/Shanghai")
	if status != "" || reason != "" {
		t.Fatalf("unexpected status=%q reason=%q", status, reason)
	}
	if query.AccountID != "acc-1" || query.Region != "cn-north-4" || query.ProjectID != "p-1" || query.InstanceID != "i-1" {
		t.Fatalf("identity fallback = %+v", query)
	}
	if query.Days != RDSBackupDefaultDays || query.Limit != RDSBackupDefaultLimit || query.Timezone != "Asia/Shanghai" {
		t.Fatalf("defaults = %+v", query)
	}
}

func TestBuildRDSBackupQueryPrefersRDSInstanceID(t *testing.T) {
	alert := evidenceTestAlert()
	alert.Labels["rds_cluster_id"] = "cluster-1"
	alert.Labels["rds_instance_id"] = "instance-1"
	query, status, _ := buildRDSBackupQuery(alert, nil, nil, "")
	if status != "" || query.InstanceID != "instance-1" {
		t.Fatalf("rds_instance_id must win: %+v status=%q", query, status)
	}
	query, status, _ = buildRDSBackupQuery(alert, nil, map[string]any{"instance_id": "explicit-1"}, "")
	if status != "" || query.InstanceID != "explicit-1" {
		t.Fatalf("explicit instance_id must win: %+v status=%q", query, status)
	}
}

func TestBuildRDSBackupQueryValidation(t *testing.T) {
	now := evidenceTestAlert()
	cases := []struct {
		name   string
		alert  *AlertContext
		params map[string]any
		status string
	}{
		{name: "days too large", alert: now, params: map[string]any{"days": RDSBackupMaxDays + 1}, status: chatObservationStatusInvalidArgument},
		{name: "limit too large", alert: now, params: map[string]any{"limit": RDSBackupMaxLimit + 1}, status: chatObservationStatusInvalidArgument},
		{name: "invalid instance", alert: now, params: map[string]any{"instance_id": "bad/id"}, status: chatObservationStatusInvalidArgument},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, status, _ := buildRDSBackupQuery(tc.alert, nil, tc.params, "")
			if status != tc.status {
				t.Fatalf("status = %q, want %q", status, tc.status)
			}
		})
	}
	missingAccount := evidenceTestAlert()
	delete(missingAccount.Labels, "account_id")
	if _, status, reason := buildRDSBackupQuery(missingAccount, nil, nil, ""); status != EvidenceStatusSkipped || reason != "no_account" {
		t.Fatalf("missing account = status %q reason %q", status, reason)
	}
	missingInstance := evidenceTestAlert()
	delete(missingInstance.Labels, "cloud_resource_id")
	delete(missingInstance.Labels, "rds_instance_id")
	delete(missingInstance.Labels, "rds_cluster_id")
	if _, status, reason := buildRDSBackupQuery(missingInstance, nil, nil, ""); status != EvidenceStatusSkipped || reason != "no_instance_id" {
		t.Fatalf("missing instance = status %q reason %q", status, reason)
	}
}

func TestBuildRuleHealthQueryValidation(t *testing.T) {
	alert := evidenceTestAlert()
	now := int64(1700000000)
	cases := []struct {
		name   string
		params map[string]any
		status string
	}{
		{name: "from only", params: map[string]any{"from": now - 3600}, status: chatObservationStatusInvalidArgument},
		{name: "8 days hourly allowed", params: map[string]any{"from": now - 8*24*3600, "to": now, "period": 3600}, status: ""},
		{name: "8 days minute rejected", params: map[string]any{"from": now - 8*24*3600, "to": now, "period": 300}, status: chatObservationStatusInvalidArgument},
		{name: "31 days rejected", params: map[string]any{"from": now - 31*24*3600, "to": now, "period": 3600}, status: chatObservationStatusInvalidArgument},
		{name: "limit too large", params: map[string]any{"limit": ruleHealthMaxLimit + 1}, status: chatObservationStatusInvalidArgument},
		{name: "invalid aggregator", params: map[string]any{"aggregator": "median"}, status: chatObservationStatusInvalidArgument},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, status, _ := buildRuleHealthQuery(alert, nil, tc.params, now, "Asia/Shanghai")
			if status != tc.status {
				t.Fatalf("status = %q, want %q", status, tc.status)
			}
		})
	}
}

func TestCanonicalAlertRulesToolCodeRegistered(t *testing.T) {
	for _, code := range []string{chatToolAlertRulesList, chatToolAlertRulesHealth} {
		if _, ok := toolgateway.LookupBuiltinChatTool(code); !ok {
			t.Fatalf("%s must be registered as a builtin chat tool", code)
		}
	}
	for _, code := range []string{chatToolAccountsList, chatToolResourceAnalyze, chatToolResourcesList} {
		if _, ok := toolgateway.LookupBuiltinChatTool(code); !ok {
			t.Fatalf("%s must be registered as a builtin chat tool", code)
		}
	}
	if _, ok := toolgateway.LookupBuiltinChatTool(chatToolExecutionPropose); ok {
		t.Fatalf("%s must not be registered as a builtin read-only tool", chatToolExecutionPropose)
	}
}

func resourceContextForTest() *AssetContext {
	return &AssetContext{
		ResourceID: "res-1", Name: "orders-rds",
		CloudResourceType: "rds", CloudResourceID: "cluster-1",
		Region: "cn-north-4", AccountID: "acc-1",
		Labels: map[string]string{"namespace": "SYS.RDS", "dim_name": "rds_cluster_id"},
	}
}

func TestBuildMetricEvidenceQueryFallsBackToResourceContext(t *testing.T) {
	query, status, reason := buildMetricEvidenceQuery(nil, resourceContextForTest(), map[string]any{
		"metric": "cpu_util",
	}, 1700005000)
	if status != "" || reason != "" {
		t.Fatalf("unexpected status=%q reason=%q", status, reason)
	}
	if query.AccountID != "acc-1" || query.Region != "cn-north-4" || query.Namespace != "SYS.RDS" {
		t.Fatalf("resource identity fallback = %+v", query)
	}
	if query.Dimensions["rds_cluster_id"] != "cluster-1" {
		t.Fatalf("dimensions = %+v", query.Dimensions)
	}
	if query.Metric != "rds001_cpu_util" || query.Period != defaultEvidencePeriod {
		t.Fatalf("query = %+v", query)
	}
	if query.To-query.From != evidenceMinWindow {
		t.Fatalf("resource window = %+v", query)
	}
	if query.Threshold != nil || query.Operator != "" {
		t.Fatalf("resource fallback must not invent thresholds: %+v", query)
	}
	if query.ResourceID != "res-1" || query.CloudResourceID != "cluster-1" {
		t.Fatalf("resource identity = %+v", query)
	}
}

func TestBuildMetricEvidenceQueryPrefersAlertOverResource(t *testing.T) {
	query, status, reason := buildMetricEvidenceQuery(evidenceTestAlert(), resourceContextForTest(), nil, 1700005000)
	if status != "" || reason != "" {
		t.Fatalf("unexpected status=%q reason=%q", status, reason)
	}
	// 告警上下文优先：namespace/metric/dimensions 均来自告警，资源只作为补充来源。
	if query.Namespace != "SYS.ECS" || query.Metric != "cpu_util" {
		t.Fatalf("alert context must win: %+v", query)
	}
	if query.Dimensions["instance_id"] != "i-1" {
		t.Fatalf("dimensions = %+v", query.Dimensions)
	}
	if query.Threshold == nil || *query.Threshold != 90 {
		t.Fatalf("alert threshold fallback missing: %+v", query)
	}
	if query.ResourceID != "" || query.CloudResourceID != "i-1" {
		t.Fatalf("alert identity must replace resource identity as a pair: %+v", query)
	}
	alert := evidenceTestAlert()
	alert.ResourceID = "alert-res"
	query, status, reason = buildMetricEvidenceQuery(alert, resourceContextForTest(), nil, 1700005000)
	if status != "" || reason != "" || query.ResourceID != "alert-res" || query.CloudResourceID != "i-1" {
		t.Fatalf("complete alert identity must be preserved: status=%q reason=%q query=%+v", status, reason, query)
	}
}

func TestBuildMetricEvidenceQueryResourceSkipReasons(t *testing.T) {
	noAccount := resourceContextForTest()
	noAccount.AccountID = ""
	_, status, reason := buildMetricEvidenceQuery(nil, noAccount, nil, 1700005000)
	if status != "skipped" || reason != "no_account" {
		t.Fatalf("status=%q reason=%q", status, reason)
	}

	noDimensions := resourceContextForTest()
	noDimensions.CloudResourceID = ""
	noDimensions.Labels = map[string]string{"namespace": "SYS.RDS"}
	_, status, reason = buildMetricEvidenceQuery(nil, noDimensions, nil, 1700005000)
	if status != "skipped" || reason != "no_dimensions" {
		t.Fatalf("status=%q reason=%q", status, reason)
	}

	// 资源只提供身份信息时，指标名仍缺失，返回 no_metric 供模型补参数。
	_, status, reason = buildMetricEvidenceQuery(nil, resourceContextForTest(), nil, 1700005000)
	if status != "skipped" || reason != "no_metric" {
		t.Fatalf("status=%q reason=%q", status, reason)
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

func TestBuildResourceListQuery(t *testing.T) {
	query, status, reason := buildResourceListQuery(nil, map[string]any{
		"account_id": "acc-1", "resource_type": "RDS", "keyword": "orders",
	})
	if status != "" || reason != "" {
		t.Fatalf("unexpected status=%q reason=%q", status, reason)
	}
	if query.AccountID != "acc-1" || query.ResourceType != "rds" || query.Keyword != "orders" {
		t.Fatalf("query = %+v", query)
	}
	if query.Limit != chatResourceListDefaultLimit {
		t.Fatalf("limit = %d", query.Limit)
	}

	fallback, status, _ := buildResourceListQuery(resourceContextForTest(), map[string]any{
		"resource_type": "rds",
	})
	if status != "" || fallback.AccountID != "acc-1" || fallback.Region != "cn-north-4" {
		t.Fatalf("resource fallback = %+v status=%q", fallback, status)
	}

	if _, status, reason = buildResourceListQuery(nil, map[string]any{"resource_type": "rds"}); status != "skipped" || reason != "no_account" {
		t.Fatalf("status=%q reason=%q", status, reason)
	}
	if _, status, _ = buildResourceListQuery(nil, map[string]any{"account_id": "acc-1", "limit": chatResourceListMaxLimit + 1}); status != chatObservationStatusInvalidArgument {
		t.Fatalf("limit over max accepted: %q", status)
	}
	if _, status, _ = buildResourceListQuery(nil, map[string]any{"account_id": "acc-1", "resource_type": "RDS; DROP"}); status != chatObservationStatusInvalidArgument {
		t.Fatalf("invalid resource_type accepted: %q", status)
	}
	if _, status, _ = buildResourceListQuery(nil, map[string]any{"account_id": "acc-1", "keyword": strings.Repeat("x", chatResourceListMaxKeywordRune+1)}); status != chatObservationStatusInvalidArgument {
		t.Fatalf("long keyword accepted: %q", status)
	}
}

func TestDeriveResourceCloudSelector(t *testing.T) {
	selector := deriveResourceCloudSelector(resourceContextForTest())
	if selector.Namespace != "SYS.RDS" || selector.DimensionName != "rds_cluster_id" || selector.DimensionValue != "cluster-1" {
		t.Fatalf("selector = %+v", selector)
	}

	ecs := &AssetContext{CloudResourceType: "ecs", CloudResourceID: "i-1"}
	selector = deriveResourceCloudSelector(ecs)
	if selector.Namespace != "SYS.ECS" || selector.DimensionName != "instance_id" || selector.DimensionValue != "i-1" {
		t.Fatalf("ecs selector = %+v", selector)
	}

	eip := &AssetContext{
		CloudResourceType: "eip", CloudResourceID: "eip-1",
		Labels: map[string]string{"namespace": "SYS.VPC", "dim_name": "publicip_id"},
	}
	selector = deriveResourceCloudSelector(eip)
	if selector.Namespace != "SYS.VPC" || selector.DimensionName != "publicip_id" || selector.DimensionValue != "eip-1" {
		t.Fatalf("eip selector = %+v", selector)
	}

	// 云同步写入的 instance_id 标签优先于 cloud_resource_id。
	labeled := &AssetContext{
		CloudResourceType: "ecs", CloudResourceID: "provider-ref",
		Labels: map[string]string{"instance_id": "i-9"},
	}
	selector = deriveResourceCloudSelector(labeled)
	if selector.DimensionValue != "i-9" {
		t.Fatalf("labeled selector = %+v", selector)
	}

	// RDS for PostgreSQL 单机版实际维度为 rds_instance_id：以实际维度为准。
	pg := &AssetContext{
		CloudResourceType: "rds", CloudResourceID: "pg-instance-1",
		Labels: map[string]string{"namespace": "SYS.RDS", "dim_name": "rds_instance_id"},
	}
	selector = deriveResourceCloudSelector(pg)
	if selector.DimensionName != "rds_instance_id" || selector.DimensionValue != "pg-instance-1" {
		t.Fatalf("pg selector = %+v", selector)
	}

	// SYS.VPC 实际维度含多个候选维度时，云类型映射（eip -> publicip_id）优先。
	vpc := &AssetContext{
		CloudResourceType: "eip", CloudResourceID: "eip-1",
		Labels: map[string]string{"namespace": "SYS.VPC", "dim_name": "vpc_id,publicip_id"},
	}
	selector = deriveResourceCloudSelector(vpc)
	if selector.DimensionName != "publicip_id" {
		t.Fatalf("vpc selector = %+v", selector)
	}
}

func TestBuildAssetsGetQueryValidation(t *testing.T) {
	// asset_id 精确模式。
	q, status, _ := buildAssetsGetQuery(map[string]any{"asset_id": "res-1"})
	if status != "" || q.AssetID != "res-1" || q.Limit != 5 {
		t.Fatalf("asset_id mode: %+v status=%q", q, status)
	}
	// keyword 模式。
	q, status, _ = buildAssetsGetQuery(map[string]any{"keyword": "orders", "limit": 8})
	if status != "" || q.Keyword != "orders" || q.Limit != 8 {
		t.Fatalf("keyword mode: %+v status=%q", q, status)
	}
	// 两者同给/同缺均 invalid。
	if _, status, _ := buildAssetsGetQuery(map[string]any{}); status == "" {
		t.Fatal("empty params must be invalid")
	}
	if _, status, _ := buildAssetsGetQuery(map[string]any{"asset_id": "a", "keyword": "b"}); status == "" {
		t.Fatal("both params must be invalid")
	}
	// limit 越界。
	if _, status, reason := buildAssetsGetQuery(map[string]any{"keyword": "x", "limit": 11}); status == "" || !strings.Contains(reason, "at most 10") {
		t.Fatalf("limit overflow: status=%q reason=%q", status, reason)
	}
	// keyword 超长。
	longKeyword := strings.Repeat("x", 101)
	if _, status, _ := buildAssetsGetQuery(map[string]any{"keyword": longKeyword}); status == "" {
		t.Fatal("keyword overflow must be invalid")
	}
}

func TestBuildChangeListQueryValidation(t *testing.T) {
	// 空参数合法（全局浏览缺省窗口）。
	q, status, _ := buildChangeListQuery(map[string]any{})
	if status != "" || q.Days != 7 || q.Limit != 10 {
		t.Fatalf("defaults: %+v status=%q", q, status)
	}
	// 全过滤参数。
	q, status, _ = buildChangeListQuery(map[string]any{
		"application_id": "app-1", "keyword": "支付", "status": "done",
		"risk_level": "high", "change_type": "emergency", "days": 14, "limit": 20,
	})
	if status != "" || q.ApplicationID != "app-1" || q.Days != 14 || q.Limit != 20 {
		t.Fatalf("full params: %+v status=%q", q, status)
	}
	// 枚举非法。
	if _, status, reason := buildChangeListQuery(map[string]any{"status": "bogus"}); status == "" || !strings.Contains(reason, "status must be one of") {
		t.Fatalf("bad status: %q %q", status, reason)
	}
	if _, status, _ := buildChangeListQuery(map[string]any{"risk_level": "bogus"}); status == "" {
		t.Fatal("bad risk_level must be invalid")
	}
	if _, status, _ := buildChangeListQuery(map[string]any{"change_type": "bogus"}); status == "" {
		t.Fatal("bad change_type must be invalid")
	}
	// days/limit 越界。
	if _, status, _ := buildChangeListQuery(map[string]any{"days": 31}); status == "" {
		t.Fatal("days overflow must be invalid")
	}
	if _, status, _ := buildChangeListQuery(map[string]any{"limit": 21}); status == "" {
		t.Fatal("limit overflow must be invalid")
	}
}

func TestBuildLogSearchQueryValidation(t *testing.T) {
	// 无账号且无资源上下文 → skipped/no_account。
	if _, status, reason := buildLogSearchQuery(nil, map[string]any{}); status != "skipped" || reason != "no_account" {
		t.Fatalf("no account: status=%q reason=%q", status, reason)
	}
	// 资源上下文回退。
	q, status, _ := buildLogSearchQuery(&AssetContext{AccountID: "acc-ctx"}, map[string]any{})
	if status != "" || q.AccountID != "acc-ctx" || q.Minutes != 60 || q.Limit != 10 {
		t.Fatalf("fallback: %+v status=%q", q, status)
	}
	// 显式 account_id 优先于上下文。
	q, _, _ = buildLogSearchQuery(&AssetContext{AccountID: "acc-ctx"}, map[string]any{"account_id": "acc-1"})
	if q.AccountID != "acc-1" {
		t.Fatalf("explicit account must win: %+v", q)
	}
	// severity 大小写归一 + 非法值。
	q, status, _ = buildLogSearchQuery(nil, map[string]any{"account_id": "a", "min_severity": "error"})
	if status != "" || q.MinSeverity != "ERROR" {
		t.Fatalf("severity normalize: %+v status=%q", q, status)
	}
	if _, status, _ := buildLogSearchQuery(nil, map[string]any{"account_id": "a", "min_severity": "bogus"}); status == "" {
		t.Fatal("bad severity must be invalid")
	}
	// minutes/limit 越界。
	if _, status, _ := buildLogSearchQuery(nil, map[string]any{"account_id": "a", "minutes": 1441}); status == "" {
		t.Fatal("minutes overflow must be invalid")
	}
	if _, status, _ := buildLogSearchQuery(nil, map[string]any{"account_id": "a", "limit": 21}); status == "" {
		t.Fatal("limit overflow must be invalid")
	}
}

func TestBuildTraceSearchQueryValidation(t *testing.T) {
	// 无账号且无资源上下文 → skipped/no_account。
	if _, status, reason := buildTraceSearchQuery(nil, map[string]any{}); status != "skipped" || reason != "no_account" {
		t.Fatalf("no account: status=%q reason=%q", status, reason)
	}
	// 缺省值与回退。
	q, status, _ := buildTraceSearchQuery(&AssetContext{AccountID: "acc-ctx"}, map[string]any{})
	if status != "" || q.AccountID != "acc-ctx" || q.Minutes != 60 || q.Limit != 10 {
		t.Fatalf("defaults: %+v status=%q", q, status)
	}
	// 完整参数。
	q, status, _ = buildTraceSearchQuery(nil, map[string]any{
		"account_id": "a", "service": "payment", "operation": "charge", "trace_id": "t-1",
		"error_only": true, "min_latency_ms": 500, "minutes": 120, "limit": 20,
	})
	if status != "" || q.Service != "payment" || !q.ErrorOnly || q.MinLatencyMS != 500 {
		t.Fatalf("full params: %+v status=%q", q, status)
	}
	// 负时延非法。
	if _, status, _ := buildTraceSearchQuery(nil, map[string]any{"account_id": "a", "min_latency_ms": -1}); status == "" {
		t.Fatal("negative latency must be invalid")
	}
	// minutes/limit 越界。
	if _, status, _ := buildTraceSearchQuery(nil, map[string]any{"account_id": "a", "minutes": 1441}); status == "" {
		t.Fatal("minutes overflow must be invalid")
	}
	if _, status, _ := buildTraceSearchQuery(nil, map[string]any{"account_id": "a", "limit": 21}); status == "" {
		t.Fatal("limit overflow must be invalid")
	}
}

func TestBuildTopologyGetQueryValidation(t *testing.T) {
	if _, status, reason := buildTopologyGetQuery(nil, map[string]any{}); status != "skipped" || reason != "no_account" {
		t.Fatalf("no account: status=%q reason=%q", status, reason)
	}
	q, status, _ := buildTopologyGetQuery(nil, map[string]any{"account_id": "a", "application_id": "app-1", "minutes": 240})
	if status != "" || q.AccountID != "a" || q.ApplicationID != "app-1" || q.Minutes != 240 {
		t.Fatalf("full params: %+v status=%q", q, status)
	}
	if _, status, _ := buildTopologyGetQuery(nil, map[string]any{"account_id": "a", "minutes": 1441}); status == "" {
		t.Fatal("minutes overflow must be invalid")
	}
}
