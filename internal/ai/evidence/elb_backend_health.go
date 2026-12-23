package evidence

// ELB 后端主机组健康明细证据（ai.elb_backend_health.v1）。
// 数据来自云侧 ELB 只读 OpenAPI（listener/pool/member operating_status + reason），
// 并经 CMDB 补齐 member 对应 ECS 的存在性、名称、私有 IP、CCE 集群归属与资源组用途。
// 目标：回答“哪台后端异常、资源是否还存在、当前状态与用途是什么”，避免只停留在
// “异常原因仍需后端证据确认”的泛化表述。
const ELBBackendHealthSchemaV1 = "ai.elb_backend_health.v1"

type ELBBackendHealthResult struct {
	SchemaVersion    string                   `json:"schema_version,omitempty"`
	EvidenceID       string                   `json:"evidence_id,omitempty"`
	TraceID          string                   `json:"trace_id,omitempty"`
	Status           string                   `json:"status"`
	Reason           string                   `json:"reason,omitempty"`
	CollectedAt      int64                    `json:"collected_at,omitempty"`
	ResourceID       string                   `json:"resource_id,omitempty"`
	CloudResourceID  string                   `json:"cloud_resource_id,omitempty"`
	LoadBalancerName string                   `json:"load_balancer_name,omitempty"`
	PoolID           string                   `json:"pool_id,omitempty"`
	PoolName         string                   `json:"pool_name,omitempty"`
	PoolProtocol     string                   `json:"pool_protocol,omitempty"`
	PoolAlgorithm    string                   `json:"pool_algorithm,omitempty"`
	PoolDescription  string                   `json:"pool_description,omitempty"`
	ListenerID       string                   `json:"listener_id,omitempty"`
	ListenerName     string                   `json:"listener_name,omitempty"`
	ListenerProtocol string                   `json:"listener_protocol,omitempty"`
	ListenerPort     int32                    `json:"listener_port,omitempty"`
	ClusterID        string                   `json:"cluster_id,omitempty"`
	ServiceID        string                   `json:"service_id,omitempty"`
	K8sNamespace     string                   `json:"k8s_namespace,omitempty"`
	K8sService       string                   `json:"k8s_service,omitempty"`
	Backends         []ELBBackendHealthMember `json:"backends"`
	HealthyCount     int                      `json:"healthy_count"`
	UnhealthyCount   int                      `json:"unhealthy_count"`
	NoMonitorCount   int                      `json:"no_monitor_count"`
	UnknownCount     int                      `json:"unknown_count"`
	Truncated        bool                     `json:"truncated,omitempty"`
	Limitations      []string                 `json:"limitations,omitempty"`
}

type ELBBackendHealthMember struct {
	MemberID            string `json:"member_id,omitempty"`
	Name                string `json:"name,omitempty"`
	Address             string `json:"address,omitempty"`
	ProtocolPort        int32  `json:"protocol_port,omitempty"`
	InstanceID          string `json:"instance_id,omitempty"`
	MemberType          string `json:"member_type,omitempty"`
	OperatingStatus     string `json:"operating_status,omitempty"`
	ReasonCode          string `json:"reason_code,omitempty"`
	ExpectedResponse    string `json:"expected_response,omitempty"`
	HealthcheckResponse string `json:"healthcheck_response,omitempty"`
	ListenerID          string `json:"listener_id,omitempty"`
	UpdatedAt           string `json:"updated_at,omitempty"`
	Healthy             bool   `json:"healthy"`
	ResourceID          string `json:"resource_id,omitempty"`
	ResourceName        string `json:"resource_name,omitempty"`
	ResourceType        string `json:"resource_type,omitempty"`
	ResourceStatus      string `json:"resource_status,omitempty"`
	PrivateIP           string `json:"private_ip,omitempty"`
	ResourceGroupName   string `json:"resource_group_name,omitempty"`
	ClusterID           string `json:"cluster_id,omitempty"`
	ClusterName         string `json:"cluster_name,omitempty"`
}
