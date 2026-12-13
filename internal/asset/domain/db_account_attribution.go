package domain

import (
	"context"
	"time"
)

// 数据库账号归属登记（证据完备性 P1-7，design §5.5）：
// 登记表存账号名（非密钥标识，不存密码），由 DBA/运维登记核实为 T4；
// 平台从“会话账号（内存）+ 已解析工作负载”的共现生成 candidate，
// 候选人工确认后生效，不自动写入 confirmed。
// 边界：证据链路只留 user_hash；账号名只在采集内存阶段使用——
// 本表是 CMDB 登记事实，adr 决策 7 对该口径有澄清。
const (
	DBAccountAttributionStatusCandidate = "candidate"
	DBAccountAttributionStatusConfirmed = "confirmed"
	DBAccountAttributionStatusRejected  = "rejected"

	// DBAccountAttributionSourceCooccurrence 是共现候选来源：证据采集内存阶段
	// 会话账号名与已解析工作负载的共现（哈希前完成，不落证据）。
	DBAccountAttributionSourceCooccurrence = "session_workload_cooccurrence"
	// DBAccountAttributionSourceManual 是人工登记来源（T4 登记语义的主体）。
	DBAccountAttributionSourceManual = "manual_registration"
)

// DBAccountAttribution 是一条数据库账号归属登记。
type DBAccountAttribution struct {
	AttributionID        string     `json:"attribution_id"`
	IntegrationAccountID string     `json:"integration_account_id"`
	Region               string     `json:"region"`
	InstanceID           string     `json:"instance_id"`
	AccountName          string     `json:"account_name"`
	DatabaseName         string     `json:"database_name,omitempty"`
	ClusterName          string     `json:"cluster_name,omitempty"`
	Namespace            string     `json:"namespace,omitempty"`
	WorkloadKind         string     `json:"workload_kind,omitempty"`
	WorkloadName         string     `json:"workload_name,omitempty"`
	ApplicationID        string     `json:"application_id,omitempty"`
	IsShared             bool       `json:"is_shared"`
	Status               string     `json:"status"`
	Source               string     `json:"source"`
	ObservationCount     int64      `json:"observation_count"`
	FirstSeenAt          time.Time  `json:"first_seen_at"`
	LastSeenAt           time.Time  `json:"last_seen_at"`
	ConfirmedBy          string     `json:"confirmed_by,omitempty"`
	ConfirmedAt          *time.Time `json:"confirmed_at,omitempty"`
	Note                 string     `json:"note,omitempty"`
}

// ObservedDBAccountWorkload 是一次“账号×工作负载”共现观测（采集内存阶段产物）。
type ObservedDBAccountWorkload struct {
	IntegrationAccountID string
	Region               string
	InstanceID           string
	AccountName          string
	DatabaseName         string
	ClusterName          string
	Namespace            string
	WorkloadKind         string
	WorkloadName         string
}

// DBAccountAttributionFilter 是归属登记查询过滤器。
type DBAccountAttributionFilter struct {
	InstanceID string
	Status     string
	Keyword    string
	Page       int
	PageSize   int
}

// DBAccountAttributionRepository 是归属登记仓储端口。
type DBAccountAttributionRepository interface {
	// RecordCooccurrence 按身份唯一键 upsert 候选：新建为 candidate 状态，
	// 已存在只累加计数并刷新 last_seen_at——confirmed/rejected 状态不被扫描回写（人工决定优先）。
	RecordCooccurrence(ctx context.Context, observations []ObservedDBAccountWorkload, observedAt time.Time) (int, error)
	// UpsertManual 人工登记/更新归属（首次为 confirmed 语义由用例层决定）。
	UpsertManual(ctx context.Context, attribution DBAccountAttribution, now time.Time) error
	// UpdateStatus 更新状态（确认/拒绝），记录操作人。
	UpdateStatus(ctx context.Context, attributionID, status, operatorID, note string, now time.Time) (bool, error)
	// GetByID 按业务 ID 读取。
	GetByID(ctx context.Context, attributionID string) (*DBAccountAttribution, error)
	// List 分页查询。
	List(ctx context.Context, filter DBAccountAttributionFilter) ([]DBAccountAttribution, int64, error)
}
