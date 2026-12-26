package application

import (
	"strings"
	"testing"
)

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
	query, status, reason := buildMetricEvidenceQuery(alert, nil, nil, params, 1700005000)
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
	query, status, reason := buildMetricEvidenceQuery(evidenceTestAlert(), nil, nil, nil, 1700005000)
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
			_, status, _ := buildMetricEvidenceQuery(alert, nil, nil, tc.params, from)
			if status != tc.status {
				t.Fatalf("status = %q, want %q", status, tc.status)
			}
		})
	}
}

func TestBuildMetricEvidenceQueryValidatesShape(t *testing.T) {
	alert := evidenceTestAlert()
	badNamespace := map[string]any{"namespace": "SYS RDS", "metric": "cpu_util"}
	if _, status, _ := buildMetricEvidenceQuery(alert, nil, nil, badNamespace, 1700005000); status != chatObservationStatusInvalidArgument {
		t.Fatalf("invalid namespace accepted: %q", status)
	}
	tooManyDims := map[string]any{"dimensions": map[string]string{}}
	for i := 0; i < chatMetricMaxDimensions+1; i++ {
		tooManyDims["dimensions"].(map[string]string)["k"+strings.Repeat("x", i)] = "v"
	}
	if _, status, _ := buildMetricEvidenceQuery(alert, nil, nil, tooManyDims, 1700005000); status != chatObservationStatusInvalidArgument {
		t.Fatalf("too many dimensions accepted: %q", status)
	}
	halfRange := map[string]any{"from": int64(1700000000)}
	if _, status, _ := buildMetricEvidenceQuery(alert, nil, nil, halfRange, 1700005000); status != chatObservationStatusInvalidArgument {
		t.Fatalf("half time range accepted: %q", status)
	}
	negativePeriod := map[string]any{"period": -5}
	if _, status, _ := buildMetricEvidenceQuery(alert, nil, nil, negativePeriod, 1700005000); status != chatObservationStatusInvalidArgument {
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
			_, status, reason := buildMetricEvidenceQuery(tc.alert, nil, nil, tc.params, 1700005000)
			if status != "skipped" || reason != tc.reason {
				t.Fatalf("status=%q reason=%q, want skipped/%q", status, reason, tc.reason)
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
	query, status, _ := buildMetricEvidenceQuery(nil, nil, nil, params, 1700003600)
	if status != "" || query.Metric != "rds002_mem_util" {
		t.Fatalf("alias not normalized: status=%q query=%+v", status, query)
	}
	params["namespace"] = "SYS.ECS"
	params["metric"] = "cpu_util"
	query, status, _ = buildMetricEvidenceQuery(nil, nil, nil, params, 1700003600)
	if status != "" || query.Metric != "cpu_util" {
		t.Fatalf("non-RDS namespace must not normalize: status=%q query=%+v", status, query)
	}
}

func TestBuildMetricEvidenceQueryFallsBackToResourceContext(t *testing.T) {
	query, status, reason := buildMetricEvidenceQuery(nil, resourceContextForTest(), nil, map[string]any{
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
	query, status, reason := buildMetricEvidenceQuery(evidenceTestAlert(), resourceContextForTest(), nil, nil, 1700005000)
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
	query, status, reason = buildMetricEvidenceQuery(alert, resourceContextForTest(), nil, nil, 1700005000)
	if status != "" || reason != "" || query.ResourceID != "alert-res" || query.CloudResourceID != "i-1" {
		t.Fatalf("complete alert identity must be preserved: status=%q reason=%q query=%+v", status, reason, query)
	}
}

func TestBuildMetricEvidenceQueryResourceSkipReasons(t *testing.T) {
	noAccount := resourceContextForTest()
	noAccount.AccountID = ""
	_, status, reason := buildMetricEvidenceQuery(nil, noAccount, nil, nil, 1700005000)
	if status != "skipped" || reason != "no_account" {
		t.Fatalf("status=%q reason=%q", status, reason)
	}

	noDimensions := resourceContextForTest()
	noDimensions.CloudResourceID = ""
	noDimensions.Labels = map[string]string{"namespace": "SYS.RDS"}
	_, status, reason = buildMetricEvidenceQuery(nil, noDimensions, nil, nil, 1700005000)
	if status != "skipped" || reason != "no_dimensions" {
		t.Fatalf("status=%q reason=%q", status, reason)
	}

	// 资源只提供身份信息时，指标名仍缺失，返回 no_metric 供模型补参数。
	_, status, reason = buildMetricEvidenceQuery(nil, resourceContextForTest(), nil, nil, 1700005000)
	if status != "skipped" || reason != "no_metric" {
		t.Fatalf("status=%q reason=%q", status, reason)
	}
}
