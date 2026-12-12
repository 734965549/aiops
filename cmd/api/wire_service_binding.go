package main

import (
	"context"

	aiasset "github.com/734965549/aiops/internal/ai/infrastructure/asset"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetpg "github.com/734965549/aiops/internal/asset/infrastructure/persistence"
	"github.com/734965549/aiops/internal/bootstrap"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	signozobs "github.com/734965549/aiops/internal/observability/infrastructure/provider/signoz"
	"github.com/734965549/aiops/pkg/logger"
)

// serviceBindingWiring 装配 service.name ↔ 工作负载机器观测绑定（证据完备性 P1-3）：
// 仓储始终可用（诊断解析的反查读它，表空时比对如实输出 unverified）；
// 扫描 worker 由 asset.service_binding_scan_enabled 门控，默认关闭，多实例只应单实例启用。
type serviceBindingWiring struct {
	bindings *assetpg.ServiceWorkloadBindingRepository
	service  *assetapp.ServiceBindingService
	enabled  bool
}

func newServiceBindingWiring(
	app *bootstrap.App,
	accounts integdomain.AccountRepository,
	credentials integdomain.CredentialRepository,
	vault integdomain.CredentialVault,
) *serviceBindingWiring {
	bindings := assetpg.NewServiceWorkloadBindingRepository(app.DB)
	wiring := &serviceBindingWiring{bindings: bindings, enabled: app.Cfg.Asset.ServiceBindingScanEnabled}
	if !wiring.enabled {
		return wiring
	}
	scanner := aiasset.NewServiceWorkloadSigNozScanner(accounts, signozobs.NewEndpointResolver(credentials, vault))
	wiring.service = assetapp.NewServiceBindingService(scanner, bindings, app.Cfg.Asset.ServiceBindingScanWindow(), app.Cfg.Asset.ServiceBindingRetention())
	return wiring
}

// Start 启动周期扫描 worker；未启用时不做任何事（绑定表保留既有数据，诊断反查仍可用）。
func (w *serviceBindingWiring) Start(ctx context.Context, app *bootstrap.App) {
	if w == nil || !w.enabled || w.service == nil {
		return
	}
	interval := app.Cfg.Asset.ServiceBindingScanInterval()
	go assetapp.NewServiceBindingWorker(w.service).Start(ctx, interval)
	logger.L().Info("service binding scan worker started", logger.Int("interval_seconds", int(interval.Seconds())))
}
