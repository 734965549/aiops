package domain

import "github.com/734965549/aiops/pkg/metricstats"

// EvidenceDetail 是随巡检发现持久化的证据摘要快照：让前端无需回查
// observability 证据库即可渲染趋势曲线、阈值带与上下文行。
// 只保存脱敏后的统计与采样点（最多 168 点），不保存原始日志/SQL/凭据。
type EvidenceDetail struct {
	EvidenceID      string             `json:"evidence_id"`
	Check           string             `json:"check,omitempty"`
	Type            string             `json:"type,omitempty"`
	Metric          string             `json:"metric,omitempty"`
	Unit            string             `json:"unit,omitempty"`
	Service         string             `json:"service,omitempty"`
	DimensionTarget string             `json:"dimension_target,omitempty"`
	Operator        string             `json:"operator,omitempty"`
	Threshold       float64            `json:"threshold,omitempty"`
	Stats           *metricstats.Stats `json:"stats,omitempty"`
	Series          []metricstats.Point `json:"series,omitempty"`
	// Context 是拓扑/变更等非时序证据的可读上下文行（脱敏）。
	Context string `json:"context,omitempty"`
}

// RecommendationSolution 是结构化解决方案：把“建议”升级为可执行、可验证、
// 可回滚的方案字段；零值表示历史建议或模型未提供。
type RecommendationSolution struct {
	Steps          []string `json:"steps,omitempty"`
	Impact         string   `json:"impact,omitempty"`
	Verification   string   `json:"verification,omitempty"`
	Rollback       string   `json:"rollback,omitempty"`
	ExpectedEffect string   `json:"expected_effect,omitempty"`
}
