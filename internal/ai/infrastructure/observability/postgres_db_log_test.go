package observability

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	huawei "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

type fakeRDSLogClient struct {
	slowLogs     []rdsmodel.SlowLog
	slowTotal    int32
	slowErr      error
	errorLogs    []rdsmodel.ErrorLog
	errorTotal   int32
	errorErr     error
	slowOffsets  []int64
	errorOffsets []int64
	startMS      int64
	endMS        int64
}

func (f *fakeRDSLogClient) ListSlowLogs(_ context.Context, _ huawei.AKSKCredential, _, _, _ string, startMS, endMS int64, offset, limit int64) ([]rdsmodel.SlowLog, int32, error) {
	f.startMS, f.endMS = startMS, endMS
	f.slowOffsets = append(f.slowOffsets, offset)
	if f.slowErr != nil {
		return nil, 0, f.slowErr
	}
	if int(offset) >= len(f.slowLogs) {
		return nil, f.slowTotal, nil
	}
	end := int(offset) + int(limit)
	if end > len(f.slowLogs) {
		end = len(f.slowLogs)
	}
	return f.slowLogs[offset:end], f.slowTotal, nil
}

func (f *fakeRDSLogClient) ListErrorLogs(_ context.Context, _ huawei.AKSKCredential, _, _, _ string, _, _ int64, offset, limit int64) ([]rdsmodel.ErrorLog, int32, error) {
	f.errorOffsets = append(f.errorOffsets, offset)
	if f.errorErr != nil {
		return nil, 0, f.errorErr
	}
	if int(offset) >= len(f.errorLogs) {
		return nil, f.errorTotal, nil
	}
	end := int(offset) + int(limit)
	if end > len(f.errorLogs) {
		end = len(f.errorLogs)
	}
	return f.errorLogs[offset:end], f.errorTotal, nil
}

func newDBLogTestCollector(logs huawei.RDSLogClient) *PostgresCollector {
	return NewPostgresCollector(
		&fakeAccountResolver{snapshot: &obsdomain.AccountSnapshot{AccountID: "acc-1", Provider: "huawei_cloud", AuthType: "ak_sk", ProjectID: "proj-1", OwnerTeam: "sre"}},
		&fakeAKSKResolver{cred: huawei.AKSKCredential{AccessKey: "ak", SecretKey: "sk"}},
		&fakeRDSHistory{},
		logs,
		&fakeAccountAccess{},
		time.Second*5,
	)
}

func dbLogTestQuery() aiapp.PostgresEvidenceQuery {
	return aiapp.PostgresEvidenceQuery{
		AccountID: "acc-1", Region: "cn-north-4", InstanceID: "instance-1",
		From: 1700000000, To: 1700003600, Limit: 10,
	}
}

func TestPostgresCollectorCollectsDBLogs(t *testing.T) {
	logs := &fakeRDSLogClient{
		slowLogs: []rdsmodel.SlowLog{{
			Count: "12", Time: "3600.5", LockTime: "120.3", Database: "orders", Users: "svc_order",
			QuerySample: "select * from orders where phone='13800000000' and id=42", Type: "SELECT",
			StartTime: "2023-11-14 22:00:00", ClientIp: "10.1.2.3",
		}},
		slowTotal: 1,
		errorLogs: []rdsmodel.ErrorLog{{
			Time: "2023-11-14 22:01:00", Level: "ERROR",
			Content: "deadlock detected\nDETAIL: Process 123 waits for ShareLock on transaction 456; blocked by process 789.\nSTATEMENT: update orders set status='x' where id=42",
		}},
		errorTotal: 1,
	}
	out, err := newDBLogTestCollector(logs).Collect(context.Background(), "user-1", dbLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if out.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("unexpected status: %+v", out)
	}
	dbLog := out.DBLogEvidence
	if dbLog == nil || dbLog.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("db log evidence missing or not ok: %+v", dbLog)
	}
	if len(dbLog.SlowLogs) != 1 || len(dbLog.ErrorLogs) != 1 {
		t.Fatalf("expected 1 slow + 1 error log, got %+v", dbLog)
	}
	slow := dbLog.SlowLogs[0]
	if strings.Contains(slow.SQLSummary, "13800000000") || strings.Contains(slow.SQLSummary, "42") {
		t.Fatalf("slow log sql summary must strip literals: %q", slow.SQLSummary)
	}
	if strings.Contains(slow.UserHash, "svc_order") {
		t.Fatalf("user must be hashed: %q", slow.UserHash)
	}
	if slow.ClientAddress == "10.1.2.3" {
		t.Fatalf("client ip must be masked: %q", slow.ClientAddress)
	}
	if logs.startMS != 1700000000000 || logs.endMS != 1700003600000 {
		t.Fatalf("window must be converted to ms: %d-%d", logs.startMS, logs.endMS)
	}
	errLog := dbLog.ErrorLogs[0]
	if errLog.ErrorClass != "deadlock_detected" {
		t.Fatalf("deadlock must be classified: %+v", errLog)
	}
	if !errLog.HasStatement {
		t.Fatalf("STATEMENT presence must be marked: %+v", errLog)
	}
	joined := errLog.ContentSummary + " " + errLog.DetailSummary
	if strings.Contains(joined, "update orders") || strings.Contains(joined, "status='x'") {
		t.Fatalf("STATEMENT content must never be persisted: %q", joined)
	}
	if !strings.Contains(errLog.DetailSummary, "ShareLock") {
		t.Fatalf("DETAIL lock chain must be retained: %q", errLog.DetailSummary)
	}
}

func TestPostgresCollectorDBLogPartialFailureIsolatesSides(t *testing.T) {
	logs := &fakeRDSLogClient{
		slowErr:    errors.New("provider permission denied"),
		errorLogs:  []rdsmodel.ErrorLog{{Time: "t", Level: "ERROR", Content: "connection reset by peer"}},
		errorTotal: 1,
	}
	out, err := newDBLogTestCollector(logs).Collect(context.Background(), "user-1", dbLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if out.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("db log failure must not degrade activity evidence: %+v", out)
	}
	dbLog := out.DBLogEvidence
	if dbLog.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("one side failing must keep evidence ok: %+v", dbLog)
	}
	if len(dbLog.ErrorLogs) != 1 || len(dbLog.SlowLogs) != 0 {
		t.Fatalf("error side must survive slow side failure: %+v", dbLog)
	}
	if len(dbLog.MissingEvidence) != 1 || dbLog.MissingEvidence[0] != "postgres_slow_log" {
		t.Fatalf("missing evidence must name the failed side: %+v", dbLog.MissingEvidence)
	}
	if len(dbLog.CollectionErrors) == 0 || !strings.Contains(dbLog.CollectionErrors[0], "slow_log:") {
		t.Fatalf("collection error must be recorded: %+v", dbLog.CollectionErrors)
	}
	if len(out.MissingEvidence) != 0 {
		t.Fatalf("activity missing evidence must stay clean: %+v", out.MissingEvidence)
	}
}

func TestPostgresCollectorDBLogBothSidesFail(t *testing.T) {
	logs := &fakeRDSLogClient{
		slowErr:  errors.New("timeout"),
		errorErr: errors.New("unavailable"),
	}
	out, err := newDBLogTestCollector(logs).Collect(context.Background(), "user-1", dbLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	dbLog := out.DBLogEvidence
	if dbLog.Status != aiapp.EvidenceStatusError {
		t.Fatalf("both sides failing must mark evidence error: %+v", dbLog)
	}
	if len(dbLog.MissingEvidence) != 2 {
		t.Fatalf("both missing entries must be present: %+v", dbLog.MissingEvidence)
	}
	if out.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("activity evidence must be unaffected: %+v", out)
	}
}

func TestMapPostgresErrorLogEntrySanitizesIdentity(t *testing.T) {
	entry := mapPostgresErrorLogEntry(rdsmodel.ErrorLog{
		Time: "t", Level: "FATAL",
		Content: `password authentication failed for user "svc_order" at 192.168.1.10`,
	})
	if strings.Contains(entry.ContentSummary, "svc_order") {
		t.Fatalf("user must be hashed inline: %q", entry.ContentSummary)
	}
	if strings.Contains(entry.ContentSummary, "192.168.1.10") {
		t.Fatalf("ip must be masked inline: %q", entry.ContentSummary)
	}
	if entry.ErrorClass != "auth_failure" {
		t.Fatalf("auth failure class expected: %q", entry.ErrorClass)
	}
}

func TestClassifyPostgresErrorLogClasses(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"ERROR: deadlock detected", "deadlock_detected"},
		{"ERROR: canceling statement due to lock timeout", "lock_timeout"},
		{"ERROR: canceling statement due to statement timeout", "statement_timeout"},
		{"FATAL: password authentication failed for user x", "auth_failure"},
		{"LOG: checkpoint starting: time", "checkpoint_activity"},
		{"ERROR: out of memory detail", "out_of_memory"},
		{"LOG: could not receive data from client: connection reset", "connection_issue"},
		{"FATAL: something entirely unknown", "severe_other"},
		{"LOG: routine vacuum noise", "other"},
	}
	for _, tc := range cases {
		level := "ERROR"
		if strings.HasPrefix(tc.in, "FATAL") {
			level = "FATAL"
		}
		if got := classifyPostgresErrorLog(level, tc.in); got != tc.want {
			t.Fatalf("classify(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSplitPostgresErrorLogContent(t *testing.T) {
	primary, detail, hasDetail, hasStatement := splitPostgresErrorLogContent(
		"deadlock detected\nDETAIL: Process 1 waits\nCONTEXT: while updating\nSTATEMENT: update t set a=1\nHINT: see server log")
	if primary != "deadlock detected" {
		t.Fatalf("primary: %q", primary)
	}
	if !hasDetail || !hasStatement {
		t.Fatalf("flags: detail=%v statement=%v", hasDetail, hasStatement)
	}
	if strings.Contains(detail, "update t set") {
		t.Fatalf("statement must be dropped: %q", detail)
	}
	if !strings.Contains(detail, "Process 1 waits") || !strings.Contains(detail, "while updating") {
		t.Fatalf("detail/context must merge: %q", detail)
	}
}

func TestPostgresCollectorSkipsStatementLevelEntries(t *testing.T) {
	logs := &fakeRDSLogClient{
		errorLogs: []rdsmodel.ErrorLog{
			{Time: "t1", Level: "ERROR", Content: "duplicate key value violates unique constraint \"orders_pkey\""},
			{Time: "t2", Level: "DETAIL", Content: "Key (id)=(42) already exists."},
			{Time: "t3", Level: "STATEMENT", Content: "INSERT INTO orders (id, phone) VALUES (42, '13800000000')"},
			{Time: "t4", Level: "HINT", Content: "See server log for query details."},
		},
		errorTotal: 4,
	}
	out, err := newDBLogTestCollector(logs).Collect(context.Background(), "user-1", dbLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	dbLog := out.DBLogEvidence
	if len(dbLog.ErrorLogs) != 2 {
		t.Fatalf("STATEMENT/HINT level entries must be skipped entirely: %+v", dbLog.ErrorLogs)
	}
	for _, entry := range dbLog.ErrorLogs {
		joined := entry.ContentSummary + " " + entry.DetailSummary
		if strings.Contains(joined, "INSERT INTO") || strings.Contains(joined, "13800000000") {
			t.Fatalf("raw SQL must never enter evidence: %q", joined)
		}
	}
	detail := dbLog.ErrorLogs[1]
	if strings.Contains(detail.ContentSummary, "(42)") {
		t.Fatalf("detail key values must be masked: %q", detail.ContentSummary)
	}
	if !strings.Contains(detail.ContentSummary, "=(?)") {
		t.Fatalf("masked detail key form expected: %q", detail.ContentSummary)
	}
	found := false
	for _, lim := range dbLog.Limitations {
		if strings.Contains(lim, "statement_hint_entries_skipped=2") {
			found = true
		}
	}
	if !found {
		t.Fatalf("skipped count must be visible in limitations: %+v", dbLog.Limitations)
	}
}

func TestSplitPostgresErrorLogContentInlineStatement(t *testing.T) {
	primary, _, _, hasStatement := splitPostgresErrorLogContent("deadlock detected STATEMENT: update t set a=1")
	if !hasStatement {
		t.Fatalf("inline statement must be detected")
	}
	if strings.Contains(primary, "update t") || strings.Contains(primary, "STATEMENT") {
		t.Fatalf("inline statement content must be truncated: %q", primary)
	}
	if primary != "deadlock detected" {
		t.Fatalf("primary text must survive truncation: %q", primary)
	}
}
