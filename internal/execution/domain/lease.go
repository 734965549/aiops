package domain

import "time"

// LeaseStatus 租约状态。
type LeaseStatus string

const (
	LeaseActive   LeaseStatus = "active"
	LeaseReleased LeaseStatus = "released"
	LeaseExpired  LeaseStatus = "expired"
)

// ExecutionLease 执行租约。
type ExecutionLease struct {
	LeaseID    string
	TaskID     string
	StepID     string
	AgentID    string
	MediumID   string
	Status     LeaseStatus
	ExpiresAt  time.Time
	ReleasedAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// LogStreamEntry 执行日志流条目。
type LogStreamEntry struct {
	LogID    string
	LeaseID  string
	TaskID   string
	StepID   string
	AgentID  string
	Stream   string
	Sequence int
	// Attempt 日志所属步骤执行轮次（批次 L5d 重试）；0 视同 1（历史行）。
	Attempt    int
	Content    string
	Truncated  bool
	Redacted   bool
	ObservedAt time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}
