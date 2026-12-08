package http

import (
	"context"

	identityapp "github.com/734965549/aiops/internal/identity/application"
	"github.com/734965549/aiops/internal/server"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
)

const incidentAuthResource = "incidents"

// Registrar 注册 Incident 路由到 /api/incidents。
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
	authed := groups.Authed.Group("/incidents")
	if r.authorizer == nil {
		return
	}
	authz := authorizationMiddlewareAdapter{authorizer: r.authorizer}
	authed.GET("", middleware.AuthorizeStatic(authz, incidentAuthResource, "read"), r.handler.ListIncidents)
	authed.POST("", middleware.AuthorizeStatic(authz, incidentAuthResource, "write"), r.handler.CreateIncident)
	authed.POST("/escalate", middleware.AuthorizeStatic(authz, incidentAuthResource, "write"), r.handler.EscalateAlert)
	authed.GET("/:id", middleware.AuthorizeStatic(authz, incidentAuthResource, "read"), r.handler.GetIncident)
	authed.PUT("/:id", middleware.AuthorizeStatic(authz, incidentAuthResource, "write"), r.handler.UpdateIncident)
	authed.POST("/:id/transition", middleware.AuthorizeStatic(authz, incidentAuthResource, "write"), r.handler.TransitionIncident)
	authed.POST("/:id/root-cause", middleware.AuthorizeStatic(authz, incidentAuthResource, "write"), r.handler.RecordRootCause)
	authed.POST("/:id/resolution", middleware.AuthorizeStatic(authz, incidentAuthResource, "write"), r.handler.RecordResolution)
	authed.POST("/:id/postmortem", middleware.AuthorizeStatic(authz, incidentAuthResource, "postmortem"), r.handler.PublishPostmortem)
	authed.POST("/:id/knowledge-draft", middleware.AuthorizeStatic(authz, incidentAuthResource, "postmortem"), r.handler.CreateKnowledgeDraft)
	authed.POST("/:id/links", middleware.AuthorizeStatic(authz, incidentAuthResource, "write"), r.handler.AddLink)
	authed.DELETE("/:id/links/:object_type/:object_id", middleware.AuthorizeStatic(authz, incidentAuthResource, "write"), r.handler.RemoveLink)
}
