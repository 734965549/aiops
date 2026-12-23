package evidence

// ResourceHealthFinding 是通用“资源健康/存在性/用途”事实的统一视图。
// 任意资源类证据（ELB 后端健康、未来的 ECS/RDS/CCE/DCS/DMS/EVS 等探针）只要实现
// ResourceHealthSource，即可被通用诊断事实层拾取，不需要为每个告警场景单独写装配代码。
// 目标：任何告警都必须能回答“是哪个资源、是否仍存在、是否健康/为什么、用途是什么”。
type ResourceHealthFinding struct {
	ResourceID          string `json:"resource_id,omitempty"`
	CloudResourceID     string `json:"cloud_resource_id,omitempty"`
	Name                string `json:"name,omitempty"`
	ResourceType        string `json:"resource_type,omitempty"`
	Region              string `json:"region,omitempty"`
	IntegrationAccountID string `json:"integration_account_id,omitempty"`
	ApplicationID       string `json:"application_id,omitempty"`
	ApplicationName     string `json:"application_name,omitempty"`
	Purpose             string `json:"purpose,omitempty"`
	// Existence：active（仍存在）/ stale（可能已下线或移除）/ missing（未登记或未找到）。
	Existence string `json:"existence,omitempty"`
	// Health：healthy / unhealthy / unknown。
	Health       string `json:"health,omitempty"`
	StatusReason string `json:"status_reason,omitempty"`
	Summary      string `json:"summary"`
	Pointer      string `json:"pointer,omitempty"`
}

// ResourceHealthSource 由携带资源健康信息的证据 payload 实现；
// 诊断事实层对全部证据信封做统一类型断言，贡献通用资源事实。
type ResourceHealthSource interface {
	ResourceHealthFindings() []ResourceHealthFinding
}
