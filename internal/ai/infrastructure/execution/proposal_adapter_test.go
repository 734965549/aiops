package execution

import (
	"context"
	"errors"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	execapp "github.com/734965549/aiops/internal/execution/application"
	rbapp "github.com/734965549/aiops/internal/runbook/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeTasks struct {
	created   []execapp.CreateTaskInput
	actors    []execapp.Actor
	createErr error
	existing  []execapp.TaskDTO
	listCalls int
}

func (f *fakeTasks) Create(_ context.Context, actor execapp.Actor, in execapp.CreateTaskInput) (*execapp.CreateTaskResult, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.created = append(f.created, in)
	f.actors = append(f.actors, actor)
	return &execapp.CreateTaskResult{TaskID: "task-new", Status: "pending_confirm", RiskLevel: "medium"}, nil
}

func (f *fakeTasks) List(_ context.Context, q execapp.TaskListQuery) ([]execapp.TaskDTO, int64, error) {
	f.listCalls++
	if q.SourceType != "ai_conversation" || q.ActorUserID != "" {
		return nil, 0, errors.New("dedupe query must be platform-internal and scoped to ai_conversation")
	}
	var matched []execapp.TaskDTO
	for _, task := range f.existing {
		if task.SourceID == q.SourceID {
			matched = append(matched, task)
		}
	}
	start := (q.Page - 1) * q.PageSize
	if start >= len(matched) {
		return nil, int64(len(matched)), nil
	}
	end := start + q.PageSize
	if end > len(matched) {
		end = len(matched)
	}
	return matched[start:end], int64(len(matched)), nil
}

type fakeTemplates struct {
	detail *rbapp.TemplateDetailDTO
	err    error
}

func (f *fakeTemplates) GetDetail(context.Context, string) (*rbapp.TemplateDetailDTO, error) {
	return f.detail, f.err
}

func enabledTemplate() *rbapp.TemplateDetailDTO {
	return &rbapp.TemplateDetailDTO{
		Template: rbapp.TemplateDTO{ID: "tpl-1", Name: "清理磁盘", Enabled: true},
		Steps:    []rbapp.StepDTO{{StepID: "step-a", StepOrder: 1}, {StepID: "step-b", StepOrder: 2}},
	}
}

func proposal() aiapp.ExecutionProposalInput {
	return aiapp.ExecutionProposalInput{SessionID: "s-1", TemplateID: "tpl-1", Reason: "磁盘告警 ev-1"}
}

func TestProposeFixesSourceModeAndIdentity(t *testing.T) {
	tasks := &fakeTasks{}
	adapter := NewProposalAdapter(tasks, &fakeTemplates{detail: enabledTemplate()})
	in := proposal()
	in.DryRun = true
	in.MediumID = "med-1"
	in.Parameters = map[string]map[string]any{"step-a": {"mount_point": "/data"}}
	result, err := adapter.Propose(context.Background(), "u-1", in)
	if err != nil {
		t.Fatal(err)
	}
	if result.TaskID != "task-new" || result.Duplicate || result.Status != "pending_confirm" {
		t.Fatalf("result: %+v", result)
	}
	got := tasks.created[0]
	if got.SourceType != "ai_conversation" || got.SourceID != "s-1" || got.ExecutionMode != "agent" {
		t.Fatalf("source/mode must be fixed by the adapter: %+v", got)
	}
	if got.RiskLevel != "" || got.Environment != "" || got.OperationType != "" {
		t.Fatalf("risk/environment/operation must be left to platform derivation: %+v", got)
	}
	if tasks.actors[0].UserID != "u-1" {
		t.Fatalf("task must be created as the current user: %+v", tasks.actors)
	}
	if got.RunbookTemplateID != "tpl-1" || !got.DryRun || got.MediumID != "med-1" {
		t.Fatalf("passthrough fields: %+v", got)
	}
	if got.Name != aiapp.ProposalNamePrefix+"清理磁盘" {
		t.Fatalf("AI-proposed tasks must be recognizable by name: %q", got.Name)
	}
	meta, _ := got.Parameters[aiapp.ProposalMetaKey].(map[string]any)
	if meta["proposed_by"] != "ai" || meta["session_id"] != "s-1" || meta["reason"] != "磁盘告警 ev-1" {
		t.Fatalf("provenance meta missing: %+v", got.Parameters)
	}
	if overrides, _ := got.Parameters["step-a"].(map[string]any); overrides["mount_point"] != "/data" {
		t.Fatalf("step overrides must pass through: %+v", got.Parameters)
	}
}

func TestProposeRejectsUnknownStepKeyBeforeCreating(t *testing.T) {
	tasks := &fakeTasks{}
	adapter := NewProposalAdapter(tasks, &fakeTemplates{detail: enabledTemplate()})
	in := proposal()
	in.Parameters = map[string]map[string]any{"step-zzz": {"a": 1}}
	_, err := adapter.Propose(context.Background(), "u-1", in)
	var rejected *aiapp.ProposalRejectedError
	if !errors.As(err, &rejected) || rejected.Status != "invalid_argument" || len(tasks.created) != 0 {
		t.Fatalf("unknown step key must be rejected without creating: err=%v created=%d", err, len(tasks.created))
	}
}

func TestProposeRejectsMissingOrDisabledTemplate(t *testing.T) {
	tasks := &fakeTasks{}
	notFound := NewProposalAdapter(tasks, &fakeTemplates{err: apperr.New(apperr.CodeNotFound, "runbook template not found")})
	if _, err := notFound.Propose(context.Background(), "u-1", proposal()); err == nil {
		t.Fatal("missing template must be rejected")
	} else if !errors.As(err, new(*aiapp.ProposalRejectedError)) {
		t.Fatalf("missing template must be a business rejection, got %v", err)
	}
	disabled := enabledTemplate()
	disabled.Template.Enabled = false
	off := NewProposalAdapter(tasks, &fakeTemplates{detail: disabled})
	var rejected *aiapp.ProposalRejectedError
	if _, err := off.Propose(context.Background(), "u-1", proposal()); !errors.As(err, &rejected) || rejected.Status != "rejected" {
		t.Fatalf("disabled template: %v", err)
	}
	if len(tasks.created) != 0 {
		t.Fatal("no task may be created for an unusable template")
	}
}

func TestProposeReusesOpenTaskForSameTemplateButNotTerminalOnes(t *testing.T) {
	tasks := &fakeTasks{existing: []execapp.TaskDTO{
		{ID: "task-done", SourceID: "s-1", RunbookTemplateID: "tpl-1", Status: "success"},
		{ID: "task-open", Name: "n", SourceID: "s-1", RunbookTemplateID: "tpl-1", Status: "pending_approval", RiskLevel: "high", ApprovalID: "appr-1"},
		{ID: "task-other-session", SourceID: "s-2", RunbookTemplateID: "tpl-1", Status: "pending_confirm"},
	}}
	adapter := NewProposalAdapter(tasks, &fakeTemplates{detail: enabledTemplate()})
	result, err := adapter.Propose(context.Background(), "u-1", proposal())
	if err != nil {
		t.Fatal(err)
	}
	if !result.Duplicate || result.TaskID != "task-open" || result.ApprovalID != "appr-1" || len(tasks.created) != 0 {
		t.Fatalf("an open proposal for the same template must be reused, not duplicated: %+v created=%d", result, len(tasks.created))
	}

	onlyTerminal := &fakeTasks{existing: []execapp.TaskDTO{{ID: "task-done", SourceID: "s-1", RunbookTemplateID: "tpl-1", Status: "failed"}}}
	fresh, err := NewProposalAdapter(onlyTerminal, &fakeTemplates{detail: enabledTemplate()}).Propose(context.Background(), "u-1", proposal())
	if err != nil || fresh.Duplicate || len(onlyTerminal.created) != 1 {
		t.Fatalf("a finished task must not block a new proposal: %+v %v", fresh, err)
	}
}

func TestProposeEnforcesOpenTaskQuotaPerSession(t *testing.T) {
	existing := make([]execapp.TaskDTO, 0, aiapp.ProposalMaxOpenPerSession)
	for i := 0; i < aiapp.ProposalMaxOpenPerSession; i++ {
		existing = append(existing, execapp.TaskDTO{ID: "t" + string(rune('a'+i)), SourceID: "s-1", RunbookTemplateID: "tpl-other", Status: "pending_confirm"})
	}
	tasks := &fakeTasks{existing: existing}
	adapter := NewProposalAdapter(tasks, &fakeTemplates{detail: enabledTemplate()})
	var rejected *aiapp.ProposalRejectedError
	if _, err := adapter.Propose(context.Background(), "u-1", proposal()); !errors.As(err, &rejected) || rejected.Status != "quota_exceeded" {
		t.Fatalf("quota: %v", err)
	}
	if len(tasks.created) != 0 {
		t.Fatal("no task may be created over quota")
	}
}

func TestProposeFindsOpenTaskBeyondFirstPage(t *testing.T) {
	existing := make([]execapp.TaskDTO, 0, 61)
	for i := 0; i < 60; i++ {
		existing = append(existing, execapp.TaskDTO{ID: "old", SourceID: "s-1", RunbookTemplateID: "tpl-x", Status: "success"})
	}
	existing = append(existing, execapp.TaskDTO{ID: "task-late-open", SourceID: "s-1", RunbookTemplateID: "tpl-1", Status: "pending_confirm"})
	tasks := &fakeTasks{existing: existing}
	result, err := NewProposalAdapter(tasks, &fakeTemplates{detail: enabledTemplate()}).Propose(context.Background(), "u-1", proposal())
	if err != nil || !result.Duplicate || result.TaskID != "task-late-open" || tasks.listCalls < 2 {
		t.Fatalf("an open task on a later page must still be found: %+v %v (list calls %d)", result, err, tasks.listCalls)
	}
}

func TestProposeMapsCreateErrors(t *testing.T) {
	cases := []struct {
		err        error
		wantStatus string
		wantReason string
	}{
		{apperr.New(apperr.CodeInvalidArgument, "step 1 arguments invalid"), "invalid_argument", "step 1 arguments invalid"},
		{apperr.New(apperr.CodeFailedPrecondition, "no enabled medium matches selector"), "rejected", "no enabled medium matches selector"},
		{apperr.New(apperr.CodePermissionDenied, "secret internal detail"), "rejected", "permission denied"},
	}
	for _, tc := range cases {
		adapter := NewProposalAdapter(&fakeTasks{createErr: tc.err}, &fakeTemplates{detail: enabledTemplate()})
		_, err := adapter.Propose(context.Background(), "u-1", proposal())
		var rejected *aiapp.ProposalRejectedError
		if !errors.As(err, &rejected) || rejected.Status != tc.wantStatus || rejected.Reason != tc.wantReason {
			t.Fatalf("%v -> %v", tc.err, err)
		}
	}
	boom := errors.New("pq: deadlock detected")
	_, err := NewProposalAdapter(&fakeTasks{createErr: boom}, &fakeTemplates{detail: enabledTemplate()}).Propose(context.Background(), "u-1", proposal())
	if errors.As(err, new(*aiapp.ProposalRejectedError)) || !errors.Is(err, boom) {
		t.Fatalf("system errors must stay opaque system errors: %v", err)
	}
}

func TestProposeRequiresIdentity(t *testing.T) {
	adapter := NewProposalAdapter(&fakeTasks{}, &fakeTemplates{detail: enabledTemplate()})
	if _, err := adapter.Propose(context.Background(), "", proposal()); err == nil {
		t.Fatal("missing user must be rejected")
	}
	in := proposal()
	in.SessionID = ""
	if _, err := adapter.Propose(context.Background(), "u-1", in); err == nil {
		t.Fatal("missing session must be rejected")
	}
}
