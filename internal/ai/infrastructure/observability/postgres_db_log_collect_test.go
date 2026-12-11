package observability

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	huawei "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

// pagedErrorLogClient 模拟固定总量、按页返回错误日志，可在第 failAfter 页之后报错。
type pagedErrorLogClient struct {
	total     int
	failAfter int // 成功返回的页数；<0 表示不失败
	calls     int
	limits    []int64
}

func (p *pagedErrorLogClient) ListSlowLogs(context.Context, huawei.AKSKCredential, string, string, string, int64, int64, int64, int64) ([]rdsmodel.SlowLog, int32, error) {
	return nil, 0, nil
}

func (p *pagedErrorLogClient) ListErrorLogs(_ context.Context, _ huawei.AKSKCredential, _, _, _ string, _, _ int64, offset, limit int64) ([]rdsmodel.ErrorLog, int32, error) {
	p.limits = append(p.limits, limit)
	if p.failAfter >= 0 && p.calls >= p.failAfter {
		p.calls++
		return nil, 0, errors.New("upstream timeout")
	}
	p.calls++
	rows := []rdsmodel.ErrorLog{}
	for i := int(offset); i < int(offset)+int(limit) && i < p.total; i++ {
		rows = append(rows, rdsmodel.ErrorLog{
			Time: fmt.Sprintf("2026-12-09T15:%02d:00+0000", i%60), Level: "FATAL",
			Content: fmt.Sprintf("2026-12-09 15:%02d:00 UTC [%d] FATAL:  terminating connection due to idle-in-transaction timeout", i%60, 1000+i),
		})
	}
	return rows, int32(p.total), nil
}

func TestCollectDBLogsPaginatesToConfiguredLimit(t *testing.T) {
	logs := &pagedErrorLogClient{total: 450, failAfter: -1}
	collector := newDBLogTestCollector(logs)
	collector.SetDBLogRowLimit(250)
	out, err := collector.Collect(context.Background(), "user-1", dbLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	dbLog := out.DBLogEvidence
	if dbLog == nil || len(dbLog.ErrorLogs) != 250 {
		t.Fatalf("expected 250 error logs, got %+v", dbLog)
	}
	if !dbLog.Truncated || dbLog.ErrorLogTotalCount != 450 || dbLog.PullLimit != 250 {
		t.Fatalf("truncation/total/pull limit must be recorded: %+v", dbLog)
	}
	if got := logs.limits; len(got) != 3 || got[0] != 100 || got[2] != 50 {
		t.Fatalf("page sizes must be capped at 100 and honor remaining rows: %v", got)
	}
	if dbLog.ErrorLogPIDParsed != 250 || dbLog.ErrorLogPIDUnparsed != 0 {
		t.Fatalf("pid coverage counters: %+v", dbLog)
	}
	if dbLog.ErrorLogCoveredStart == 0 || dbLog.ErrorLogCoveredEnd < dbLog.ErrorLogCoveredStart {
		t.Fatalf("covered range must be recorded: %+v", dbLog)
	}
}

func TestCollectDBLogsKeepsPartialPagesOnFailure(t *testing.T) {
	logs := &pagedErrorLogClient{total: 450, failAfter: 2}
	collector := newDBLogTestCollector(logs)
	out, err := collector.Collect(context.Background(), "user-1", dbLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	dbLog := out.DBLogEvidence
	if dbLog == nil || dbLog.Status != aiapp.EvidenceStatusOK || len(dbLog.ErrorLogs) != 200 {
		t.Fatalf("pages fetched before the failure must be kept: %+v", dbLog)
	}
	if !dbLog.Truncated {
		t.Fatalf("partial pull must be marked truncated: %+v", dbLog)
	}
	if len(dbLog.CollectionErrors) != 1 || !strings.HasPrefix(dbLog.CollectionErrors[0], "error_log:") {
		t.Fatalf("failure must be recorded: %+v", dbLog.CollectionErrors)
	}
	for _, missing := range dbLog.MissingEvidence {
		if missing == "postgres_error_log" {
			t.Fatalf("partial error log must not be reported as wholly missing: %+v", dbLog.MissingEvidence)
		}
	}
}

func TestMapPostgresErrorLogEntryParsesPIDAndStripsPrefix(t *testing.T) {
	entry := mapPostgresErrorLogEntry(rdsmodel.ErrorLog{
		Time: "2026-12-09T15:58:01+0000", Level: "LOG",
		Content: "2026-12-09 15:58:01 UTC:10.51.12.7(53422):jgcloud@aurora:[1636385]:LOG:  unexpected EOF on client connection with an open transaction",
	})
	if entry.Pid != 1636385 {
		t.Fatalf("pid must be parsed from the prefix: %+v", entry)
	}
	for _, leaked := range []string{"jgcloud", "aurora", "10.51.12.7", "53422", "[1636385]"} {
		if strings.Contains(entry.ContentSummary, leaked) {
			t.Fatalf("prefix fragment %q leaked into summary: %q", leaked, entry.ContentSummary)
		}
	}
	if !strings.Contains(entry.ContentSummary, "unexpected EOF on client connection with an open transaction") {
		t.Fatalf("message body must survive: %q", entry.ContentSummary)
	}
}

func TestMapPostgresErrorLogEntryKeepsMessagesWithoutPrefix(t *testing.T) {
	entry := mapPostgresErrorLogEntry(rdsmodel.ErrorLog{Time: "t", Level: "ERROR", Content: "ERROR:  deadlock detected"})
	if entry.Pid != 0 || !strings.Contains(entry.ContentSummary, "deadlock detected") {
		t.Fatalf("message without prefix must be unchanged and pid unparsed: %+v", entry)
	}
}

func TestCollectDBLogsFlagsUnparsablePIDs(t *testing.T) {
	logs := &fakeRDSLogClient{
		errorLogs:  []rdsmodel.ErrorLog{{Time: "2026-12-09 15:58:01", Level: "FATAL", Content: "terminating connection due to administrator command"}},
		errorTotal: 1,
	}
	out, err := newDBLogTestCollector(logs).Collect(context.Background(), "user-1", dbLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	dbLog := out.DBLogEvidence
	if dbLog.ErrorLogPIDUnparsed != 1 || dbLog.ErrorLogPIDParsed != 0 {
		t.Fatalf("counters: %+v", dbLog)
	}
	found := false
	for _, limitation := range dbLog.Limitations {
		found = found || limitation == postgresDBLogLimitationPIDMiss
	}
	if !found {
		t.Fatalf("pid-unparsed limitation must be recorded: %+v", dbLog.Limitations)
	}
}
