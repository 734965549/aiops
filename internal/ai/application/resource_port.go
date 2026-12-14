package application

import "context"

// AssetContext 是 AI 分析所需的资产/云资源脱敏快照。
// Labels 只用于服务端推导 CES namespace 与主维度，不整体进入模型输入。
type AssetContext struct {
	ResourceID        string            `json:"resource_id"`
	Name              string            `json:"name,omitempty"`
	ApplicationID     string            `json:"application_id,omitempty"`
	ResourceType      string            `json:"resource_type,omitempty"`
	CloudResourceType string            `json:"cloud_resource_type,omitempty"`
	CloudResourceID   string            `json:"cloud_resource_id,omitempty"`
	Region            string            `json:"region,omitempty"`
	AccountID         string            `json:"account_id,omitempty"`
	// Source/Verified/VerificationSource 是资产可信度标注：
	// identity_registration 来源且未验证的资源，名称只是客户端自报，模型引用时必须如实标注。
	Source             string            `json:"source,omitempty"`
	Verified           bool              `json:"verified"`
	VerificationSource string            `json:"verification_source,omitempty"`
	Labels             map[string]string `json:"-"`
}

// CloudSelector 返回资源对应的 CES namespace 与主维度，用于指标查询与规则查询推导。
func (c *AssetContext) CloudSelector() (namespace, dimensionName, dimensionValue string) {
	selector := deriveResourceCloudSelector(c)
	return selector.Namespace, selector.DimensionName, selector.DimensionValue
}

// AssetReader 按资源标识读取分析所需的资源上下文。
// 实现方负责资源对象级数据范围校验，拒绝时返回 PERMISSION_DENIED。
type AssetReader interface {
	GetForAnalysis(ctx context.Context, userID, resourceID string) (*AssetContext, error)
}

// ResourceQuery 是一次云同步资源发现请求（provider 无关）。
type ResourceQuery struct {
	AccountID    string
	ResourceType string
	Region       string
	Keyword      string
	Limit        int
}

// ResourceSummary 是注入对话观测的云资源摘要。
// Labels 仅用于服务端推导 namespace/主维度，json:"-" 保证不进入模型输入。
type ResourceSummary struct {
	ResourceID        string `json:"resource_id"`
	Name              string `json:"name,omitempty"`
	CloudResourceType string `json:"cloud_resource_type,omitempty"`
	CloudResourceID   string `json:"cloud_resource_id,omitempty"`
	Region            string `json:"region,omitempty"`
	AccountID         string `json:"account_id,omitempty"`
	Namespace         string `json:"namespace,omitempty"`
	DimensionName     string `json:"dimension_name,omitempty"`
	DimensionValue    string `json:"dimension_value,omitempty"`
	// Engine 是数据库等资源的引擎类型（mysql/postgresql/sqlserver），用于规则体检按引擎匹配实例。
	Engine string            `json:"engine,omitempty"`
	Labels map[string]string `json:"-"`
}

// ResourceListResult 是资源发现结果；status 非 ok 时 Resources 为空且 Reason 说明原因。
type ResourceListResult struct {
	Status    string            `json:"status"`
	Reason    string            `json:"reason,omitempty"`
	Resources []ResourceSummary `json:"resources,omitempty"`
}

// ResourceDiscoveryPort 按账号发现云同步资源，由 infrastructure/asset 适配。
// 实现方负责账号解析与数据范围校验：业务失败以 Result.Status 表达。
type ResourceDiscoveryPort interface {
	List(ctx context.Context, userID string, q ResourceQuery) (*ResourceListResult, error)
}

// AssetDetailQuery 是 assets.get 的查询请求（批次 J5a）：asset_id 精确或 keyword 模糊二选一。
type AssetDetailQuery struct {
	AssetID string
	Keyword string
	Limit   int
}

// AssetDetail 是注入对话观测的 CMDB 资产/应用脱敏详情。
// 不携带 labels 原文（与 resource.analyze 同一边界）。
type AssetDetail struct {
	AssetType       string   `json:"asset_type"` // application / resource
	AssetID         string   `json:"asset_id"`
	Name            string   `json:"name,omitempty"`
	Environment     string   `json:"environment,omitempty"`
	Namespace       string   `json:"namespace,omitempty"`
	Description     string   `json:"description,omitempty"`
	Origin          string   `json:"origin,omitempty"`
	ServiceNames    []string `json:"observability_service_names,omitempty"`
	ResourceCount   int      `json:"resource_count,omitempty"`
	ResourceType    string   `json:"resource_type,omitempty"`
	ApplicationID   string   `json:"application_id,omitempty"`
	ApplicationName string   `json:"application_name,omitempty"`
	Source          string   `json:"source,omitempty"`
	Verified        bool     `json:"verified"`
	VerifySource    string   `json:"verification_source,omitempty"`
	TrustLevel      string   `json:"trust_level,omitempty"`
	CloudType       string   `json:"cloud_resource_type,omitempty"`
	CloudID         string   `json:"cloud_resource_id,omitempty"`
	Region          string   `json:"region,omitempty"`
	AccountID       string   `json:"integration_account_id,omitempty"`
	SyncStatus      string   `json:"sync_status,omitempty"`
}

// AssetDetailResult 是 assets.get 结果；status 非 ok 时 Reason 说明原因。
type AssetDetailResult struct {
	Status  string        `json:"status"`
	Reason  string        `json:"reason,omitempty"`
	Assets  []AssetDetail `json:"assets,omitempty"`
}

// AssetDetailPort 读取 CMDB 资产/应用详情（批次 J5a）。
// 实现方负责对象级数据范围校验；业务失败以 Result.Status 表达。
type AssetDetailPort interface {
	Get(ctx context.Context, userID string, q AssetDetailQuery) (*AssetDetailResult, error)
}

// SetAssetDetails 注入资产详情读取能力；nil 表示关闭 assets.get 工具。
func (s *ChatService) SetAssetDetails(port AssetDetailPort) {
	if s == nil {
		return
	}
	s.assetDetails = port
}

// SetChangeList 注入变更浏览能力（批次 J5b）；nil 表示关闭 changes.list 工具。
func (s *ChatService) SetChangeList(port ChangeListPort) {
	if s == nil {
		return
	}
	s.changeList = port
}

// SetLogSearch 注入日志检索能力（批次 J5c）；nil 表示关闭 logs.search 工具。
func (s *ChatService) SetLogSearch(port LogSearchPort) {
	if s == nil {
		return
	}
	s.logSearch = port
}

// SetTraceSearch 注入链路检索能力（批次 J5d）；nil 表示关闭 traces.search 工具。
func (s *ChatService) SetTraceSearch(port TraceSearchPort) {
	if s == nil {
		return
	}
	s.traceSearch = port
}

// SetTopologyGet 注入拓扑读取能力（批次 J5d）；nil 表示关闭 topology.get 工具。
func (s *ChatService) SetTopologyGet(port TopologyGetPort) {
	if s == nil {
		return
	}
	s.topologyGet = port
}

// SetAssets 注入资源上下文读取能力；nil 表示关闭 resource.analyze 工具。
func (s *ChatService) SetAssets(assets AssetReader) {
	if s == nil {
		return
	}
	s.assets = assets
}

// SetResources 注入资源发现能力；nil 表示关闭 resources.list 工具。
func (s *ChatService) SetResources(resources ResourceDiscoveryPort) {
	if s == nil {
		return
	}
	s.resources = resources
}
