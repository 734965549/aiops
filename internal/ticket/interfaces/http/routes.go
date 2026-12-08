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
	// 批次 X4：附件删除「uploader 或 write」语义——write 软校验复用同一条授权链。
	if authorizer != nil {
		handler.SetAttachmentWriteChecker(attachmentWriteCheckerAdapter{authorizer: authorizer})
	}
	return &Registrar{handler: handler, authorizer: authorizer}
}

// attachmentWriteCheckerAdapter 经身份授权端口做 tickets:write 软校验（批次 X4）。
// SkipDataScope 与静态路由同口径——附件删除不携带数据范围实例。
type attachmentWriteCheckerAdapter struct{ authorizer routeAuthorizer }

func (a attachmentWriteCheckerAdapter) CheckWrite(ctx context.Context, userID string) (bool, error) {
	res, err := a.authorizer.Authorize(ctx, identityapp.AuthorizationInput{
		UserID: userID, Resource: ticketAuthResource, Action: "write", SkipDataScope: true,
	})
	if err != nil {
		return false, err
	}
	return res != nil && res.Allowed, nil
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
	// 附件（批次 X4）：上传 write；列表/下载 read；删除 read 基线 + 服务内 uploader-or-write 判定。
	authed.POST("/:id/attachments", middleware.AuthorizeStatic(authz, ticketAuthResource, "write"), r.handler.UploadAttachment)
	authed.GET("/:id/attachments", middleware.AuthorizeStatic(authz, ticketAuthResource, "read"), r.handler.ListAttachments)
	authed.GET("/:id/attachments/:attachment_id/download", middleware.AuthorizeStatic(authz, ticketAuthResource, "read"), r.handler.DownloadAttachment)
	authed.DELETE("/:id/attachments/:attachment_id", middleware.AuthorizeStatic(authz, ticketAuthResource, "read"), r.handler.DeleteAttachment)
	authed.POST("/:id/links", middleware.AuthorizeStatic(authz, ticketAuthResource, "write"), r.handler.AddLink)
	authed.DELETE("/:id/links/:object_type/:object_id", middleware.AuthorizeStatic(authz, ticketAuthResource, "write"), r.handler.RemoveLink)
}
