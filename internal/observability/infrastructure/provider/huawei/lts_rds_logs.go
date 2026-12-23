package huawei

import (
	"context"
	"encoding/json"
	"strings"

	apperr "github.com/734965549/aiops/pkg/errors"
)

const (
	LTSRDSLogTypeSlow  = "slow_log"
	LTSRDSLogTypeError = "error_log"
	ltsRDSMaxStreams   = 25
	ltsRDSPerStreamMax = 100
)

// LTSRDSLogEntry 是从 LTS PaaS 日志流解析出的 RDS 慢日志/错误日志条目（未脱敏内部载体，
// 由 AI 证据层复用现有 RDS 日志脱敏与分类 mapper 后再落库）。
type LTSRDSLogEntry struct {
	LogType      string
	InstanceID   string
	Time         string
	StartTime    string
	Level        string
	Content      string
	Database     string
	User         string
	ClientIP     string
	Operation    string
	Count        string
	QueryTime    string
	LockTime     string
	RowsSent     string
	RowsExamined string
	QuerySample  string
}

// RDSLTSLogReader 是 LTS 侧 RDS 慢日志/错误日志读取端口（AI Postgres 证据采集可选依赖）。
type RDSLTSLogReader interface {
	SearchRDSLogs(ctx context.Context, cred AKSKCredential, projectID, region, instanceID, logType string, fromMS, toMS int64, limit int) ([]LTSRDSLogEntry, bool, error)
}

var _ RDSLTSLogReader = (*LTSClient)(nil)

// SearchRDSLogs 通过 IAM 发现候选 RDS 慢/错误日志流，按实例 ID 关键词查询并逐行校验
// labels.instance_id/log_type 后返回结构化条目；只读，不修改 LTS 配置。
func (c *LTSClient) SearchRDSLogs(ctx context.Context, cred AKSKCredential, projectID, region, instanceID, logType string, fromMS, toMS int64, limit int) ([]LTSRDSLogEntry, bool, error) {
	instanceID = strings.TrimSpace(instanceID)
	logType = strings.ToLower(strings.TrimSpace(logType))
	if instanceID == "" {
		return nil, false, apperr.New(apperr.CodeInvalidArgument, "instance_id is required")
	}
	if logType != LTSRDSLogTypeSlow && logType != LTSRDSLogTypeError {
		return nil, false, apperr.New(apperr.CodeInvalidArgument, "log_type must be slow_log or error_log")
	}
	if fromMS <= 0 || toMS <= fromMS {
		return nil, false, apperr.New(apperr.CodeInvalidArgument, "invalid time window")
	}
	if limit <= 0 {
		limit = ltsRDSPerStreamMax
	}
	streams, err := c.ListStreams(ctx, cred, projectID, region)
	if err != nil {
		return nil, false, err
	}
	candidates := selectRDSLTSStreams(streams, logType)
	if len(candidates) == 0 {
		return []LTSRDSLogEntry{}, false, nil
	}
	perStreamLimit := limit
	if perStreamLimit > ltsRDSPerStreamMax {
		perStreamLimit = ltsRDSPerStreamMax
	}
	entries := make([]LTSRDSLogEntry, 0, perStreamLimit)
	seen := map[string]bool{}
	truncated := false
	for _, stream := range candidates {
		if ctx.Err() != nil {
			return nil, truncated, ctx.Err()
		}
		rows, err := c.SearchLogs(ctx, cred, projectID, region, LTSLogQuery{
			LogGroupID: stream.LogGroupID, LogStreamID: stream.LogStreamID,
			Keyword: instanceID, FromMS: fromMS, ToMS: toMS, Limit: int32(perStreamLimit),
		})
		if err != nil {
			return nil, truncated, err
		}
		if len(rows) >= perStreamLimit {
			truncated = true
		}
		for _, row := range rows {
			entry, ok := parseLTSRDSLogRow(row)
			if !ok {
				continue
			}
			if strings.TrimSpace(entry.InstanceID) != instanceID {
				continue
			}
			if entry.LogType != "" && entry.LogType != logType {
				continue
			}
			if entry.LogType == "" {
				entry.LogType = logType
			}
			key := entry.LogType + "|" + entry.InstanceID + "|" + row.LineNum + "|" + entry.Content + "|" + entry.QuerySample
			if seen[key] {
				continue
			}
			seen[key] = true
			entries = append(entries, entry)
		}
	}
	sortRDSLTSLogEntries(entries)
	if len(entries) > limit {
		entries = entries[:limit]
		truncated = true
	}
	return entries, truncated, nil
}

// selectRDSLTSStreams 按流/组名称筛选候选 RDS 日志流：slow 流含 slow，error 流含 error/errlog；
// 排除 k8s/containerfile 等无关流；优先 RDS/SQL 命名流并保持确定性顺序。
func selectRDSLTSStreams(streams []LTSStreamInfo, logType string) []LTSStreamInfo {
	type ranked struct {
		info  LTSStreamInfo
		score int
	}
	matches := make([]ranked, 0, 8)
	for _, stream := range streams {
		text := strings.ToLower(strings.TrimSpace(stream.LogGroupName + " " + stream.LogStreamName + " " + stream.LogStreamAlias))
		if text == "" || strings.Contains(text, "k8s") || strings.Contains(text, "containerfile") {
			continue
		}
		matched := false
		if logType == LTSRDSLogTypeSlow {
			matched = strings.Contains(text, "slow")
		} else {
			matched = strings.Contains(text, "error") || strings.Contains(text, "errlog")
		}
		if !matched {
			continue
		}
		score := 1
		for _, hint := range []string{"rds", "mysql", "postgres", "pg-", "sql", "dbs"} {
			if strings.Contains(text, hint) {
				score += 5
				break
			}
		}
		matches = append(matches, ranked{info: stream, score: score})
	}
	// 确定性排序：优先 RDS/SQL 命名流，其次组名、流名、ID。
	for i := 1; i < len(matches); i++ {
		for j := i; j > 0; j-- {
			a, b := matches[j-1], matches[j]
			if a.score > b.score ||
				(a.score == b.score && compareLTSStreamLess(a.info, b.info)) {
				break
			}
			matches[j-1], matches[j] = matches[j], matches[j-1]
		}
	}
	if len(matches) > ltsRDSMaxStreams {
		matches = matches[:ltsRDSMaxStreams]
	}
	out := make([]LTSStreamInfo, 0, len(matches))
	for _, item := range matches {
		out = append(out, item.info)
	}
	return out
}

func compareLTSStreamLess(a, b LTSStreamInfo) bool {
	if a.LogGroupName != b.LogGroupName {
		return a.LogGroupName < b.LogGroupName
	}
	if a.LogStreamName != b.LogStreamName {
		return a.LogStreamName < b.LogStreamName
	}
	if a.LogGroupID != b.LogGroupID {
		return a.LogGroupID < b.LogGroupID
	}
	return a.LogStreamID < b.LogStreamID
}

func parseLTSRDSLogRow(row LTSLogRow) (LTSRDSLogEntry, bool) {
	labels := row.Labels
	contentMap := decodeLTSContentMap(row.Content)
	pick := func(keys ...string) string {
		for _, key := range keys {
			if v := strings.TrimSpace(labels[key]); v != "" {
				return v
			}
			if v := strings.TrimSpace(contentMap[key]); v != "" {
				return v
			}
		}
		return ""
	}
	entry := LTSRDSLogEntry{
		LogType:      strings.ToLower(pick("log_type")),
		InstanceID:   pick("instance_id"),
		Time:         pick("log_time", "time"),
		StartTime:    pick("start_time", "log_time", "time"),
		Level:        pick("severity", "level"),
		Database:     pick("database"),
		User:         pick("user", "users"),
		ClientIP:     pick("client_ip", "host"),
		Operation:    pick("operate_type", "operation", "type"),
		Count:        pick("count"),
		QueryTime:    pick("query_time", "execute_time"),
		LockTime:     pick("lock_time"),
		RowsSent:     pick("rows_sent"),
		RowsExamined: pick("rows_examined"),
		QuerySample:  pick("command_text", "statement", "query_sample", "sql"),
		Content:      pick("raw_message", "content", "message"),
	}
	if entry.Content == "" && !json.Valid([]byte(row.Content)) {
		entry.Content = strings.TrimSpace(row.Content)
	}
	if entry.QuerySample == "" && entry.LogType == LTSRDSLogTypeSlow && !json.Valid([]byte(row.Content)) {
		entry.QuerySample = strings.TrimSpace(row.Content)
	}
	if entry.InstanceID == "" && entry.LogType == "" && entry.StartTime == "" && entry.Content == "" && entry.QuerySample == "" {
		return LTSRDSLogEntry{}, false
	}
	if entry.Time == "" {
		entry.Time = entry.StartTime
	}
	if entry.StartTime == "" {
		entry.StartTime = entry.Time
	}
	return entry, true
}

func decodeLTSContentMap(content string) map[string]string {
	out := map[string]string{}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return out
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	raw := map[string]any{}
	if err := dec.Decode(&raw); err != nil {
		return out
	}
	for key, value := range raw {
		switch typed := value.(type) {
		case string:
			out[key] = typed
		case json.Number:
			out[key] = typed.String()
		case bool:
			if typed {
				out[key] = "true"
			} else {
				out[key] = "false"
			}
		}
	}
	return out
}

func sortRDSLTSLogEntries(entries []LTSRDSLogEntry) {
	less := func(a, b LTSRDSLogEntry) bool {
		if a.StartTime != b.StartTime {
			return a.StartTime > b.StartTime
		}
		if a.LogType != b.LogType {
			return a.LogType < b.LogType
		}
		return a.QuerySample < b.QuerySample
	}
	for i := 1; i < len(entries); i++ {
		for j := i; j > 0 && less(entries[j], entries[j-1]); j-- {
			entries[j], entries[j-1] = entries[j-1], entries[j]
		}
	}
}
