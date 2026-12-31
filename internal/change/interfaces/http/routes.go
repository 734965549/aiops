package http

import (
	"context"

	identityapp "github.com/734965549/aiops/internal/identity/application"
	"github.com/734965549/aiops/internal/server"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
)

const changeAuthResource = "changes"

// Registrar 注册 Change 路由到 /api/changes。
type Registrar struct {
	handler    *Handler
	authorizer routeAuthorizer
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
func NewRegistrar(handler *Handler, authorizer routeAuthorizer) *Registrar {
	return &Registrar{handler: handler, authorizer: authorizer}
}

func (r *Registrar) RegisterRoutes(groups server.RouteGroups) {
	authed := groups.Authed.Group("/changes")
	if r.authorizer == nil {
		return
	}
	authz := authorizationMiddlewareAdapter{authorizer: r.authorizer}
	authed.GET("", middleware.AuthorizeStatic(authz, changeAuthResource, "read"), r.handler.ListChanges)
	authed.POST("", middleware.AuthorizeStatic(authz, changeAuthResource, "write"), r.handler.CreateChange)
	// 发版事件静态子路径必须先于 /:id 注册（ops/change-contract.md §7）。
	authed.GET("/release-events", middleware.AuthorizeStatic(authz, changeAuthResource, "read"), r.handler.ListReleaseEvents)
	authed.POST("/release-events", middleware.AuthorizeStatic(authz, changeAuthResource, "write"), r.handler.CreateManualReleaseEvent)
	authed.GET("/release-events/:event_id/observation", middleware.AuthorizeStatic(authz, changeAuthResource, "read"), r.handler.GetReleaseEventObservation)
	authed.GET("/:id", middleware.AuthorizeStatic(authz, changeAuthResource, "read"), r.handler.GetChange)
	authed.PUT("/:id", middleware.AuthorizeStatic(authz, changeAuthResource, "write"), r.handler.UpdateChange)
	authed.POST("/:id/submit-approval", middleware.AuthorizeStatic(authz, changeAuthResource, "write"), r.handler.SubmitApproval)
	authed.POST("/:id/transition", middleware.AuthorizeStatic(authz, changeAuthResource, "write"), r.handler.TransitionChange)
	authed.POST("/:id/report", middleware.AuthorizeStatic(authz, changeAuthResource, "write"), r.handler.RecordReport)
	authed.POST("/:id/analyze-risk", middleware.AuthorizeStatic(authz, changeAuthResource, "write"), r.handler.AnalyzeRisk)
	authed.PUT("/:id/steps", middleware.AuthorizeStatic(authz, changeAuthResource, "write"), r.handler.DefineSteps)
	authed.POST("/:id/steps/:step_no/complete", middleware.AuthorizeStatic(authz, changeAuthResource, "write"), r.handler.CompleteStep)
	authed.POST("/:id/steps/:step_no/resume", middleware.AuthorizeStatic(authz, changeAuthResource, "write"), r.handler.ResumeStep)
}
