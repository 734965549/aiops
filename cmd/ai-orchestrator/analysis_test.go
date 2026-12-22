package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestAnalysisServer(modelURL string) *analysisServer {
	return &analysisServer{
		cfg: Config{
			APIKey:       "test-key",
			ModelBaseURL: modelURL,
			ModelAPIKey:  "model-key",
			ModelName:    "test-model",
			ModelPath:    "/v1/chat/completions",
			Timeout:      2 * time.Second,
		},
		client: &http.Client{Timeout: 2 * time.Second},
	}
}

func TestHandleInvokeSuccess(t *testing.T) {
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer model-key" {
			t.Errorf("authorization = %q", got)
		}
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode model request: %v", err)
		}
		if req.ResponseFormat.Type != "json_object" || req.Model != "test-model" {
			t.Errorf("unexpected model request: %+v", req)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]string{
					"role":    "assistant",
					"content": "{\"summary\":\"CPU 持续超阈值\",\"risk_level\":\"high\",\"recommendations\":[\"建议创建 CPU 扩容处置任务\"],\"references\":[],\"uncertainties\":[]}",
				},
			}},
			"usage": map[string]any{"total_tokens": 42},
		})
	}))
	defer model.Close()

	server := newTestAnalysisServer(model.URL)
	body := `{"tool_code":"alarm.analyze","payload":{"alert":{"name":"HighCPU"},"evidence":{"status":"ok","metrics":[{"evidence_id":"ev-1"}]}}}`
	req := httptest.NewRequest(http.MethodPost, "/api/tool/invoke", strings.NewReader(body))
	req.Header.Set("X-API-Key", "test-key")
	rec := httptest.NewRecorder()
	server.handleInvoke(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var out analysisOutput
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if out.Summary != "CPU 持续超阈值" || out.RiskLevel != "high" {
		t.Fatalf("unexpected output: %+v", out)
	}
	if len(out.References) != 1 || out.References[0] != "observability evidence ev-1" {
		t.Fatalf("unexpected references: %+v", out.References)
	}
}

func TestHandleInvokeRejectsBadAPIKey(t *testing.T) {
	router := NewRouter(Config{APIKey: "test-key", ModelBaseURL: "http://127.0.0.1:1", Timeout: time.Second})
	req := httptest.NewRequest(http.MethodPost, "/api/tool/invoke", strings.NewReader(`{"tool_code":"alarm.analyze"}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestRouterAcceptsPlatformBearerAPIKey(t *testing.T) {
	router := NewRouter(Config{APIKey: "test-key", ModelBaseURL: "http://127.0.0.1:1", Timeout: time.Second})
	req := httptest.NewRequest(http.MethodPost, "/api/tool/invoke", strings.NewReader(`{"tool_code":"other.tool"}`))
	req.Header.Set("X-API-Key", "Bearer test-key")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("auth should pass, status = %d", rec.Code)
	}
}

func TestHandleInvokeRejectsUnsupportedTool(t *testing.T) {
	server := newTestAnalysisServer("http://127.0.0.1:1")
	req := httptest.NewRequest(http.MethodPost, "/api/tool/invoke", strings.NewReader(`{"tool_code":"other.tool"}`))
	req.Header.Set("X-API-Key", "test-key")
	rec := httptest.NewRecorder()
	server.handleInvoke(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
}

func TestHandleInvokeFallsBackOnModelError(t *testing.T) {
	calls := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, "upstream down", http.StatusInternalServerError)
	}))
	defer model.Close()

	server := newTestAnalysisServer(model.URL)
	body := `{"tool_code":"alarm.analyze","payload":{"alert":{"name":"HighCPU"},"evidence":{"status":"ok","metrics":[{"evidence_id":"ev-2"}]}}}`
	req := httptest.NewRequest(http.MethodPost, "/api/tool/invoke", strings.NewReader(body))
	req.Header.Set("X-API-Key", "test-key")
	rec := httptest.NewRecorder()
	server.handleInvoke(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	if calls != modelRetryAttempts {
		t.Fatalf("model calls = %d, want %d", calls, modelRetryAttempts)
	}
	var out analysisOutput
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if out.RiskLevel != "info" || len(out.Uncertainties) == 0 {
		t.Fatalf("unexpected fallback: %+v", out)
	}
	if len(out.References) != 1 || out.References[0] != "observability evidence ev-2" {
		t.Fatalf("fallback should keep evidence refs: %+v", out.References)
	}
}

func TestParseAnalysisRequiresSummary(t *testing.T) {
	if _, err := parseAnalysis(`{"risk_level":"high"}`); err == nil {
		t.Fatal("expected missing summary error")
	}
}

func TestEvidenceReferencesDeduplicates(t *testing.T) {
	payload := map[string]any{
		"evidence": map[string]any{
			"metrics": []any{
				map[string]any{"evidence_id": "ev-1"},
				map[string]any{"evidence_id": "ev-1"},
				map[string]any{"evidence_id": ""},
			},
		},
	}
	refs := evidenceReferences(payload)
	if len(refs) != 1 || refs[0] != "observability evidence ev-1" {
		t.Fatalf("unexpected refs: %+v", refs)
	}
}

func TestBuildUserPromptCarriesValidationFeedback(t *testing.T) {
	prompt, err := buildUserPrompt(map[string]any{
		"alert":    map[string]any{"name": "HighCPU"},
		"evidence": map[string]any{"status": "ok"},
		"validation_feedback": map[string]any{
			"unknown_evidence_ids": []string{"ev-99999999-9999-9999-9999-999999999999"},
		},
	})
	if err != nil {
		t.Fatalf("build user prompt: %v", err)
	}
	if !strings.Contains(prompt, "validation_feedback") || !strings.Contains(prompt, "ev-99999999") {
		t.Fatalf("validation feedback missing from type-c prompt: %s", prompt)
	}
}

func TestBuildUserPromptCarriesResourceSaturation(t *testing.T) {
	prompt, err := buildUserPrompt(map[string]any{
		"alert":    map[string]any{"name": "LongTx"},
		"evidence": map[string]any{"status": "ok"},
		"resource_saturation": map[string]any{"metrics": []any{
			map[string]any{"metric": "rds001_cpu_util", "evidence_id": "ev-cpu"},
		}},
		"resource_saturation_collection": []any{map[string]any{"aspect": "cpu", "status": "ok"}},
	})
	if err != nil {
		t.Fatalf("build user prompt: %v", err)
	}
	if !strings.Contains(prompt, "resource_saturation") || !strings.Contains(prompt, "rds001_cpu_util") ||
		!strings.Contains(prompt, "resource_saturation_collection") {
		t.Fatalf("resource saturation missing from type-c prompt: %s", prompt)
	}

	refs := evidenceReferences(map[string]any{
		"evidence": map[string]any{"metrics": []any{map[string]any{"evidence_id": "ev-primary"}}},
		"resource_saturation": map[string]any{"metrics": []any{
			map[string]any{"evidence_id": "ev-cpu"}, map[string]any{"evidence_id": "ev-primary"},
		}},
	})
	if len(refs) != 2 || refs[1] != "observability evidence ev-cpu" {
		t.Fatalf("resource refs missing/dedup failed: %+v", refs)
	}
}

// 批次 W1e：降级响应必须显式携带 degraded=true——平台据此外记 provider_degraded/审计 partial。
func TestHandleInvokeDegradedMarkedExplicitly(t *testing.T) {
	// 模型端点不可达：触发保守降级。
	server := newTestAnalysisServer("http://127.0.0.1:1")
	body := `{"tool_code":"alarm.analyze","payload":{"alert":{"name":"HighCPU"},"evidence":{"status":"ok","metrics":[{"evidence_id":"ev-1"}]}}}`
	req := httptest.NewRequest(http.MethodPost, "/api/tool/invoke", strings.NewReader(body))
	req.Header.Set("X-API-Key", "test-key")
	rec := httptest.NewRecorder()
	server.handleInvoke(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("degraded response still HTTP 200, status = %d", rec.Code)
	}
	var out analysisOutput
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !out.Degraded {
		t.Fatalf("degraded must be explicitly marked, got %+v", out)
	}
	if out.RiskLevel != "info" {
		t.Fatalf("degraded risk level must be info, got %q", out.RiskLevel)
	}
	// 成功路径不得携带 degraded 标记（omitempty 语义）。
	raw := rec.Body.Bytes()
	var probe map[string]any
	if err := json.Unmarshal(raw, &probe); err == nil {
		if v, ok := probe["degraded"]; ok && v != true {
			t.Fatalf("degraded field malformed: %v", v)
		}
	}
}

// 批次 W1e：PostgreSQL 会话族证据与 similar_cases 必须进入模型 user prompt——此前登记"参考实现不消费"。
// rdsconn 场景起，EvidencePlan 平级下发的连接来源/调用链/K8s 事件/近期变更键同样不得被参考实现丢弃。
func TestBuildUserPromptConsumesPostgresFamilyAndSimilarCases(t *testing.T) {
	payload := map[string]any{
		"alert":                map[string]any{"name": "LongTx"},
		"evidence":             map[string]any{"status": "ok"},
		"postgres_activity":    map[string]any{"sessions": []any{map[string]any{"pid": 1, "state": "active"}}},
		"postgres_lock":        map[string]any{"locks": []any{}},
		"postgres_top_sql":     map[string]any{"top_sql": []any{}},
		"postgres_wait_events": map[string]any{"wait_events": []any{}},
		"postgres_db_log":      map[string]any{"entries": []any{}},
		"workload_resolution":  map[string]any{"resolutions": []any{}},
		"application_log":      map[string]any{"entries": []any{}},
		"trace":                map[string]any{"spans": []any{}},
		"k8s_workload_events":  map[string]any{"events": []any{}},
		"recent_changes":       map[string]any{"changes": []any{}},
		"metric_periodicity":   map[string]any{"breach_days": 3},
		"similar_cases":        []any{map[string]any{"case_id": "case-1", "summary": "历史相似长事务"}},
	}
	prompt, err := buildUserPrompt(payload)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(prompt), &body); err != nil {
		t.Fatalf("prompt is not json: %v", err)
	}
	for _, key := range []string{"postgres_activity", "postgres_lock", "postgres_top_sql", "postgres_wait_events", "postgres_db_log", "workload_resolution", "application_log", "trace", "k8s_workload_events", "recent_changes", "metric_periodicity", "similar_cases"} {
		if _, ok := body[key]; !ok {
			t.Fatalf("prompt missing consumed key %s", key)
		}
	}
	if task, _ := body["task"].(string); !strings.Contains(task, "指标周期性画像") {
		t.Fatalf("reference task prompt must name metric periodicity evidence: %q", task)
	}
	// 缺省不注入：无证据键时 prompt 不得臆造空对象。
	bare, err := buildUserPrompt(map[string]any{"alert": map[string]any{"name": "x"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(bare, "postgres_activity") || strings.Contains(bare, "similar_cases") || strings.Contains(bare, "workload_resolution") || strings.Contains(bare, "metric_periodicity") {
		t.Fatal("absent evidence keys must not be fabricated into prompt")
	}
}
