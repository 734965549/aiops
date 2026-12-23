package main

import (
	"context"
	"time"

	aiasset "github.com/734965549/aiops/internal/ai/infrastructure/asset"
	"github.com/734965549/aiops/internal/ai/toolgateway"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	assetaudit "github.com/734965549/aiops/internal/asset/infrastructure/audit"
	assetpg "github.com/734965549/aiops/internal/asset/infrastructure/persistence"
	"github.com/734965549/aiops/internal/bootstrap"
	"github.com/734965549/aiops/pkg/config"
	"github.com/734965549/aiops/pkg/logger"
)

// wireTopologyWeave 装配 AI 拓扑编织（adr-huawei-native-first-sync W3）。
// 服务始终装配——手动触发 API 不随 config 门控（ADR Q5：默认关闭仅指周期触发，
// 手动触发先行）；可用前提是有启用中的类型 b provider（触发时如实报错）。
// 成本纪律：batch_size × max_batches_per_run 双上限。
func wireTopologyWeave(
	app *bootstrap.App,
	providerRegistry *toolgateway.ProviderRegistry,
	resources assetdomain.ResourceRepository,
	relations assetdomain.ResourceRelationRepository,
	candidates assetdomain.DependencyCandidateRepository,
	auditRecorder *assetaudit.Recorder,
) *assetapp.TopologyWeaveService {
	return assetapp.NewTopologyWeaveService(
		resources, relations, candidates, assetpg.NewWeaveRunRepository(app.DB),
		aiasset.NewTopologyWeaveModelAdapter(providerRegistry, app.Cfg.Asset.WeaveProviderID),
		auditRecorder, app.Cfg.Asset.WeaveBatchSize, app.Cfg.Asset.WeaveMaxBatchesPerRun,
	)
}

// wireTopologyWeaveSettings 装配运行时织网开关服务（2026-12-22）。
// 部署配置默认开启并作为上限；前端拓扑页可关闭/重新开启，选择持久化到
// asset_topology_weave_setting，worker 每轮 tick 读取生效值（免重启即时生效）。
func wireTopologyWeaveSettings(app *bootstrap.App, auditRecorder *assetaudit.Recorder) *assetapp.TopologyWeaveSettingsService {
	return assetapp.NewTopologyWeaveSettingsService(
		assetpg.NewWeaveSettingRepository(app.DB),
		auditRecorder,
		assetapp.TopologyWeaveSettingsConfig{
			WeaveEnabled:             app.Cfg.Asset.WeaveEnabled,
			LifecycleEnabled:         app.Cfg.Asset.WeaveLifecycleEnabled,
			WeaveIntervalSeconds:     app.Cfg.Asset.WeaveIntervalSeconds,
			LifecycleIntervalSeconds: app.Cfg.Asset.WeaveLifecycleIntervalSeconds,
		},
	)
}

// startTopologyWeaveWorker 周期触发 config 门控（默认开启）；多实例只应单实例启用。
// 运行时开关（settingsSvc）每轮 tick 检查，前端关闭后立即跳过后续周期轮次。
func startTopologyWeaveWorker(rootCtx context.Context, cfg config.AssetConfig, svc *assetapp.TopologyWeaveService, settingsSvc *assetapp.TopologyWeaveSettingsService) {
	if !cfg.WeaveEnabled || svc == nil {
		return
	}
	worker := assetapp.NewTopologyWeaveWorker(svc)
	if settingsSvc != nil {
		worker.SetEnabledGate(settingsSvc.WeaveEnabled)
	}
	worker.Start(rootCtx, time.Duration(cfg.WeaveIntervalSeconds)*time.Second)
	logger.L().Info("topology weave worker started", logger.Int("interval_seconds", cfg.WeaveIntervalSeconds))
}

// startTopologyWeaveLifecycleWorker 编织边生命周期 worker（W5：重验/升降档/冲突让步）。
// 独立 config 门控（默认开启）——不与 weave_enabled 联动：编织是模型成本决策，
// 生命周期是无模型成本的维护任务。运行时开关每轮 tick 检查。多实例只应单实例启用。
func startTopologyWeaveLifecycleWorker(
	rootCtx context.Context,
	cfg config.AssetConfig,
	resources assetdomain.ResourceRepository,
	relations assetdomain.ResourceRelationRepository,
	candidates assetdomain.DependencyCandidateRepository,
	negatives assetdomain.ResolutionNegativeSampleRepository,
	auditRecorder *assetaudit.Recorder,
	settingsSvc *assetapp.TopologyWeaveSettingsService,
) {
	if !cfg.WeaveLifecycleEnabled {
		return
	}
	service := assetapp.NewTopologyWeaveLifecycleService(resources, relations, candidates, negatives, auditRecorder)
	worker := assetapp.NewTopologyWeaveLifecycleWorker(service)
	if settingsSvc != nil {
		worker.SetEnabledGate(settingsSvc.LifecycleEnabled)
	}
	worker.Start(rootCtx, time.Duration(cfg.WeaveLifecycleIntervalSeconds)*time.Second)
	logger.L().Info("topology weave lifecycle worker started", logger.Int("interval_seconds", cfg.WeaveLifecycleIntervalSeconds))
}
