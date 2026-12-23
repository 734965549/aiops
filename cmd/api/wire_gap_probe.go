package main

import (
	"context"
	"errors"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/domain"
	aiasset "github.com/734965549/aiops/internal/ai/infrastructure/asset"
	aiexecution "github.com/734965549/aiops/internal/ai/infrastructure/execution"
	aiinspection "github.com/734965549/aiops/internal/ai/infrastructure/inspection"
	aiobs "github.com/734965549/aiops/internal/ai/infrastructure/observability"
	aipersistence "github.com/734965549/aiops/internal/ai/infrastructure/persistence"
	aihttp "github.com/734965549/aiops/internal/ai/interfaces/http"
	"github.com/734965549/aiops/internal/ai/toolgateway"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/internal/bootstrap"
	execapp "github.com/734965549/aiops/internal/execution/application"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	obsinteg "github.com/734965549/aiops/internal/observability/infrastructure/integration"
	huaweiobs "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	"github.com/734965549/aiops/internal/observability/infrastructure/provider/signoz"
	"github.com/734965549/aiops/pkg/logger"
)

// 证据缺口周期探测装配（证据完备性 P2-1，design §9 闭环 C）。
// 探测数据面全部复用既有只读端口；worker 由 ai.gap_probe_enabled 门控，默认关闭，
// 多实例部署只应单实例启用（与 pod inventory/service binding 口径一致）。

type gapProbeWiring struct {
	service *aiapp.GapProbeService
	enabled bool
}

// evidenceGapAssembly 聚合视图 handler + 探测 wiring 的装配产物。
type evidenceGapAssembly struct {
	handler *aihttp.EvidenceGapHandler
	probe   *gapProbeWiring
}

// wireEvidenceGaps 装配证据缺口治理（P2-1）：聚合视图仓储/服务/handler + 周期探测 wiring。
// 从 main.go 抽离以控制装配入口文件规模。
func wireEvidenceGaps(
	app *bootstrap.App,
	analysisOutputRepo *aipersistence.AnalysisOutputRepository,
	accounts integdomain.AccountRepository,
	credentials integdomain.CredentialRepository,
	vault integdomain.CredentialVault,
	obsAccounts *obsinteg.AccountAdapter,
	resources assetdomain.ResourceRepository,
	huaweiCreds *huaweiobs.CredentialProvider,
	registry *toolgateway.ProviderRegistry,
	execSvc *execapp.TaskService,
	auditRecorder aiapp.AuditRecorder,
) evidenceGapAssembly {
	// 批次 F5 一键转执行服务在此构造（main.go 规模硬顶纪律，与 wireAIMemoryKnowledge 同一先例）。
	remediationSvc := aiapp.NewGapRemediationExecutionService(aiexecution.NewRemediationAdapter(execSvc), auditRecorder)
	svc := aiapp.NewEvidenceGapService(analysisOutputRepo, analysisOutputRepo, aipersistence.NewGapProbeResultRepository(app.DB))
	svc.SetProbeTargetMetadataResolver(&gapProbeTargetMetadataResolver{accounts: accounts, resources: resources})
	handler := aihttp.NewEvidenceGapHandler(svc)
	// 批次 F5 一键转执行：requires_execution=true 缺口生成 simulated 待确认整改任务
	//（契约 §10.30；未装配执行服务时端点 503，与 narrative 未注入同一先例）。
	if remediationSvc != nil {
		handler.SetRemediationUseCase(remediationSvc)
	}
	// 批次 G5 叙述增强：复用巡检分析适配器（内容无关的类型 b 结构化单发通道），
	// 不经用户工具权限网关；输出校验与降级决策在 application 层。
	handler.SetNarrativeUseCase(aiapp.NewEvidenceGapNarrativeService(svc, aiinspection.NewAnalysisModelAdapter(registry)))
	return evidenceGapAssembly{
		handler: handler,
		probe:   newGapProbeWiring(app, accounts, credentials, vault, obsAccounts, resources, huaweiCreds),
	}
}

func newGapProbeWiring(
	app *bootstrap.App,
	accounts integdomain.AccountRepository,
	credentials integdomain.CredentialRepository,
	vault integdomain.CredentialVault,
	obsAccounts *obsinteg.AccountAdapter,
	resources assetdomain.ResourceRepository,
	huaweiCreds *huaweiobs.CredentialProvider,
) *gapProbeWiring {
	repo := aipersistence.NewGapProbeResultRepository(app.DB)
	service := aiapp.NewGapProbeService(repo)
	wiring := &gapProbeWiring{service: service, enabled: app.Cfg.AI.GapProbeEnabled}
	if !wiring.enabled {
		return wiring
	}

	// SigNoz k8sattributes：复用 P1-3 扫描器，Bindable 计数在适配层完成。
	scanner := aiasset.NewServiceWorkloadSigNozScanner(accounts, signoz.NewEndpointResolver(credentials, vault))
	service.SetSigNoz(&gapProbeSigNozAdapter{scanner: scanner})

	// CCE RBAC pods 只读：复用 P1-2 清单数据面（独立实例，快照缓存不与 inventory worker 共享）。
	kubeSource := &kubePodInventorySource{
		accounts: obsAccounts, resources: resources, creds: huaweiCreds, kube: huaweiobs.NewCCEKubeClient(),
		defaultTemplate: strings.TrimSpace(app.Cfg.Asset.PodInventoryEndpointTemplate),
		snapshots:       map[string]obsdomain.AccountSnapshot{},
	}
	service.SetCCE(&gapProbeCCEAdapter{source: kubeSource})

	// LTS 配置完整性：纯配置解析，不发起数据面调用。
	service.SetLTS(&gapProbeLTSAdapter{accounts: accounts})

	// RDS 关键参数：复用 P1-6 采集器（系统上下文空 userID）+ CMDB rds 资源枚举。
	rdsCollector := aiobs.NewRDSParametersCollector(obsAccounts, huaweiCreds, huaweiobs.NewRDSParametersClient(), nil, app.Cfg.AI.EvidenceTimeout())
	service.SetRDS(rdsCollector, &gapProbeRDSInstanceAdapter{accounts: obsAccounts, resources: resources})
	return wiring
}

// Start 启动周期探测 worker；未启用时不做任何事。
func (w *gapProbeWiring) Start(ctx context.Context, app *bootstrap.App) {
	if w == nil || !w.enabled || w.service == nil {
		return
	}
	interval := app.Cfg.AI.GapProbeInterval()
	aiapp.NewGapProbeWorker(w.service, interval).Start(ctx)
	logger.L().Info("evidence gap probe worker started", logger.Int("interval_seconds", int(interval.Seconds())))
}

// ---- SigNoz 适配 ----

type gapProbeSigNozAdapter struct {
	scanner *aiasset.ServiceWorkloadSigNozScanner
}

func (a *gapProbeSigNozAdapter) ProbeK8sAttributes(ctx context.Context, window time.Duration) (aiapp.GapProbeSigNozScan, error) {
	observations, stats, err := a.scanner.ScanServiceWorkloadsWithStats(ctx, window)
	if err != nil {
		return aiapp.GapProbeSigNozScan{}, err
	}
	bindable := 0
	for _, observation := range observations {
		if observation.Bindable() {
			bindable++
		}
	}
	return aiapp.GapProbeSigNozScan{
		Observed: len(observations), Bindable: bindable,
		AccountsTotal: stats.AccountsTotal, AccountsResolved: stats.AccountsResolved,
		SourcesTotal: stats.SourcesTotal, SourcesFailed: stats.SourcesFailed,
		WindowSeconds: stats.EffectiveWindowSeconds,
	}, nil
}

// ---- CCE 适配 ----

type gapProbeCCEAdapter struct {
	source *kubePodInventorySource
}

func (a *gapProbeCCEAdapter) ListClusters(ctx context.Context) ([]aiapp.GapProbeCCECluster, error) {
	targets, err := a.source.ListTargets(ctx, "")
	if err != nil {
		return nil, err
	}
	out := make([]aiapp.GapProbeCCECluster, 0, len(targets))
	for _, target := range targets {
		out = append(out, aiapp.GapProbeCCECluster{
			AccountID:         target.AccountID,
			Region:            target.Region,
			ClusterResourceID: target.ClusterResourceID,
			CloudClusterID:    target.CloudClusterID,
		})
	}
	return out, nil
}

func (a *gapProbeCCEAdapter) ProbePodsReadonly(ctx context.Context, cluster aiapp.GapProbeCCECluster) (bool, error) {
	return a.source.CheckPodsReadonly(ctx, assetapp.PodInventoryTarget{
		AccountID:         cluster.AccountID,
		Region:            cluster.Region,
		ClusterResourceID: cluster.ClusterResourceID,
		CloudClusterID:    cluster.CloudClusterID,
	})
}

// ---- LTS 适配 ----

type gapProbeLTSAdapter struct {
	accounts integdomain.AccountRepository
}

func (a *gapProbeLTSAdapter) ListLTSConfigStates(ctx context.Context) ([]aiapp.GapProbeLTSTarget, error) {
	enabled := true
	accounts, err := a.accounts.List(ctx, integdomain.AccountFilter{Provider: "huawei_cloud", Enabled: &enabled, Limit: 200})
	if err != nil {
		return nil, err
	}
	out := make([]aiapp.GapProbeLTSTarget, 0, len(accounts))
	for _, account := range accounts {
		if string(account.AuthType) != "ak_sk" {
			continue
		}
		ltsCfg := huaweiobs.ParseLTSConfig(account.ExtraConfig)
		// 与采集侧同口径：显式流配置或默认启用的 IAM 自动发现（lts_auto_discover 未显式 false）都视为可用。
		out = append(out, aiapp.GapProbeLTSTarget{
			AccountID:  account.AccountID,
			Configured: ltsCfg.Configured() || ltsCfg.AutoDiscoveryEnabled(),
		})
	}
	return out, nil
}

// ---- RDS 实例枚举适配 ----

const gapProbeRDSInstanceLimit = 500

type gapProbeAssetAccountLister interface {
	ListAssetAccounts(ctx context.Context) ([]obsdomain.AccountSnapshot, error)
}

type gapProbeCloudResourceLister interface {
	ListCloudResourcesPaged(ctx context.Context, filter assetdomain.CloudResourceFilter) ([]assetdomain.Resource, error)
}

type gapProbeRDSInstanceAdapter struct {
	accounts  gapProbeAssetAccountLister
	resources gapProbeCloudResourceLister
}

func (a *gapProbeRDSInstanceAdapter) ListRDSInstances(ctx context.Context) ([]aiapp.GapProbeRDSInstance, error) {
	if a == nil || a.accounts == nil || a.resources == nil {
		return nil, errors.New("gap probe rds instance adapter is not configured")
	}
	accounts, err := a.accounts.ListAssetAccounts(ctx)
	if err != nil {
		return nil, err
	}
	out := []aiapp.GapProbeRDSInstance{}
	for _, account := range accounts {
		if account.Provider != "huawei_cloud" || account.AuthType != "ak_sk" {
			continue
		}
		regions := account.Regions
		if len(regions) == 0 {
			regions = []string{""}
		}
		for _, region := range regions {
			rows, listErr := a.resources.ListCloudResourcesPaged(ctx, assetdomain.CloudResourceFilter{
				IntegrationAccountID: account.AccountID, CloudResourceType: "rds", Region: region, Limit: gapProbeRDSInstanceLimit,
			})
			if listErr != nil {
				logger.From(ctx).Warn("gap probe list rds instances failed", logger.String("account_id", account.AccountID), logger.Error(listErr))
				continue
			}
			for _, row := range rows {
				if row.SyncStatus == assetdomain.SyncStatusStale {
					continue
				}
				if strings.TrimSpace(row.CloudResourceID) == "" || strings.TrimSpace(row.IntegrationAccountID) == "" {
					continue
				}
				// log_disconnections 是 PostgreSQL 参数；MySQL/SQLServer 等引擎不存在该参数，
				// 不纳入探测枚举，避免把引擎差异呈现成未知缺口。
				if !isPostgreSQLRDSEngine(row.Labels) {
					continue
				}
				out = append(out, aiapp.GapProbeRDSInstance{
					AccountID:  row.IntegrationAccountID,
					Region:     row.Region,
					InstanceID: row.CloudResourceID,
				})
			}
		}
	}
	return out, nil
}

// gapProbeResourceLookup 是探测目标可读化所需的 CMDB 查询子集（*asset ResourceRepository 实现）。
type gapProbeResourceLookup interface {
	GetByID(ctx context.Context, id string) (*assetdomain.Resource, error)
	ListByCloudResourceID(ctx context.Context, cloudResourceID string) ([]assetdomain.Resource, error)
}

// gapProbeTargetMetadataResolver 把探测 target_key 解析成人类可读资源名/账号名/区域/云资源 ID。
// 解析失败的单个目标按空元数据降级（前端回退展示 target_key），不影响明细返回。
type gapProbeTargetMetadataResolver struct {
	accounts  integdomain.AccountRepository
	resources gapProbeResourceLookup
}

func (r *gapProbeTargetMetadataResolver) ResolveProbeTargets(ctx context.Context, targets []aiapp.EvidenceGapProbeTarget) map[string]aiapp.ProbeTargetMetadata {
	out := map[string]aiapp.ProbeTargetMetadata{}
	if r == nil || r.resources == nil {
		return out
	}
	accountNames := map[string]string{}
	accountName := func(accountID string) string {
		accountID = strings.TrimSpace(accountID)
		if accountID == "" || r.accounts == nil {
			return ""
		}
		if name, ok := accountNames[accountID]; ok {
			return name
		}
		var name string
		if account, err := r.accounts.GetByID(ctx, accountID); err == nil && account != nil {
			name = strings.TrimSpace(account.Name)
		}
		accountNames[accountID] = name
		return name
	}
	for _, target := range targets {
		key := strings.TrimSpace(target.TargetKey)
		meta := aiapp.ProbeTargetMetadata{}
		switch {
		case strings.HasPrefix(key, "rds:"):
			accountID, instanceID := splitProbeTargetKey(key, "rds:")
			meta.AccountName = accountName(accountID)
			if rows, err := r.resources.ListByCloudResourceID(ctx, instanceID); err == nil {
				if row := pickProbeResource(rows, accountID, "rds", instanceID); row != nil {
					meta.DisplayName = strings.TrimSpace(row.Name)
					meta.ResourceID = strings.TrimSpace(row.CloudResourceID)
					meta.Region = strings.TrimSpace(row.Region)
					if meta.AccountName == "" {
						meta.AccountName = accountName(row.IntegrationAccountID)
					}
				}
			}
		case strings.HasPrefix(key, "cce:"):
			accountID, clusterResourceID := splitProbeTargetKey(key, "cce:")
			meta.AccountName = accountName(accountID)
			if row, err := r.resources.GetByID(ctx, clusterResourceID); err == nil && row != nil {
				meta.DisplayName = strings.TrimSpace(row.Name)
				meta.ResourceID = strings.TrimSpace(row.CloudResourceID)
				meta.Region = strings.TrimSpace(row.Region)
				if meta.AccountName == "" {
					meta.AccountName = accountName(row.IntegrationAccountID)
				}
			}
		case strings.HasPrefix(key, "lts:"):
			accountID := strings.TrimSpace(strings.TrimPrefix(key, "lts:"))
			name := accountName(accountID)
			if name != "" {
				meta.DisplayName = name
			} else {
				meta.DisplayName = "LTS 日志配置"
			}
			meta.ResourceID = accountID
		case key == "signoz:default":
			meta.DisplayName = "SigNoz 遥测数据源"
			if r.accounts != nil {
				enabled := true
				if list, err := r.accounts.List(ctx, integdomain.AccountFilter{Provider: string(integdomain.ProviderSigNoz), Enabled: &enabled, Limit: 1}); err == nil && len(list) > 0 {
					meta.AccountName = strings.TrimSpace(list[0].Name)
				}
			}
		default:
			continue
		}
		if meta.DisplayName != "" || meta.AccountName != "" || meta.Region != "" || meta.ResourceID != "" {
			out[key] = meta
		}
	}
	return out
}

func splitProbeTargetKey(key, prefix string) (string, string) {
	rest := strings.TrimSpace(strings.TrimPrefix(key, prefix))
	if idx := strings.Index(rest, "/"); idx >= 0 {
		return strings.TrimSpace(rest[:idx]), strings.TrimSpace(rest[idx+1:])
	}
	return rest, ""
}

func pickProbeResource(rows []assetdomain.Resource, accountID, resourceType, cloudResourceID string) *assetdomain.Resource {
	var fallback *assetdomain.Resource
	for i := range rows {
		row := rows[i]
		if resourceType != "" && row.CloudResourceType != "" && row.CloudResourceType != resourceType {
			continue
		}
		if cloudResourceID != "" && row.CloudResourceID != cloudResourceID {
			continue
		}
		if row.IntegrationAccountID == accountID {
			return &row
		}
		if fallback == nil {
			fallback = &row
		}
	}
	return fallback
}

// isPostgreSQLRDSEngine 按 CMDB labels.engine 判断 RDS 实例是否为 PostgreSQL 引擎（大小写不敏感，
// 兼容 GaussDB(for PostgreSQL) 一类包含 postgres 的引擎名）。
func isPostgreSQLRDSEngine(labels map[string]string) bool {
	for key, value := range labels {
		if !strings.EqualFold(strings.TrimSpace(key), "engine") {
			continue
		}
		engine := strings.ToLower(strings.TrimSpace(value))
		return engine == "postgresql" || strings.Contains(engine, "postgres")
	}
	return false
}

// 编译期端口断言。
var (
	_ aiapp.GapProbeSigNozPort        = (*gapProbeSigNozAdapter)(nil)
	_ aiapp.GapProbeCCEPort           = (*gapProbeCCEAdapter)(nil)
	_ aiapp.GapProbeLTSPort           = (*gapProbeLTSAdapter)(nil)
	_ aiapp.GapProbeRDSInstanceSource = (*gapProbeRDSInstanceAdapter)(nil)
	_ domain.GapProbeResultRepository = (*aipersistence.GapProbeResultRepository)(nil)
)
