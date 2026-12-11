package observability

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	huawei "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
)

const postgresSampleTimeTimezoneUnresolved = "sample_time_timezone_unresolved_assume_utc"

var postgresUTCOffsetPattern = regexp.MustCompile(`^([+-])(\d{1,2})(?::?(\d{2}))?$`)

// postgresTimezoneLookupTimeout 限制可选实例元数据查询最多消耗总预算的 1/5（封顶 2s）。
// 时区解析影响解释正确性，但不能反过来拖垮历史会话主证据。
func postgresTimezoneLookupTimeout(total time.Duration) time.Duration {
	budget := total / 5
	if budget <= 0 {
		budget = time.Millisecond
	}
	if budget > 2*time.Second {
		budget = 2 * time.Second
	}
	return budget
}

type postgresInstanceTimezoneResolver interface {
	InstanceTimezone(ctx context.Context, cred huawei.AKSKCredential, projectID, region, instanceID string) (string, error)
}

// resolvePostgresSampleTimeLocation 尽力读取 RDS 实例 time_zone。历史会话 API 的
// sample_time 是无时区文本；只有实例元数据明确给出时区时才把它规范化成 RFC3339。
// 读取失败/无权限/值不可解析时返回 nil，由调用方显式记录 UTC 假设限制。
func resolvePostgresSampleTimeLocation(ctx context.Context, history huawei.RDSHistoryClient, cred huawei.AKSKCredential, projectID, region, instanceID string) (*time.Location, string, bool) {
	resolver, ok := history.(postgresInstanceTimezoneResolver)
	if !ok || resolver == nil {
		return nil, "", false
	}
	raw, err := resolver.InstanceTimezone(ctx, cred, projectID, region, instanceID)
	raw = strings.TrimSpace(raw)
	if err != nil || raw == "" {
		return nil, raw, false
	}
	loc, ok := parsePostgresEvidenceLocation(raw)
	if !ok {
		return nil, raw, false
	}
	return loc, raw, true
}

func parsePostgresEvidenceLocation(value string) (*time.Location, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, false
	}
	if loc, err := time.LoadLocation(value); err == nil {
		return loc, true
	}
	upper := strings.ToUpper(value)
	if upper == "UTC" || upper == "GMT" || upper == "Z" {
		return time.UTC, true
	}
	rest := upper
	for _, prefix := range []string{"UTC", "GMT"} {
		if strings.HasPrefix(rest, prefix) {
			rest = strings.TrimSpace(strings.TrimPrefix(rest, prefix))
			break
		}
	}
	match := postgresUTCOffsetPattern.FindStringSubmatch(rest)
	if len(match) == 0 {
		return nil, false
	}
	hours, err := strconv.Atoi(match[2])
	if err != nil {
		return nil, false
	}
	minutes := 0
	if match[3] != "" {
		minutes, err = strconv.Atoi(match[3])
		if err != nil || minutes >= 60 {
			return nil, false
		}
	}
	offset := hours*3600 + minutes*60
	if match[1] == "-" {
		offset = -offset
	}
	if offset < -14*3600 || offset > 14*3600 {
		return nil, false
	}
	return time.FixedZone(value, offset), true
}

// normalizePostgresTimestamp 将无时区的 RDS 时间文本按实例时区转成 RFC3339。
// 无法解析或输入已经带 offset 时保持原语义，不猜测修正。
func normalizePostgresTimestamp(value string, loc *time.Location) string {
	value = strings.TrimSpace(value)
	if value == "" || loc == nil {
		return value
	}
	explicitLayouts := []string{
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05Z07:00",
	}
	for _, layout := range explicitLayouts {
		if parsed, err := time.Parse(layout, value); err == nil {
			// 显式 offset 已是绝对时间；统一换算到实例时区输出，避免同一 payload
			// 混排 Z/+08:00 文本后让字符串排序偏离真实时间顺序。
			return formatPostgresNormalizedTime(parsed.In(loc))
		}
	}
	naiveLayouts := []string{
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
	}
	for _, layout := range naiveLayouts {
		if parsed, err := time.ParseInLocation(layout, value, loc); err == nil {
			return formatPostgresNormalizedTime(parsed)
		}
	}
	return value
}

func formatPostgresNormalizedTime(value time.Time) string {
	if value.Nanosecond() != 0 {
		return value.Format(time.RFC3339Nano)
	}
	return value.Format(time.RFC3339)
}
