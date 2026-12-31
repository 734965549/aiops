package domain

import (
	"errors"
	"strings"
	"time"
)

// 发版事件领域模型（ops/change-contract.md §7，步骤 12.2）。
// 发版事件只记录事实，不需要审批，可用 ChangeID 关联变更单。

var (
	ErrInvalidReleaseEvent  = errors.New("invalid release event")
	ErrReleaseEventNotFound = errors.New("release event not found")
	ErrReleaseEventExists   = errors.New("release event already exists")
)

const (
	ReleaseEventSourceCCE    = "cce"
	ReleaseEventSourceManual = "manual"
)

// ReleaseKind 发版事件类型。
type ReleaseKind string

const (
	ReleaseKindRelease  ReleaseKind = "release"  // 换了镜像
	ReleaseKindRollback ReleaseKind = "rollback" // 切回旧版本
	ReleaseKindRestart  ReleaseKind = "restart"  // 镜像没变只是重启
	ReleaseKindConfig   ReleaseKind = "config"   // 只改了配置
)

func (k ReleaseKind) IsValid() bool {
	switch k {
	case ReleaseKindRelease, ReleaseKindRollback, ReleaseKindRestart, ReleaseKindConfig:
		return true
	}
	return false
}

// ReleaseStatus 发版事件状态，只能前进：running -> success|failed|canceled，终态不可变。
type ReleaseStatus string

const (
	ReleaseStatusRunning  ReleaseStatus = "running"
	ReleaseStatusSuccess  ReleaseStatus = "success"
	ReleaseStatusFailed   ReleaseStatus = "failed"
	ReleaseStatusCanceled ReleaseStatus = "canceled"
)

func (s ReleaseStatus) IsValid() bool {
	switch s {
	case ReleaseStatusRunning, ReleaseStatusSuccess, ReleaseStatusFailed, ReleaseStatusCanceled:
		return true
	}
	return false
}

func (s ReleaseStatus) IsTerminal() bool {
	return s == ReleaseStatusSuccess || s == ReleaseStatusFailed || s == ReleaseStatusCanceled
}

// ReleaseStatusCanAdvance 报告 from -> to 是否为允许的前进（相同状态视为无变化，允许幂等写入）。
func ReleaseStatusCanAdvance(from, to ReleaseStatus) bool {
	if from == to {
		return true
	}
	switch from {
	case ReleaseStatusRunning:
		return to == ReleaseStatusSuccess || to == ReleaseStatusFailed || to == ReleaseStatusCanceled
	}
	return false
}

// ReleaseOrigin 发版事件来源渠道。
type ReleaseOrigin string

const (
	ReleaseOriginCCE      ReleaseOrigin = "cce"
	ReleaseOriginCodeArts ReleaseOrigin = "codearts"
	ReleaseOriginWebhook  ReleaseOrigin = "webhook"
	ReleaseOriginManual   ReleaseOrigin = "manual"
)

func (o ReleaseOrigin) IsValid() bool {
	switch o {
	case ReleaseOriginCCE, ReleaseOriginCodeArts, ReleaseOriginWebhook, ReleaseOriginManual:
		return true
	}
	return false
}

// ReleaseEvent 发版事件（事实记录）。
type ReleaseEvent struct {
	EventID       string        `json:"event_id"`
	SourceID      string        `json:"source_id"`
	ExternalID    string        `json:"external_id"`
	ApplicationID string        `json:"application_id"`
	ServiceName   string        `json:"service_name"`
	Environment   string        `json:"environment"`
	ClusterID     string        `json:"cluster_id"`
	Namespace     string        `json:"namespace"`
	WorkloadKind  string        `json:"workload_kind"`
	WorkloadName  string        `json:"workload_name"`
	ImagesBefore  []string      `json:"images_before"`
	ImagesAfter   []string      `json:"images_after"`
	Kind          ReleaseKind   `json:"kind"`
	StartedAt     time.Time     `json:"started_at"`
	FinishedAt    *time.Time    `json:"finished_at"`
	Status        ReleaseStatus `json:"status"`
	OperatorName  string        `json:"operator_name"`
	CommitID      string        `json:"commit_id"`
	ChangeURL     string        `json:"change_url"`
	ChangeID      string        `json:"change_id"`
	Origin        ReleaseOrigin `json:"origin"`
	CreatedAt     time.Time     `json:"created_at"`
	UpdatedAt     time.Time     `json:"updated_at"`
}

// Validate 校验必填字段与枚举合法性。手工补录与采集落库前都必须通过。
func (e *ReleaseEvent) Validate() error {
	if e == nil {
		return ErrInvalidReleaseEvent
	}
	e.EventID = strings.TrimSpace(e.EventID)
	e.SourceID = strings.TrimSpace(e.SourceID)
	e.ExternalID = strings.TrimSpace(e.ExternalID)
	e.ServiceName = strings.TrimSpace(e.ServiceName)
	if e.EventID == "" || e.SourceID == "" || e.ExternalID == "" {
		return ErrInvalidReleaseEvent
	}
	if e.ServiceName == "" || len([]rune(e.ServiceName)) > 253 {
		return ErrInvalidReleaseEvent
	}
	if !e.Kind.IsValid() || !e.Status.IsValid() || !e.Origin.IsValid() {
		return ErrInvalidReleaseEvent
	}
	if e.StartedAt.IsZero() {
		return ErrInvalidReleaseEvent
	}
	if e.FinishedAt != nil && e.FinishedAt.Before(e.StartedAt) {
		return ErrInvalidReleaseEvent
	}
	return nil
}

// ReleaseWorkloadState 采集器保存的当前生效工作负载状态。
// 用于识别回滚（活跃 revision 从新切到旧）与 StatefulSet/DaemonSet 无历史回补时的逐轮镜像比对。
type ReleaseWorkloadState struct {
	IntegrationAccountID string    `json:"integration_account_id"`
	Region               string    `json:"region"`
	CloudClusterID       string    `json:"cloud_cluster_id"`
	Namespace            string    `json:"namespace"`
	WorkloadKind         string    `json:"workload_kind"`
	WorkloadName         string    `json:"workload_name"`
	ActiveRevision       string    `json:"active_revision"`
	ActiveReplicaSet     string    `json:"active_replicaset"`
	Images               []string  `json:"images"`
	ImageDigests         []string  `json:"image_digests"`
	ObservedAt           time.Time `json:"observed_at"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}
