package prometheus

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 最小诚实 PromQL 映射（2026-12-04 评审决策）：
//   - metric 直译为 PromQL 指标名主体（必须是合法指标名，不做表达式注入）；
//   - dimensions 转 label matcher（key="value"，值做转义）；
//   - aggregator 仅支持少量明确映射：空=原始值直查；avg/max/min/sum→对应
//     _over_time 窗口聚合（窗口=period）；其余显式报错不臆造；
//   - namespace 在 Prometheus 无对应概念：非空显式报错（不静默丢弃用户输入）；
//   - rate/irate 等计数器语义依赖指标类型知识，不猜测，文档引导直接查询原始值。

var promQLAggregators = map[string]string{
	"avg": "avg_over_time",
	"max": "max_over_time",
	"min": "min_over_time",
	"sum": "sum_over_time",
}

// buildRangeQuery 把统一查询模型翻译成 PromQL range 查询表达式。
func buildRangeQuery(q domain.MetricQuery) (string, error) {
	metric := strings.TrimSpace(q.Metric)
	if !isValidPromMetricName(metric) {
		return "", apperr.New(apperr.CodeInvalidArgument, "metric must be a valid prometheus metric name")
	}
	if strings.TrimSpace(q.Namespace) != "" {
		return "", apperr.New(apperr.CodeInvalidArgument, "prometheus has no namespace concept; use full metric name in metric field")
	}
	expr := metric
	if len(q.Dimensions) > 0 {
		keys := make([]string, 0, len(q.Dimensions))
		for k := range q.Dimensions {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var sb strings.Builder
		sb.WriteString(metric)
		sb.WriteByte('{')
		for i, k := range keys {
			if !isValidPromLabelName(k) {
				return "", apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("dimension key %q is not a valid prometheus label name", k))
			}
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(k)
			sb.WriteString("=\"")
			sb.WriteString(escapePromLabelValue(q.Dimensions[k]))
			sb.WriteByte('"')
		}
		sb.WriteByte('}')
		expr = sb.String()
	}
	agg := strings.ToLower(strings.TrimSpace(q.Aggregator))
	if agg == "" || agg == "raw" {
		return expr, nil
	}
	fn, ok := promQLAggregators[agg]
	if !ok {
		return "", apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("aggregator %q is not supported for prometheus; supported: avg/max/min/sum or empty for raw values", q.Aggregator))
	}
	window := q.Period
	if window <= 0 {
		window = 60
	}
	return fmt.Sprintf("%s(%s[%ds])", fn, expr, window), nil
}

func isValidPromMetricName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_' || r == ':' {
			continue
		}
		if r >= '0' && r <= '9' && i > 0 {
			continue
		}
		return false
	}
	return true
}

func isValidPromLabelName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_' {
			continue
		}
		if r >= '0' && r <= '9' && i > 0 {
			continue
		}
		return false
	}
	return true
}

// escapePromLabelValue 按 Go/PromQL 字符串转义规则转义 label 值（两者规则一致）。
func escapePromLabelValue(s string) string {
	quoted := strconv.Quote(s)
	return quoted[1 : len(quoted)-1]
}
