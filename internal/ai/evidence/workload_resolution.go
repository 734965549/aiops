package evidence

// 客户端工作负载解析证据（证据完备性 design §5/§6.4，P1-2）：把数据库会话的客户端连接来源
// 解析到“集群/命名空间/工作负载”，由网络与编排层事实得出（Pod IP 时间版本、CCE 节点、ECS 私网 IP），
// 不依赖客户端自报的 application_name。
//
// 硬约束：完整客户端 IP 只存在于采集内存阶段；本证据只含 /24 脱敏网段、分类结果与解析结论。

const WorkloadResolutionEvidenceSchemaV1 = "ai.workload_resolution.v1"

// 解析方法。
const (
	WorkloadMethodPodIPTimeVersion = "pod_ip_time_version"
	WorkloadMethodCCENode          = "cce_node_resource"
	WorkloadMethodECSPrivateIP     = "ecs_private_ip"
	WorkloadMethodNone             = "none"
)

// 归属粒度：workload 最细；node 只能证明来自该节点；resource 是非容器 ECS 资源；none 未解析。
const (
	WorkloadGranularityWorkload = "workload"
	WorkloadGranularityNode     = "node"
	WorkloadGranularityResource = "resource"
	WorkloadGranularityNone     = "none"
)

// 自报名与平台观测服务名的比对结论（design §5.4，P1-3）。
const (
	ServiceBindingConsistent   = "consistent"
	ServiceBindingInconsistent = "inconsistent"
	ServiceBindingNoSelfReport = "no_self_report"
	// ServiceBindingUnverified 表示平台没有该工作负载的服务名绑定，无法比对
	// （k8sattributes 缺失/扫描未启用/该工作负载无遥测）。
	ServiceBindingUnverified = "unverified"
)

// 解析附带的 limitation 稳定标识。
const (
	LimitationPodInventoryNotCollected = "pod_inventory_not_collected"
	LimitationPodNotInInventory        = "pod_not_in_inventory"
	LimitationPodIPAmbiguous           = "pod_ip_ambiguous"
	LimitationClusterNetworkMissing    = "cluster_network_unavailable"
	LimitationInventoryRefreshFailed   = "pod_inventory_refresh_failed"
	LimitationInventoryForbidden       = GapCCERBACDenied
	LimitationNodePrivateIPMissing     = GapSyncModeCESNoPrivateIP
	// LimitationNoServiceBinding 表示该工作负载没有平台观测的 service.name 绑定可查。
	LimitationNoServiceBinding = "no_service_binding_for_workload"
	// LimitationServiceBindingClusterUnverified 表示绑定未限定到本集群，按低置信处理。
	LimitationServiceBindingClusterUnverified = "service_binding_cluster_unverified"
)

// WorkloadResolution 是一个 pid 的连接来源解析结果。
type WorkloadResolution struct {
	PID int32 `json:"pid"`
	// ClientNetwork 是客户端地址的 /24（IPv6 为 /64）脱敏网段，不含完整 IP。
	ClientNetwork string `json:"client_network,omitempty"`
	IPClass       string `json:"ip_class"`
	Method        string `json:"method"`
	Granularity   string `json:"granularity"`
	// TrustLevel 是该归属结论的可信级别：网络/编排层精确命中为 T3；未解析为空。
	TrustLevel string `json:"trust_level,omitempty"`
	Ambiguous  bool   `json:"ambiguous,omitempty"`
	// MatchedAt 是匹配所用的时间锚点（Unix 秒，事务开启或最早采样）。
	MatchedAt         int64  `json:"matched_at,omitempty"`
	ClusterResourceID string `json:"cluster_resource_id,omitempty"`
	ClusterName       string `json:"cluster_name,omitempty"`
	ClusterMode       string `json:"cluster_mode,omitempty"`
	Namespace         string `json:"namespace,omitempty"`
	WorkloadKind      string `json:"workload_kind,omitempty"`
	WorkloadName      string `json:"workload_name,omitempty"`
	PodName           string `json:"pod_name,omitempty"`
	NodeName          string `json:"node_name,omitempty"`
	OwnerResourceID   string `json:"owner_resource_id,omitempty"`
	// 以下为 P1-3 字段：客户端自报名、平台经 k8sattributes 观测到的该工作负载对应服务名，及二者比对结论。
	// 自报名只用于比对展示，不作为身份依据。
	SelfReportedName         string   `json:"self_reported_name,omitempty"`
	BoundServices            []string `json:"bound_services,omitempty"`
	ServiceBindingComparison string   `json:"service_binding_comparison,omitempty"`
	GapCode                  string   `json:"gap_code,omitempty"`
	Limitations              []string `json:"limitations,omitempty"`
}

// WorkloadResolveClient 是一个待解析的连接来源。IP 是完整客户端地址，仅内存使用，绝不落库/落日志。
type WorkloadResolveClient struct {
	PID           int32
	IP            string
	ClientNetwork string
	AtUnix        int64
	// AppName 是会话自报的 application_name（仅用于与平台观测的服务名比对，不作为身份依据）。
	AppName string
}

// WorkloadResolveQuery 限定账号与区域；实现方只在该账号范围内匹配资源与 Pod。
type WorkloadResolveQuery struct {
	AccountID string
	Region    string
	Clients   []WorkloadResolveClient
}

// WorkloadResolutionEvidenceResult 是 workload_resolution 类型的独立证据快照。
type WorkloadResolutionEvidenceResult struct {
	Status           string               `json:"status"`
	Reason           string               `json:"reason,omitempty"`
	EvidenceID       string               `json:"evidence_id,omitempty"`
	SchemaVersion    string               `json:"schema_version,omitempty"`
	Provider         string               `json:"provider,omitempty"`
	TraceID          string               `json:"trace_id,omitempty"`
	ResourceID       string               `json:"resource_id,omitempty"`
	InstanceID       string               `json:"instance_id,omitempty"`
	WindowStart      int64                `json:"window_start,omitempty"`
	WindowEnd        int64                `json:"window_end,omitempty"`
	CollectedAt      int64                `json:"collected_at,omitempty"`
	SourceEvidenceID string               `json:"source_evidence_id,omitempty"`
	CollectionSource string               `json:"collection_source"`
	OriginalCount    int                  `json:"original_count"`
	RetainedCount    int                  `json:"retained_count"`
	Truncated        bool                 `json:"truncated,omitempty"`
	Limitations      []string             `json:"limitations,omitempty"`
	CollectionErrors []string             `json:"collection_errors,omitempty"`
	Resolutions      []WorkloadResolution `json:"resolutions,omitempty"`
	// InventoryObservedAt 是 Pod IP 清单最近一次观测时间（Unix 秒）；0 表示清单未观测过。
	InventoryObservedAt int64 `json:"inventory_observed_at,omitempty"`
}

// BestResolution 返回最优解析：粒度越细越优先（workload > node > resource），同粒度保持输入顺序。
// 歧义或未解析的结果不会被选中。
func (r *WorkloadResolutionEvidenceResult) BestResolution() (WorkloadResolution, bool) {
	if r == nil || r.Status != EvidenceStatusOK {
		return WorkloadResolution{}, false
	}
	rank := func(item WorkloadResolution) int {
		if item.Ambiguous {
			return 0
		}
		switch item.Granularity {
		case WorkloadGranularityWorkload:
			return 3
		case WorkloadGranularityNode:
			return 2
		case WorkloadGranularityResource:
			return 1
		}
		return 0
	}
	best, bestRank := WorkloadResolution{}, 0
	for _, item := range r.Resolutions {
		if current := rank(item); current > bestRank {
			best, bestRank = item, current
		}
	}
	return best, bestRank > 0
}

// WorkloadResolvedAtWorkloadLevel 判断是否至少有一个 pid 解析到无歧义的工作负载（应用原因必需组的身份链条件）。
func (r *WorkloadResolutionEvidenceResult) WorkloadResolvedAtWorkloadLevel() bool {
	best, ok := r.BestResolution()
	return ok && best.Granularity == WorkloadGranularityWorkload
}
