package domain

import (
	"context"
	"time"
)

const (
	ServiceIdentityAutomationManualRequired = "manual_required"
	ServiceIdentityAutomationRejected       = "rejected"
	ServiceIdentityAutomationRegisterFailed = "register_failed"
	ServiceIdentityAutomationAutoRegistered = "auto_registered"
	ServiceIdentityAutomationRolledBack     = "rolled_back"
	ServiceIdentityAutomationRollbackFailed = "rollback_failed"
)

// ServiceIdentityAutomationBatch 记录一次双模型判定和自动登记产物；不暴露数据库自增 ID。
type ServiceIdentityAutomationBatch struct {
	ID              string
	IdentityID      string
	IdentityName    string
	Status          string
	DecisionPayload map[string]any
	ApplicationID   string
	ResourceID      string
	ErrorMessage    string
	CreatedBy       string
	RolledBackBy    string
	RolledBackAt    *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type ServiceIdentityAutomationBatchRepository interface {
	Create(ctx context.Context, batch *ServiceIdentityAutomationBatch) error
	GetByID(ctx context.Context, batchID string) (*ServiceIdentityAutomationBatch, error)
	Update(ctx context.Context, batch *ServiceIdentityAutomationBatch) error
	List(ctx context.Context, limit, offset int) ([]ServiceIdentityAutomationBatch, int64, error)
	// GetLatestByIdentity 返回该身份最近一次判定批次；无批次时返回 ErrNotFound。
	GetLatestByIdentity(ctx context.Context, identityID string) (*ServiceIdentityAutomationBatch, error)
}
