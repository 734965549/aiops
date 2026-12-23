package observability

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	huawei "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

type ltsRDSCall struct {
	instanceID string
	logType    string
	fromMS     int64
	toMS       int64
	limit      int
}

type fakeRDSLTSLogReader struct {
	entries   map[string][]huawei.LTSRDSLogEntry
	truncated map[string]bool
	errs      map[string]error
	calls     []ltsRDSCall
}

func (f *fakeRDSLTSLogReader) SearchRDSLogs(_ context.Context, _ huawei.AKSKCredential, _, _, instanceID, logType string, fromMS, toMS int64, limit int) ([]huawei.LTSRDSLogEntry, bool, error) {
	f.calls = append(f.calls, ltsRDSCall{instanceID: instanceID, logType: logType, fromMS: fromMS, toMS: toMS, limit: limit})
	if err := f.errs[logType]; err != nil {
		return nil, false, err
	}
	return f.entries[logType], f.truncated[logType], nil
}

func newDBLogTestCollectorWithConfig(logs huawei.RDSLogClient, extraConfig string) *PostgresCollector {
	return NewPostgresCollector(
		&fakeAccountResolver{snapshot: &obsdomain.AccountSnapshot{
			AccountID: "acc-1", Provider: "huawei_cloud", AuthType: "ak_sk", ProjectID: "proj-1", OwnerTeam: "sre",
			Regions: []string{"cn-north-4"}, ExtraConfig: []byte(extraConfig),
		}},
		&fakeAKSKResolver{cred: huawei.AKSKCredential{AccessKey: "ak", SecretKey: "sk"}},
		&fakeRDSHistory{},
		logs,
		&fakeAccountAccess{},
		time.Second*5,
	)
}

func TestPostgresCollectorFallsBackToLTSRDSLogs(t *testing.T) {
	logs := &fakeRDSLogClient{}
	reader := &fakeRDSLTSLogReader{
		entries: map[string][]huawei.LTSRDSLogEntry{
			huawei.LTSRDSLogTypeSlow: {{
				LogType: huawei.LTSRDSLogTypeSlow, InstanceID: "instance-1", Time: "2023-11-14 22:00:00", StartTime: "2023-11-14 22:00:00",
				Database: "orders", User: "svc_order", ClientIP: "10.1.2.3", Operation: "SELECT", Count: "12",
				QueryTime: "3600.5", LockTime: "120.3", RowsSent: "5", RowsExamined: "100",
				QuerySample: "select * from orders where phone='13800000000' and id=42",
			}},
			huawei.LTSRDSLogTypeError: {
				{
					LogType: huawei.LTSRDSLogTypeError, Time: "2023-11-14 22:01:00", Level: "ERROR",
					Content: "deadlock detected\nDETAIL: Process 123 waits for ShareLock on transaction 456; blocked by process 789.\nSTATEMENT: update orders set status='x' where id=42",
				},
				{LogType: huawei.LTSRDSLogTypeError, Time: "2023-11-14 22:01:01", Level: "STATEMENT", Content: "update orders set status='x' where id=42"},
			},
		},
		truncated: map[string]bool{huawei.LTSRDSLogTypeSlow: true},
	}
	collector := newDBLogTestCollectorWithConfig(logs, `{}`)
	collector.SetRDSLTSLogReader(reader)
	out, err := collector.Collect(context.Background(), "user-1", dbLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	dbLog := out.DBLogEvidence
	if dbLog == nil || dbLog.Status != "ok" || dbLog.CollectionSource != postgresDBLogCollectionSourceRDSPLUS {
		t.Fatalf("LTS fallback evidence wrong: %+v", dbLog)
	}
	if len(dbLog.SlowLogs) != 1 || len(dbLog.ErrorLogs) != 1 {
		t.Fatalf("expected 1 slow + 1 error log from LTS, got %+v", dbLog)
	}
	slow := dbLog.SlowLogs[0]
	if strings.Contains(slow.SQLSummary, "13800000000") || strings.Contains(slow.SQLSummary, "42") {
		t.Fatalf("slow log sql summary must strip literals: %q", slow.SQLSummary)
	}
	if strings.Contains(slow.UserHash, "svc_order") || slow.ClientAddress == "10.1.2.3" {
		t.Fatalf("slow log identity must be sanitized: %+v", slow)
	}
	errLog := dbLog.ErrorLogs[0]
	if errLog.ErrorClass != "deadlock_detected" || !errLog.HasStatement {
		t.Fatalf("error log classification wrong: %+v", errLog)
	}
	joined := errLog.ContentSummary + " " + errLog.DetailSummary
	if strings.Contains(joined, "update orders") || strings.Contains(joined, "status='x'") {
		t.Fatalf("STATEMENT content must never be persisted: %q", joined)
	}
	if !containsLimitation(dbLog.Limitations, "statement_hint_entries_skipped=1") ||
		!containsLimitation(dbLog.Limitations, "lts_slow_log_truncated") || !dbLog.Truncated {
		t.Fatalf("LTS limitations/truncation must be visible: %+v", dbLog)
	}
	if len(reader.calls) != 2 {
		t.Fatalf("expected slow+error LTS queries, got %+v", reader.calls)
	}
	for _, call := range reader.calls {
		if call.instanceID != "instance-1" || call.fromMS != 1700000000000 || call.toMS != 1700003600000 || call.limit != defaultPostgresDBLogRowLimit {
			t.Fatalf("LTS query args wrong: %+v", call)
		}
	}
	if reader.calls[0].logType != huawei.LTSRDSLogTypeSlow || reader.calls[1].logType != huawei.LTSRDSLogTypeError {
		t.Fatalf("LTS log types wrong: %+v", reader.calls)
	}
}

func TestPostgresCollectorLTSFallbackRescuesRDSFailure(t *testing.T) {
	logs := &fakeRDSLogClient{slowErr: errors.New("provider permission denied")}
	reader := &fakeRDSLTSLogReader{entries: map[string][]huawei.LTSRDSLogEntry{
		huawei.LTSRDSLogTypeSlow:  {{LogType: huawei.LTSRDSLogTypeSlow, Time: "t1", QueryTime: "1.0", QuerySample: "select 1"}},
		huawei.LTSRDSLogTypeError: {{LogType: huawei.LTSRDSLogTypeError, Time: "t2", Level: "ERROR", Content: "connection reset by peer"}},
	}}
	collector := newDBLogTestCollectorWithConfig(logs, `{}`)
	collector.SetRDSLTSLogReader(reader)
	out, err := collector.Collect(context.Background(), "user-1", dbLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	dbLog := out.DBLogEvidence
	if dbLog.Status != "ok" || dbLog.CollectionSource != postgresDBLogCollectionSourceRDSPLUS {
		t.Fatalf("LTS must rescue RDS failure: %+v", dbLog)
	}
	if len(dbLog.SlowLogs) != 1 || len(dbLog.ErrorLogs) != 1 || len(dbLog.CollectionErrors) != 0 || len(dbLog.MissingEvidence) != 0 {
		t.Fatalf("rescued evidence must be clean: %+v", dbLog)
	}
	if !containsLimitation(dbLog.Limitations, "slow_log_rds_api_error_fallback_lts") {
		t.Fatalf("RDS fallback limitation expected: %+v", dbLog.Limitations)
	}
}

func TestPostgresCollectorLTSFallbackHonorsOptOut(t *testing.T) {
	logs := &fakeRDSLogClient{
		slowErr:    errors.New("provider permission denied"),
		errorLogs:  []rdsmodel.ErrorLog{{Time: "t", Level: "ERROR", Content: "connection reset by peer"}},
		errorTotal: 1,
	}
	reader := &fakeRDSLTSLogReader{entries: map[string][]huawei.LTSRDSLogEntry{
		huawei.LTSRDSLogTypeSlow: {{LogType: huawei.LTSRDSLogTypeSlow, Time: "t1", QuerySample: "select 1"}},
	}}
	collector := newDBLogTestCollectorWithConfig(logs, `{"lts_auto_discover":false}`)
	collector.SetRDSLTSLogReader(reader)
	out, err := collector.Collect(context.Background(), "user-1", dbLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	dbLog := out.DBLogEvidence
	if len(reader.calls) != 0 {
		t.Fatalf("opting out of LTS auto-discovery must skip LTS fallback: %+v", reader.calls)
	}
	if dbLog.Status != "ok" || dbLog.CollectionSource != postgresDBLogCollectionSourceRDS {
		t.Fatalf("source must stay RDS API when LTS is opted out: %+v", dbLog)
	}
	if len(dbLog.MissingEvidence) != 1 || dbLog.MissingEvidence[0] != "postgres_slow_log" {
		t.Fatalf("failed side must stay missing: %+v", dbLog.MissingEvidence)
	}
	if !hasCollectionErrorPrefix(dbLog.CollectionErrors, "slow_log:") {
		t.Fatalf("RDS failure must stay recorded: %+v", dbLog.CollectionErrors)
	}
}

func TestPostgresCollectorLTSFallbackFailureMarksMissing(t *testing.T) {
	logs := &fakeRDSLogClient{slowErr: errors.New("timeout"), errorErr: errors.New("unavailable")}
	reader := &fakeRDSLTSLogReader{errs: map[string]error{
		huawei.LTSRDSLogTypeSlow:  errors.New("lts slow unavailable"),
		huawei.LTSRDSLogTypeError: errors.New("lts error unavailable"),
	}}
	collector := newDBLogTestCollectorWithConfig(logs, `{}`)
	collector.SetRDSLTSLogReader(reader)
	out, err := collector.Collect(context.Background(), "user-1", dbLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	dbLog := out.DBLogEvidence
	if dbLog.Status != "error" || len(dbLog.MissingEvidence) != 2 {
		t.Fatalf("both RDS and LTS failing must mark both sides missing/error: %+v", dbLog)
	}
	for _, prefix := range []string{"slow_log:", "slow_log_lts:", "error_log:", "error_log_lts:"} {
		if !hasCollectionErrorPrefix(dbLog.CollectionErrors, prefix) {
			t.Fatalf("collection errors must include %q: %+v", prefix, dbLog.CollectionErrors)
		}
	}
	if len(reader.calls) != 2 {
		t.Fatalf("both sides should attempt LTS fallback: %+v", reader.calls)
	}
}

func TestPostgresCollectorPrefersNonEmptyRDSOverLTS(t *testing.T) {
	logs := &fakeRDSLogClient{
		slowLogs:   []rdsmodel.SlowLog{{Time: "t1", Database: "orders", QuerySample: "select 1"}},
		slowTotal:  1,
		errorLogs:  []rdsmodel.ErrorLog{{Time: "t2", Level: "ERROR", Content: "deadlock detected"}},
		errorTotal: 1,
	}
	reader := &fakeRDSLTSLogReader{entries: map[string][]huawei.LTSRDSLogEntry{
		huawei.LTSRDSLogTypeSlow:  {{LogType: huawei.LTSRDSLogTypeSlow, Time: "t1", QuerySample: "select 2"}},
		huawei.LTSRDSLogTypeError: {{LogType: huawei.LTSRDSLogTypeError, Time: "t2", Level: "ERROR", Content: "duplicate"}},
	}}
	collector := newDBLogTestCollectorWithConfig(logs, `{}`)
	collector.SetRDSLTSLogReader(reader)
	out, err := collector.Collect(context.Background(), "user-1", dbLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(reader.calls) != 0 {
		t.Fatalf("non-empty RDS API results must not be replaced by LTS: %+v", reader.calls)
	}
	if out.DBLogEvidence.CollectionSource != postgresDBLogCollectionSourceRDS {
		t.Fatalf("source must stay RDS API: %+v", out.DBLogEvidence)
	}
}

func containsLimitation(limitations []string, want string) bool {
	for _, limitation := range limitations {
		if limitation == want {
			return true
		}
	}
	return false
}

func hasCollectionErrorPrefix(errors []string, prefix string) bool {
	for _, item := range errors {
		if strings.HasPrefix(item, prefix) {
			return true
		}
	}
	return false
}
