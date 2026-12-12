package asset

import (
	"context"
	"sort"
	"strings"
	"time"

	aiapplication "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
)

// 客户端工作负载解析器（证据完备性 design §5.1，P1-2）。
//
// 解析顺序：集群网络元数据分类 → Pod IP 时间版本精确命中 → CCE 节点 → ECS 私网 IP → 未解析。
// 所有归属结论都来自网络/编排层事实（T3），不使用 application_name 等客户端自报信息；
// 完整客户端 IP 只出现在入参与内存查询里，返回结果只含 /24 脱敏网段与结论。
const (
	// podMatchSlack 是 Pod IP 时间匹配的容差：覆盖观测间隔与采样时钟偏差。
	podMatchSlack = 90 * time.Second
	// inventoryMaxAge 是诊断前允许使用的清单最大陈旧度，超过则（启用时）按需刷新。
	inventoryMaxAge = 2 * time.Minute
	// inventoryRefreshTimeout 约束按需刷新的最长耗时，避免拖慢诊断主链路。
	inventoryRefreshTimeout = 20 * time.Second
	// nodeIPProbeLimit 是检查“节点 ECS 是否同步了私网 IP”最多探测的节点数。
	nodeIPProbeLimit = 20
	// bindingLookupMaxAge 是比照 service.name 绑定时接受的最大未观测时长：绑定保留期内
	// 最近一次仍被观测到的绑定才参与比对，避免把工作负载下线前的陈旧绑定当作现状。
	bindingLookupMaxAge = 7 * 24 * time.Hour
	// maxBoundServices 限制写入证据的绑定服务名条数（同一工作负载通常只有一个 service.name）。
	maxBoundServices = 5
)

type podVersionFinder interface {
	FindByIPAt(ctx context.Context, integrationAccountID, podIP string, at time.Time, slack time.Duration) ([]assetdomain.PodIPVersion, error)
	LatestObservedAt(ctx context.Context, integrationAccountID string) (time.Time, bool, error)
}

type podInventoryRefresher interface {
	RefreshIfStale(ctx context.Context, accountID string, maxAge time.Duration) (bool, assetapp.PodInventoryRunSummary)
}

type ecsResourceLookup interface {
	ListByCloudResourceID(ctx context.Context, cloudResourceID string) ([]assetdomain.Resource, error)
}

// serviceBindingLister 按工作负载反查平台观测的 service.name 绑定（P1-3）。实现是 asset 绑定仓储。
type serviceBindingLister interface {
	ListByWorkload(ctx context.Context, namespace, workloadKind, workloadName string, since time.Time) ([]assetdomain.ServiceWorkloadBinding, error)
}

// WorkloadResolverAdapter 实现 aiapplication.WorkloadResolver。
// refresher/nodes 可选：未配置按需刷新时直接使用现有清单；未配置节点查询时不做 hybrid 就绪探测。
type WorkloadResolverAdapter struct {
	clusters  aiapplication.ClusterNetworkPort
	matcher   aiapplication.SessionResourceIPMatcher
	versions  podVersionFinder
	refresher podInventoryRefresher
	nodes     ecsResourceLookup
	bindings  serviceBindingLister
}

func NewWorkloadResolverAdapter(clusters aiapplication.ClusterNetworkPort, matcher aiapplication.SessionResourceIPMatcher, versions podVersionFinder) *WorkloadResolverAdapter {
	return &WorkloadResolverAdapter{clusters: clusters, matcher: matcher, versions: versions}
}

// SetInventoryRefresher 启用诊断前的按需清单刷新（清单 worker 启用时由装配层注入）。
func (a *WorkloadResolverAdapter) SetInventoryRefresher(refresher podInventoryRefresher) {
	a.refresher = refresher
}

// SetNodeLookup 启用 hybrid 就绪探测：检查 CCE 节点 ECS 是否同步了私网 IP。
func (a *WorkloadResolverAdapter) SetNodeLookup(nodes ecsResourceLookup) { a.nodes = nodes }

// SetBindingLookup 启用自报名比对（P1-3）：解析到工作负载后反查 platform 观测的 service.name 绑定。
// 未注入时比对结论恒为 unverified，不影响身份解析主链路。
func (a *WorkloadResolverAdapter) SetBindingLookup(bindings serviceBindingLister) {
	a.bindings = bindings
}

var _ aiapplication.WorkloadResolver = (*WorkloadResolverAdapter)(nil)

func (a *WorkloadResolverAdapter) ResolveWorkloads(ctx context.Context, userID string, q aiapplication.WorkloadResolveQuery) (*aiapplication.WorkloadResolutionEvidenceResult, error) {
	result := &aiapplication.WorkloadResolutionEvidenceResult{
		Status: evidence.EvidenceStatusOK, SchemaVersion: evidence.WorkloadResolutionEvidenceSchemaV1,
		CollectionSource: "cmdb_cluster_network+pod_ip_inventory",
	}
	if a == nil || a.matcher == nil || strings.TrimSpace(q.AccountID) == "" {
		result.Status, result.Reason = evidence.EvidenceStatusSkipped, "workload resolver is not configured or account is missing"
		return result, nil
	}
	state := a.prepare(ctx, q, result)
	ownerCache := map[string]*evidence.ClientIPOwner{}
	for _, client := range q.Clients {
		if strings.TrimSpace(client.IP) == "" {
			continue
		}
		owner, cached := ownerCache[client.IP]
		if !cached {
			owner = a.matchOwner(ctx, userID, q, client.IP)
			ownerCache[client.IP] = owner
		}
		result.Resolutions = append(result.Resolutions, a.resolveClient(ctx, q, client, owner, state))
	}
	sortResolutionsByValue(result.Resolutions)
	if len(result.Resolutions) == 0 {
		result.Status, result.Reason = evidence.EvidenceStatusSkipped, "no client addresses to resolve"
	}
	return result, nil
}

// resolveState 是一次解析内共享的上下文（集群元数据、清单新鲜度、节点探测结论）。
type resolveState struct {
	clusters           []evidence.CCEClusterNetwork
	clusterByID        map[string]evidence.CCEClusterNetwork
	inventoryObserved  bool
	nodeIPMissing      bool
	nodeIPProbeDone    bool
	inventoryForbidden bool
}

func (a *WorkloadResolverAdapter) prepare(ctx context.Context, q aiapplication.WorkloadResolveQuery, result *aiapplication.WorkloadResolutionEvidenceResult) *resolveState {
	state := &resolveState{clusterByID: map[string]evidence.CCEClusterNetwork{}}
	if a.refresher != nil {
		refreshCtx, cancel := context.WithTimeout(ctx, inventoryRefreshTimeout)
		_, summary := a.refresher.RefreshIfStale(refreshCtx, q.AccountID, inventoryMaxAge)
		cancel()
		if summary.Forbidden > 0 {
			state.inventoryForbidden = true
			result.Limitations = appendUnique(result.Limitations, evidence.LimitationInventoryForbidden)
		}
		if summary.Failed > 0 {
			result.Limitations = appendUnique(result.Limitations, evidence.LimitationInventoryRefreshFailed)
		}
	}
	if a.versions != nil {
		if latest, ok, err := a.versions.LatestObservedAt(ctx, q.AccountID); err == nil && ok {
			state.inventoryObserved = true
			result.InventoryObservedAt = latest.Unix()
		}
	}
	if !state.inventoryObserved {
		result.Limitations = appendUnique(result.Limitations, evidence.LimitationPodInventoryNotCollected)
	}
	if a.clusters != nil {
		clusters, err := a.clusters.ListClusterNetworks(ctx, aiapplication.ClusterNetworkQuery{AccountID: q.AccountID, Region: q.Region})
		if err != nil {
			// 底层错误可能含库/网络细节，不进证据 payload；只留固定标识。
			result.CollectionErrors = append(result.CollectionErrors, "cluster_network:unavailable")
			result.Limitations = appendUnique(result.Limitations, evidence.LimitationClusterNetworkMissing)
		}
		state.clusters = clusters
		for _, cluster := range clusters {
			state.clusterByID[cluster.ResourceID] = cluster
		}
		if len(clusters) > 0 {
			missing := 0
			for _, cluster := range clusters {
				if !cluster.HasNetworkMetadata() {
					missing++
				}
			}
			if missing > 0 {
				result.Limitations = appendUnique(result.Limitations, evidence.GapCCENetworkMetadataMissing)
			}
		}
	}
	return state
}

func (a *WorkloadResolverAdapter) matchOwner(ctx context.Context, userID string, q aiapplication.WorkloadResolveQuery, ip string) *evidence.ClientIPOwner {
	match, err := a.matcher.MatchResourceByPrivateIP(ctx, userID, aiapplication.SessionResourceIPMatchQuery{AccountID: q.AccountID, Region: q.Region, PrivateIP: ip})
	if err != nil || match == nil || match.Ambiguous || match.ResourceID == "" {
		return nil
	}
	return &evidence.ClientIPOwner{ResourceID: match.ResourceID, CloudResourceID: match.CloudResourceID, CloudResourceType: match.CloudResourceType}
}

func (a *WorkloadResolverAdapter) resolveClient(ctx context.Context, q aiapplication.WorkloadResolveQuery, client aiapplication.WorkloadResolveClient, owner *evidence.ClientIPOwner, state *resolveState) aiapplication.WorkloadResolution {
	classification := evidence.ClassifyClientIP(client.IP, state.clusters, owner)
	out := aiapplication.WorkloadResolution{
		PID: client.PID, ClientNetwork: client.ClientNetwork, IPClass: classification.Class,
		Method: evidence.WorkloadMethodNone, Granularity: evidence.WorkloadGranularityNone,
		MatchedAt: client.AtUnix, Limitations: append([]string(nil), classification.Limitations...),
	}
	pod, ambiguous := a.matchPod(ctx, q, client)
	if ambiguous {
		out.Ambiguous = true
		out.GapCode = evidence.GapPodIPAmbiguous
		out.Limitations = appendUnique(out.Limitations, evidence.LimitationPodIPAmbiguous)
		return out
	}
	if pod != nil {
		return a.enrichServiceBinding(ctx, a.podResolution(out, *pod, state), client)
	}
	switch classification.Class {
	case evidence.ClientIPClassPod:
		return a.unresolvedPod(out, classification, state)
	case evidence.ClientIPClassNode:
		out.Method, out.Granularity, out.TrustLevel = evidence.WorkloadMethodCCENode, evidence.WorkloadGranularityNode, "T3"
		out.ClusterResourceID, out.ClusterName, out.ClusterMode = classification.ClusterResourceID, classification.ClusterName, classification.ClusterMode
		out.OwnerResourceID = classification.OwnerResourceID
		if len(classification.Limitations) > 0 {
			out.GapCode = evidence.GapOverlaySNATNodeOnly
		}
		return out
	case evidence.ClientIPClassECS:
		out.Method, out.Granularity, out.TrustLevel = evidence.WorkloadMethodECSPrivateIP, evidence.WorkloadGranularityResource, "T3"
		out.OwnerResourceID = classification.OwnerResourceID
		return out
	}
	out.GapCode = evidence.GapClientIPUnclassified
	if a.nodePrivateIPsMissing(ctx, state) {
		out.GapCode = evidence.GapSyncModeCESNoPrivateIP
		out.Limitations = appendUnique(out.Limitations, evidence.LimitationNodePrivateIPMissing)
	}
	return out
}

// matchPod 按 pod_ip + 采样时间命中 Pod 版本；多行命中判歧义，不归属。
func (a *WorkloadResolverAdapter) matchPod(ctx context.Context, q aiapplication.WorkloadResolveQuery, client aiapplication.WorkloadResolveClient) (*assetdomain.PodIPVersion, bool) {
	if a.versions == nil || client.AtUnix <= 0 {
		return nil, false
	}
	versions, err := a.versions.FindByIPAt(ctx, q.AccountID, client.IP, time.Unix(client.AtUnix, 0).UTC(), podMatchSlack)
	if err != nil || len(versions) == 0 {
		return nil, false
	}
	if len(versions) > 1 {
		return nil, true
	}
	return &versions[0], false
}

func (a *WorkloadResolverAdapter) podResolution(out aiapplication.WorkloadResolution, pod assetdomain.PodIPVersion, state *resolveState) aiapplication.WorkloadResolution {
	out.Method, out.Granularity, out.TrustLevel = evidence.WorkloadMethodPodIPTimeVersion, evidence.WorkloadGranularityWorkload, "T3"
	out.IPClass = evidence.ClientIPClassPod
	out.ClusterResourceID = pod.ClusterResourceID
	if cluster, ok := state.clusterByID[pod.ClusterResourceID]; ok {
		out.ClusterName, out.ClusterMode = cluster.Name, cluster.Mode
	}
	out.Namespace, out.WorkloadKind, out.WorkloadName = pod.Namespace, pod.WorkloadKind, pod.WorkloadName
	out.PodName, out.NodeName = pod.PodName, pod.NodeName
	return out
}

// enrichServiceBinding 为工作负载级解析附加自报名比对（design §5.4/§5.6，P1-3）：
// 平台经 k8sattributes 观测到该工作负载运行哪些 service.name，与会话自报的 application_name 比对。
// 比对结论分四态：无自报（no_self_report）优先；有自报但平台无绑定观测为 unverified；
// 有绑定且名称一致为 consistent（仅 T2 名称互证，不升级身份级别），不一致为 inconsistent（本身是发现）。
// 非工作负载级解析没有可比对的工作负载身份，不附加比对字段。
func (a *WorkloadResolverAdapter) enrichServiceBinding(ctx context.Context, out aiapplication.WorkloadResolution, client aiapplication.WorkloadResolveClient) aiapplication.WorkloadResolution {
	if out.Granularity != evidence.WorkloadGranularityWorkload || out.Ambiguous {
		return out
	}
	out.SelfReportedName = strings.TrimSpace(client.AppName)
	bindings := a.lookupBindings(ctx, out)
	out.BoundServices = boundServiceNames(bindings)
	switch {
	case out.SelfReportedName == "":
		out.ServiceBindingComparison = evidence.ServiceBindingNoSelfReport
	case len(out.BoundServices) == 0:
		out.ServiceBindingComparison = evidence.ServiceBindingUnverified
		out.Limitations = appendUnique(out.Limitations, evidence.LimitationNoServiceBinding)
	case serviceNameMatches(out.SelfReportedName, out.BoundServices):
		out.ServiceBindingComparison = evidence.ServiceBindingConsistent
	default:
		out.ServiceBindingComparison = evidence.ServiceBindingInconsistent
	}
	if len(bindings) > 0 && serviceBindingClusterUnverified(out, bindings) {
		out.Limitations = appendUnique(out.Limitations, evidence.LimitationServiceBindingClusterUnverified)
	}
	return out
}

// lookupBindings 反查近 bindingLookupMaxAge 内仍被观测的绑定，并按集群名过滤：
// 两侧都有集群名且不一致时，是恰好同名同命名空间的另一个工作负载，必须排除；查询失败按无绑定处理。
func (a *WorkloadResolverAdapter) lookupBindings(ctx context.Context, out aiapplication.WorkloadResolution) []assetdomain.ServiceWorkloadBinding {
	if a.bindings == nil || out.Namespace == "" || out.WorkloadKind == "" || out.WorkloadName == "" {
		return nil
	}
	bindings, err := a.bindings.ListByWorkload(ctx, out.Namespace, out.WorkloadKind, out.WorkloadName, time.Now().Add(-bindingLookupMaxAge))
	if err != nil {
		return nil
	}
	matched := make([]assetdomain.ServiceWorkloadBinding, 0, len(bindings))
	for _, binding := range bindings {
		if binding.ClusterName != "" && out.ClusterName != "" && binding.ClusterName != out.ClusterName {
			continue
		}
		matched = append(matched, binding)
	}
	return matched
}

// boundServiceNames 去重 service.name，保持仓储返回的 last_seen 倒序，最多 maxBoundServices 条。
func boundServiceNames(bindings []assetdomain.ServiceWorkloadBinding) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		name := strings.TrimSpace(binding.ServiceName)
		if name == "" {
			continue
		}
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
		if len(out) >= maxBoundServices {
			break
		}
	}
	return out
}

func serviceNameMatches(selfReported string, boundServices []string) bool {
	for _, name := range boundServices {
		if name == selfReported {
			return true
		}
	}
	return false
}

// serviceBindingClusterUnverified 判断绑定比对是否无法核实集群相关性：
// 解析侧或全部绑定侧缺集群名时，同名同命名空间工作负载的跨集群误并无法排除，比对置信度降级。
func serviceBindingClusterUnverified(out aiapplication.WorkloadResolution, bindings []assetdomain.ServiceWorkloadBinding) bool {
	if out.ClusterName == "" {
		return true
	}
	for _, binding := range bindings {
		if binding.ClusterName == "" {
			return true
		}
	}
	return false
}

func (a *WorkloadResolverAdapter) unresolvedPod(out aiapplication.WorkloadResolution, classification evidence.ClientIPClassification, state *resolveState) aiapplication.WorkloadResolution {
	out.ClusterResourceID, out.ClusterName, out.ClusterMode = classification.ClusterResourceID, classification.ClusterName, classification.ClusterMode
	out.GapCode = evidence.GapPodInventoryGap
	switch {
	case state.inventoryForbidden:
		out.GapCode = evidence.GapCCERBACDenied
	case !state.inventoryObserved:
		out.Limitations = appendUnique(out.Limitations, evidence.LimitationPodInventoryNotCollected)
	default:
		out.Limitations = appendUnique(out.Limitations, evidence.LimitationPodNotInInventory)
	}
	if classification.Ambiguous {
		out.Ambiguous, out.GapCode = true, evidence.GapPodIPAmbiguous
		out.Limitations = appendUnique(out.Limitations, evidence.LimitationPodIPAmbiguous)
	}
	return out
}

// nodePrivateIPsMissing 探测 hybrid 增强是否缺失：存在 CCE 节点但节点 ECS 都没有同步私网 IP 时，
// 客户端 IP 无法关联到节点/ECS（ces 模式 CES 是指标面，不含私网 IP）。结论缓存，每次解析只探测一次。
func (a *WorkloadResolverAdapter) nodePrivateIPsMissing(ctx context.Context, state *resolveState) bool {
	if state.nodeIPProbeDone {
		return state.nodeIPMissing
	}
	state.nodeIPProbeDone = true
	if a.nodes == nil {
		return false
	}
	checked, withIP := 0, 0
	for _, cluster := range state.clusters {
		for _, nodeID := range cluster.NodeInstanceIDs {
			if checked >= nodeIPProbeLimit {
				break
			}
			rows, err := a.nodes.ListByCloudResourceID(ctx, nodeID)
			if err != nil {
				continue
			}
			for _, row := range rows {
				if row.CloudResourceType != "ecs" {
					continue
				}
				checked++
				if strings.TrimSpace(row.PrivateIP) != "" {
					withIP++
				}
			}
		}
	}
	state.nodeIPMissing = checked > 0 && withIP == 0
	return state.nodeIPMissing
}

// sortResolutionsByValue 把信息量最高的结论排在前面（工作负载 > 节点 > 资源 > 歧义 > 未解析），同级按 pid 稳定，
// 字节裁剪从尾部丢弃时优先保住最有价值的解析。
func sortResolutionsByValue(items []aiapplication.WorkloadResolution) {
	rank := func(item aiapplication.WorkloadResolution) int {
		if item.Ambiguous {
			return 1
		}
		switch item.Granularity {
		case evidence.WorkloadGranularityWorkload:
			return 4
		case evidence.WorkloadGranularityNode:
			return 3
		case evidence.WorkloadGranularityResource:
			return 2
		}
		return 0
	}
	sort.SliceStable(items, func(i, j int) bool {
		if ri, rj := rank(items[i]), rank(items[j]); ri != rj {
			return ri > rj
		}
		return items[i].PID < items[j].PID
	})
}

func appendUnique(items []string, value string) []string {
	for _, item := range items {
		if item == value {
			return items
		}
	}
	return append(items, value)
}
