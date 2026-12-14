package application

import (
	"encoding/json"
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
