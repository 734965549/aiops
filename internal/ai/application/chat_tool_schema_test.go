package application

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/toolgateway"
	apperr "github.com/734965549/aiops/pkg/errors"
)

func TestMetricsQueryResourceIDDerivesIdentity(t *testing.T) {
	svc, _, _, _, _, evidence := newChatTestService(t)
	reader := &fakeAssetReader{resource: testAssetContext()}
	svc.SetAssets(reader)
	data := &chatContextData{}
	ok := svc.refreshMetricObservation(context.Background(), "u-1", &domain.Session{SessionID: "s-1"}, data, map[string]any{
		"resource_id": "res-1",
		"metric":      "cpu_util",
		"from":        float64(1700000000),
		"to":          float64(1700003600),
	})
	if !ok {
		t.Fatalf("expected metric query to succeed: %+v", data.Observations)
	}
	if reader.calls != 1 || reader.userID != "u-1" || reader.resourceID != "res-1" {
		t.Fatalf("resource reader must be called with scoped identity: %+v", reader)
	}
	if evidence.calls != 1 {
		t.Fatalf("metric collector calls = %d", evidence.calls)
	}
	got := evidence.got
	if got.AccountID != "acc-1" || got.Region != "cn-north-4" || got.Namespace != "SYS.RDS" {
		t.Fatalf("resource identity not derived: %+v", got)
	}
	if len(got.Dimensions) != 1 || got.Dimensions["rds_cluster_id"] != "cluster-1" {
		t.Fatalf("resource dimensions not derived: %+v", got.Dimensions)
	}
	if got.Metric != "rds001_cpu_util" || got.From != 1700000000 || got.To != 1700003600 {
		t.Fatalf("model params not applied: %+v", got)
	}
}

func TestMetricsQueryResourceIDBeatsAlertDerivation(t *testing.T) {
	svc, _, _, _, _, evidence := newChatTestService(t)
	svc.SetAssets(&fakeAssetReader{resource: testAssetContext()})
	data := &chatContextData{Alert: evidenceTestAlert()}
	ok := svc.refreshMetricObservation(context.Background(), "u-1", &domain.Session{SessionID: "s-1"}, data, map[string]any{
		"resource_id": "res-1",
		"metric":      "cpu_util",
		"from":        float64(1700000000),
		"to":          float64(1700003600),
	})
	if !ok {
		t.Fatalf("expected metric query to succeed: %+v", data.Observations)
	}
	got := evidence.got
	if got.Namespace != "SYS.RDS" || got.Dimensions["rds_cluster_id"] != "cluster-1" {
		t.Fatalf("resource_id derivation must beat alert derivation: %+v", got)
	}
}

func TestMetricsQueryResourceIDRejectsConflictingDimensions(t *testing.T) {
	svc, _, _, _, _, evidence := newChatTestService(t)
	svc.SetAssets(&fakeAssetReader{resource: testAssetContext()})
	data := &chatContextData{}
	ok := svc.refreshMetricObservation(context.Background(), "u-1", &domain.Session{SessionID: "s-1"}, data, map[string]any{
		"resource_id": "res-1",
		"metric":      "cpu_util",
		"dimensions":  map[string]any{"rds_cluster_id": "cluster-other"},
	})
	if ok {
		t.Fatal("conflicting resource_id and dimensions must be rejected")
	}
	if evidence.calls != 0 {
		t.Fatalf("conflicting params must not query: calls=%d", evidence.calls)
	}
	obs := data.Observations[len(data.Observations)-1]
	if obs.Status != chatObservationStatusInvalidArgument {
		t.Fatalf("status = %q, want invalid_argument", obs.Status)
	}

	// 指向同一对象时允许通过。
	ok = svc.refreshMetricObservation(context.Background(), "u-1", &domain.Session{SessionID: "s-1"}, data, map[string]any{
		"resource_id": "res-1",
		"metric":      "cpu_util",
		"dimensions":  map[string]any{"rds_cluster_id": "cluster-1"},
	})
	if !ok {
		t.Fatalf("matching resource_id and dimensions must succeed: %+v", data.Observations)
	}
	if evidence.got.Dimensions["rds_cluster_id"] != "cluster-1" {
		t.Fatalf("dimensions = %+v", evidence.got.Dimensions)
	}
}

func TestMetricsQueryResourceIDDeniedDoesNotLeakResource(t *testing.T) {
	svc, _, _, _, _, evidence := newChatTestService(t)
	reader := &fakeAssetReader{err: apperr.New(apperr.CodePermissionDenied, "no access to resource")}
	svc.SetAssets(reader)
	data := &chatContextData{}
	x := &engineToolExecutor{svc: svc, userID: "u-1", session: &domain.Session{SessionID: "s-1"}, data: data}
	result, err := x.Execute(context.Background(), toolgateway.NativeToolCall{
		CallID: "c1", Name: chatToolMetricsQuery,
		ArgumentsJSON: `{"resource_id":"res-secret","metric":"cpu_util","from":1700000000,"to":1700003600}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if reader.calls != 1 || reader.resourceID != "res-secret" {
		t.Fatalf("resource reader calls = %d resource_id = %q", reader.calls, reader.resourceID)
	}
	if evidence.calls != 0 {
		t.Fatalf("denied resource must not query metrics: calls=%d", evidence.calls)
	}
	if !strings.Contains(result.Content, "data_scope_denied") || !strings.Contains(result.Content, `"status":"denied"`) {
		t.Fatalf("denial must be reported in tool result: %s", result.Content)
	}
	if strings.Contains(result.Content, "orders-rds") || strings.Contains(result.Content, "cluster-1") {
		t.Fatalf("denied tool result must not leak resource details: %s", result.Content)
	}
	obs := data.Observations[len(data.Observations)-1]
	if obs.Status != "denied" || obs.Reason != "data_scope_denied" {
		t.Fatalf("observation = %+v", obs)
	}
}

func TestEngineToolExecutorInvalidJSONReturnsInvalidArgument(t *testing.T) {
	svc, _, _, _, _, evidence := newChatTestService(t)
	data := &chatContextData{}
	x := &engineToolExecutor{svc: svc, userID: "u-1", session: &domain.Session{SessionID: "s-1"}, data: data}
	result, err := x.Execute(context.Background(), toolgateway.NativeToolCall{
		CallID: "c1", Name: chatToolMetricsQuery, ArgumentsJSON: `{"metric":`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Content, `"status":"invalid_argument"`) {
		t.Fatalf("invalid JSON must return invalid_argument to the model: %s", result.Content)
	}
	if evidence.calls != 0 {
		t.Fatalf("invalid JSON must not reach the executor: calls=%d", evidence.calls)
	}
	if len(data.Observations) == 0 {
		t.Fatal("invalid JSON must be recorded as a tool observation")
	}
	obs := data.Observations[len(data.Observations)-1]
	if obs.Status != chatObservationStatusInvalidArgument || !obs.Allowed {
		t.Fatalf("observation = %+v", obs)
	}
}

func TestMetricsQueryResourceIDDoesNotInheritAlertOrPageIdentity(t *testing.T) {
	svc, _, _, _, _, evidence := newChatTestService(t)
	// 手工录入资产：没有账号/区域/命名空间/维度；告警与页面资源虽然有完整身份，但绝不能借用。
	manual := &AssetContext{ResourceID: "res-manual", Name: "手工录入主机"}
	svc.SetAssets(&fakeAssetReader{resource: manual})
	data := &chatContextData{Alert: evidenceTestAlert(), Resource: testAssetContext()}
	ok := svc.refreshMetricObservation(context.Background(), "u-1", &domain.Session{SessionID: "s-1"}, data, map[string]any{
		"resource_id": "res-manual",
		"metric":      "cpu_util",
		"from":        float64(1700000000),
		"to":          float64(1700003600),
	})
	if ok {
		t.Fatalf("resource without own identity must skip, got observations=%+v", data.Observations)
	}
	if evidence.calls != 0 {
		t.Fatalf("must not query alert/page resource when resource_id lacks identity: calls=%d query=%+v", evidence.calls, evidence.got)
	}
	obs := data.Observations[len(data.Observations)-1]
	if obs.Status != "skipped" || obs.Reason != "no_account" {
		t.Fatalf("observation = %+v, want skipped/no_account", obs)
	}
}

func TestBuildMetricEvidenceQueryResourceIDRequiresOwnIdentity(t *testing.T) {
	alert := evidenceTestAlert()
	params := map[string]any{
		"resource_id": "res-2", "metric": "cpu_util",
		"from": int64(1700000000), "to": int64(1700003600),
	}
	cases := []struct {
		name     string
		resource *AssetContext
		reason   string
	}{
		{
			name:     "missing account",
			resource: &AssetContext{ResourceID: "res-2"},
			reason:   "no_account",
		},
		{
			name:     "missing region",
			resource: &AssetContext{ResourceID: "res-2", AccountID: "acc-2"},
			reason:   "no_region",
		},
		{
			name:     "missing namespace",
			resource: &AssetContext{ResourceID: "res-2", AccountID: "acc-2", Region: "cn-north-4"},
			reason:   "no_namespace",
		},
		{
			name: "missing dimensions",
			resource: &AssetContext{
				ResourceID: "res-2", AccountID: "acc-2", Region: "cn-north-4",
				CloudResourceType: "rds", Labels: map[string]string{"namespace": "SYS.RDS"},
			},
			reason: "no_dimensions",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, status, reason := buildMetricEvidenceQuery(alert, testAssetContext(), tc.resource, params, 1700005000)
			if status != "skipped" || reason != tc.reason {
				t.Fatalf("status=%q reason=%q, want skipped/%q", status, reason, tc.reason)
			}
		})
	}
}

func TestMetricsQueryResourceIDUsesAlertWindowWhenTimeOmitted(t *testing.T) {
	alert := evidenceTestAlert()
	alertQuery, skip := deriveMetricEvidenceQuery(alert)
	if skip != "" {
		t.Fatalf("alert fixture invalid: %s", skip)
	}
	params := map[string]any{"resource_id": "res-1", "metric": "cpu_util"}
	query, status, reason := buildMetricEvidenceQuery(alert, nil, resourceContextForTest(), params, 1700005000)
	if status != "" || reason != "" {
		t.Fatalf("unexpected status=%q reason=%q", status, reason)
	}
	if query.From != alertQuery.From || query.To != alertQuery.To {
		t.Fatalf("window = %d..%d, want alert window %d..%d", query.From, query.To, alertQuery.From, alertQuery.To)
	}

	// 模型显式传入的时间仍然优先于告警时段。
	params["from"], params["to"] = int64(1700000000), int64(1700003600)
	query, status, reason = buildMetricEvidenceQuery(alert, nil, resourceContextForTest(), params, 1700005000)
	if status != "" || reason != "" {
		t.Fatalf("unexpected status=%q reason=%q", status, reason)
	}
	if query.From != 1700000000 || query.To != 1700003600 {
		t.Fatalf("explicit window = %d..%d", query.From, query.To)
	}
}

func TestMetricsQueryResourceIDNeverInheritsAlertProject(t *testing.T) {
	alert := evidenceTestAlert() // project_id = p-1
	baseParams := map[string]any{
		"resource_id": "res-1", "metric": "cpu_util",
		"from": int64(1700000000), "to": int64(1700003600),
	}

	res := resourceContextForTest()
	res.Labels["project_id"] = "p-resource"
	query, status, reason := buildMetricEvidenceQuery(alert, nil, res, baseParams, 1700005000)
	if status != "" || reason != "" {
		t.Fatalf("unexpected status=%q reason=%q", status, reason)
	}
	if query.ProjectID != "p-resource" {
		t.Fatalf("project_id = %q, want resource project p-resource", query.ProjectID)
	}

	// 模型显式 project_id 优先于资源标签。
	explicit := map[string]any{
		"resource_id": "res-1", "metric": "cpu_util", "project_id": "p-explicit",
		"from": int64(1700000000), "to": int64(1700003600),
	}
	query, status, reason = buildMetricEvidenceQuery(alert, nil, res, explicit, 1700005000)
	if status != "" || reason != "" || query.ProjectID != "p-explicit" {
		t.Fatalf("status=%q reason=%q project=%q, want p-explicit", status, reason, query.ProjectID)
	}

	// 资源没有 project_id 时也不能回退告警项目。
	noProject := resourceContextForTest()
	noProject.Labels["project_id"] = ""
	query, status, reason = buildMetricEvidenceQuery(alert, nil, noProject, baseParams, 1700005000)
	if status != "" || reason != "" || query.ProjectID != "" {
		t.Fatalf("status=%q reason=%q project=%q, want empty project", status, reason, query.ProjectID)
	}
}

// chatToolParamContracts 把每个模型可见工具映射到参数结构体（nil 表示无参数工具）。
// 新增工具必须同时登记参数结构体与 chatToolParametersSchema，否则一致性测试失败。
var chatToolParamContracts = map[string]any{
	chatToolAlarmAnalyze:        nil,
	chatToolAccountsList:        nil,
	chatToolResourceAnalyze:     chatResourceAnalyzeParams{},
	chatToolMetricsQuery:        chatMetricParams{},
	chatToolPostgresActivity:    chatPostgresActivityParams{},
	chatToolAlertRulesList:      chatAlertRulesParams{},
	chatToolAlertRulesHealth:    chatRuleHealthParams{},
	chatToolRDSBackupQuery:      chatRDSBackupParams{},
	chatToolRDSParametersQuery:  chatRDSParametersParams{},
	chatToolResourcesList:       chatResourceListParams{},
	chatToolAssetsGet:           chatAssetsGetParams{},
	chatToolChangesList:         chatChangeListParams{},
	chatToolLogsSearch:          chatLogSearchParams{},
	chatToolTracesSearch:        chatTraceSearchParams{},
	chatToolTopologyGet:         chatTopologyGetParams{},
	chatToolCMDBTopologyGet:     chatCMDBTopologyParams{},
	chatToolAlertClusterAnalyze: chatAlertClusterParams{},
	chatToolRunbooksList:        chatRunbooksListParams{},
	chatToolExecutionPropose:    chatExecutionProposeParams{},
	chatToolSessionLifecycle:    chatSessionLifecycleParams{},
	chatToolDBLogQuery:          chatDBLogQueryParams{},
	chatToolWorkloadResolve:     chatWorkloadResolveParams{},
	chatToolTraceQuery:          chatTraceQueryParams{},
	chatToolLogsQuery:           chatLogsQueryParams{},
	chatToolChangesQuery:        chatChangesQueryParams{},
	chatToolAppMetricsQuery:     chatAppMetricsQueryParams{},
}

// TestChatToolSchemaDeclarationsMatchParamStructs 逐个工具比对声明字段与参数结构体的 json 标签。
// 覆盖只读注册表与提议注册表的全部工具；工具新增或字段变更时自动受检查。
func TestChatToolSchemaDeclarationsMatchParamStructs(t *testing.T) {
	registry := map[string]bool{}
	for code := range buildChatToolRegistry() {
		registry[code] = true
	}
	for code := range buildChatProposalRegistry() {
		registry[code] = true
	}
	for code := range registry {
		contract, ok := chatToolParamContracts[code]
		if !ok {
			t.Fatalf("tool %s missing chatToolParamContracts entry", code)
		}
		schemaRaw, ok := chatToolParametersSchema[code]
		if !ok || strings.TrimSpace(schemaRaw) == "" {
			t.Fatalf("tool %s missing chatToolParametersSchema entry", code)
		}
		if strings.TrimSpace(chatToolDescriptions[code]) == "" {
			t.Fatalf("tool %s missing chatToolDescriptions entry", code)
		}
		var schema map[string]any
		if err := json.Unmarshal([]byte(schemaRaw), &schema); err != nil {
			t.Fatalf("tool %s schema is not valid JSON: %v", code, err)
		}
		if schema["type"] != "object" {
			t.Fatalf("tool %s schema type = %v, want object", code, schema["type"])
		}
		props := schemaPropertiesForTest(t, code, schema)
		expected := map[string]bool{}
		if contract != nil {
			expected = jsonTagNamesForTest(contract)
		}
		if len(props) != len(expected) {
			t.Fatalf("tool %s schema fields (%d) != param struct fields (%d): schema=%v struct=%v",
				code, len(props), len(expected), sortedPropertyKeys(props), sortedKeySet(expected))
		}
		for name := range expected {
			if _, exists := props[name]; !exists {
				t.Fatalf("tool %s schema missing declared field %q", code, name)
			}
		}
		for name := range props {
			if !expected[name] {
				t.Fatalf("tool %s schema declares field %q not present in param struct", code, name)
			}
		}
		assertSchemaPropertyDescriptions(t, code, props)
		if rawRequired, ok := schema["required"]; ok {
			required, ok := rawRequired.([]any)
			if !ok {
				t.Fatalf("tool %s required must be an array", code)
			}
			for _, item := range required {
				name, ok := item.(string)
				if !ok {
					t.Fatalf("tool %s required entry is not a string: %v", code, item)
				}
				if _, exists := props[name]; !exists {
					t.Fatalf("tool %s required field %q not declared in properties", code, name)
				}
			}
		}
	}
	for code := range chatToolParametersSchema {
		if !registry[code] {
			t.Fatalf("chatToolParametersSchema declares unregistered tool %q", code)
		}
	}
}

func schemaPropertiesForTest(t *testing.T, code string, schema map[string]any) map[string]any {
	t.Helper()
	raw, ok := schema["properties"]
	if !ok {
		return map[string]any{}
	}
	props, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("tool %s properties must be an object", code)
	}
	return props
}

func jsonTagNamesForTest(v any) map[string]bool {
	typ := reflect.TypeOf(v)
	out := map[string]bool{}
	for i := 0; i < typ.NumField(); i++ {
		name := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		out[name] = true
	}
	return out
}

func assertSchemaPropertyDescriptions(t *testing.T, tool string, props map[string]any) {
	t.Helper()
	for name, raw := range props {
		prop, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("tool %s property %s must be an object", tool, name)
		}
		desc, _ := prop["description"].(string)
		if strings.TrimSpace(desc) == "" {
			t.Fatalf("tool %s property %s missing description", tool, name)
		}
		if nestedRaw, ok := prop["properties"]; ok {
			nested, ok := nestedRaw.(map[string]any)
			if !ok {
				t.Fatalf("tool %s property %s properties must be an object", tool, name)
			}
			assertSchemaPropertyDescriptions(t, tool+"."+name, nested)
		}
		if items, ok := prop["items"].(map[string]any); ok {
			if nestedRaw, ok := items["properties"]; ok {
				nested, ok := nestedRaw.(map[string]any)
				if !ok {
					t.Fatalf("tool %s property %s items properties must be an object", tool, name)
				}
				assertSchemaPropertyDescriptions(t, tool+"."+name+"[]", nested)
			}
		}
	}
}

func sortedPropertyKeys(props map[string]any) []string {
	out := make([]string, 0, len(props))
	for key := range props {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func sortedKeySet(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for key := range set {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}
