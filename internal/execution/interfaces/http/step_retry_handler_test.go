package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
)

// 批次 L5d 步骤重试端点 handler 测试：鉴权/绑定/风险确认/错误映射/主路径状态流转。

// ResetStepAndTransition 内存镜像重试事务（步骤 failed→复位 与任务流转同生共死）。
func (r *execHTTPFakeTaskRepo) ResetStepAndTransition(ctx context.Context, taskID string, step domain.Step, fromStatus, toStatus domain.TaskStatus, mutator func(*domain.Task)) (*domain.Task, error) {
	if r.steps == nil {
		return nil, domain.ErrInvalidArgument
	}
	r.steps.mu.Lock()
	found := false
	for i := range r.steps.rows {
		row := &r.steps.rows[i]
		if row.ID == step.ID && row.TaskID == taskID && row.Status == domain.StepFailed {
			r.steps.rows[i] = step
			found = true
		}
	}
	r.steps.mu.Unlock()
	if !found {
		return nil, domain.ErrInvalidTransition
	}
	return r.UpdateStatusIf(ctx, taskID, fromStatus, toStatus, mutator)
}

func seedRetryTask(tasks *execHTTPFakeTaskRepo, steps *execHTTPFakeStepRepo, risk domain.RiskLevel) {
	now := time.Now()
	_ = tasks.Create(context.Background(), &domain.Task{
		ID: "task-retry", Name: "deploy", Status: domain.StatusFailed, ErrorMessage: "boom",
		ExecutionMode: domain.ModeAgent, MediumID: "med-1", OperationType: domain.OpCommand,
		RiskLevel: risk, CreatedAt: now, UpdatedAt: now,
	})
	_ = steps.Create(context.Background(), &domain.Step{
		ID: "step-r1", TaskID: "task-retry", StepOrder: 1, Name: "发布", ActionType: "command",
		Status: domain.StepFailed, Phase: domain.StepPhaseForward, ErrorMessage: "boom", Attempt: 1,
		CreatedAt: now, UpdatedAt: now,
	})
}

func postRetry(engine http.Handler, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/executions/tasks/task-retry/steps/step-r1/retry", strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w
}

func TestRetryStepEndpointUnauthenticated(t *testing.T) {
	engine, _ := newExecutionHTTPEngine(t, &fakeExecHTTPAuthorizer{allowed: true})
	if w := postRetry(engine, "", `{}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d, want 401", w.Code)
	}
}

func TestRetryStepEndpointPermissionDeniedUsesConfirmPermission(t *testing.T) {
	authz := &fakeExecHTTPAuthorizer{allowed: false}
	engine, token := newExecutionHTTPEngine(t, authz)
	if w := postRetry(engine, token, `{}`); w.Code != http.StatusForbidden {
		t.Fatalf("status=%d, want 403", w.Code)
	}
	if authz.last.Resource != "executions" || authz.last.Action != "confirm" {
		t.Fatalf("retry must reuse the confirm permission, got %s:%s", authz.last.Resource, authz.last.Action)
	}
}

func TestRetryStepEndpointBadBody(t *testing.T) {
	engine, token := newExecutionHTTPEngine(t, &fakeExecHTTPAuthorizer{allowed: true})
	if w := postRetry(engine, token, `not-json`); w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d, want 400", w.Code)
	}
}

func TestRetryStepEndpointMediumRiskNeedsConfirmText(t *testing.T) {
	engine, token, tasks, steps := newExecutionHTTPEngineWithRepos(t, &fakeExecHTTPAuthorizer{allowed: true})
	seedRetryTask(tasks, steps, domain.RiskMedium)
	w := postRetry(engine, token, `{}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("missing CONFIRM must be rejected with 400, got %d body=%s", w.Code, w.Body.String())
	}
	if got, _ := tasks.GetByID(context.Background(), "task-retry"); got.Status != domain.StatusFailed {
		t.Fatalf("rejected retry must not move the task, got %s", got.Status)
	}
}

func TestRetryStepEndpointHappyPath(t *testing.T) {
	engine, token, tasks, steps := newExecutionHTTPEngineWithRepos(t, &fakeExecHTTPAuthorizer{allowed: true})
	seedRetryTask(tasks, steps, domain.RiskMedium)
	w := postRetry(engine, token, `{"confirm_text":"CONFIRM"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	env := decodeExecEnvelope(t, w.Body.Bytes())
	if env.Code != "OK" {
		t.Fatalf("code=%s msg=%s", env.Code, env.Message)
	}
	got, _ := tasks.GetByID(context.Background(), "task-retry")
	if got.Status != domain.StatusRunning || got.ErrorMessage != "" {
		t.Fatalf("task must be revived: %+v", got)
	}
	rows, _ := steps.ListByTaskID(context.Background(), "task-retry")
	if rows[0].Status != domain.StepPending || rows[0].Attempt != 2 {
		t.Fatalf("step must be reset for attempt 2: %+v", rows[0])
	}
	// 响应体必须带出新轮次，前端据此刷新。
	if !strings.Contains(w.Body.String(), `"attempt":2`) {
		t.Fatalf("response must expose the new attempt: %s", w.Body.String())
	}
}

func TestRetryStepEndpointErrorMapping(t *testing.T) {
	engine, token, tasks, steps := newExecutionHTTPEngineWithRepos(t, &fakeExecHTTPAuthorizer{allowed: true})
	seedRetryTask(tasks, steps, domain.RiskLow)

	req := httptest.NewRequest(http.MethodPost, "/api/executions/tasks/ghost/steps/x/retry", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown task: status=%d, want 404", w.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/executions/tasks/task-retry/steps/ghost/retry", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown step: status=%d, want 404", w.Code)
	}

	// 非 failed 任务 → 412 语义（FAILED_PRECONDITION）。
	tasks.byID["task-retry"].Status = domain.StatusRunning
	if w := postRetry(engine, token, `{}`); w.Code != http.StatusPreconditionFailed {
		t.Fatalf("running task: status=%d, want 412 body=%s", w.Code, w.Body.String())
	}
}
