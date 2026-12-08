package http

import (
	"context"

	identityapp "github.com/734965549/aiops/internal/identity/application"
	"github.com/734965549/aiops/internal/server"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
)

const knowledgeAuthResource = "knowledge"

// Registrar 注册 Knowledge 路由到 /api/knowledge。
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
	authed := groups.Authed.Group("/knowledge")
	if r.authorizer == nil {
		return
	}
	authz := authorizationMiddlewareAdapter{authorizer: r.authorizer}
	authed.GET("/documents", middleware.AuthorizeStatic(authz, knowledgeAuthResource, "read"), r.handler.ListDocuments)
	authed.POST("/documents", middleware.AuthorizeStatic(authz, knowledgeAuthResource, "write"), r.handler.CreateDocument)
	authed.GET("/documents/:document_id", middleware.AuthorizeStatic(authz, knowledgeAuthResource, "read"), r.handler.GetDocument)
	authed.PUT("/documents/:document_id", middleware.AuthorizeStatic(authz, knowledgeAuthResource, "write"), r.handler.UpdateDocument)
	authed.GET("/documents/:document_id/versions", middleware.AuthorizeStatic(authz, knowledgeAuthResource, "read"), r.handler.ListVersions)
	authed.POST("/documents/:document_id/transition", middleware.AuthorizeStatic(authz, knowledgeAuthResource, "publish"), r.handler.TransitionDocument)
	authed.POST("/documents/:document_id/feedback", middleware.AuthorizeStatic(authz, knowledgeAuthResource, "read"), r.handler.SubmitFeedback)
	authed.GET("/categories", middleware.AuthorizeStatic(authz, knowledgeAuthResource, "read"), r.handler.ListCategories)
	authed.POST("/categories", middleware.AuthorizeStatic(authz, knowledgeAuthResource, "write"), r.handler.CreateCategory)
}
