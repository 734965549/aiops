package http

import (
	"context"

	identityapp "github.com/734965549/aiops/internal/identity/application"
	"github.com/734965549/aiops/internal/server"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
)

// Registrar 注册 Notification 路由。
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

// RegisterRoutes 注册 /notifications 路由族。权限码：app:notifications:{read,manage,send}。
func (r *Registrar) RegisterRoutes(groups server.RouteGroups) {
	if r.authorizer == nil {
		return
	}
	authz := authorizationMiddlewareAdapter{authorizer: r.authorizer}
	authed := groups.Authed.Group("/notifications")

	read := middleware.AuthorizeStatic(authz, "notifications", "read")
	manage := middleware.AuthorizeStatic(authz, "notifications", "manage")
	send := middleware.AuthorizeStatic(authz, "notifications", "send")

	authed.GET("/channels", read, r.handler.ListChannels)
	authed.POST("/channels", manage, r.handler.CreateChannel)
	authed.PATCH("/channels/:channel_id", manage, r.handler.UpdateChannel)
	authed.POST("/channels/:channel_id/enable", manage, r.handler.EnableChannel)
	authed.POST("/channels/:channel_id/disable", manage, r.handler.DisableChannel)
	authed.POST("/channels/:channel_id/test", send, r.handler.TestSendChannel)

	authed.GET("/templates", read, r.handler.ListTemplates)
	authed.POST("/templates", manage, r.handler.CreateTemplate)
	authed.PATCH("/templates/:template_id", manage, r.handler.UpdateTemplate)
	authed.POST("/templates/:template_id/enable", manage, r.handler.EnableTemplate)
	authed.POST("/templates/:template_id/disable", manage, r.handler.DisableTemplate)

	authed.GET("/messages", read, r.handler.ListMessages)
	authed.POST("/messages/:message_id/resend", send, r.handler.ResendMessage)
}
