package evidence

import (
	"regexp"
	"strings"
)

// PostgreSQL 只读直连证据（证据完备性 P2-2，design §6.4/§11）：
// 告警触发时刻经固定模板采集的实例内现场——空闲事务持有的关系锁、锁模式、
// 是否分配 xid、按账号聚合的语句统计。模板版本化固定在服务端，
// 模型与用户均不可指定 SQL；账号名只留 user_hash，SQL 文本不进证据。
const PostgresHeldLocksEvidenceSchemaV1 = "ai.postgres_held_locks.v1"

// 直连模板版本常量：与服务端固定 SQL 一一对应，版本变更必须同步 schema 评审。
const (
	PostgresDirectTemplateHeldLocksV1       = "held_locks.v1"
	PostgresDirectTemplateXactXIDV1         = "xact_xid.v1"
	PostgresDirectTemplateStatementsByUserV1 = "pg_stat_statements_by_user.v1"
)

// 直连证据 limitation 语义常量：配置缺失类如实记录，不进 collection_errors 噪声。
const (
	LimitationDirectCredentialNotConfigured = "db_direct_credential_not_configured"
	LimitationDirectDisabled                = "db_direct_disabled"
	LimitationDirectFrequencyLimited        = "db_direct_frequency_limited"
	LimitationDirectStatementsNotEnabled    = "pg_stat_statements_not_enabled"
	LimitationDirectPartialTemplates        = "some_templates_failed"
)

// HeldLockRow 一条事务持锁记录（模板 held_locks.v1 输出）。
// 对象名按白名单脱敏：仅保留可打印标识符形态，异常形态掩码为哈希。
type HeldLockRow struct {
	PID               int64  `json:"pid"`
	UserHash          string `json:"user_hash"`
	DatabaseHash      string `json:"database_hash,omitempty"`
	LockType          string `json:"locktype"`
	LockMode          string `json:"lock_mode"`
	ObjectName        string `json:"object_name,omitempty"`
	ObjectNameMasked  bool   `json:"object_name_masked,omitempty"`
	XactAgeSeconds    int64  `json:"xact_age_seconds,omitempty"`
	IdleInTransaction bool   `json:"idle_in_transaction"`
	BackendXIDHeld    bool   `json:"backend_xid_held"`
}

// XactXIDRow 一条事务 xid 分配记录（模板 xact_xid.v1 输出）：
// 已分配 xid 的空闲事务阻止 vacuum 推进，是长事务危害的关键证据。
type XactXIDRow struct {
	PID               int64  `json:"pid"`
	UserHash          string `json:"user_hash"`
	BackendXIDHeld    bool   `json:"backend_xid_held"`
	XactAgeSeconds    int64  `json:"xact_age_seconds,omitempty"`
	IdleInTransaction bool   `json:"idle_in_transaction"`
}

// StatementsByUserRow 按账号聚合的语句统计（模板 pg_stat_statements_by_user.v1 输出）。
// 只有聚合计数/耗时——queryid 与 SQL 文本不进证据。
type StatementsByUserRow struct {
	UserHash       string  `json:"user_hash"`
	Calls          int64   `json:"calls"`
	TotalSeconds   float64 `json:"total_seconds"`
	MeanSeconds    float64 `json:"mean_seconds"`
	Rows           int64   `json:"rows"`
	SharedBlksRead int64   `json:"shared_blks_read,omitempty"`
}

// PostgresHeldLocksEvidenceResult 是只读直连证据快照。
type PostgresHeldLocksEvidenceResult struct {
	Status           string `json:"status"`
	Reason           string `json:"reason,omitempty"`
	SchemaVersion    string `json:"schema_version"`
	EvidenceID       string `json:"evidence_id,omitempty"`
	Provider         string `json:"provider,omitempty"`
	TraceID          string `json:"trace_id,omitempty"`
	ResourceID       string `json:"resource_id,omitempty"`
	InstanceID       string `json:"instance_id,omitempty"`
	// TemplatesExecuted 是本次成功执行的模板版本清单；缺席模板的原因进 limitations。
	TemplatesExecuted []string             `json:"templates_executed,omitempty"`
	HeldLocks         []HeldLockRow        `json:"held_locks,omitempty"`
	XactXIDs          []XactXIDRow         `json:"xact_xids,omitempty"`
	StatementsByUser  []StatementsByUserRow `json:"statements_by_user,omitempty"`
	WindowStart       int64                `json:"window_start,omitempty"`
	WindowEnd         int64                `json:"window_end,omitempty"`
	CollectedAt       int64                `json:"collected_at,omitempty"`
	OriginalCount     int                  `json:"original_count,omitempty"`
	RetainedCount     int                  `json:"retained_count,omitempty"`
	Truncated         bool                 `json:"truncated,omitempty"`
	Limitations       []string             `json:"limitations,omitempty"`
	CollectionErrors  []string             `json:"collection_errors,omitempty"`
}

// 对象名白名单形态：可打印标识符（字母/数字/下划线/点/短横线），长度有界。
// RDS 实例上对象名是 schema 元数据而非业务数据；异常形态（控制字符/引号/超长）
// 掩码为哈希，防止证据载荷被异常对象名污染。
var directObjectNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.\-$]{1,96}$`)

// SanitizeDirectObjectName 对象名白名单脱敏：匹配白名单形态原样保留，
// 否则返回空串（调用方置 masked 标记并保留哈希供核对）。
func SanitizeDirectObjectName(name string) (safe string, whitelisted bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", true
	}
	if directObjectNamePattern.MatchString(name) {
		return name, true
	}
	return "", false
}
