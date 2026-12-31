package observability

import (
	"context"
	"errors"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	huawei "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	"github.com/734965549/aiops/pkg/logger"
)

// K8s 工作负载事件/rollout 证据采集（证据完备性 design §6.4 change_events 的 K8s 侧切片）。
//
// 链路：workload_resolution 解析出的工作负载（含集群资源标识）→ CMDB 反查云集群 ID →
// CCE Kubernetes API 只读读取命名空间 events/pods/replicasets → 内存精确归属推导。
//
// 安全硬约束：
//   - 只读三List接口；不读 secrets/configmaps；事件 message 客户端侧已截断首行。
//   - 集群资源行的 IntegrationAccountID 必须与查询账号一致——绝不跨账号使用凭据（纵深防御，
//     正常链路上 resolution 本就只在告警账号范围内解析）。
//   - 归属不完整即降级：pods/replicasets 读取失败时事件归属集合不完整，宁可以 error 如实呈现，
//     不把"归属不了所以为空"伪装成"窗口内无事发生"（design §1 取到即保留、缺口可见）。
const (
	// defaultK8sEventsTimeout 单次采集总超时（含全部命名空间读取）。
	defaultK8sEventsTimeout = 30 * time.Second
	// k8sEventsCollectionSource 是 evidence.collection_source 的稳定值。
	k8sEventsCollectionSource = "cce_kubernetes_api"
	// k8sEventsMaxScopes 单次诊断采集的工作负载范围上限（与日志锚定同一焦点约束）。
	k8sEventsMaxScopes = 2
)

// K8sClusterCoordinateLookup 把 CMDB 集群资源业务 ID 解析为 K8s API 寻址坐标。
// 由 aiasset 适配实现；实现方只读 CMDB，不触网。
type K8sClusterCoordinateLookup interface {
	LookupClusterCoordinates(ctx context.Context, clusterResourceID string) (cloudClusterID, region, accountID string, err error)
}

// K8sWorkloadEventsCollector 实现 aiapp.K8sWorkloadEventsPort。
type K8sWorkloadEventsCollector struct {
	accounts    AccountResolver
	credentials AKSKResolver
	kube        huawei.CCEKubeClient
	clusters    K8sClusterCoordinateLookup
	access      aiapp.AccountAccessAuthorizer
	timeout     time.Duration
	template    string // 全局缺省网关模板；账号 extra_config 可覆盖
}

func NewK8sWorkloadEventsCollector(
	accounts AccountResolver,
	credentials AKSKResolver,
	kube huawei.CCEKubeClient,
	clusters K8sClusterCoordinateLookup,
	access aiapp.AccountAccessAuthorizer,
	timeout time.Duration,
	defaultEndpointTemplate string,
) *K8sWorkloadEventsCollector {
	if timeout <= 0 {
		timeout = defaultK8sEventsTimeout
	}
	return &K8sWorkloadEventsCollector{
		accounts: accounts, credentials: credentials, kube: kube, clusters: clusters,
		access: access, timeout: timeout, template: strings.TrimSpace(defaultEndpointTemplate),
	}
}

var _ aiapp.K8sWorkloadEventsPort = (*K8sWorkloadEventsCollector)(nil)

// CollectK8sWorkloadEvents 采集一组工作负载的事件/rollout 证据。
func (c *K8sWorkloadEventsCollector) CollectK8sWorkloadEvents(ctx context.Context, userID string, q aiapp.K8sWorkloadEventsCollectQuery) (*aiapp.K8sWorkloadEventsResult, error) {
	if c != nil && c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	result := &aiapp.K8sWorkloadEventsResult{
		Status:           aiapp.EvidenceStatusError,
		SchemaVersion:    aiapp.K8sWorkloadEventsSchemaV1,
		CollectionSource: k8sEventsCollectionSource,
		AccountID:        q.AccountID,
		ResourceID:       q.ResourceID,
		InstanceID:       q.InstanceID,
		WindowStart:      q.WindowStart,
		WindowEnd:        q.WindowEnd,
		CollectedAt:      time.Now().Unix(),
		Query: &aiapp.K8sWorkloadEventsQueryContext{
			Scopes: append([]aiapp.K8sWorkloadEventsScope(nil), q.Scopes...), WindowStart: q.WindowStart, WindowEnd: q.WindowEnd,
		},
	}
	if c == nil || c.accounts == nil || c.credentials == nil || c.kube == nil || c.clusters == nil {
		result.Reason = "k8s workload events collector is not configured"
		return result, nil
	}
	scopes, invalid := validK8sEventScopes(q.Scopes)
	if len(scopes) == 0 {
		result.Status = aiapp.EvidenceStatusSkipped
		result.Reason = firstNonEmptyString(invalid, "no resolvable workload scopes")
		return result, nil
	}
	snapshot, err := c.accounts.ResolveAccount(ctx, q.AccountID)
	if err != nil || snapshot == nil {
		result.Reason = "resolve integration account failed"
		return result, nil
	}
	if snapshot.AuthType != "ak_sk" {
		result.Status = aiapp.EvidenceStatusUnsupported
		result.Reason = "k8s workload events require ak_sk auth"
		return result, nil
	}
	if c.access != nil && strings.TrimSpace(userID) != "" {
		ref := aiapp.AccountRef{AccountID: snapshot.AccountID, OwnerTeam: snapshot.OwnerTeam, Regions: append([]string(nil), snapshot.Regions...)}
		if err := c.access.Authorize(ctx, userID, ref); err != nil {
			result.Status = aiapp.EvidenceStatusPermissionDenied
			result.Reason = "no access to integration account for k8s workload events"
			return result, nil
		}
	}
	cred, err := c.credentials.ResolveAKSK(ctx, *snapshot)
	if err != nil {
		result.Reason = evidenceErrorReason(err, "resolve huawei credential failed")
		return result, nil
	}
	template := huawei.CCEKubeEndpointTemplate(snapshot.ExtraConfig, c.template)

	groups := groupK8sEventScopes(scopes)
	anyOK := false
	anyForbidden := false
	totalRows := 0
	for _, group := range groups {
		cloudClusterID, region, ownerAccount, lookupErr := c.clusters.LookupClusterCoordinates(ctx, group.clusterResourceID)
		if lookupErr != nil {
			c.failGroup(result, group, "error", "cluster coordinates lookup failed")
			continue
		}
		if ownerAccount != "" && ownerAccount != q.AccountID {
			// 纵深防御：绝不把本账号凭据用于其它账号的集群。
			c.failGroup(result, group, "error", "cluster belongs to a different integration account")
			continue
		}
		target := huawei.CCEKubeTarget{ClusterID: cloudClusterID, Region: region, EndpointTemplate: template}
		reads := c.readNamespace(ctx, cred, target, group.namespace)
		totalRows += len(reads.events)
		for _, scope := range group.scopes {
			section, sectionErr := buildK8sSectionFromReads(scope, reads, q.WindowStart, q.WindowEnd)
			if sectionErr != "" {
				result.CollectionErrors = append(result.CollectionErrors, scope.Label()+":"+sectionErr)
			}
			if section.Status == "ok" {
				anyOK = true
			}
			if section.Status == "forbidden" {
				anyForbidden = true
			}
			result.Workloads = append(result.Workloads, section)
		}
	}
	result.Query.EventRowsRead = totalRows
	finalizeK8sCollectionOutcome(result, anyOK, anyForbidden)
	if result.Status != aiapp.EvidenceStatusOK || len(result.CollectionErrors) > 0 {
		logger.From(ctx).Warn("k8s workload events collection degraded",
			logger.String("account_id", q.AccountID), logger.String("status", result.Status),
			logger.Int("sections", len(result.Workloads)), logger.Int("collection_errors", len(result.CollectionErrors)))
	}
	return result, nil
}

// validK8sEventScopes 过滤缺字段的范围并限量；返回有效范围与首个无效原因。
func validK8sEventScopes(in []aiapp.K8sWorkloadEventsScope) ([]aiapp.K8sWorkloadEventsScope, string) {
	invalid := ""
	seen := map[string]bool{}
	out := make([]aiapp.K8sWorkloadEventsScope, 0, len(in))
	for _, scope := range in {
		if len(out) >= k8sEventsMaxScopes {
			break
		}
		if strings.TrimSpace(scope.ClusterResourceID) == "" || strings.TrimSpace(scope.Namespace) == "" ||
			strings.TrimSpace(scope.WorkloadKind) == "" || strings.TrimSpace(scope.WorkloadName) == "" {
			if invalid == "" {
				invalid = "workload scope missing cluster/namespace/kind/name"
			}
			continue
		}
		key := scope.ClusterResourceID + "|" + scope.Label()
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, scope)
	}
	return out, invalid
}

type k8sEventScopeGroup struct {
	clusterResourceID string
	namespace         string
	scopes            []aiapp.K8sWorkloadEventsScope
}

// groupK8sEventScopes 按 集群+命名空间 归并范围：同组共享一轮命名空间读取。
func groupK8sEventScopes(scopes []aiapp.K8sWorkloadEventsScope) []k8sEventScopeGroup {
	order := []string{}
	groups := map[string]*k8sEventScopeGroup{}
	for _, scope := range scopes {
		key := scope.ClusterResourceID + "|" + scope.Namespace
		group, ok := groups[key]
		if !ok {
			group = &k8sEventScopeGroup{clusterResourceID: scope.ClusterResourceID, namespace: scope.Namespace}
			groups[key] = group
			order = append(order, key)
		}
		group.scopes = append(group.scopes, scope)
	}
	out := make([]k8sEventScopeGroup, 0, len(order))
	for _, key := range order {
		out = append(out, *groups[key])
	}
	return out
}

// failGroup 把一组范围全部标记为失败（集群坐标缺失/跨账号等组级原因）。
func (c *K8sWorkloadEventsCollector) failGroup(result *aiapp.K8sWorkloadEventsResult, group k8sEventScopeGroup, status, reason string) {
	for _, scope := range group.scopes {
		result.Workloads = append(result.Workloads, aiapp.K8sWorkloadEventsWorkload{
			ClusterResourceID: scope.ClusterResourceID, Namespace: scope.Namespace,
			WorkloadKind: scope.WorkloadKind, WorkloadName: scope.WorkloadName,
			Status: status, Reason: reason,
		})
		result.CollectionErrors = append(result.CollectionErrors, scope.Label()+":"+reason)
	}
}

// k8sNamespaceReads 是一个命名空间一轮读取的原料与逐项错误。
type k8sNamespaceReads struct {
	pods        []evidence.K8sPodWorkloadRef
	replicaSets []evidence.K8sReplicaSetRef
	events      []evidence.K8sEventFacts
	podsErr     error
	rsErr       error
	eventsErr   error
}

// readNamespace 读取一轮命名空间原料：单接口失败不阻断其它接口（降级粒度由装配规则决定）。
func (c *K8sWorkloadEventsCollector) readNamespace(ctx context.Context, cred huawei.AKSKCredential, target huawei.CCEKubeTarget, namespace string) k8sNamespaceReads {
	reads := k8sNamespaceReads{}
	pods, err := c.kube.ListNamespacePods(ctx, cred, target, namespace)
	if err != nil {
		reads.podsErr = err
	} else {
		for _, pod := range pods {
			reads.pods = append(reads.pods, evidence.K8sPodWorkloadRef{
				Name: pod.Name, Namespace: pod.Namespace, WorkloadKind: pod.WorkloadKind, WorkloadName: pod.WorkloadName,
				Phase: pod.Phase, Ready: pod.Ready, RestartCount: pod.RestartCount, NodeName: pod.NodeName,
				Containers: k8sContainerHealth(pod.Containers),
			})
		}
	}
	sets, err := c.kube.ListNamespaceReplicaSets(ctx, cred, target, namespace)
	if err != nil {
		reads.rsErr = err
	} else {
		for _, rs := range sets {
			reads.replicaSets = append(reads.replicaSets, evidence.K8sReplicaSetRef{
				Name: rs.Name, Namespace: rs.Namespace, Deployment: rs.Deployment, Revision: rs.Revision,
				CreatedAtUnix: rs.CreatedAtUnix, Desired: rs.Desired, Ready: rs.Ready, Images: append([]string(nil), rs.Images...),
			})
		}
	}
	events, err := c.kube.ListNamespaceEvents(ctx, cred, target, namespace)
	if err != nil {
		reads.eventsErr = err
	} else {
		for _, event := range events {
			reads.events = append(reads.events, evidence.K8sEventFacts{
				Namespace: event.Namespace, InvolvedKind: event.InvolvedKind, InvolvedName: event.InvolvedName,
				Type: event.Type, Reason: event.Reason, Message: event.Message, Count: event.Count,
				FirstSeenUnix: event.FirstSeenUnix, LastSeenUnix: event.LastSeenUnix,
			})
		}
	}
	return reads
}

// k8sContainerHealth 把 provider 侧容器状态映射为证据层容器健康摘要。
func k8sContainerHealth(containers []huawei.K8sContainerStatus) []evidence.K8sContainerHealth {
	if len(containers) == 0 {
		return nil
	}
	out := make([]evidence.K8sContainerHealth, 0, len(containers))
	for _, container := range containers {
		item := evidence.K8sContainerHealth{
			Name: container.Name, Ready: container.Ready, RestartCount: container.RestartCount,
			WaitingReason: container.WaitingReason,
		}
		if container.Terminated != nil {
			code := container.Terminated.ExitCode
			item.TerminatedReason = container.Terminated.Reason
			item.TerminatedExitCode = &code
		}
		if container.LastTerminated != nil {
			code := container.LastTerminated.ExitCode
			item.LastTerminatedReason = container.LastTerminated.Reason
			item.LastExitCode = &code
			item.LastMessage = container.LastTerminated.Message
		}
		out = append(out, item)
	}
	return out
}

// buildK8sSectionFromReads 按降级规则装配一个工作负载分节：
//   - 事件只在归属三要素（pods+replicasets+events）全部读取成功时纳入——归属不完整会把
//     "归属不了"伪装成"无事发生"，宁可以 error/forbidden 如实呈现；
//   - revision 时间线独立于事件：replicasets 读取成功即推导；
//   - 任一读取失败时分节按 forbidden 优先、否则 error 呈现，原因聚合各失败项。
func buildK8sSectionFromReads(scope aiapp.K8sWorkloadEventsScope, reads k8sNamespaceReads, windowStart, windowEnd int64) (aiapp.K8sWorkloadEventsWorkload, string) {
	attributionComplete := reads.podsErr == nil && reads.rsErr == nil && reads.eventsErr == nil
	if attributionComplete {
		return evidence.BuildK8sWorkloadSection(scope, reads.pods, reads.replicaSets, reads.events, windowStart, windowEnd), ""
	}
	section := aiapp.K8sWorkloadEventsWorkload{
		ClusterResourceID: scope.ClusterResourceID, Namespace: scope.Namespace,
		WorkloadKind: scope.WorkloadKind, WorkloadName: scope.WorkloadName,
	}
	failures := []string{}
	forbidden := false
	if reads.podsErr != nil {
		failures = append(failures, "pods:"+k8sReadErrorReason(reads.podsErr))
		forbidden = forbidden || errors.Is(reads.podsErr, huawei.ErrCCEKubeForbidden)
	}
	if reads.rsErr != nil {
		failures = append(failures, "replicasets:"+k8sReadErrorReason(reads.rsErr))
		forbidden = forbidden || errors.Is(reads.rsErr, huawei.ErrCCEKubeForbidden)
	}
	if reads.eventsErr != nil {
		failures = append(failures, "events:"+k8sReadErrorReason(reads.eventsErr))
		forbidden = forbidden || errors.Is(reads.eventsErr, huawei.ErrCCEKubeForbidden)
	}
	if forbidden {
		section.Status = "forbidden"
	} else {
		section.Status = "error"
	}
	section.Reason = strings.Join(failures, ";")
	// revision 时间线不依赖事件归属：RS 读取成功即推导，部分数据也好过没有。
	if reads.rsErr == nil {
		partial := evidence.BuildK8sWorkloadSection(scope, nil, reads.replicaSets, nil, windowStart, windowEnd)
		section.Revisions = partial.Revisions
	}
	// Pod 健康状态同样独立于事件归属：pods 读取成功即保留，用于崩溃/未就绪诊断。
	if reads.podsErr == nil {
		partial := evidence.BuildK8sWorkloadSection(scope, reads.pods, nil, nil, windowStart, windowEnd)
		section.Pods = partial.Pods
	}
	return section, section.Reason
}

// finalizeK8sCollectionOutcome 汇总顶层状态：至少一节 ok 则整体 ok（部分失败进 collection_errors）；
// 全失败时按 forbidden 优先映射 limitation 缺口码，并如实表达空事件的保留期限制。
func finalizeK8sCollectionOutcome(result *aiapp.K8sWorkloadEventsResult, anyOK, anyForbidden bool) {
	if anyForbidden {
		result.Limitations = appendK8sLimitation(result.Limitations, evidence.GapCCERBACDenied)
	}
	deploymentOnlyNoted := false
	totalEvents := 0
	for _, section := range result.Workloads {
		if section.Status == "ok" {
			totalEvents += section.EventsTotal
		}
		if section.WorkloadKind != "Deployment" && !deploymentOnlyNoted {
			result.Limitations = appendK8sLimitation(result.Limitations, evidence.LimitationK8sRolloutDeploymentOnly)
			deploymentOnlyNoted = true
		}
	}
	if anyOK {
		result.Status = aiapp.EvidenceStatusOK
		result.Reason = ""
		if totalEvents == 0 {
			// 空事件既不能证实也不能证伪"无事发生"——保留期限制必须随证据表达。
			result.Limitations = appendK8sLimitation(result.Limitations, evidence.LimitationK8sEventsRetentionLimited)
		}
		return
	}
	if len(result.Workloads) > 0 {
		result.Reason = "all workload sections failed"
	}
}

func appendK8sLimitation(limitations []string, item string) []string {
	for _, existing := range limitations {
		if existing == item {
			return limitations
		}
	}
	return append(limitations, item)
}

// k8sReadErrorReason 把读取错误映射为稳定原因串；RBAC 拒绝用缺口码原值便于聚合。
func k8sReadErrorReason(err error) string {
	if errors.Is(err, huawei.ErrCCEKubeForbidden) {
		return evidence.GapCCERBACDenied
	}
	return "read_failed"
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
