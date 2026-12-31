package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	aiasset "github.com/734965549/aiops/internal/ai/infrastructure/asset"
	aiobs "github.com/734965549/aiops/internal/ai/infrastructure/observability"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	assetpg "github.com/734965549/aiops/internal/asset/infrastructure/persistence"
	"github.com/734965549/aiops/internal/bootstrap"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	obsinteg "github.com/734965549/aiops/internal/observability/infrastructure/integration"
	huaweiobs "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	"github.com/734965549/aiops/pkg/logger"
)

// podInventoryWiring 装配 Pod IP 时间版本清单（证据完备性 P1-2）：
// 仓储始终可用（诊断解析读它）；观测 worker 与按需刷新由 asset.pod_inventory_enabled 门控，默认关闭。
type podInventoryWiring struct {
	versions *assetpg.PodIPVersionRepository
	service  *assetapp.PodInventoryService
	enabled  bool
	cfg      podInventoryConfig
	// source 与 cache 始终构造：Pod 清单未启用时仍供发版事件采集等共享读取方使用。
	source *kubePodInventorySource
	cache  *cceClusterSnapshotCache
}

type podInventoryConfig struct {
	interval func() (seconds float64)
}

func newPodInventoryWiring(
	app *bootstrap.App,
	accounts *obsinteg.AccountAdapter,
	resources assetdomain.ResourceRepository,
	creds *huaweiobs.CredentialProvider,
) *podInventoryWiring {
	versions := assetpg.NewPodIPVersionRepository(app.DB)
	cache := newCCEClusterSnapshotCache(
		huaweiobs.NewCCEKubeClient(), huaweiobs.NewCCEKubeSnapshotClient(),
		cceSnapshotCacheTTL, app.Cfg.Change.ReleaseEventsEnabled,
	)
	source := &kubePodInventorySource{
		accounts: accounts, resources: resources, creds: creds, kube: huaweiobs.NewCCEKubeClient(),
		snapshotCache:   cache,
		defaultTemplate: strings.TrimSpace(app.Cfg.Asset.PodInventoryEndpointTemplate),
		snapshots:       map[string]obsdomain.AccountSnapshot{},
	}
	wiring := &podInventoryWiring{versions: versions, enabled: app.Cfg.Asset.PodInventoryEnabled, source: source, cache: cache}
	if !wiring.enabled {
		return wiring
	}
	wiring.service = assetapp.NewPodInventoryService(source, versions, app.Cfg.Asset.PodInventoryRetention())
	return wiring
}

// attachResolver 把连接来源→工作负载解析器注入 PG 证据采集器。解析读 CMDB 集群网络元数据与 Pod IP 清单，
// 不依赖 worker 是否启用：未启用时清单为空，解析如实输出 pod_inventory_not_collected 缺口。
// 启用时额外开启诊断前按需刷新，保证清单足够新。
func (w *podInventoryWiring) attachResolver(collector *aiobs.PostgresCollector, resources assetdomain.ResourceRepository, bindings *assetpg.ServiceWorkloadBindingRepository) {
	resolver := aiasset.NewWorkloadResolverAdapter(
		aiasset.NewClusterNetworkAdapter(resources), aiasset.NewSessionIPMatcherAdapter(resources), w.versions,
	)
	resolver.SetNodeLookup(resources)
	if bindings != nil {
		resolver.SetBindingLookup(bindings)
	}
	if w.service != nil {
		resolver.SetInventoryRefresher(w.service)
	}
	collector.SetWorkloadResolver(resolver)
}

// Start 启动周期观测 worker；未启用时不做任何事。多实例部署只应单实例启用（契约登记）。
func (w *podInventoryWiring) Start(ctx context.Context, app *bootstrap.App) {
	if w == nil || !w.enabled || w.service == nil {
		return
	}
	interval := app.Cfg.Asset.PodInventoryInterval()
	go assetapp.NewPodInventoryWorker(w.service).Start(ctx, interval)
	logger.L().Info("pod inventory worker started", logger.Int("interval_seconds", int(interval.Seconds())))
}

// kubePodInventorySource 把 asset 的清单端口适配到华为云账号、CMDB 集群资源与 CCE Kubernetes API 客户端。
// 账号发现用 assets 能力过滤，仅处理 huawei_cloud + ak_sk；集群来自云同步写入的 CCE 资源。
type kubePodInventorySource struct {
	accounts        *obsinteg.AccountAdapter
	resources       assetdomain.ResourceRepository
	creds           *huaweiobs.CredentialProvider
	kube            huaweiobs.CCEKubeClient
	snapshotCache   *cceClusterSnapshotCache
	defaultTemplate string
	// snapshots 由 ListTargets 刷新、FetchPods 读取；周期 worker 与按需刷新可能并发，需加锁。
	mu        sync.RWMutex
	snapshots map[string]obsdomain.AccountSnapshot
}

const podInventoryClusterLimit = 200

func (s *kubePodInventorySource) ListTargets(ctx context.Context, accountID string) ([]assetapp.PodInventoryTarget, error) {
	accounts, err := s.accounts.ListAssetAccounts(ctx)
	if err != nil {
		return nil, err
	}
	snapshots := map[string]obsdomain.AccountSnapshot{}
	targets := []assetapp.PodInventoryTarget{}
	for _, account := range accounts {
		if account.Provider != "huawei_cloud" || account.AuthType != "ak_sk" || (accountID != "" && account.AccountID != accountID) {
			continue
		}
		snapshots[account.AccountID] = account
		regions := account.Regions
		if len(regions) == 0 {
			regions = []string{""}
		}
		for _, region := range regions {
			rows, listErr := s.resources.ListCloudResourcesPaged(ctx, assetdomain.CloudResourceFilter{
				IntegrationAccountID: account.AccountID, CloudResourceType: "cce", Region: region, Limit: podInventoryClusterLimit,
			})
			if listErr != nil {
				logger.From(ctx).Warn("pod inventory list clusters failed", logger.String("account_id", account.AccountID), logger.Error(listErr))
				continue
			}
			for _, row := range rows {
				if row.SyncStatus == assetdomain.SyncStatusStale || strings.TrimSpace(row.CloudResourceID) == "" {
					continue
				}
				targets = append(targets, assetapp.PodInventoryTarget{
					AccountID: account.AccountID, Region: row.Region, ClusterResourceID: row.ID, CloudClusterID: row.CloudResourceID,
				})
			}
		}
	}
	s.mu.Lock()
	for id, snapshot := range snapshots {
		s.snapshots[id] = snapshot
	}
	s.mu.Unlock()
	return targets, nil
}

func (s *kubePodInventorySource) resolveKubeTarget(ctx context.Context, target assetapp.PodInventoryTarget) (huaweiobs.AKSKCredential, huaweiobs.CCEKubeTarget, error) {
	s.mu.RLock()
	account, ok := s.snapshots[target.AccountID]
	s.mu.RUnlock()
	if !ok {
		return huaweiobs.AKSKCredential{}, huaweiobs.CCEKubeTarget{}, errors.New("pod inventory: account snapshot is not available")
	}
	cred, err := s.creds.ResolveAKSK(ctx, account)
	if err != nil {
		return huaweiobs.AKSKCredential{}, huaweiobs.CCEKubeTarget{}, err
	}
	return cred, huaweiobs.CCEKubeTarget{
		ClusterID: target.CloudClusterID, Region: target.Region, EndpointTemplate: s.endpointTemplate(account),
	}, nil
}

func (s *kubePodInventorySource) FetchPods(ctx context.Context, target assetapp.PodInventoryTarget) ([]assetdomain.ObservedPod, error) {
	cred, kubeTarget, err := s.resolveKubeTarget(ctx, target)
	if err != nil {
		return nil, err
	}
	var pods []huaweiobs.K8sPod
	if s.snapshotCache != nil {
		snapshot, snapErr := s.snapshotCache.Get(ctx, cred, kubeTarget, true)
		if snapErr != nil {
			if errors.Is(snapErr, huaweiobs.ErrCCEKubeForbidden) {
				return nil, errors.Join(assetapp.ErrPodInventoryForbidden, snapErr)
			}
			return nil, snapErr
		}
		pods = snapshot.Pods
	} else {
		pods, err = s.kube.ListPods(ctx, cred, kubeTarget)
		if err != nil {
			if errors.Is(err, huaweiobs.ErrCCEKubeForbidden) {
				return nil, errors.Join(assetapp.ErrPodInventoryForbidden, err)
			}
			return nil, err
		}
	}
	out := make([]assetdomain.ObservedPod, 0, len(pods))
	for _, pod := range pods {
		out = append(out, assetdomain.ObservedPod{
			Namespace: pod.Namespace, Name: pod.Name, UID: pod.UID, IP: pod.PodIP, NodeName: pod.NodeName, Phase: pod.Phase,
			HostNetwork: pod.HostNetwork, WorkloadKind: pod.WorkloadKind, WorkloadName: pod.WorkloadName, StartedAt: pod.StartedAt,
		})
	}
	return out, nil
}

// CheckPodsReadonly 轻量探测入口：仅请求一页 pods（limit=1）判断集群级只读 RBAC，不拉全量清单。
func (s *kubePodInventorySource) CheckPodsReadonly(ctx context.Context, target assetapp.PodInventoryTarget) (bool, error) {
	cred, kubeTarget, err := s.resolveKubeTarget(ctx, target)
	if err != nil {
		return false, err
	}
	if err := s.kube.CheckPodsReadonly(ctx, cred, kubeTarget); err != nil {
		if errors.Is(err, huaweiobs.ErrCCEKubeForbidden) {
			return true, err
		}
		return false, err
	}
	return false, nil
}

// accountProjectID 返回最近一次目标发现缓存账号的 IAM project id（SWR 等 SDK 调用需要）。
func (s *kubePodInventorySource) accountProjectID(accountID string) string {
	s.mu.RLock()
	account, ok := s.snapshots[accountID]
	s.mu.RUnlock()
	if !ok {
		return ""
	}
	return strings.TrimSpace(account.ProjectID)
}

// accountProvider 返回最近一次目标发现缓存的账号 provider（未命中返回空串，由登记服务兜底）。
func (s *kubePodInventorySource) accountProvider(accountID string) string {
	s.mu.RLock()
	account, ok := s.snapshots[accountID]
	s.mu.RUnlock()
	if !ok {
		return ""
	}
	return account.Provider
}

// endpointTemplate 账号 extra_config.cce_kube_endpoint_template 优先于全局配置；二者皆空时由客户端用缺省模板。
func (s *kubePodInventorySource) endpointTemplate(account obsdomain.AccountSnapshot) string {
	var extra struct {
		Template string `json:"cce_kube_endpoint_template"`
	}
	if len(account.ExtraConfig) > 0 {
		_ = json.Unmarshal(account.ExtraConfig, &extra)
	}
	if template := strings.TrimSpace(extra.Template); template != "" {
		return template
	}
	return s.defaultTemplate
}
