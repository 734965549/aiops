package http

import (
	"context"

	identityapp "github.com/734965549/aiops/internal/identity/application"
	"github.com/734965549/aiops/internal/server"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
)

const ticketAuthResource = "tickets"

// Registrar 注册 Ticket 路由到 /api/tickets。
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
	authed := groups.Authed.Group("/tickets")
	if r.authorizer == nil {
		return
	}
	authz := authorizationMiddlewareAdapter{authorizer: r.authorizer}
	authed.GET("", middleware.AuthorizeStatic(authz, ticketAuthResource, "read"), r.handler.ListTickets)
	authed.POST("", middleware.AuthorizeStatic(authz, ticketAuthResource, "write"), r.handler.CreateTicket)
	authed.GET("/:id", middleware.AuthorizeStatic(authz, ticketAuthResource, "read"), r.handler.GetTicket)
	authed.PUT("/:id", middleware.AuthorizeStatic(authz, ticketAuthResource, "write"), r.handler.UpdateTicket)
	authed.POST("/:id/transition", middleware.AuthorizeStatic(authz, ticketAuthResource, "write"), r.handler.TransitionTicket)
	authed.POST("/:id/assign", middleware.AuthorizeStatic(authz, ticketAuthResource, "assign"), r.handler.AssignTicket)
	authed.POST("/:id/comments", middleware.AuthorizeStatic(authz, ticketAuthResource, "write"), r.handler.AddComment)
	authed.POST("/:id/participants", middleware.AuthorizeStatic(authz, ticketAuthResource, "assign"), r.handler.AddParticipant)
	authed.DELETE("/:id/participants/:user_id", middleware.AuthorizeStatic(authz, ticketAuthResource, "assign"), r.handler.RemoveParticipant)
	authed.POST("/:id/ai-summary", middleware.AuthorizeStatic(authz, ticketAuthResource, "write"), r.handler.GenerateAISummary)
	authed.POST("/:id/ai-postmortem", middleware.AuthorizeStatic(authz, ticketAuthResource, "write"), r.handler.GenerateAIPostmortem)
	authed.POST("/:id/links", middleware.AuthorizeStatic(authz, ticketAuthResource, "write"), r.handler.AddLink)
	authed.DELETE("/:id/links/:object_type/:object_id", middleware.AuthorizeStatic(authz, ticketAuthResource, "write"), r.handler.RemoveLink)
}
