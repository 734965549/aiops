package evidence

import "strings"

// RDS 实例参数证据（证据完备性 P1-6，design L3/§7.2）：
// 实例当前生效的参数配置快照，供诊断核对 log_disconnections/log_min_duration_statement/
// idle_in_transaction_session_timeout/statement_timeout 等真实值——
// 会话如何结束、为何被断开，只有对照参数真实值才能诚实判断。
const RDSParametersEvidenceSchemaV1 = "ai.rds_parameters.v1"

// RDSParametersWhitelist 是 rds.parameters.query 允许的参数名白名单（design §7.2：
// 参数名只能取白名单）。白名单覆盖 design E10 校准项与长事务诊断相关超时/日志参数。
var RDSParametersWhitelist = []string{
	"log_connections",
	"log_disconnections",
	"log_min_messages",
	"log_min_duration_statement",
	"log_line_prefix",
	"idle_in_transaction_session_timeout",
	"idle_session_timeout",
	"statement_timeout",
	"lock_timeout",
	"max_connections",
}

// RDSParametersWhitelisted 报告参数名是否在白名单内（大小写不敏感）。
func RDSParametersWhitelisted(name string) bool {
	for _, allowed := range RDSParametersWhitelist {
		if strings.EqualFold(strings.TrimSpace(name), allowed) {
			return true
		}
	}
	return false
}

// RDSParameterValue 是一个实例参数的当前生效值。
type RDSParameterValue struct {
	Name            string `json:"name"`
	Value           string `json:"value"`
	RestartRequired bool   `json:"restart_required"`
	Readonly        bool   `json:"readonly"`
	ValueRange      string `json:"value_range,omitempty"`
	Type            string `json:"type,omitempty"`
	Description     string `json:"description,omitempty"`
}

// RDSParametersEvidenceResult 是实例参数证据快照；status 非 ok 时 reason 说明原因。
type RDSParametersEvidenceResult struct {
	Status           string `json:"status"`
	Reason           string `json:"reason,omitempty"`
	SchemaVersion    string `json:"schema_version"`
	EvidenceID       string `json:"evidence_id,omitempty"`
	SourceEvidenceID string `json:"source_evidence_id,omitempty"`
	Provider         string `json:"provider,omitempty"`
	TraceID          string `json:"trace_id,omitempty"`
	ResourceID       string `json:"resource_id,omitempty"`
	InstanceID       string `json:"instance_id,omitempty"`
	ProjectID        string `json:"project_id,omitempty"`
	// RequestedNames 是本次请求的白名单参数名；MissingNames 是实例未返回的项。
	RequestedNames   []string             `json:"requested_names,omitempty"`
	MissingNames     []string             `json:"missing_names,omitempty"`
	Parameters       []RDSParameterValue  `json:"parameters,omitempty"`
	WindowStart      int64                `json:"window_start,omitempty"`
	WindowEnd        int64                `json:"window_end,omitempty"`
	CollectedAt      int64                `json:"collected_at,omitempty"`
	OriginalCount    int                  `json:"original_count,omitempty"`
	RetainedCount    int                  `json:"retained_count,omitempty"`
	Truncated        bool                 `json:"truncated,omitempty"`
	CollectionSource string               `json:"collection_source,omitempty"`
	Limitations      []string             `json:"limitations,omitempty"`
	CollectionErrors []string             `json:"collection_errors,omitempty"`
}
