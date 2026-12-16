package http

import (
	"context"

	identityapp "github.com/734965549/aiops/internal/identity/application"
	"github.com/734965549/aiops/internal/server"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
)

// Registrar 注册 Execution 路由。
type Registrar struct {
	handler      *Handler
	agentHandler *AgentHandler
	authorizer   routeAuthorizer
}

type routeAuthorizer interface {
	Authorize(ctx context.Context, input identityapp.AuthorizationInput) (*identityapp.AuthorizationResult, error)
}

type authorizationMiddlewareAdapter struct{ authorizer routeAuthorizer }

func (a authorizationMiddlewareAdapter) Authorize(ctx context.Context, in middleware.AuthorizationInput) (*middleware.AuthorizationResult, error) {
	res, err := a.authorizer.Authorize(ctx, identityapp.AuthorizationInput{
		UserID: in.UserID, Resource: in.Resource, Action: in.Action,
		ObjectOwner: in.ObjectOwner, ObjectDept: in.ObjectDept, ObjectTeam: in.ObjectTeam,
		ObjectRegion: in.ObjectRegion, ObjectTags: in.ObjectTags, ToolCode: in.ToolCode,
		UserConfirmed: in.UserConfirmed, RequiredPermission: in.RequiredPermission, SkipDataScope: in.SkipDataScope,
	})
	if res == nil || err != nil {
		return nil, err
	}
	return &middleware.AuthorizationResult{
		Allowed: res.Allowed, Reason: res.Reason, MatchedRoles: res.MatchedRoleNames,
		MatchedPerms: res.MatchedPermissions, MatchedScopes: res.MatchedScopes, ToolMode: res.ToolMode,
	}, nil
}

// NewRegistrar 构造路由注册器。
func NewRegistrar(handler *Handler, agentHandler *AgentHandler, authorizer routeAuthorizer) *Registrar {
	return &Registrar{handler: handler, agentHandler: agentHandler, authorizer: authorizer}
}

func (r *Registrar) RegisterRoutes(groups server.RouteGroups) {
	authed := groups.Authed.Group("/executions")
	if r.authorizer == nil {
		return
	}
	authz := authorizationMiddlewareAdapter{authorizer: r.authorizer}
	authed.GET("/tasks", middleware.AuthorizeStatic(authz, executionAuthResource, "read"), r.handler.ListTasks)
	authed.GET("/tasks/:task_id", middleware.AuthorizeStatic(authz, executionAuthResource, "read"), r.handler.GetTask)
	authed.GET("/tasks/:task_id/logs", middleware.AuthorizeStatic(authz, executionAuthResource, "read"), r.handler.ListTaskLogs)
	authed.GET("/tasks/:task_id/logs/stream", middleware.AuthorizeStatic(authz, executionAuthResource, "read"), r.handler.StreamTaskLogs)
	authed.POST("/tasks", middleware.AuthorizeStatic(authz, executionAuthResource, "create"), r.handler.CreateTask)
	authed.POST("/tasks/:task_id/confirm", middleware.AuthorizeStatic(authz, executionAuthResource, "confirm"), r.handler.ConfirmTask)
	authed.POST("/tasks/:task_id/execute", middleware.AuthorizeStatic(authz, executionAuthResource, "execute"), r.handler.ExecuteTask)
	// 批次 L5d 失败步骤手动重试：权限沿用 confirm（重试=重新授权同一计划的同一步骤再次真实执行）。
	authed.POST("/tasks/:task_id/steps/:step_id/retry", middleware.AuthorizeStatic(authz, executionAuthResource, "confirm"), r.handler.RetryStep)
	// 批次 8 回滚编排：发起/确认/放弃共用 app:executions:rollback（权限独立于 confirm）。
	authed.POST("/tasks/:task_id/rollback", middleware.AuthorizeStatic(authz, executionAuthResource, "rollback"), r.handler.InitiateRollback)
	authed.POST("/tasks/:task_id/rollback/confirm", middleware.AuthorizeStatic(authz, executionAuthResource, "rollback"), r.handler.ConfirmRollback)
	authed.POST("/tasks/:task_id/rollback/cancel", middleware.AuthorizeStatic(authz, executionAuthResource, "rollback"), r.handler.CancelRollback)

	authed.GET("/media", authorizePermission(authz, "app:executions:media:read"), r.handler.ListMedia)
	authed.GET("/media/:medium_id", authorizePermission(authz, "app:executions:media:read"), r.handler.GetMedium)
	authed.POST("/media", authorizePermission(authz, "app:executions:media:create"), r.handler.CreateMedium)
	authed.PATCH("/media/:medium_id", authorizePermission(authz, "app:executions:media:update"), r.handler.UpdateMedium)
	authed.POST("/media/:medium_id/enable", authorizePermission(authz, "app:executions:media:update"), r.handler.EnableMedium)
	authed.POST("/media/:medium_id/disable", authorizePermission(authz, "app:executions:media:update"), r.handler.DisableMedium)
	// 用户侧代理管理（与 agent 面 /register 等静态段共存，gin 静态优先无冲突）。
	authed.GET("/agents", authorizePermission(authz, "app:executions:agents:manage"), r.handler.ListAgents)
	authed.GET("/agents/:agent_id", authorizePermission(authz, "app:executions:agents:manage"), r.handler.GetAgent)
	authed.POST("/agents/:agent_id/enable", authorizePermission(authz, "app:executions:agents:manage"), r.handler.EnableAgent)
	authed.POST("/agents/:agent_id/disable", authorizePermission(authz, "app:executions:agents:manage"), r.handler.DisableAgent)
	authed.GET("/agents/:agent_id/tokens", authorizePermission(authz, "app:executions:agents:manage"), r.handler.ListAgentTokens)
	authed.POST("/agents/:agent_id/tokens/:token_ref_id/revoke", authorizePermission(authz, "app:executions:agents:manage"), r.handler.RevokeAgentToken)
	authed.GET("/command-specs", authorizePermission(authz, "app:executions:command_specs:read"), r.handler.ListCommandSpecs)
	authed.GET("/command-specs/:command_spec_id", authorizePermission(authz, "app:executions:command_specs:read"), r.handler.GetCommandSpec)
	// 批次 L5b 受控脚本库管理面：权限种子自 migration 0022 存在且仅绑 admin。
	// disable 走 delete 权限（disable 即删除语义，与种子描述一致）；enable 走 update 权限。
	authed.POST("/command-specs", authorizePermission(authz, "app:executions:command_specs:create"), r.handler.CreateCommandSpec)
	authed.PATCH("/command-specs/:command_spec_id", authorizePermission(authz, "app:executions:command_specs:update"), r.handler.UpdateCommandSpec)
	authed.POST("/command-specs/:command_spec_id/enable", authorizePermission(authz, "app:executions:command_specs:update"), r.handler.EnableCommandSpec)
	authed.POST("/command-specs/:command_spec_id/disable", authorizePermission(authz, "app:executions:command_specs:delete"), r.handler.DisableCommandSpec)

	if r.agentHandler != nil {
		agentGroup := groups.Public.Group("/executions/agents")
		agentGroup.POST("/register", r.agentHandler.Register)
		if r.agentHandler.agents != nil {
			secured := agentGroup.Group("", AgentAuth(r.agentHandler.agents))
			secured.POST("/:agent_id/heartbeat", r.agentHandler.Heartbeat)
			secured.POST("/:agent_id/lease", r.agentHandler.Lease)
			secured.POST("/:agent_id/tasks/:task_id/lease/renew", r.agentHandler.RenewLease)
			secured.POST("/:agent_id/tasks/:task_id/logs", r.agentHandler.AppendLog)
			secured.POST("/:agent_id/tasks/:task_id/result", r.agentHandler.ReportResult)
		}
	}
}
