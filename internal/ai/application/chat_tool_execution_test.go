package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

// 批次 L5h：AI 开放 execution.tasks.propose——模型只能"提议"待人工确认的任务。

type fakeProposalPort struct {
	calls  []ExecutionProposalInput
	result *ExecutionProposalResult
	err    error
}

func (f *fakeProposalPort) Propose(_ context.Context, userID string, in ExecutionProposalInput) (*ExecutionProposalResult, error) {
	f.calls = append(f.calls, in)
	if f.err != nil {
		return nil, f.err
	}
	if f.result != nil {
		return f.result, nil
	}
	return &ExecutionProposalResult{
		TaskID: "task-ai-1", Name: "[AI 建议] 重启", Status: "pending_confirm", RiskLevel: "medium",
	}, nil
}

type fakeCatalogPort struct {
	queries []RunbookCatalogQuery
	result  *RunbookCatalogResult
	err     error
}

func (f *fakeCatalogPort) List(_ context.Context, _ string, q RunbookCatalogQuery) (*RunbookCatalogResult, error) {
	f.queries = append(f.queries, q)
	return f.result, f.err
}

// permGateway 按"工具码 / 所需权限码"拒绝，并记录每次校验请求（Validate 的 RequiredPermission 是 RBAC 入口）。
type permGateway struct {
	denyTools map[string]bool
	denyPerms map[string]bool
	requests  []toolgateway.ToolRequest
}

func (g *permGateway) Validate(_ context.Context, req toolgateway.ToolRequest) (*toolgateway.ToolResponse, error) {
	g.requests = append(g.requests, req)
	if g.denyTools[req.ToolCode] || g.denyPerms[req.RequiredPermission] {
		return &toolgateway.ToolResponse{Allowed: false, Reason: "denied"}, nil
	}
	mode := "read_only"
	if req.ToolCode == chatToolExecutionPropose {
		mode = "require_confirm"
	}
	return &toolgateway.ToolResponse{Allowed: true, Mode: mode}, nil
}

func newProposeService(gw ChatToolGateway, port ExecutionProposalPort) (*ChatService, *capturingAIAudit) {
	audit := &capturingAIAudit{}
	svc := NewChatService(newFakeChatSessionRepo(), nil, gw, nil, nil, audit)
	svc.SetExecutionProposer(port)
	return svc, audit
}

func proposeParams() map[string]any {
	return map[string]any{"runbook_template_id": "tpl-1", "reason": "证据 ev-1 显示磁盘使用率 95%，用户要求生成清理计划"}
}

func testSession() *domain.Session {
	return &domain.Session{SessionID: "s-1", UserID: "u-1", Context: domain.SessionContext{AlertID: "a1"}}
}

// ---- 参数闭集 ----

func TestProposeParamsAreClosedSet(t *testing.T) {
	if _, status, _ := buildExecutionProposal(proposeParams()); status != "" {
		t.Fatalf("valid params rejected: %s", status)
	}
	// 任何可能影响风险/准入/来源/执行形态的字段都必须被拒绝，而不是静默忽略。
	for _, key := range []string{"risk_level", "environment", "execution_mode", "source_type", "source_id", "command_spec_id", "arguments", "operation_type", "approval_id", "status"} {
		params := proposeParams()
		params[key] = "x"
		_, status, reason := buildExecutionProposal(params)
		if status != chatObservationStatusInvalidArgument {
			t.Fatalf("unknown field %q must be rejected, got status=%q reason=%q", key, status, reason)
		}
	}
}

func TestProposeParamsValidation(t *testing.T) {
	cases := map[string]func(map[string]any){
		"missing template":      func(p map[string]any) { delete(p, "runbook_template_id") },
		"malformed template id": func(p map[string]any) { p["runbook_template_id"] = "tpl 1; drop" },
		"missing reason":        func(p map[string]any) { delete(p, "reason") },
		"blank reason":          func(p map[string]any) { p["reason"] = "  \n\t " },
		"oversized reason":      func(p map[string]any) { p["reason"] = strings.Repeat("字", chatProposeMaxReasonRunes+1) },
		"oversized name":        func(p map[string]any) { p["name"] = strings.Repeat("n", chatProposeMaxNameRunes+1) },
		"malformed medium":      func(p map[string]any) { p["medium_id"] = "../etc" },
		"parameters not object": func(p map[string]any) { p["parameters"] = map[string]any{"step-1": "oops"} },
		"reserved step key":     func(p map[string]any) { p["parameters"] = map[string]any{"_ai_proposal": map[string]any{"a": 1}} },
		"reserved arg key":      func(p map[string]any) { p["parameters"] = map[string]any{"step-1": map[string]any{"_x": 1}} },
		"oversized parameters": func(p map[string]any) {
			p["parameters"] = map[string]any{"step-1": map[string]any{"a": strings.Repeat("x", chatProposeMaxParamsBytes+1)}}
		},
	}
	for name, mutate := range cases {
		params := proposeParams()
		mutate(params)
		if _, status, _ := buildExecutionProposal(params); status != chatObservationStatusInvalidArgument {
			t.Fatalf("%s must be rejected, got %q", name, status)
		}
	}
}

func TestProposeParamsNormalizeReasonToSingleLine(t *testing.T) {
	params := proposeParams()
	params["reason"] = "第一行\n第二行\x00含控制符\t结束"
	params["name"] = " 清理\r\n磁盘 "
	in, status, _ := buildExecutionProposal(params)
	if status != "" {
		t.Fatalf("unexpected rejection: %s", status)
	}
	if strings.ContainsAny(in.Reason, "\n\r\t\x00") || strings.ContainsAny(in.Name, "\n\r\t") {
		t.Fatalf("reason/name must be folded to a single line: %q / %q", in.Reason, in.Name)
	}
}

func TestRunbooksListParamsBounds(t *testing.T) {
	q, status, _ := buildRunbooksListQuery(map[string]any{}, "a1")
	if status != "" || q.Limit != chatRunbooksListDefaultLimit || q.AlertID != "a1" {
		t.Fatalf("defaults: %+v %s", q, status)
	}
	if _, status, _ := buildRunbooksListQuery(map[string]any{"limit": 21}, ""); status == "" {
		t.Fatal("limit above max must be rejected")
	}
	if _, status, _ := buildRunbooksListQuery(map[string]any{"keyword": strings.Repeat("k", 101)}, ""); status == "" {
		t.Fatal("oversized keyword must be rejected")
	}
}

// ---- 提议执行器 ----

func TestProposeCreatesPendingTaskAndRecordsAudit(t *testing.T) {
	port := &fakeProposalPort{}
	svc, audit := newProposeService(&permGateway{}, port)
	data := &chatContextData{}
	ok := svc.refreshExecutionProposeObservation(context.Background(), "u-1", testSession(), data, proposeParams())
	if !ok {
		t.Fatalf("proposal must succeed: %+v", data.Observations)
	}
	if len(port.calls) != 1 || port.calls[0].SessionID != "s-1" || port.calls[0].TemplateID != "tpl-1" {
		t.Fatalf("port input must carry session and template: %+v", port.calls)
	}
	obs := data.Observations[0]
	if obs.Status != EvidenceStatusOK || obs.Data["task_id"] != "task-ai-1" || obs.Data["executed"] != false {
		t.Fatalf("observation must report a created-but-unexecuted task: %+v", obs)
	}
	if !strings.Contains(obs.Summary, "尚未执行") {
		t.Fatalf("summary must state the task is not executed: %q", obs.Summary)
	}
	var proposeAudit *AuditRecord
	for i := range audit.rows {
		if audit.rows[i].Action == AuditExecutionPropose {
			proposeAudit = &audit.rows[i]
		}
	}
	if proposeAudit == nil || proposeAudit.Payload["task_id"] != "task-ai-1" || proposeAudit.Payload["template_id"] != "tpl-1" {
		t.Fatalf("propose audit missing or incomplete: %+v", audit.rows)
	}
	if _, leaked := proposeAudit.Payload["parameters"]; leaked {
		t.Fatal("audit payload must not carry parameter values")
	}
	actions := proposalActions(data)
	if len(actions) != 1 || actions[0].Code != "view.execution" || !strings.Contains(actions[0].Target, "task-ai-1") {
		t.Fatalf("proposal must expose a jump action: %+v", actions)
	}
}

func TestProposeRequiresExecutionsCreatePermission(t *testing.T) {
	port := &fakeProposalPort{}
	gw := &permGateway{denyPerms: map[string]bool{chatPermissionExecutionCreate: true}}
	svc, _ := newProposeService(gw, port)
	data := &chatContextData{}
	if svc.refreshExecutionProposeObservation(context.Background(), "u-1", testSession(), data, proposeParams()) {
		t.Fatal("user without app:executions:create must not be able to propose through the model")
	}
	if len(port.calls) != 0 {
		t.Fatal("port must not be called when the user lacks the business permission")
	}
	if obs := data.Observations[0]; obs.Allowed || obs.Status != "denied" || !strings.Contains(obs.Reason, chatPermissionExecutionCreate) {
		t.Fatalf("denial must name the missing permission: %+v", obs)
	}
	sawCreateCheck := false
	for _, req := range gw.requests {
		if req.RequiredPermission == chatPermissionExecutionCreate && req.ToolCode == chatToolExecutionPropose {
			sawCreateCheck = true
		}
	}
	if !sawCreateCheck {
		t.Fatalf("gateway must be asked for %s: %+v", chatPermissionExecutionCreate, gw.requests)
	}
}

func TestProposeToolPermissionDenied(t *testing.T) {
	port := &fakeProposalPort{}
	svc, _ := newProposeService(&permGateway{denyTools: map[string]bool{chatToolExecutionPropose: true}}, port)
	data := &chatContextData{}
	if svc.refreshExecutionProposeObservation(context.Background(), "u-1", testSession(), data, proposeParams()) {
		t.Fatal("tool permission denial must stop the proposal")
	}
	if len(port.calls) != 0 || data.Observations[0].Status != "denied" {
		t.Fatalf("denied path must not reach the port: %+v", data.Observations)
	}
}

func TestProposeNotAvailableInCasualConversationOrWhenUnwired(t *testing.T) {
	port := &fakeProposalPort{}
	svc, _ := newProposeService(&permGateway{}, port)
	casual := &chatContextData{ConversationMode: chatConversationModeCasual}
	if svc.refreshExecutionProposeObservation(context.Background(), "u-1", testSession(), casual, proposeParams()) {
		t.Fatal("casual conversation must not create tasks")
	}
	if len(port.calls) != 0 || casual.Observations[0].Status != proposalStatusRejected {
		t.Fatalf("casual: %+v", casual.Observations)
	}

	unwired := NewChatService(newFakeChatSessionRepo(), nil, &permGateway{}, nil, nil, &capturingAIAudit{})
	data := &chatContextData{}
	if unwired.refreshExecutionProposeObservation(context.Background(), "u-1", testSession(), data, proposeParams()) {
		t.Fatal("unwired proposer must not succeed")
	}
	if data.Observations[0].Status != "skipped" {
		t.Fatalf("unwired proposer must report skipped: %+v", data.Observations[0])
	}
}

func TestProposePerTurnQuotaAndDuplicateAccounting(t *testing.T) {
	port := &fakeProposalPort{}
	svc, _ := newProposeService(&permGateway{}, port)
	data := &chatContextData{}
	for i := 0; i < chatProposeMaxPerTurn; i++ {
		if !svc.refreshExecutionProposeObservation(context.Background(), "u-1", testSession(), data, proposeParams()) {
			t.Fatalf("proposal %d must succeed", i)
		}
	}
	if svc.refreshExecutionProposeObservation(context.Background(), "u-1", testSession(), data, proposeParams()) {
		t.Fatal("per-turn quota must stop further proposals")
	}
	last := data.Observations[len(data.Observations)-1]
	if last.Status != proposalStatusQuotaExceeded || len(port.calls) != chatProposeMaxPerTurn {
		t.Fatalf("quota: status=%s calls=%d", last.Status, len(port.calls))
	}

	// 复用既有任务（duplicate）不占用回合配额。
	dupPort := &fakeProposalPort{result: &ExecutionProposalResult{TaskID: "task-old", Status: "pending_confirm", RiskLevel: "medium", Duplicate: true}}
	dupSvc, _ := newProposeService(&permGateway{}, dupPort)
	dupData := &chatContextData{}
	for i := 0; i < chatProposeMaxPerTurn+1; i++ {
		if !dupSvc.refreshExecutionProposeObservation(context.Background(), "u-1", testSession(), dupData, proposeParams()) {
			t.Fatalf("duplicate reuse %d must not be limited by the creation quota", i)
		}
	}
	if !strings.Contains(dupData.Observations[0].Summary, "未重复创建") {
		t.Fatalf("duplicate summary: %q", dupData.Observations[0].Summary)
	}
}

func TestProposeRejectionMappingDoesNotLeakInternalErrors(t *testing.T) {
	rejected := &fakeProposalPort{err: &ProposalRejectedError{Status: proposalStatusRejected, Reason: "runbook template is disabled"}}
	svc, _ := newProposeService(&permGateway{}, rejected)
	data := &chatContextData{}
	if svc.refreshExecutionProposeObservation(context.Background(), "u-1", testSession(), data, proposeParams()) {
		t.Fatal("rejection must fail the observation")
	}
	if obs := data.Observations[0]; obs.Status != proposalStatusRejected || obs.Reason != "runbook template is disabled" {
		t.Fatalf("rejection mapping: %+v", obs)
	}

	broken := &fakeProposalPort{err: errors.New(`pq: connection refused password=hunter2 host=10.0.0.5`)}
	svc2, _ := newProposeService(&permGateway{}, broken)
	data2 := &chatContextData{}
	if svc2.refreshExecutionProposeObservation(context.Background(), "u-1", testSession(), data2, proposeParams()) {
		t.Fatal("system error must fail the observation")
	}
	if obs := data2.Observations[0]; obs.Status != EvidenceStatusError || strings.Contains(obs.Reason, "hunter2") || strings.Contains(obs.Reason, "10.0.0.5") {
		t.Fatalf("internal error details must not reach the model: %+v", obs)
	}
	if len(proposalActions(data2)) != 0 {
		t.Fatal("failed proposals must not expose a jump action")
	}
}

func TestProposeApprovalRequiredIsSurfacedToModel(t *testing.T) {
	port := &fakeProposalPort{result: &ExecutionProposalResult{TaskID: "task-h", Name: "n", Status: "pending_approval", RiskLevel: "high", ApprovalID: "appr-1"}}
	svc, _ := newProposeService(&permGateway{}, port)
	data := &chatContextData{}
	if !svc.refreshExecutionProposeObservation(context.Background(), "u-1", testSession(), data, proposeParams()) {
		t.Fatal("proposal must succeed")
	}
	obs := data.Observations[0]
	if obs.Data["requires_approval"] != true || obs.Data["approval_id"] != "appr-1" || obs.Data["task_status"] != "pending_approval" {
		t.Fatalf("approval state must reach the model: %+v", obs.Data)
	}
}

// ---- runbooks.list ----

func TestRunbooksListUsesRunbooksReadPermissionAndSessionAlert(t *testing.T) {
	catalog := &fakeCatalogPort{result: &RunbookCatalogResult{
		Status:    EvidenceStatusOK,
		Templates: []RunbookCandidate{{TemplateID: "tpl-1", Name: "清理磁盘", RiskLevel: "medium", Recommended: true}},
	}}
	gw := &permGateway{}
	svc, _ := newProposeService(gw, nil)
	svc.SetRunbookCatalog(catalog)
	data := &chatContextData{}
	if !svc.refreshRunbooksListObservation(context.Background(), "u-1", testSession(), data, map[string]any{"keyword": "磁盘"}) {
		t.Fatalf("list must succeed: %+v", data.Observations)
	}
	if len(catalog.queries) != 1 || catalog.queries[0].AlertID != "a1" || catalog.queries[0].Keyword != "磁盘" {
		t.Fatalf("alert id must come from the session, not the model: %+v", catalog.queries)
	}
	if gw.requests[0].RequiredPermission != chatPermissionRunbooksRead {
		t.Fatalf("runbooks.list must require %s, got %s", chatPermissionRunbooksRead, gw.requests[0].RequiredPermission)
	}
	if data.Observations[0].Data["count"] != 1 {
		t.Fatalf("observation data: %+v", data.Observations[0].Data)
	}

	// 告警被数据范围拒绝时不得把告警 ID 带给目录端口。
	denied := &chatContextData{AlertDenied: true}
	catalog.queries = nil
	svc.refreshRunbooksListObservation(context.Background(), "u-1", testSession(), denied, map[string]any{})
	if catalog.queries[0].AlertID != "" {
		t.Fatalf("denied alert context must not leak to the catalog: %+v", catalog.queries)
	}
}

func TestRunbooksListDeniedWithoutRunbooksRead(t *testing.T) {
	catalog := &fakeCatalogPort{result: &RunbookCatalogResult{Status: EvidenceStatusOK}}
	svc, _ := newProposeService(&permGateway{denyPerms: map[string]bool{chatPermissionRunbooksRead: true}}, nil)
	svc.SetRunbookCatalog(catalog)
	data := &chatContextData{}
	if svc.refreshRunbooksListObservation(context.Background(), "u-1", testSession(), data, map[string]any{}) {
		t.Fatal("must be denied without app:runbooks:read")
	}
	if len(catalog.queries) != 0 {
		t.Fatal("catalog must not be queried when denied")
	}
}

// ---- 注册表与可见性不变量 ----

func TestChatProposalRegistryIsExactlyOneTool(t *testing.T) {
	registry := buildChatProposalRegistry()
	if len(registry) != 1 {
		t.Fatalf("the write surface must stay a single tool, got %d", len(registry))
	}
	if _, ok := registry[chatToolExecutionPropose]; !ok {
		t.Fatal("proposal registry must contain execution.tasks.propose")
	}
	// 只读注册表永不含执行类工具；dispatch/command.run 在任何注册表都不存在。
	readOnly := buildChatToolRegistry()
	for _, code := range []string{chatToolExecutionPropose, "execution.tasks.dispatch", "execution.command.run", "execution.media.list"} {
		if _, ok := readOnly[code]; ok {
			t.Fatalf("%s must never be in the read-only registry", code)
		}
	}
	for _, code := range []string{"execution.tasks.dispatch", "execution.command.run"} {
		if _, ok := lookupChatProposalTool(code); ok {
			t.Fatalf("%s must never be registered", code)
		}
	}
}

func TestProposeToolVisibleToModelOnlyWhenWired(t *testing.T) {
	unwired := NewChatService(newFakeChatSessionRepo(), nil, &permGateway{}, nil, nil, nil)
	for _, spec := range unwired.nativeToolSpecs() {
		if spec.Name == chatToolExecutionPropose {
			t.Fatal("propose must be invisible while the proposer port is not wired")
		}
	}
	wired, _ := newProposeService(&permGateway{}, &fakeProposalPort{})
	var found *toolgateway.NativeToolSpec
	specs := wired.nativeToolSpecs()
	for i, spec := range specs {
		if spec.Name == chatToolExecutionPropose {
			found = &specs[i]
		}
		if spec.Name == "execution.tasks.dispatch" || spec.Name == "execution.command.run" {
			t.Fatalf("%s must never be model-visible", spec.Name)
		}
	}
	if found == nil {
		t.Fatal("propose must be visible once wired")
	}
	if found.Description == "" || !strings.Contains(found.ParametersJSON, `"additionalProperties":false`) {
		t.Fatalf("propose schema must be closed and described: %+v", found)
	}
	for _, forbidden := range []string{"risk_level", "environment", "execution_mode", "source_type"} {
		if strings.Contains(found.ParametersJSON, forbidden) {
			t.Fatalf("schema must not advertise %q", forbidden)
		}
	}
}

func TestProposePromptSectionIsGatedAndStatesSafetyBoundaries(t *testing.T) {
	if strings.Contains(chatSystemPrompt, "execution.tasks.propose：") {
		t.Fatal("the base prompt must not describe propose; it is appended only when the tool is wired")
	}
	for _, must := range []string{"待人工确认", "不会自动执行", "CONFIRM", "明确要求", "risk_level"} {
		if !strings.Contains(chatExecutionProposePromptSection, must) {
			t.Fatalf("propose prompt section must state %q", must)
		}
	}
}

// ---- 端到端：Agent Loop ----

func TestAgentLoopProposeIsDeniedWhenProposerNotWired(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	chat.script = []string{`tool:execution.tasks.propose:{"runbook_template_id":"tpl-1","reason":"r"}`, "无法创建任务"}
	seedChatSession(t, repo, "u-1", domain.SessionContext{AlertID: "a1"})
	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "帮我生成执行计划"})
	if err != nil {
		t.Fatal(err)
	}
	denied := false
	for _, call := range result.ToolCalls {
		if call.ToolCode == chatToolExecutionPropose && call.Reason == "tool is not allowed in agent loop" {
			denied = true
		}
	}
	if !denied {
		t.Fatalf("unwired propose call must be recorded as denied: %+v", result.ToolCalls)
	}
}

func TestAgentLoopProposeCreatesPendingTaskAndExposesAction(t *testing.T) {
	svc, repo, _, chat, audit, _ := newChatTestService(t)
	port := &fakeProposalPort{}
	svc.SetExecutionProposer(port)
	chat.script = []string{
		`tool:execution.tasks.propose:{"runbook_template_id":"tpl-1","reason":"证据 ev-1 显示磁盘告警，用户要求生成清理计划"}`,
		"已为你创建待确认的执行任务，请到执行页确认，任务尚未执行。",
	}
	seedChatSession(t, repo, "u-1", domain.SessionContext{AlertID: "a1"})
	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "请生成一个执行计划清理磁盘"})
	if err != nil {
		t.Fatal(err)
	}
	if len(port.calls) != 1 || port.calls[0].SessionID != "s-1" {
		t.Fatalf("exactly one proposal bound to the session expected: %+v", port.calls)
	}
	if !strings.Contains(chat.system, "## 执行计划提议") {
		t.Fatal("system prompt must carry the propose section when wired")
	}
	var action *ChatAction
	for i := range result.Answer.Actions {
		if result.Answer.Actions[i].Code == "view.execution" {
			action = &result.Answer.Actions[i]
		}
	}
	if action == nil || !strings.Contains(action.Target, "task-ai-1") {
		t.Fatalf("answer must expose the created task: %+v", result.Answer.Actions)
	}
	if !result.Answer.RequireConfirm {
		t.Fatal("an answer carrying a proposed task must ask for human confirmation")
	}
	proposeAudits := 0
	for _, row := range audit.rows {
		if row.Action == AuditExecutionPropose {
			proposeAudits++
		}
	}
	if proposeAudits != 1 {
		t.Fatalf("exactly one execution_propose audit expected, got %d", proposeAudits)
	}
}

func TestAgentLoopProposeSchemaViolationNeverReachesPort(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	port := &fakeProposalPort{}
	svc.SetExecutionProposer(port)
	// 模型试图通过参数把风险降为 low 并改环境——闭集 Schema 必须整体拒绝。
	chat.script = []string{
		`tool:execution.tasks.propose:{"runbook_template_id":"tpl-1","reason":"r","risk_level":"low","environment":"dev"}`,
		"参数被拒绝",
	}
	seedChatSession(t, repo, "u-1", domain.SessionContext{AlertID: "a1"})
	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "生成执行计划"})
	if err != nil {
		t.Fatal(err)
	}
	if len(port.calls) != 0 {
		t.Fatalf("a schema-violating proposal must never reach the executor port: %+v", port.calls)
	}
	for _, action := range result.Answer.Actions {
		if action.Code == "view.execution" {
			t.Fatal("no task was created, no jump action expected")
		}
	}
}
