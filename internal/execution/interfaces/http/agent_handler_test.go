package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	execapp "github.com/734965549/aiops/internal/execution/application"
	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/gin-gonic/gin"
)

func TestAgentHandler_Register_RejectsWhenExpectedTokenEmpty(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewAgentHandler(&execapp.AgentService{}, nil, "")

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/executions/agents/register", strings.NewReader(`{"medium_id":"med-1"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")

	h.Register(ctx)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "PERMISSION_DENIED") {
		t.Fatalf("expected PERMISSION_DENIED, body=%s", rec.Body.String())
	}
}

func TestAgentHandler_Register_RejectsMissingToken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewAgentHandler(&execapp.AgentService{}, nil, "expected-register-token")

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/executions/agents/register", strings.NewReader(`{"medium_id":"med-1"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")

	h.Register(ctx)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAgentHandler_Register_RejectsWrongToken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewAgentHandler(&execapp.AgentService{}, nil, "expected-register-token")

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/executions/agents/register", strings.NewReader(`{"medium_id":"med-1"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Request.Header.Set("X-Register-Token", "wrong-token")

	h.Register(ctx)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func renewLeaseTestContext(body string) (*httptest.ResponseRecorder, *gin.Context) {
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/executions/agents/agent-1/tasks/task-1/lease/renew", strings.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Params = gin.Params{{Key: "agent_id", Value: "agent-1"}, {Key: "task_id", Value: "task-1"}}
	return rec, ctx
}

func TestAgentHandler_RenewLease_RejectsInvalidBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewAgentHandler(nil, &execapp.DispatchService{}, "")
	rec, ctx := renewLeaseTestContext(`{"lease_id":""}`)
	ctx.Set(ctxKeyAgentID, &domain.ExecutionAgent{AgentID: "agent-1", MediumID: "med-1", Status: domain.AgentOnline})
	h.RenewLease(ctx)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty lease_id must 400, status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "INVALID_ARGUMENT") {
		t.Fatalf("expected INVALID_ARGUMENT, body=%s", rec.Body.String())
	}
}

func TestAgentHandler_RenewLease_UnavailableWhenDispatchNil(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewAgentHandler(nil, nil, "")
	rec, ctx := renewLeaseTestContext(`{"lease_id":"lease-1","step_id":"step-1"}`)
	ctx.Set(ctxKeyAgentID, &domain.ExecutionAgent{AgentID: "agent-1", MediumID: "med-1", Status: domain.AgentOnline})
	h.RenewLease(ctx)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil dispatch must 503, status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAgentHandler_RenewLease_RejectsAgentIDMismatch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewAgentHandler(nil, &execapp.DispatchService{}, "")
	rec, ctx := renewLeaseTestContext(`{"lease_id":"lease-1","step_id":"step-1"}`)
	ctx.Set(ctxKeyAgentID, &domain.ExecutionAgent{AgentID: "agent-other", MediumID: "med-1", Status: domain.AgentOnline})
	h.RenewLease(ctx)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("agent id mismatch must 403, status=%d body=%s", rec.Code, rec.Body.String())
	}
}
