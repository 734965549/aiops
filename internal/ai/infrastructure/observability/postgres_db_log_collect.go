package observability

import (
	"context"
	"errors"
	"fmt"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	huawei "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

const (
	// RDS ListSlowLogsNew/ListErrorLogsNew 的 limit 取值范围为 1~100（SDK 文档）。
	postgresDBLogPageLimit         = 100
	defaultPostgresDBLogRowLimit   = 1000
	postgresDBLogLimitationPIDMiss = "error_log_pid_unparsed"
)

// SetDBLogRowLimit 配置慢日志/错误日志每侧分页拉取行数上限。
// <=0 时恢复默认 1000；实际拉取仍受 collector 总超时约束。
func (c *PostgresCollector) SetDBLogRowLimit(limit int) {
	if c == nil {
		return
	}
	if limit <= 0 {
		limit = defaultPostgresDBLogRowLimit
	}
	c.dbLogRowLimit = limit
}

func (c *PostgresCollector) effectiveDBLogRowLimit() int {
	if c == nil || c.dbLogRowLimit <= 0 {
		return defaultPostgresDBLogRowLimit
	}
	return c.dbLogRowLimit
}

// collectDBLogs 采集同窗同实例的 RDS 慢日志与错误日志。两侧相互独立：
// 单侧失败只记入 db_log 证据的 missing_evidence/collection_errors；
// 两侧都失败时证据整体为 error（无任何可留证数据）。
// 单侧超时/分页中途失败时保留已拉取的分页并标记 truncated，与历史会话拉取口径一致。
// 当 RDS OpenAPI 某侧无数据或失败、账号未关闭 LTS 自动发现时，按 LTS PaaS 日志流回退读取。
func (c *PostgresCollector) collectDBLogs(queryCtx context.Context, cred huawei.AKSKCredential, provider string, extraConfig []byte, q aiapp.PostgresEvidenceQuery) *aiapp.PostgresDBLogEvidenceResult {
	rowLimit := c.effectiveDBLogRowLimit()
	result := &aiapp.PostgresDBLogEvidenceResult{
		Status: aiapp.EvidenceStatusOK, Provider: provider,
		ProjectID: q.ProjectID, ResourceID: q.ResourceID, InstanceID: q.InstanceID,
		WindowStart: q.From, WindowEnd: q.To, CollectedAt: time.Now().Unix(),
		CollectionSource: postgresDBLogCollectionSourceRDS, PullLimit: rowLimit,
	}
	if c.logs == nil {
		result.Status = aiapp.EvidenceStatusError
		result.Reason = "rds log client is not configured"
		result.MissingEvidence = []string{"postgres_slow_log", "postgres_error_log"}
		return result
	}
	slowLogs, slowTotal, slowErr := fetchDBLogPages(queryCtx, rowLimit, func(offset, limit int64) ([]rdsmodel.SlowLog, int32, error) {
		return c.logs.ListSlowLogs(queryCtx, cred, q.ProjectID, q.Region, q.InstanceID, q.From*1000, q.To*1000, offset, limit)
	})
	slowFatal := false
	if len(slowLogs) == 0 && c.ltsDBLogFallbackEnabled(extraConfig) {
		entries, truncated, ltsErr := c.searchLTSDBLogs(queryCtx, cred, q, huawei.LTSRDSLogTypeSlow, rowLimit)
		if ltsErr == nil {
			applyLTSSlowLogEntries(result, entries, truncated, slowErr)
		} else {
			slowFatal = recordDBLogPullFailure(queryCtx, result, "slow_log", "postgres_slow_log", "rds slow log query", slowErr, len(slowLogs))
			appendDBLogLTSError(result, "slow_log_lts", "lts slow log query", ltsErr)
			if len(slowLogs) == 0 {
				result.MissingEvidence = appendPostgresMissing(result.MissingEvidence, "postgres_slow_log")
				slowFatal = true
			}
		}
	} else {
		slowFatal = recordDBLogPullFailure(queryCtx, result, "slow_log", "postgres_slow_log", "rds slow log query", slowErr, len(slowLogs))
		if !slowFatal {
			result.SlowLogTotalCount = slowTotal
			for _, item := range slowLogs {
				result.SlowLogs = append(result.SlowLogs, mapPostgresSlowLogEntry(item))
			}
			result.Truncated = result.Truncated || slowErr != nil || postgresDBLogTruncated(slowTotal, len(slowLogs), rowLimit)
		}
	}
	errorLogs, errorTotal, errorErr := fetchDBLogPages(queryCtx, rowLimit, func(offset, limit int64) ([]rdsmodel.ErrorLog, int32, error) {
		return c.logs.ListErrorLogs(queryCtx, cred, q.ProjectID, q.Region, q.InstanceID, q.From*1000, q.To*1000, offset, limit)
	})
	errorFatal := false
	if len(errorLogs) == 0 && c.ltsDBLogFallbackEnabled(extraConfig) {
		entries, truncated, ltsErr := c.searchLTSDBLogs(queryCtx, cred, q, huawei.LTSRDSLogTypeError, rowLimit)
		if ltsErr == nil {
			applyLTSErrorLogEntries(result, entries, truncated, errorErr)
		} else {
			errorFatal = recordDBLogPullFailure(queryCtx, result, "error_log", "postgres_error_log", "rds error log query", errorErr, len(errorLogs))
			appendDBLogLTSError(result, "error_log_lts", "lts error log query", ltsErr)
			if len(errorLogs) == 0 {
				result.MissingEvidence = appendPostgresMissing(result.MissingEvidence, "postgres_error_log")
				errorFatal = true
			}
		}
	} else {
		errorFatal = recordDBLogPullFailure(queryCtx, result, "error_log", "postgres_error_log", "rds error log query", errorErr, len(errorLogs))
		if !errorFatal {
			result.ErrorLogTotalCount = errorTotal
			skipped := 0
			for _, item := range errorLogs {
				// RDS 把多行事件的续行拆成独立条目：level=STATEMENT 的条目 content
				// 即未脱敏 SQL 原文，level=HINT 无诊断价值，一律不进证据。
				if postgresErrorLogEntrySkippable(item.Level) {
					skipped++
					continue
				}
				result.ErrorLogs = append(result.ErrorLogs, mapPostgresErrorLogEntry(item))
			}
			if skipped > 0 {
				result.Limitations = append(result.Limitations, fmt.Sprintf("statement_hint_entries_skipped=%d", skipped))
			}
			result.Truncated = result.Truncated || errorErr != nil || postgresDBLogTruncated(errorTotal, len(errorLogs), rowLimit)
			annotateErrorLogPIDCoverage(result)
		}
	}
	if slowFatal && errorFatal {
		result.Status = aiapp.EvidenceStatusError
		result.Reason = "rds slow log and error log queries both failed"
		return result
	}
	return result
}

// recordDBLogPullFailure 记录单侧日志拉取失败；返回 true 表示该侧没有任何可留证数据（整侧缺失）。
// 已拉到部分分页时只记 collection_errors 并交给调用方标记 truncated。
func recordDBLogPullFailure(ctx context.Context, result *aiapp.PostgresDBLogEvidenceResult, errPrefix, missing, label string, err error, fetched int) bool {
	if err == nil {
		return false
	}
	reason := evidenceErrorReason(err, label+" failed")
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		reason = label + " timeout"
	}
	result.CollectionErrors = append(result.CollectionErrors, errPrefix+":"+reason)
	if fetched > 0 {
		return false
	}
	result.MissingEvidence = appendPostgresMissing(result.MissingEvidence, missing)
	return true
}

// annotateErrorLogPIDCoverage 统计 pid 解析覆盖并记录实际覆盖的时间范围，
// 让诊断区分“窗口内没有该 pid 的结束日志”与“日志格式无法解析出 pid”。
func annotateErrorLogPIDCoverage(result *aiapp.PostgresDBLogEvidenceResult) {
	for _, entry := range result.ErrorLogs {
		if entry.Pid > 0 {
			result.ErrorLogPIDParsed++
		} else {
			result.ErrorLogPIDUnparsed++
		}
	}
	if result.ErrorLogPIDUnparsed > 0 && result.ErrorLogPIDParsed == 0 {
		result.Limitations = append(result.Limitations, postgresDBLogLimitationPIDMiss)
	}
	if start, end, ok := evidence.PostgresErrorLogTimeRange(result.ErrorLogs); ok {
		result.ErrorLogCoveredStart, result.ErrorLogCoveredEnd = start, end
	}
}

func postgresDBLogTruncated(total int32, fetched, rowLimit int) bool {
	if total > int32(fetched) {
		return true
	}
	return total < 0 && rowLimit > 0 && fetched >= rowLimit
}

// fetchDBLogPages 慢/错误日志分页拉取：日志 API 的 offset 是 int64 行偏移，
// 与历史会话分页语义一致但类型不同，因此独立实现。出错时返回已拉取的分页（调用方决定是否保留）。
func fetchDBLogPages[T any](ctx context.Context, maxRows int, fetch func(offset, limit int64) ([]T, int32, error)) ([]T, int32, error) {
	if maxRows <= 0 {
		maxRows = defaultPostgresDBLogRowLimit
	}
	out := make([]T, 0, minInt(maxRows, postgresDBLogPageLimit))
	var total int32
	for offset := 0; offset < maxRows; {
		if err := ctx.Err(); err != nil {
			return out, total, err
		}
		limit := int64(postgresDBLogPageLimit)
		if remaining := maxRows - offset; remaining < int(limit) {
			limit = int64(remaining)
		}
		rows, rowTotal, err := fetch(int64(offset), limit)
		if err != nil {
			return out, total, err
		}
		total = rowTotal
		out = append(out, rows...)
		if len(rows) < int(limit) || (total > 0 && len(out) >= int(total)) {
			break
		}
		offset += len(rows)
		if len(rows) == 0 {
			break
		}
	}
	return out, total, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
