package application

import "strings"

// 诊断类工具参数契约：字段与 chatToolParametersSchema 声明一一对应（chat_tool_schema_test 校验）。
// 定点补查工具（P1-5/P1-6）的参数值还需经 chat_tool_provenance 溯源校验。

type chatPostgresActivityParams struct {
	From  *int64 `json:"from"`
	To    *int64 `json:"to"`
	Limit int    `json:"limit"`
}

type chatWorkloadParam struct {
	Cluster   string `json:"cluster"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

func (w chatWorkloadParam) values() (cluster, namespace, name string) {
	return strings.TrimSpace(w.Cluster), strings.TrimSpace(w.Namespace), strings.TrimSpace(w.Name)
}

type chatSessionLifecycleParams struct {
	Pids       []int32 `json:"pids"`
	EvidenceID string  `json:"evidence_id"`
}

type chatWorkloadResolveParams struct {
	Pids       []int32 `json:"pids"`
	EvidenceID string  `json:"evidence_id"`
}

type chatDBLogQueryParams struct {
	AnchorTime    int64  `json:"anchor_time"`
	WindowSeconds int    `json:"window_seconds"`
	EvidenceID    string `json:"evidence_id"`
}

type chatTraceQueryParams struct {
	Workload      chatWorkloadParam `json:"workload"`
	AnchorTime    int64             `json:"anchor_time"`
	WindowSeconds int               `json:"window_seconds"`
	EvidenceID    string            `json:"evidence_id"`
}

type chatLogsQueryParams struct {
	Workload      chatWorkloadParam `json:"workload"`
	AnchorTime    int64             `json:"anchor_time"`
	WindowSeconds int               `json:"window_seconds"`
	Keywords      []string          `json:"keywords"`
	MinSeverity   string            `json:"min_severity"`
	EvidenceID    string            `json:"evidence_id"`
}

type chatChangesQueryParams struct {
	AnchorTime int64              `json:"anchor_time"`
	EvidenceID string             `json:"evidence_id"`
	Workload   *chatWorkloadParam `json:"workload"`
}

type chatAppMetricsQueryParams struct {
	Workload      chatWorkloadParam `json:"workload"`
	Metric        string            `json:"metric"`
	WindowSeconds int               `json:"window_seconds"`
	AnchorTime    int64             `json:"anchor_time"`
	Aggregator    string            `json:"aggregator"`
	EvidenceID    string            `json:"evidence_id"`
}
