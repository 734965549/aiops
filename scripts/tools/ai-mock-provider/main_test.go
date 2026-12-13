package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func userPromptMessages(question string) []chatMessage {
	// 与服务端 buildChatUserPrompt 同形：user content 是 JSON 包装体。
	body, _ := json.Marshal(map[string]any{"question": question, "observations": []any{}})
	return []chatMessage{
		{Role: "system", Content: "你是企业运维平台的 AI 运维助手。你只依据输入的页面上下文"},
		{Role: "user", Content: string(body)},
	}
}

func withToolResult(messages []chatMessage) []chatMessage {
	out := append([]chatMessage(nil), messages...)
	out = append(out,
		chatMessage{Role: "assistant", Content: "", ToolCalls: []any{map[string]any{"id": "call_0"}}},
		chatMessage{Role: "tool", Content: `{"tool":"alarm.analyze","allowed":true,"data":{}}`, ToolCallID: "call_0"},
	)
	return out
}

func TestLoopScenarioRoundOneRequestsTools(t *testing.T) {
	decision, scenario := decideResponse(userPromptMessages("请核对。MOCK_TOOL_LOOP"))
	if scenario != "loop" {
		t.Fatalf("scenario: %s", scenario)
	}
	if len(decision.Calls) != 2 || decision.Calls[0].Name != "alarm.analyze" || decision.Calls[1].Name != "metrics.query" {
		t.Fatalf("round 1 must request alarm.analyze + metrics.query: %+v", decision.Calls)
	}
}

func TestLoopScenarioAnswersAfterToolResults(t *testing.T) {
	decision, scenario := decideResponse(withToolResult(userPromptMessages("请核对。MOCK_TOOL_LOOP")))
	if scenario != "answer_after_loop" {
		t.Fatalf("scenario: %s", scenario)
	}
	if len(decision.Calls) != 0 || decision.Text != chatAnswerText {
		t.Fatalf("round 2 must be free text answer: %+v", decision)
	}
	if strings.Contains(decision.Text, "{") {
		t.Fatalf("v2 answer must be free text, not JSON: %q", decision.Text)
	}
}

func TestDenyScenarioRequestsExecutionToolOnce(t *testing.T) {
	decision, _ := decideResponse(userPromptMessages("MOCK_TOOL_DENY"))
	if len(decision.Calls) != 1 || decision.Calls[0].Name != "execution.tasks.propose" {
		t.Fatalf("deny scenario must request execution tool: %+v", decision.Calls)
	}
	decision, _ = decideResponse(withToolResult(userPromptMessages("MOCK_TOOL_DENY")))
	if len(decision.Calls) != 0 {
		t.Fatalf("deny round 2 must answer: %+v", decision.Calls)
	}
}

func TestInfiniteScenarioVariesWindowPerRound(t *testing.T) {
	first, _ := decideResponse(userPromptMessages("MOCK_TOOL_INFINITE"))
	if len(first.Calls) != 1 || first.Calls[0].Name != "alarm.analyze" {
		t.Fatalf("infinite round 1 must be alarm.analyze: %+v", first.Calls)
	}
	round2 := withToolResult(userPromptMessages("MOCK_TOOL_INFINITE"))
	second, _ := decideResponse(round2)
	if len(second.Calls) != 1 || second.Calls[0].Name != "metrics.query" {
		t.Fatalf("infinite round 2 must be metrics.query: %+v", second.Calls)
	}
	round3 := withToolResult(round2)
	third, _ := decideResponse(round3)
	if len(third.Calls) != 1 {
		t.Fatalf("infinite round 3 must keep requesting: %+v", third.Calls)
	}
	if second.Calls[0].Args == third.Calls[0].Args {
		t.Fatalf("windows must vary across rounds: %s vs %s", second.Calls[0].Args, third.Calls[0].Args)
	}
}

func TestRulesScenarioUsesMarkerParams(t *testing.T) {
	question := `体检。MOCK_TOOL_RULES {"account_id":"acc-1","region":"cn-north-4","namespace":"SYS.RDS","metric":"cpu_util","dimensions":{"instance_id":"i-1"},"from":100,"to":200,"period":86400}`
	decision, scenario := decideResponse(userPromptMessages(question))
	if scenario != "rules" {
		t.Fatalf("scenario: %s", scenario)
	}
	if len(decision.Calls) != 2 {
		t.Fatalf("rules round 1 must request two tools: %+v", decision.Calls)
	}
	var rulesArgs map[string]any
	if err := json.Unmarshal([]byte(decision.Calls[0].Args), &rulesArgs); err != nil {
		t.Fatalf("rules args invalid json: %v", err)
	}
	if rulesArgs["account_id"] != "acc-1" || rulesArgs["namespace"] != "SYS.RDS" {
		t.Fatalf("rules args must come from marker: %s", decision.Calls[0].Args)
	}
	var metricArgs map[string]any
	if err := json.Unmarshal([]byte(decision.Calls[1].Args), &metricArgs); err != nil {
		t.Fatalf("metric args invalid json: %v", err)
	}
	if metricArgs["metric"] != "cpu_util" {
		t.Fatalf("metric args must come from marker: %s", decision.Calls[1].Args)
	}
	// 第二轮回答必须带规则体检/指标证据标记词（e2e-ai-rules.ps1 断言）。
	answer, scenario := decideResponse(withToolResult(userPromptMessages(question)))
	if scenario != "answer_after_rules" {
		t.Fatalf("scenario: %s", scenario)
	}
	if !strings.Contains(answer.Text, "规则体检") || !strings.Contains(answer.Text, "指标证据") {
		t.Fatalf("rules answer missing marker words: %q", answer.Text)
	}
}

func TestAnalyzeAlertKeepsJSONEnvelope(t *testing.T) {
	messages := []chatMessage{
		{Role: "system", Content: "你是企业运维平台的告警分析助手。只依据输入的告警快照"},
		{Role: "user", Content: `{"alert":{"id":"a1"}}`},
	}
	decision, scenario := decideResponse(messages)
	if scenario != "analyze_alert" {
		t.Fatalf("scenario: %s", scenario)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(decision.Text), &parsed); err != nil {
		t.Fatalf("analyze-alert answer must stay structured JSON: %v", err)
	}
	if parsed["summary"] == nil {
		t.Fatalf("analyze-alert answer missing summary: %s", decision.Text)
	}
}

func TestInspectionKeepsFindingsJSON(t *testing.T) {
	messages := []chatMessage{
		{Role: "system", Content: "你是企业运维平台的巡检分析器。"},
		{Role: "user", Content: `{"evidence_id":"ev-123","check":"metrics.cpu"}`},
	}
	decision, scenario := decideResponse(messages)
	if scenario != "inspection_analysis" {
		t.Fatalf("scenario: %s", scenario)
	}
	if !strings.Contains(decision.Text, "ev-123") || !strings.Contains(decision.Text, "metrics.cpu") {
		t.Fatalf("inspection findings must echo evidence context: %s", decision.Text)
	}
}

func TestCompletionEndpointNativeToolCallShape(t *testing.T) {
	// 端到端形状：POST 工具回合响应必须是 native tool_calls wire 格式。
	body := `{"messages":[{"role":"system","content":"你是企业运维平台的 AI 运维助手"},{"role":"user","content":"{\"question\":\"核对。MOCK_TOOL_LOOP\"}"}],"tools":[{"type":"function","function":{"name":"alarm.analyze"}}]}`
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
	// 直接调用 decide+writeCompletion 的联合逻辑（handler 逻辑的简单重组）。
	decision, _ := decideResponse([]chatMessage{
		{Role: "system", Content: "你是企业运维平台的 AI 运维助手"},
		{Role: "user", Content: `{"question":"核对。MOCK_TOOL_LOOP"}`},
	})
	recorder := httptest.NewRecorder()
	writeCompletion(recorder, decision)
	if recorder.Code != 200 {
		t.Fatalf("status: %d", recorder.Code)
	}
	var resp struct {
		Choices []struct {
			Message struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
		t.Fatalf("response decode: %v", err)
	}
	calls := resp.Choices[0].Message.ToolCalls
	if len(calls) != 2 || calls[0].Function.Name != "alarm.analyze" {
		t.Fatalf("wire tool_calls shape wrong: %+v", resp.Choices[0].Message)
	}
	if calls[0].ID == "" || calls[0].Type != "function" {
		t.Fatalf("wire call must carry id/type: %+v", calls[0])
	}
	if resp.Choices[0].FinishReason != "tool_calls" {
		t.Fatalf("finish reason: %s", resp.Choices[0].FinishReason)
	}
	_ = req
}
