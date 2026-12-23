package http

import (
	"context"

	identityapp "github.com/734965549/aiops/internal/identity/application"
	"github.com/734965549/aiops/internal/server"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
)

const assetAuthResource = "assets"

// Registrar 注册 Asset 路由到 /api/assets。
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
	authed := groups.Authed.Group("/assets")
	if r.authorizer == nil {
		return
	}
	authz := authorizationMiddlewareAdapter{authorizer: r.authorizer}
	authed.GET("/dimension-options", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.DimensionOptions)
	authed.GET("/applications", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.ListApplications)
	authed.GET("/applications/:application_id", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.GetApplication)
	authed.POST("/applications", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.CreateApplication)
	authed.PUT("/applications/:id", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.UpdateApplication)
	authed.DELETE("/applications/:id", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.DeleteApplication)
	authed.GET("/applications/:application_id/deletion-precheck", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.GetApplicationDeletionPrecheck)
	authed.POST("/applications/:application_id/cascade-delete", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.CascadeDeleteApplication)
	authed.GET("/applications/:application_id/resources", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.ListResources)
	authed.GET("/applications/:application_id/metrics", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.GetApplicationMetrics)
	authed.GET("/applications/:application_id/logs", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.GetApplicationLogs)
	authed.GET("/applications/:application_id/resource-facets", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.ListResourceFilterOptions)
	authed.GET("/resources/resolve", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.ResolveResource)
	authed.GET("/resources/:id", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.GetResource)
	authed.GET("/resources/:id/metrics", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.GetResourceMetrics)
	authed.GET("/resources/:id/logs", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.GetResourceLogs)
	authed.POST("/resources", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.CreateResource)
	authed.PUT("/resources/:id", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.UpdateResource)
	authed.DELETE("/resources/:id", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.DeleteResource)
	authed.GET("/resources/:id/deletion-precheck", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.GetResourceDeletionPrecheck)
	authed.GET("/topology", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.GetTopology)
	authed.GET("/resource-relations", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.ListResourceRelations)
	authed.GET("/dependency-candidates", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.ListDependencyCandidates)
	authed.POST("/dependency-candidates/:candidate_id/confirm", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.ConfirmDependencyCandidate)
	authed.POST("/dependency-candidates/:candidate_id/reject", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.RejectDependencyCandidate)
	// 数据库账号归属登记（P1-7）：候选人工确认/拒绝 + DBA 直接登记。
	authed.GET("/db-account-attributions", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.ListDBAccountAttributions)
	authed.POST("/db-account-attributions", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.RegisterDBAccountAttribution)
	authed.POST("/db-account-attributions/:attribution_id/confirm", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.ConfirmDBAccountAttribution)
	authed.POST("/db-account-attributions/:attribution_id/reject", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.RejectDBAccountAttribution)
	// 数据库只读直连凭据登记（P2-2）：坐标管理 + 连通测试；口令只写不读。
	authed.GET("/db-direct-credentials", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.ListDBDirectCredentials)
	authed.POST("/db-direct-credentials", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.UpsertDBDirectCredential)
	authed.DELETE("/db-direct-credentials/:credential_id", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.DeleteDBDirectCredential)
	authed.POST("/db-direct-credentials/:credential_id/test", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.TestDBDirectCredential)
	authed.GET("/resolution-negative-samples", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.ListResolutionNegativeSamples)
	authed.GET("/resolution-negative-samples/stats", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.ResolutionNegativeStats)
	authed.GET("/service-identity-candidates", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.ListServiceIdentityCandidates)
	authed.POST("/service-identity-candidates/:identity_id/register", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.RegisterServiceIdentityCandidate)
	authed.POST("/service-identity-candidates/:identity_id/ignore", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.IgnoreServiceIdentityCandidate)
	authed.POST("/service-identity-candidates/:identity_id/verify", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.VerifyServiceIdentityCandidate)
	authed.POST("/service-identity-candidates/discover-inventory", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.DiscoverServiceInventory)
	authed.POST("/service-identity-candidates/:identity_id/auto-evaluate", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.EvaluateServiceIdentityAutomation)
	authed.GET("/service-identity-automation-batches", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.ListServiceIdentityAutomationBatches)
	authed.POST("/service-identity-automation-batches/rollback-bulk", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.BulkRollbackServiceIdentityAutomation)
	authed.POST("/service-identity-automation-batches/:batch_id/rollback", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.RollbackServiceIdentityAutomation)
	authed.POST("/resource-relations", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.CreateResourceRelation)
	authed.DELETE("/resource-relations/:relation_id", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.DeleteResourceRelation)
	authed.POST("/topology/weave-runs", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.TriggerTopologyWeave)
	authed.GET("/topology/weave-runs", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.ListTopologyWeaveRuns)
	authed.POST("/topology/weave-runs/:run_id/rollback", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.RollbackTopologyWeave)
	authed.GET("/topology/weave-settings", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.GetTopologyWeaveSettings)
	authed.PUT("/topology/weave-settings", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.UpdateTopologyWeaveSettings)
	authed.POST("/sync", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.TriggerSync)
	authed.GET("/sync/batches", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.ListSyncBatches)
	authed.GET("/sync/batches/:batch_id", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.GetSyncBatch)
	authed.GET("/match-rules", middleware.AuthorizeStatic(authz, assetAuthResource, "read"), r.handler.ListMatchRules)
	authed.POST("/match-rules", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.CreateMatchRule)
	authed.PUT("/match-rules/:id", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.UpdateMatchRule)
	authed.DELETE("/match-rules/:id", middleware.AuthorizeStatic(authz, assetAuthResource, "write"), r.handler.DeleteMatchRule)
}
