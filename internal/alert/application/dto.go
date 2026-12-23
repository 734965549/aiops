package application

import (
	"time"

	"github.com/734965549/aiops/internal/alert/domain"
)

// AlertDTO 对外 API 告警对象，字段与 ops/alert-contract.md §5.1 对齐；时间为 Unix 秒。
type AlertDTO struct {
	ID              string            `json:"id"`
	ExternalID      string            `json:"external_id,omitempty"`
	Source          string            `json:"source"`
	SourceID        string            `json:"source_id,omitempty"`
	SourceName      string            `json:"source_name,omitempty"`
	Fingerprint     string            `json:"fingerprint"`
	DedupKey        string            `json:"dedup_key"`
	Name            string            `json:"name"`
	Summary         string            `json:"summary,omitempty"`
	Description     string            `json:"description,omitempty"`
	Severity        string            `json:"severity"`
	Status          string            `json:"status"`
	RuleID          string            `json:"rule_id,omitempty"`
	RuleName        string            `json:"rule_name,omitempty"`
	BusinessLine    string            `json:"business_line,omitempty"`
	Environment     string            `json:"environment,omitempty"`
	ApplicationID   string            `json:"application_id,omitempty"`
	ApplicationName string            `json:"application_name,omitempty"`
	ResourceID      string            `json:"resource_id,omitempty"`
	ResourceType    string            `json:"resource_type,omitempty"`
	ResourceName    string            `json:"resource_name,omitempty"`
	OwnerUserID     string            `json:"owner_user_id,omitempty"`
	AssigneeUserID  string            `json:"assignee_user_id,omitempty"`
	Labels          map[string]string `json:"labels"`
	Annotations     map[string]string `json:"annotations"`
	OccurrenceCount int               `json:"occurrence_count"`
	FirstSeenAt     int64             `json:"first_seen_at"`
	LastSeenAt      int64             `json:"last_seen_at"`
	RecoveredAt     *int64            `json:"recovered_at,omitempty"`
	AcknowledgedAt  *int64            `json:"acknowledged_at,omitempty"`
	ClosedAt        *int64            `json:"closed_at,omitempty"`
	SilencedUntil   *int64            `json:"silenced_until,omitempty"`
	CreatedAt       int64             `json:"created_at"`
	UpdatedAt       int64             `json:"updated_at"`
}

// AlertEventDTO 时间线事件。
type AlertEventDTO struct {
	ID        string         `json:"id"`
	AlertID   string         `json:"alert_id"`
	EventType string         `json:"event_type"`
	ActorType string         `json:"actor_type"`
	ActorID   string         `json:"actor_id,omitempty"`
	ActorName string         `json:"actor_name,omitempty"`
	Message   string         `json:"message,omitempty"`
	Payload   map[string]any `json:"payload"`
	CreatedAt int64          `json:"created_at"`
}

// AlertDetailDTO 告警详情。
// events 默认只返回最近 N 条（见 event_limit），events_total/events_truncated 供前端提示历史被截断。
type AlertDetailDTO struct {
	Alert           AlertDTO        `json:"alert"`
	Events          []AlertEventDTO `json:"events"`
	EventsTotal     int64           `json:"events_total"`
	EventsTruncated bool            `json:"events_truncated"`
	EventLimit      int             `json:"event_limit"`
	Related         map[string]any  `json:"related"`
}

// AlertSourceDTO 接入源（不含明文密钥）。
type AlertSourceDTO struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Type           string         `json:"type"`
	Enabled        bool           `json:"enabled"`
	SecretMasked   string         `json:"secret_masked,omitempty"`
	Environment    string         `json:"environment,omitempty"`
	BusinessLine   string         `json:"business_line,omitempty"`
	Description    string         `json:"description,omitempty"`
	DeliveryMode   string         `json:"delivery_mode"`
	AccountID      string         `json:"account_id,omitempty"`
	PullConfig     *PullConfigDTO `json:"pull_config,omitempty"`
	LastSyncAt     int64          `json:"last_sync_at,omitempty"`
	LastSyncStatus string         `json:"last_sync_status,omitempty"`
	CreatedAt      int64          `json:"created_at"`
	UpdatedAt      int64          `json:"updated_at"`
}

// PullConfigDTO 拉取配置对外结构；默认值始终展开，便于前端展示。
type PullConfigDTO struct {
	PullIntervalSeconds int               `json:"pull_interval_seconds"`
	SeverityMap         map[string]string `json:"severity_map"`
	RegionFilter        []string          `json:"region_filter"`
}

// ScopeFailureDTO 单个 scope 的失败摘要（CES 契约 §8）。
type ScopeFailureDTO struct {
	Region    string `json:"region"`
	ProjectID string `json:"project_id"`
	Reason    string `json:"reason"`
}

// AlertSyncResultDTO 手动/定时拉取完成摘要（CES 契约 §8）。
type AlertSyncResultDTO struct {
	SourceID      string            `json:"source_id"`
	AccountID     string            `json:"account_id"`
	Regions       []string          `json:"regions"`
	Status        string            `json:"status"`
	Accepted      int               `json:"accepted"`
	Created       int               `json:"created"`
	Updated       int               `json:"updated"`
	Recovered     int               `json:"recovered"`
	Ignored       int               `json:"ignored"`
	FailedRecords int               `json:"failed_records"`
	FailedScopes  []ScopeFailureDTO `json:"failed_scopes"`
	DurationMS    int64             `json:"duration_ms"`
	LastSyncAt    int64             `json:"last_sync_at"`
}

// IngestResultDTO Webhook 接入结果（§6.1 / §6.2 响应 data）。
type IngestResultDTO struct {
	Accepted  int `json:"accepted"`
	Created   int `json:"created"`
	Updated   int `json:"updated"`
	Recovered int `json:"recovered"`
	Ignored   int `json:"ignored"`
	// Failed 仅用于拉取式接入的失败记录统计，不进入 Webhook 响应。
	Failed int `json:"-"`
}

func ToAlertDTO(a domain.Alert) AlertDTO {
	labels := a.Labels
	if labels == nil {
		labels = map[string]string{}
	}
	annotations := a.Annotations
	if annotations == nil {
		annotations = map[string]string{}
	}
	return AlertDTO{
		ID:              a.ID,
		ExternalID:      a.ExternalID,
		Source:          a.Source,
		SourceID:        a.SourceID,
		SourceName:      a.SourceName,
		Fingerprint:     a.Fingerprint,
		DedupKey:        a.DedupKey,
		Name:            a.Name,
		Summary:         a.Summary,
		Description:     a.Description,
		Severity:        string(a.Severity),
		Status:          string(a.Status),
		RuleID:          a.RuleID,
		RuleName:        a.RuleName,
		BusinessLine:    a.BusinessLine,
		Environment:     a.Environment,
		ApplicationID:   a.ApplicationID,
		ApplicationName: a.ApplicationName,
		ResourceID:      a.ResourceID,
		ResourceType:    a.ResourceType,
		ResourceName:    a.ResourceName,
		OwnerUserID:     a.OwnerUserID,
		AssigneeUserID:  a.AssigneeUserID,
		Labels:          labels,
		Annotations:     annotations,
		OccurrenceCount: a.OccurrenceCount,
		FirstSeenAt:     a.FirstSeenAt.Unix(),
		LastSeenAt:      a.LastSeenAt.Unix(),
		RecoveredAt:     timePtrToUnix(a.RecoveredAt),
		AcknowledgedAt:  timePtrToUnix(a.AcknowledgedAt),
		ClosedAt:        timePtrToUnix(a.ClosedAt),
		SilencedUntil:   timePtrToUnix(a.SilencedUntil),
		CreatedAt:       a.CreatedAt.Unix(),
		UpdatedAt:       a.UpdatedAt.Unix(),
	}
}

func ToAlertEventDTO(e domain.AlertEvent) AlertEventDTO {
	payload := e.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	return AlertEventDTO{
		ID:        e.ID,
		AlertID:   e.AlertID,
		EventType: string(e.EventType),
		ActorType: string(e.ActorType),
		ActorID:   e.ActorID,
		ActorName: e.ActorName,
		Message:   e.Message,
		Payload:   payload,
		CreatedAt: e.CreatedAt.Unix(),
	}
}

func ToAlertSourceDTO(s domain.AlertSource, secretMasked string) AlertSourceDTO {
	dto := AlertSourceDTO{
		ID:           s.ID,
		Name:         s.Name,
		Type:         string(s.Type),
		Enabled:      s.Enabled,
		SecretMasked: secretMasked,
		Environment:  s.Environment,
		BusinessLine: s.BusinessLine,
		Description:  s.Description,
		AccountID:    s.AccountID,
		CreatedAt:    s.CreatedAt.Unix(),
		UpdatedAt:    s.UpdatedAt.Unix(),
	}
	mode := s.DeliveryMode
	if mode == "" {
		mode = domain.DeliveryModeWebhook
	}
	dto.DeliveryMode = string(mode)
	if mode == domain.DeliveryModePull {
		cfg, err := domain.NormalizePullConfig(s.PullConfig)
		if err != nil {
			cfg = s.PullConfig
		}
		dto.PullConfig = &PullConfigDTO{
			PullIntervalSeconds: cfg.PullIntervalSeconds,
			SeverityMap:         cfg.SeverityMap,
			RegionFilter:        cfg.RegionFilter,
		}
		if s.LastSyncAt != nil {
			dto.LastSyncAt = s.LastSyncAt.Unix()
		}
		dto.LastSyncStatus = s.LastSyncStatus
	}
	return dto
}

func timePtrToUnix(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	v := t.Unix()
	return &v
}
