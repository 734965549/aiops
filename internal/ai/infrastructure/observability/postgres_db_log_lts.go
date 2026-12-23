package observability

import (
	"context"
	"fmt"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	huawei "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

const (
	postgresDBLogCollectionSourceRDS     = "rds_slow_error_log_api"
	postgresDBLogCollectionSourceRDSPLUS = "rds_slow_error_log_api+lts_rds_logs"
)

// ltsDBLogFallbackEnabled 判断当前账号/collector 是否允许使用 LTS 回退：
// 未注入 LTS reader 或账号显式配置 lts_auto_discover=false 时不启用。
func (c *PostgresCollector) ltsDBLogFallbackEnabled(extraConfig []byte) bool {
	return c != nil && c.ltsRDSLogs != nil && huawei.ParseLTSConfig(extraConfig).AutoDiscoveryEnabled()
}

func (c *PostgresCollector) searchLTSDBLogs(
	ctx context.Context,
	cred huawei.AKSKCredential,
	q aiapp.PostgresEvidenceQuery,
	logType string,
	limit int,
) ([]huawei.LTSRDSLogEntry, bool, error) {
	return c.ltsRDSLogs.SearchRDSLogs(ctx, cred, q.ProjectID, q.Region, q.InstanceID, logType, q.From*1000, q.To*1000, limit)
}

// applyLTSSlowLogEntries 复用现有慢日志 mapper/脱敏逻辑，把 LTS 条目写入证据结果。
func applyLTSSlowLogEntries(result *aiapp.PostgresDBLogEvidenceResult, entries []huawei.LTSRDSLogEntry, truncated bool, rdsErr error) {
	result.CollectionSource = postgresDBLogCollectionSourceRDSPLUS
	result.SlowLogTotalCount = int32(len(entries))
	for _, entry := range entries {
		result.SlowLogs = append(result.SlowLogs, mapPostgresSlowLogEntry(ltsSlowLogModel(entry)))
	}
	if rdsErr != nil {
		result.Limitations = append(result.Limitations, "slow_log_rds_api_error_fallback_lts")
	}
	if truncated {
		result.Truncated = true
		result.Limitations = append(result.Limitations, "lts_slow_log_truncated")
	}
}

// applyLTSErrorLogEntries 复用现有错误日志 mapper/脱敏与 STATEMENT/HINT 过滤逻辑。
func applyLTSErrorLogEntries(result *aiapp.PostgresDBLogEvidenceResult, entries []huawei.LTSRDSLogEntry, truncated bool, rdsErr error) {
	result.CollectionSource = postgresDBLogCollectionSourceRDSPLUS
	result.ErrorLogTotalCount = int32(len(entries))
	skipped := 0
	for _, entry := range entries {
		item := ltsErrorLogModel(entry)
		if postgresErrorLogEntrySkippable(item.Level) {
			skipped++
			continue
		}
		result.ErrorLogs = append(result.ErrorLogs, mapPostgresErrorLogEntry(item))
	}
	if skipped > 0 {
		result.Limitations = append(result.Limitations, fmt.Sprintf("statement_hint_entries_skipped=%d", skipped))
	}
	if rdsErr != nil {
		result.Limitations = append(result.Limitations, "error_log_rds_api_error_fallback_lts")
	}
	if truncated {
		result.Truncated = true
		result.Limitations = append(result.Limitations, "lts_error_log_truncated")
	}
	annotateErrorLogPIDCoverage(result)
}

func appendDBLogLTSError(result *aiapp.PostgresDBLogEvidenceResult, errPrefix, label string, err error) {
	result.CollectionErrors = append(result.CollectionErrors, errPrefix+":"+evidenceErrorReason(err, label+" failed"))
}

func ltsSlowLogModel(entry huawei.LTSRDSLogEntry) rdsmodel.SlowLog {
	return rdsmodel.SlowLog{
		Count:        entry.Count,
		Time:         entry.Time,
		LockTime:     entry.LockTime,
		RowsSent:     entry.RowsSent,
		RowsExamined: entry.RowsExamined,
		Database:     entry.Database,
		Users:        entry.User,
		QuerySample:  entry.QuerySample,
		Type:         entry.Operation,
		StartTime:    entry.StartTime,
		ClientIp:     entry.ClientIP,
	}
}

func ltsErrorLogModel(entry huawei.LTSRDSLogEntry) rdsmodel.ErrorLog {
	return rdsmodel.ErrorLog{Time: entry.Time, Level: entry.Level, Content: entry.Content}
}
