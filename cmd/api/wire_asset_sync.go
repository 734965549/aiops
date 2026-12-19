package main

import (
	"context"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	assetauthz "github.com/734965549/aiops/internal/asset/infrastructure/authz"
	assetinteg "github.com/734965549/aiops/internal/asset/infrastructure/integration"
	assetobs "github.com/734965549/aiops/internal/asset/infrastructure/observability"
	identityapp "github.com/734965549/aiops/internal/identity/application"
)

// wireAssetSyncService 装配资产云同步服务（从 main.go 提取，控制装配入口规模）。
// 行为与原内联装配逐字节一致：数据范围注入、进程级 lifecycle、崩溃批次 reaper。
func wireAssetSyncService(
	apps assetdomain.ApplicationRepository,
	resources assetdomain.ResourceRepository,
	batches assetdomain.SyncBatchRepository,
	discovery *assetobs.DiscoveryAdapter,
	integration *assetinteg.AccountAdapter,
	auditRecorder assetapp.AuditRecorder,
	authorizationSvc *identityapp.AuthorizationService,
	rootCtx context.Context,
) *assetapp.SyncService {
	svc := assetapp.NewSyncService(apps, resources, batches, discovery, integration, auditRecorder)
	svc.SetDataScope(assetauthz.NewAdapter(authorizationSvc), integration)
	svc.SetLifecycle(rootCtx)
	// 周期 reaper：回收崩溃遗留的过期 running 批次（含 sync_reaped 审计），不依赖再次手动触发。
	svc.StartReaper(0)
	return svc
}
