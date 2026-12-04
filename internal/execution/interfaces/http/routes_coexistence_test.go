package http

import (
	"context"
	"testing"

	identityapp "github.com/734965549/aiops/internal/identity/application"
	"github.com/734965549/aiops/internal/server"
	"github.com/gin-gonic/gin"
)

// TestAgentRoutesCoexistWithoutPanic 回归覆盖：用户侧 /executions/agents 管理路由
// 与 agent 面 /register /:agent_id/heartbeat 等在同一路由树共存不 panic（gin 静态优先）。
func TestAgentRoutesCoexistWithoutPanic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	public := engine.Group("/api")
	authed := engine.Group("/api")
	defer func() {
		if rec := recover(); rec != nil {
			t.Fatalf("route registration panicked: %v", rec)
		}
	}()
	registrar := NewRegistrar(&Handler{}, &AgentHandler{}, fakeRouteAuthorizer{})
	registrar.RegisterRoutes(server.RouteGroups{Public: public, Authed: authed})
}

type fakeRouteAuthorizer struct{}

func (fakeRouteAuthorizer) Authorize(_ context.Context, _ identityapp.AuthorizationInput) (*identityapp.AuthorizationResult, error) {
	return &identityapp.AuthorizationResult{Allowed: true}, nil
}
