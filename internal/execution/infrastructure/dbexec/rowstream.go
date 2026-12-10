package dbexec

import (
	"encoding/json"
	"fmt"
)

// 结果集三层截断（强制，用户 2026-12-10 决策）：
const (
	MaxRows         = 500        // 行数硬上限
	MaxValueBytes   = 4 * 1024   // 单值字节上限
	MaxOutputBytes  = 256 * 1024 // 总输出字节上限
	truncatedMarker = "…<truncated>"
)

// RowEncoder 把扫描后的行值编码为结构化 JSON 行——
// 协议：columns 头行 → 每行一个 row 对象 → 调用方收尾写 summary。
// 脱敏先于截断（顺序语义见 mask.go 头部注释）。
type RowEncoder struct {
	plans      []ColumnPlan
	bytesUsed  int
	rows       int
	truncated  bool
	stopReason string
}

func NewRowEncoder(plans []ColumnPlan) *RowEncoder {
	return &RowEncoder{plans: plans}
}

// EncodeColumns 输出列头行并计入字节预算。
func (e *RowEncoder) EncodeColumns() (string, error) {
	names := make([]string, len(e.plans))
	for i, p := range e.plans {
		names[i] = p.Name
	}
	line, err := marshalLine(map[string]any{"type": "columns", "names": names})
	if err != nil {
		return "", err
	}
	e.bytesUsed += len(line)
	return line, nil
}

// EncodeRow 编码一行——返回值依次：JSON 行、是否应继续读取、错误。
// 行数/字节任一超限即标记截断并指示停止；单值超限仅截断该值继续。
func (e *RowEncoder) EncodeRow(values []any) (string, bool, error) {
	if e.rows >= MaxRows {
		e.truncated = true
		e.stopReason = fmt.Sprintf("row limit %d reached", MaxRows)
		return "", false, nil
	}
	display := make([]string, len(values))
	for i, raw := range values {
		var plan ColumnPlan
		if i < len(e.plans) {
			plan = e.plans[i]
		}
		out := FormatValue(plan, raw)
		if len(out) > MaxValueBytes {
			out = out[:MaxValueBytes-len(truncatedMarker)] + truncatedMarker
		}
		display[i] = out
	}
	line, err := marshalLine(map[string]any{"type": "row", "values": display})
	if err != nil {
		return "", false, err
	}
	if e.bytesUsed+len(line) > MaxOutputBytes {
		e.truncated = true
		e.stopReason = fmt.Sprintf("output byte limit %d reached", MaxOutputBytes)
		return "", false, nil
	}
	e.bytesUsed += len(line)
	e.rows++
	return line, true, nil
}

// Summary 收尾行——truncated/stop_reason 如实呈现，不隐藏截断事实。
func (e *RowEncoder) Summary() string {
	line, _ := marshalLine(map[string]any{
		"type":      "summary",
		"rows":      e.rows,
		"truncated": e.truncated,
		"reason":    e.stopReason,
	})
	return line
}

// Truncated 供调用方在 summary 之外做指标/审计语义。
func (e *RowEncoder) Truncated() bool { return e.truncated }

func marshalLine(v map[string]any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("marshal row line: %w", err)
	}
	return string(raw), nil
}
