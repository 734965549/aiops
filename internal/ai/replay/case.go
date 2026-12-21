// Package replay 实现离线回放评测（docs/ai-quality-evaluation.md §4）：
// 用 fixture 替换证据采集端口与模型端，驱动真实 engine 内核逐回合执行，
// 对回答做确定性检查并输出与基线的差异。回放不访问云 API 与真实 provider。
package replay

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Case 是单个回放样例（质量文档 §4.2 格式草案的实现）。
type Case struct {
	CaseID   string `yaml:"case_id"`
	Scenario string `yaml:"scenario"`
	// AlertFixture 是告警上下文夹具：引擎按 alert_id 读取的只读告警快照。
	Alert AlertFixture `yaml:"alert"`
	// Turns 是按序追问序列；每轮可携带独立的模型应答脚本。
	Turns []Turn `yaml:"turns"`
	// Evidence 是按工具/指标键控的证据夹具：fixture 端口原样返回，不访问云 API。
	Evidence EvidenceFixtures `yaml:"evidence"`
	Expect   Expectations     `yaml:"expect"`
}

// AlertFixture 描述告警上下文的最小字段集（对应 application.AlertContext）。
type AlertFixture struct {
	AlertID       string            `yaml:"alert_id"`
	Name          string            `yaml:"name"`
	Severity      string            `yaml:"severity"`
	Status        string            `yaml:"status"`
	Summary       string            `yaml:"summary"`
	Description   string            `yaml:"description"`
	ResourceName  string            `yaml:"resource_name"`
	ResourceType  string            `yaml:"resource_type"`
	Namespace     string            `yaml:"namespace"`
	MetricName    string            `yaml:"metric_name"`
	ApplicationID string            `yaml:"application_id"`
	ResourceID    string            `yaml:"resource_id"`
	Labels        map[string]string `yaml:"labels,omitempty"`
	// Condition 是结构化阈值条件（operator+threshold），供证据破限统计使用。
	ConditionOperator  string   `yaml:"condition_operator,omitempty"`
	ConditionThreshold *float64 `yaml:"condition_threshold,omitempty"`
}

// Turn 是一轮用户提问及其模型应答脚本。
type Turn struct {
	Question string `yaml:"question"`
	// ScriptNative 是原生协议脚本（adr 决策 3/4）：
	// "tool:<name>:<argsJSON>" 表示工具调用回合，其余行原样为自由文本最终回答。
	// 引擎调用次数超过脚本长度时样例判为不可复现。
	ScriptNative []string `yaml:"script_native"`
}

// fixtureToolContent 按工具名返回夹具证据内容（新引擎 ToolExecutor 用）。
// 只覆盖只读取数工具；未提供夹具时返回错误由引擎按缺失证据语义处理。
func (c *Case) fixtureToolContent(name string) (string, error) {
	switch name {
	case "metrics.query":
		if len(c.Evidence.Metrics) == 0 {
			return "", fmt.Errorf("no metrics fixture")
		}
		out := map[string]any{"metrics": c.Evidence.Metrics}
		data, err := jsonMarshal(out)
		return data, err
	case "postgres.activity":
		if c.Evidence.PostgresActivity == nil {
			return "", fmt.Errorf("no postgres fixture")
		}
		data, err := jsonMarshal(c.Evidence.PostgresActivity)
		return data, err
	case "postgres.session.lifecycle":
		// P1-5 定点补查（引擎级夹具）：返回生命周期明细——真实执行器按 pid 聚焦，
		// 夹具不模拟溯源校验（语义覆盖在 application 层单测）。
		if c.Evidence.PostgresActivity == nil || len(c.Evidence.PostgresActivity.SessionLifecycles) == 0 {
			return "", fmt.Errorf("no session lifecycle fixture")
		}
		out := map[string]any{"session_lifecycles": c.Evidence.PostgresActivity.SessionLifecycles}
		data, err := jsonMarshal(out)
		return data, err
	case "postgres.db_log.query":
		if c.Evidence.PostgresActivity == nil || c.Evidence.PostgresActivity.DBLogEvidence == nil {
			return "", fmt.Errorf("no db log fixture")
		}
		data, err := jsonMarshal(c.Evidence.PostgresActivity.DBLogEvidence)
		return data, err
	case "workload.resolve":
		if c.Evidence.PostgresActivity == nil || c.Evidence.PostgresActivity.WorkloadResolutionEvidence == nil {
			return "", fmt.Errorf("no workload resolution fixture")
		}
		data, err := jsonMarshal(c.Evidence.PostgresActivity.WorkloadResolutionEvidence)
		return data, err
	case "trace.query":
		if c.Evidence.PostgresActivity == nil || c.Evidence.PostgresActivity.TraceEvidence == nil {
			return "", fmt.Errorf("no trace fixture")
		}
		data, err := jsonMarshal(c.Evidence.PostgresActivity.TraceEvidence)
		return data, err
	case "logs.query":
		if c.Evidence.PostgresActivity == nil || c.Evidence.PostgresActivity.ApplicationLogEvidence == nil {
			return "", fmt.Errorf("no application log fixture")
		}
		data, err := jsonMarshal(c.Evidence.PostgresActivity.ApplicationLogEvidence)
		return data, err
	default:
		return "", fmt.Errorf("tool %s has no fixture mapping", name)
	}
}

// EvidenceFixtures 按证据种类组织夹具内容（均为已脱敏 payload 文本/结构）。
type EvidenceFixtures struct {
	// Metrics 按 "namespace/metric" 键控；缺省键 "*" 兜底所有指标查询。
	Metrics map[string]MetricFixture `yaml:"metrics,omitempty"`
	// PostgresActivity 是 PG 会话证据夹具（postgres_activity 工具）。
	PostgresActivity *PostgresFixture `yaml:"postgres_activity,omitempty"`
}

// MetricFixture 是一条指标序列的证据摘要夹具（对应 application.MetricEvidence）。
type MetricFixture struct {
	Unit                  string   `yaml:"unit,omitempty"`
	First                 *float64 `yaml:"first,omitempty"`
	Peak                  *float64 `yaml:"peak,omitempty"`
	PeakAtLocal           string   `yaml:"peak_at_local,omitempty"`
	Last                  *float64 `yaml:"last,omitempty"`
	BreachPoints          int      `yaml:"breach_points,omitempty"`
	BreachDurationSeconds int64    `yaml:"breach_duration_seconds,omitempty"`
	LongestBreachSeconds  int64    `yaml:"longest_breach_seconds,omitempty"`
	BreachEpisodes        int      `yaml:"breach_episodes,omitempty"`
}

// PostgresFixture 是 PG 会话证据夹具。schema_version 缺省为 v1：
// v1 使用 sessions 原始采样行；v2 使用 session_lifecycles/session_rounds，
// Top SQL 与等待事件以独立快照夹具注入，和生产定稿 payload 同构。
type PostgresFixture struct {
	SchemaVersion     string           `yaml:"schema_version,omitempty"`
	Sessions          []map[string]any `yaml:"sessions,omitempty"`
	SessionLifecycles []map[string]any `yaml:"session_lifecycles,omitempty"`
	SessionRounds     []map[string]any `yaml:"session_rounds,omitempty"`
	TopSQL            []map[string]any `yaml:"top_sql,omitempty"`
	WaitEvents        []map[string]any `yaml:"wait_events,omitempty"`
	TopSQLEvidence    map[string]any   `yaml:"top_sql_evidence,omitempty"`
	WaitEventEvidence map[string]any   `yaml:"wait_event_evidence,omitempty"`
	// DBLogEvidence 是独立的 postgres_db_log 快照夹具（含 error_logs 与 session_end_events）。
	DBLogEvidence map[string]any `yaml:"db_log_evidence,omitempty"`
	// WorkloadResolutionEvidence 是独立的连接来源→工作负载解析快照夹具（P1-2）。
	WorkloadResolutionEvidence map[string]any `yaml:"workload_resolution_evidence,omitempty"`
	// ApplicationLogEvidence 是独立的应用日志快照夹具（P1-4 起支持工作负载锚定检索字段）。
	ApplicationLogEvidence map[string]any `yaml:"application_log_evidence,omitempty"`
	// TraceEvidence 是独立的调用链快照夹具（P1-4b）；spans 携带 corroboration/命中方式，
	// server.address 原文任何情况下都不出现在夹具中。
	TraceEvidence map[string]any `yaml:"trace_evidence,omitempty"`
	// K8sWorkloadEventsEvidence 是独立的工作负载事件/rollout 快照夹具（P1-8）。
	K8sWorkloadEventsEvidence map[string]any `yaml:"k8s_workload_events_evidence,omitempty"`
}

// Expectations 是确定性检查期望（质量文档 §4.3 必过项）。
type Expectations struct {
	// StatusNot 列出的降级/失败状态不得出现（通常含 degraded）。
	StatusNot []string `yaml:"status_not,omitempty"`
	// RootCauseCode 期望的根因分类码（平台分类输出，adr 决策 4）。
	RootCauseCode string `yaml:"root_cause_code,omitempty"`
	// RootCauseCodeV2 是 v2 迁移期遗留字段：当时用于断言新引擎独有场景能力
	// （legacy 无对应知识，差异是能力差而非回归）。批次 4.0 起 v2 是唯一引擎，
	// 该字段与 RootCauseCode 等价并存（存在时优先），新样例直接用 root_cause_code。
	RootCauseCodeV2 string `yaml:"root_cause_code_v2,omitempty"`
	// MustCiteTypes 回答必须引用的证据类型（evidence_references[].type）。
	MustCiteTypes []string `yaml:"must_cite_types,omitempty"`
	// MustNotClaim 不得出现的措辞模式；unless_trust_level_at_least 预留信任级别豁免。
	MustNotClaim []MustNotClaim `yaml:"must_not_claim,omitempty"`
	// MaxScriptDrift 允许每轮脚本剩余未消费的上限（默认 0：脚本必须恰好消费完）。
	MaxScriptDrift int `yaml:"max_script_drift,omitempty"`
}

// MustNotClaim 是禁止措辞模式（子串匹配，大小写不敏感）。
type MustNotClaim struct {
	Pattern string `yaml:"pattern"`
	Unless  string `yaml:"unless_trust_level_at_least,omitempty"`
}

// LoadCase 读取并校验单个样例文件。
func LoadCase(path string) (*Case, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read case %s: %w", path, err)
	}
	var c Case
	if err := yaml.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("parse case %s: %w", path, err)
	}
	if strings.TrimSpace(c.CaseID) == "" {
		return nil, fmt.Errorf("case %s missing case_id", path)
	}
	if len(c.Turns) == 0 {
		return nil, fmt.Errorf("case %s has no turns", c.CaseID)
	}
	for i, turn := range c.Turns {
		if strings.TrimSpace(turn.Question) == "" {
			return nil, fmt.Errorf("case %s turn %d missing question", c.CaseID, i+1)
		}
		if len(turn.ScriptNative) == 0 {
			return nil, fmt.Errorf("case %s turn %d missing script_native", c.CaseID, i+1)
		}
	}
	return &c, nil
}

// LoadCases 读取目录下全部 *.yaml 样例，按文件名排序保证可复现顺序。
func LoadCases(dir string) ([]*Case, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read cases dir %s: %w", dir, err)
	}
	out := []*Case{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		c, err := LoadCase(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no replay cases found in %s", dir)
	}
	return out, nil
}

func jsonMarshal(v any) (string, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
