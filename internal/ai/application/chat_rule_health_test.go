package application

import "testing"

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
