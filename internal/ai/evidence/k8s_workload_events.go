package evidence

import "sort"

// K8s 工作负载事件/rollout 证据（证据完备性 design §6.4 change_events 的 K8s 侧切片）：
// 回答"告警前窗口内该工作负载有没有重启/崩溃/驱逐/发布/回滚"。
//
// 与 recent_changes（平台变更单，CMDB 持久事实）不同，K8s 事件是瞬态证据：
// 集群内保留期短（通常小时级），告警触发链与诊断链采集时都按"取到即保留"快照落库。
// 事件缺席不等于无事发生——可能是保留期已过，覆盖度与观测文案如实表达该限制。
//
// 归属判定是精确的 ownerReferences 链（与 Pod IP 清单同一逻辑），不按名称前缀猜测：
// 同名前缀工作负载（usage / usage-api）不会互相污染事件归属。
//
// 安全口径：事件 message 只保留截断首行（probe 详情可能携带冗长响应）；
// 不读 secrets/configmaps；镜像名属常规运维数据按资产口径处理。

const K8sWorkloadEventsSchemaV1 = "ai.k8s_workload_events.v1"

// 事件归属方式。
const (
	K8sEventAttributionWorkload   = "workload"   // 直接挂在工作负载对象（如 Deployment ScalingReplicaSet）
	K8sEventAttributionReplicaSet = "replicaset" // 挂在该工作负载的 ReplicaSet
	K8sEventAttributionPod        = "pod"        // 挂在该工作负载的 Pod
)

// 证据附带的 limitation 稳定标识。
const (
	// LimitationK8sEventsRetentionLimited 表示事件为空或稀少时无法区分"无事发生"与"保留期已过"。
	LimitationK8sEventsRetentionLimited = "k8s_events_retention_limited"
	// LimitationK8sRolloutDeploymentOnly 表示 revision 时间线只对 Deployment 类工作负载推导。
	LimitationK8sRolloutDeploymentOnly = "rollout_timeline_deployment_only"
	// LimitationK8sEventsTruncated 表示事件条数按预算截断。
	LimitationK8sEventsTruncated = "k8s_events_truncated"
)

// K8sWorkloadEventsScope 是一个待采集的工作负载范围：与日志/trace 范围同构，
// 但保留集群标识——K8s API 按集群寻址，集群资源 ID 来自 workload_resolution 证据。
type K8sWorkloadEventsScope struct {
	ClusterResourceID string `json:"cluster_resource_id"`
	Namespace         string `json:"namespace"`
	WorkloadKind      string `json:"workload_kind"`
	WorkloadName      string `json:"workload_name"`
	PodName           string `json:"pod_name,omitempty"` // 解析命中时的 Pod，供回放核对
}

// Label 返回该范围的稳定展示标签。
func (s K8sWorkloadEventsScope) Label() string {
	return s.Namespace + "/" + s.WorkloadKind + "/" + s.WorkloadName
}

// K8sWorkloadEvent 是一条归属到工作负载的事件（evidence 层形态）。
type K8sWorkloadEvent struct {
	Type          string `json:"type"` // Normal / Warning
	Reason        string `json:"reason"`
	Message       string `json:"message,omitempty"` // 截断首行
	InvolvedKind  string `json:"involved_kind"`
	InvolvedName  string `json:"involved_name"`
	Attribution   string `json:"attribution"` // workload / replicaset / pod
	Count         int32  `json:"count"`
	FirstSeenUnix int64  `json:"first_seen_unix,omitempty"`
	LastSeenUnix  int64  `json:"last_seen_unix,omitempty"`
}

// K8sRolloutRevision 是 rollout 时间线中的一个 revision（由 ReplicaSet 推导）。
type K8sRolloutRevision struct {
	ReplicaSetName string   `json:"replica_set_name"`
	Revision       string   `json:"revision,omitempty"`
	CreatedAtUnix  int64    `json:"created_at_unix,omitempty"`
	Desired        int32    `json:"desired"`
	Ready          int32    `json:"ready"`
	Active         bool     `json:"active"`    // 当前仍承载副本（desired>0）
	InWindow       bool     `json:"in_window"` // 创建时间落在查询窗口内（=窗口内发生的发布/回滚）
	Images         []string `json:"images,omitempty"`
}

// K8sContainerHealth 是容器级当前/上次终止状态摘要（崩溃根因定位）。
type K8sContainerHealth struct {
	Name                 string `json:"name"`
	Ready                bool   `json:"ready"`
	RestartCount         int32  `json:"restart_count"`
	WaitingReason        string `json:"waiting_reason,omitempty"`
	TerminatedReason     string `json:"terminated_reason,omitempty"`
	TerminatedExitCode   *int32 `json:"terminated_exit_code,omitempty"`
	LastTerminatedReason string `json:"last_terminated_reason,omitempty"`
	LastExitCode         *int32 `json:"last_exit_code,omitempty"`
	LastMessage          string `json:"last_message,omitempty"`
}

// K8sPodHealth 是 Pod 级当前健康视图（就绪/重启/容器状态）。
type K8sPodHealth struct {
	Name         string               `json:"name"`
	Phase        string               `json:"phase,omitempty"`
	Ready        bool                 `json:"ready"`
	RestartCount int32                `json:"restart_count"`
	NodeName     string               `json:"node_name,omitempty"`
	Containers   []K8sContainerHealth `json:"containers,omitempty"`
}

// K8sWorkloadEventsWorkload 是一个工作负载的采集分节：部分失败只影响本节。
type K8sWorkloadEventsWorkload struct {
	ClusterResourceID string               `json:"cluster_resource_id"`
	Namespace         string               `json:"namespace"`
	WorkloadKind      string               `json:"workload_kind"`
	WorkloadName      string               `json:"workload_name"`
	Status            string               `json:"status"` // ok / error / forbidden
	Reason            string               `json:"reason,omitempty"`
	EventsTotal       int                  `json:"events_total"` // 归属命中且窗口内的截断前条数
	Events            []K8sWorkloadEvent   `json:"events,omitempty"`
	Revisions         []K8sRolloutRevision `json:"revisions,omitempty"`
	Pods              []K8sPodHealth       `json:"pods,omitempty"`
}

// K8sWorkloadEventsQueryContext 记录本轮采集口径，供回放与事实说明。
type K8sWorkloadEventsQueryContext struct {
	Scopes        []K8sWorkloadEventsScope `json:"scopes"`
	WindowStart   int64                    `json:"window_start"`
	WindowEnd     int64                    `json:"window_end"`
	EventRowsRead int                      `json:"event_rows_read,omitempty"` // 归属判定前读取的命名空间事件总行数
}

// K8sWorkloadEventsResult 是 k8s_workload_events 类型的独立证据快照；
// 语义同其它维度证据：ok 且持久化成功才携带 evidence_id 进入诊断，失败只影响本证据。
type K8sWorkloadEventsResult struct {
	Status           string                         `json:"status"`
	Reason           string                         `json:"reason,omitempty"`
	EvidenceID       string                         `json:"evidence_id,omitempty"`
	SchemaVersion    string                         `json:"schema_version,omitempty"`
	Provider         string                         `json:"provider,omitempty"`
	AccountID        string                         `json:"account_id,omitempty"`
	TraceID          string                         `json:"trace_id,omitempty"`
	ResourceID       string                         `json:"resource_id,omitempty"`
	InstanceID       string                         `json:"instance_id,omitempty"`
	WindowStart      int64                          `json:"window_start,omitempty"`
	WindowEnd        int64                          `json:"window_end,omitempty"`
	CollectedAt      int64                          `json:"collected_at,omitempty"`
	SourceEvidenceID string                         `json:"source_evidence_id,omitempty"`
	CollectionSource string                         `json:"collection_source"`
	Truncated        bool                           `json:"truncated,omitempty"`
	Limitations      []string                       `json:"limitations,omitempty"`
	CollectionErrors []string                       `json:"collection_errors,omitempty"`
	Workloads        []K8sWorkloadEventsWorkload    `json:"workloads,omitempty"`
	Query            *K8sWorkloadEventsQueryContext `json:"query,omitempty"`
}

// ---- 归属与窗口推导（纯函数，采集与回放共用同一语义）----

// K8sPodWorkloadRef 是归属判定所需的 Pod 最小事实：名字与其 ownerReferences 解析出的工作负载。
type K8sPodWorkloadRef struct {
	Name         string
	Namespace    string
	WorkloadKind string
	WorkloadName string
	Phase        string
	Ready        bool
	RestartCount int32
	NodeName     string
	Containers   []K8sContainerHealth
}

// K8sReplicaSetRef 是归属与 rollout 推导所需的 ReplicaSet 最小事实。
type K8sReplicaSetRef struct {
	Name          string
	Namespace     string
	Deployment    string // 属主 Deployment（无属主为空）
	Revision      string
	CreatedAtUnix int64
	Desired       int32
	Ready         int32
	Images        []string
}

// K8sEventFacts 是经采集器映射后的事件最小事实（归属判定前）。
type K8sEventFacts struct {
	InvolvedKind  string
	InvolvedName  string
	Namespace     string
	Type          string
	Reason        string
	Message       string
	Count         int32
	FirstSeenUnix int64
	LastSeenUnix  int64
}

const (
	// K8sEventsPerWorkloadCap 单工作负载保留事件条数上限（Warning 优先，同权重按时间倒序）。
	K8sEventsPerWorkloadCap = 30
	// K8sRevisionsPerWorkloadCap rollout 时间线保留 revision 数上限。
	K8sRevisionsPerWorkloadCap = 10
	// K8sPodsPerWorkloadCap 单工作负载保留 Pod 健康状态条数上限（未就绪/重启优先，再按名称）。
	K8sPodsPerWorkloadCap = 20
	k8sRevisionImageCap   = 4
)

// BuildK8sWorkloadSection 对一个工作负载范围做事件归属与 rollout 推导。
// 归属规则（精确链，无名称猜测）：
//   - 事件挂在工作负载对象本身（kind+name 精确相等）→ workload
//   - 挂在属于该工作负载的 ReplicaSet（属主链命中）→ replicaset
//   - 挂在解析到该工作负载的 Pod（ownerReferences 链）→ pod
//
// 窗口语义：lastSeen>=windowStart 且 firstSeen<=windowEnd（与窗口有重叠即纳入）；
// 时间为空的事件无法判定重叠，保守纳入（保留期本身就短，宁可保留供模型判断）。
func BuildK8sWorkloadSection(
	scope K8sWorkloadEventsScope,
	pods []K8sPodWorkloadRef,
	replicaSets []K8sReplicaSetRef,
	events []K8sEventFacts,
	windowStart, windowEnd int64,
) K8sWorkloadEventsWorkload {
	section := K8sWorkloadEventsWorkload{
		ClusterResourceID: scope.ClusterResourceID,
		Namespace:         scope.Namespace,
		WorkloadKind:      scope.WorkloadKind,
		WorkloadName:      scope.WorkloadName,
		Status:            "ok",
	}
	podNames := map[string]bool{}
	var podHealth []K8sPodHealth
	for _, pod := range pods {
		if pod.Namespace == scope.Namespace && pod.WorkloadKind == scope.WorkloadKind && pod.WorkloadName == scope.WorkloadName {
			podNames[pod.Name] = true
			podHealth = append(podHealth, K8sPodHealth{
				Name: pod.Name, Phase: pod.Phase, Ready: pod.Ready, RestartCount: pod.RestartCount,
				NodeName: pod.NodeName, Containers: append([]K8sContainerHealth(nil), pod.Containers...),
			})
		}
	}
	sort.SliceStable(podHealth, func(i, j int) bool {
		pi, pj := podHealthPriority(podHealth[i]), podHealthPriority(podHealth[j])
		if pi != pj {
			return pi > pj
		}
		return podHealth[i].Name < podHealth[j].Name
	})
	if len(podHealth) > K8sPodsPerWorkloadCap {
		podHealth = podHealth[:K8sPodsPerWorkloadCap]
	}
	section.Pods = podHealth
	rsNames := map[string]bool{}
	var revisions []K8sRolloutRevision
	for _, rs := range replicaSets {
		if rs.Namespace != scope.Namespace || rs.Deployment == "" || rs.Deployment != scope.WorkloadName || scope.WorkloadKind != "Deployment" {
			continue
		}
		rsNames[rs.Name] = true
		revisions = append(revisions, buildK8sRevision(rs, windowStart, windowEnd))
	}
	for _, event := range events {
		if event.Namespace != scope.Namespace {
			continue
		}
		attribution := ""
		switch {
		case event.InvolvedKind == scope.WorkloadKind && event.InvolvedName == scope.WorkloadName:
			attribution = K8sEventAttributionWorkload
		case event.InvolvedKind == "ReplicaSet" && rsNames[event.InvolvedName]:
			attribution = K8sEventAttributionReplicaSet
		case event.InvolvedKind == "Pod" && podNames[event.InvolvedName]:
			attribution = K8sEventAttributionPod
		}
		if attribution == "" || !k8sEventOverlapsWindow(event, windowStart, windowEnd) {
			continue
		}
		section.Events = append(section.Events, K8sWorkloadEvent{
			Type: event.Type, Reason: event.Reason, Message: event.Message,
			InvolvedKind: event.InvolvedKind, InvolvedName: event.InvolvedName, Attribution: attribution,
			Count: event.Count, FirstSeenUnix: event.FirstSeenUnix, LastSeenUnix: event.LastSeenUnix,
		})
	}
	section.EventsTotal = len(section.Events)
	sort.SliceStable(section.Events, func(i, j int) bool {
		wi, wj := 0, 0
		if section.Events[i].Type == "Warning" {
			wi = 1
		}
		if section.Events[j].Type == "Warning" {
			wj = 1
		}
		if wi != wj {
			return wi > wj
		}
		return section.Events[i].LastSeenUnix > section.Events[j].LastSeenUnix
	})
	if len(section.Events) > K8sEventsPerWorkloadCap {
		section.Events = section.Events[:K8sEventsPerWorkloadCap]
	}
	sort.SliceStable(revisions, func(i, j int) bool {
		return revisions[i].CreatedAtUnix > revisions[j].CreatedAtUnix
	})
	if len(revisions) > K8sRevisionsPerWorkloadCap {
		revisions = revisions[:K8sRevisionsPerWorkloadCap]
	}
	section.Revisions = revisions
	return section
}

// buildK8sRevision 由 ReplicaSet 推导一个 revision 条目：创建时间在窗口内视为窗口内发布/回滚，
// desired>0 视为当前仍承载副本；回滚到旧 revision 会重新拉起旧 RS，因此 Active 与创建时间独立记录。
func buildK8sRevision(rs K8sReplicaSetRef, windowStart, windowEnd int64) K8sRolloutRevision {
	images := rs.Images
	if len(images) > k8sRevisionImageCap {
		images = images[:k8sRevisionImageCap]
	}
	return K8sRolloutRevision{
		ReplicaSetName: rs.Name, Revision: rs.Revision, CreatedAtUnix: rs.CreatedAtUnix,
		Desired: rs.Desired, Ready: rs.Ready,
		Active:   rs.Desired > 0,
		InWindow: rs.CreatedAtUnix >= windowStart && rs.CreatedAtUnix <= windowEnd,
		Images:   images,
	}
}

// podHealthPriority 让异常 Pod（未就绪/重启/等待中/有非零退出码）优先进入证据，
// 健康 Pod 在预算不足时可被裁掉而不丢关键诊断信号。
func podHealthPriority(pod K8sPodHealth) int {
	score := 0
	if !pod.Ready {
		score += 4
	}
	if pod.RestartCount > 0 {
		score += 2
	}
	for _, container := range pod.Containers {
		if container.WaitingReason != "" {
			score += 3
		}
		if container.LastExitCode != nil && *container.LastExitCode != 0 {
			score += 2
		}
		if container.TerminatedExitCode != nil && *container.TerminatedExitCode != 0 {
			score += 1
		}
	}
	return score
}

// k8sEventOverlapsWindow 事件与窗口有重叠即纳入；时间为空无法判定时保守纳入。
func k8sEventOverlapsWindow(event K8sEventFacts, windowStart, windowEnd int64) bool {
	if event.LastSeenUnix == 0 && event.FirstSeenUnix == 0 {
		return true
	}
	if event.LastSeenUnix != 0 && event.LastSeenUnix < windowStart {
		return false
	}
	if event.FirstSeenUnix != 0 && event.FirstSeenUnix > windowEnd {
		return false
	}
	return true
}
