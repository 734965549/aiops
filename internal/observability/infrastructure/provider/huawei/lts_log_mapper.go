package huawei

import (
	"strconv"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
)

// MapLTSLogRows 把 LTS 行映射为平台 LogEntry。
//
// 诚实口径（契约登记）：
//   - LTS v2 响应没有独立时间戳字段；line_num 官方文档描述为纳秒级时间戳序列号，
//     但文档示例为 16 位（微秒量级），口径矛盾未实测。按数量级启发式转换：
//     >=1e18 按纳秒、>=1e15 按微秒、其余按毫秒；解析失败 timestamp=0。
//   - level 无来源不臆造（空字符串）；service 由调用方按账号配置回填。
//   - trace_id 本地子串过滤由调用方完成，不在此处实现。
func MapLTSLogRows(rows []LTSLogRow, service string) []domain.LogEntry {
	entries := make([]domain.LogEntry, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, domain.LogEntry{
			Timestamp: lineNumToEpochSeconds(row.LineNum),
			Service:   service,
			Message:   row.Content,
			Labels:    row.Labels,
			Ref:       row.LineNum,
		})
	}
	return entries
}

// lineNumToEpochSeconds 按数量级启发式把 line_num 转成 epoch 秒。
func lineNumToEpochSeconds(lineNum string) int64 {
	lineNum = strings.TrimSpace(lineNum)
	if lineNum == "" {
		return 0
	}
	n, err := strconv.ParseInt(lineNum, 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	switch {
	case n >= 1e18:
		return n / 1e9 // 纳秒
	case n >= 1e15:
		return n / 1e6 // 微秒
	case n >= 1e12:
		return n / 1e3 // 毫秒
	default:
		return n // 秒级或不识别，原样返回
	}
}
