package domain

import "time"

// MediumType 执行介体类型。
type MediumType string

const (
	MediumJumpbox     MediumType = "jumpbox"
	MediumTargetHost  MediumType = "target_host"
	MediumK8sPod      MediumType = "kubernetes_pod"
	MediumCloudRunCmd MediumType = "cloud_run_command"
	MediumDBReadonly  MediumType = "database_readonly"
)

func (m MediumType) IsValid() bool {
	switch m {
	case MediumJumpbox, MediumTargetHost, MediumK8sPod, MediumCloudRunCmd, MediumDBReadonly:
		return true
	default:
		return false
	}
}

// MediumHealthStatus 介体健康状态。
type MediumHealthStatus string

const (
	MediumHealthUnknown MediumHealthStatus = "unknown"
	MediumHealthOnline  MediumHealthStatus = "online"
	MediumHealthOffline MediumHealthStatus = "offline"
)

// ExecutionMedium 执行介体。
type ExecutionMedium struct {
	MediumID          string
	Name              string
	MediumType        MediumType
	Environment       string
	Region            string
	NetworkZone       string
	// IntegrationAccountID 为 cloud_run_command 介体绑定的 integration 云账号（批次 9）；
	// 其他介体类型恒空。平台直连 worker 据此解 AK/SK 调厂商 API。
	IntegrationAccountID string
	Capabilities      []string
	AllowedCommandIDs []string
	MaxRiskLevel      RiskLevel
	Enabled           bool
	HealthStatus      MediumHealthStatus
	Description       string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}
