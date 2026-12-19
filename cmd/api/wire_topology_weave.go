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

// startTopologyWeaveWorker 周期触发 config 门控（默认关闭）；多实例只应单实例启用。
func startTopologyWeaveWorker(rootCtx context.Context, cfg config.AssetConfig, svc *assetapp.TopologyWeaveService) {
	if !cfg.WeaveEnabled || svc == nil {
		return
	}
	worker := assetapp.NewTopologyWeaveWorker(svc)
	worker.Start(rootCtx, time.Duration(cfg.WeaveIntervalSeconds)*time.Second)
	logger.L().Info("topology weave worker started", logger.Int("interval_seconds", cfg.WeaveIntervalSeconds))
}

// startTopologyWeaveLifecycleWorker 编织边生命周期 worker（W5：重验/升降档/冲突让步）。
// 独立 config 门控默认关闭——不与 weave_enabled 联动：编织是模型成本决策，
// 生命周期是无模型成本的维护任务，运维按节奏独立启用。多实例只应单实例启用。
func startTopologyWeaveLifecycleWorker(
	rootCtx context.Context,
	cfg config.AssetConfig,
	resources assetdomain.ResourceRepository,
	relations assetdomain.ResourceRelationRepository,
	candidates assetdomain.DependencyCandidateRepository,
	negatives assetdomain.ResolutionNegativeSampleRepository,
	auditRecorder *assetaudit.Recorder,
) {
	if !cfg.WeaveLifecycleEnabled {
		return
	}
	service := assetapp.NewTopologyWeaveLifecycleService(resources, relations, candidates, negatives, auditRecorder)
	worker := assetapp.NewTopologyWeaveLifecycleWorker(service)
	worker.Start(rootCtx, time.Duration(cfg.WeaveLifecycleIntervalSeconds)*time.Second)
	logger.L().Info("topology weave lifecycle worker started", logger.Int("interval_seconds", cfg.WeaveLifecycleIntervalSeconds))
}
