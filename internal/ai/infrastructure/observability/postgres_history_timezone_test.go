package observability

import (
	"context"
	"testing"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	huawei "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

func TestParsePostgresEvidenceLocation(t *testing.T) {
	tests := []struct {
		value      string
		wantOffset int
	}{
		{"UTC", 0}, {"GMT", 0}, {"UTC+08:00", 8 * 3600}, {"utc+8", 8 * 3600},
		{"GMT-12:00", -12 * 3600}, {"Asia/Shanghai", 8 * 3600},
	}
	for _, tt := range tests {
		loc, ok := parsePostgresEvidenceLocation(tt.value)
		if !ok {
			t.Fatalf("%s must parse", tt.value)
		}
		_, offset := time.Date(2026, 1, 1, 0, 0, 0, 0, loc).Zone()
		if offset != tt.wantOffset {
			t.Fatalf("%s offset=%d want %d", tt.value, offset, tt.wantOffset)
		}
	}
	for _, invalid := range []string{"", "Mars/Olympus", "UTC+25:00", "UTC+08:99"} {
		if _, ok := parsePostgresEvidenceLocation(invalid); ok {
			t.Fatalf("%q must not parse", invalid)
		}
	}
}

func TestNormalizePostgresTimestampUsesInstanceTimezone(t *testing.T) {
	loc, ok := parsePostgresEvidenceLocation("UTC+08:00")
	if !ok {
		t.Fatal("UTC+08:00 must parse")
	}
	got := normalizePostgresTimestamp("2023-11-15 06:10:00", loc)
	if got != "2023-11-15T06:10:00+08:00" {
		t.Fatalf("normalized time = %q", got)
	}
	parsed, err := time.Parse(time.RFC3339, got)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2023, 11, 14, 22, 10, 0, 0, time.UTC).Unix()
	if parsed.Unix() != want {
		t.Fatalf("unix=%d want %d", parsed.Unix(), want)
	}
	if raw := normalizePostgresTimestamp("2023-11-15 06:10:00", nil); raw != "2023-11-15 06:10:00" {
		t.Fatalf("unresolved timezone must preserve provider text, got %q", raw)
	}
	if explicit := normalizePostgresTimestamp("2023-11-14T22:10:00Z", loc); explicit != "2023-11-15T06:10:00+08:00" {
		t.Fatalf("explicit absolute time must canonicalize to instance zone, got %q", explicit)
	}
}

type timezoneRDSHistory struct {
	*fakeRDSHistory
	timezone string
	err      error
	calls    int
}

func (f *timezoneRDSHistory) InstanceTimezone(_ context.Context, _ huawei.AKSKCredential, _, _, _ string) (string, error) {
	f.calls++
	return f.timezone, f.err
}

func TestPostgresCollectorNormalizesSampleTimesWithInstanceTimezone(t *testing.T) {
	history := &timezoneRDSHistory{
		fakeRDSHistory: &fakeRDSHistory{
			sessions: []rdsmodel.Session{{
				SessionId: historyInt32(42), SampleTime: historyString("2023-11-15 06:10:00"),
				SessionStartTime: historyString("2023-11-15 05:00:00"), TransactionStartTime: historyString("2023-11-15 05:30:00"),
				QueryStartTime: historyString("2023-11-15 06:00:00"), StateChangeTime: historyString("2023-11-15 06:01:00"),
			}},
			sessionTotal: 1,
			events:       []rdsmodel.Event{{SampleTime: historyString("2023-11-15 06:10:00")}},
			eventTotal:   1,
			topSQL:       []rdsmodel.TopSql{{SampleTime: historyString("2023-11-15 06:10:00")}},
			topTotal:     1,
		},
		timezone: "UTC+08:00",
	}
	collector := NewPostgresCollector(
		&fakeAccountResolver{snapshot: &obsdomain.AccountSnapshot{AccountID: "acc-1", AuthType: "ak_sk", ProjectID: "proj-1"}},
		&fakeAKSKResolver{cred: huawei.AKSKCredential{AccessKey: "ak", SecretKey: "sk"}}, history, &fakeRDSLogClient{}, nil, time.Second,
	)
	out, err := collector.Collect(context.Background(), "", aiapp.PostgresEvidenceQuery{AccountID: "acc-1", Region: "cn-north-4", InstanceID: "instance-1", From: 1, To: 2})
	if err != nil {
		t.Fatal(err)
	}
	if history.calls != 1 || out.SampleTimeTimezone != "UTC+08:00" {
		t.Fatalf("timezone resolution missing: calls=%d result=%+v", history.calls, out)
	}
	if out.Sessions[0].SampleTime != "2023-11-15T06:10:00+08:00" || out.Sessions[0].TransactionStartTime != "2023-11-15T05:30:00+08:00" {
		t.Fatalf("session timestamps not normalized: %+v", out.Sessions[0])
	}
	if out.WaitEvents[0].SampleTime != "2023-11-15T06:10:00+08:00" || out.TopSQL[0].SampleTime != "2023-11-15T06:10:00+08:00" {
		t.Fatalf("dimension timestamps not normalized: wait=%+v top=%+v", out.WaitEvents[0], out.TopSQL[0])
	}
	for _, limitation := range out.Limitations {
		if limitation == postgresSampleTimeTimezoneUnresolved {
			t.Fatalf("resolved timezone must not retain unresolved limitation: %+v", out.Limitations)
		}
	}
}

type blockingTimezoneRDSHistory struct {
	*fakeRDSHistory
}

func (f *blockingTimezoneRDSHistory) InstanceTimezone(ctx context.Context, _ huawei.AKSKCredential, _, _, _ string) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

func TestPostgresCollectorTimezoneLookupTimeoutDoesNotBlockMainEvidence(t *testing.T) {
	history := &blockingTimezoneRDSHistory{fakeRDSHistory: &fakeRDSHistory{
		sessions: []rdsmodel.Session{{SessionId: historyInt32(42), SampleTime: historyString("2023-11-15 06:10:00")}}, sessionTotal: 1,
	}}
	collector := NewPostgresCollector(
		&fakeAccountResolver{snapshot: &obsdomain.AccountSnapshot{AccountID: "acc-1", AuthType: "ak_sk", ProjectID: "proj-1"}},
		&fakeAKSKResolver{cred: huawei.AKSKCredential{AccessKey: "ak", SecretKey: "sk"}}, history, &fakeRDSLogClient{}, nil, 500*time.Millisecond,
	)
	started := time.Now()
	out, err := collector.Collect(context.Background(), "", aiapp.PostgresEvidenceQuery{AccountID: "acc-1", Region: "cn-north-4", InstanceID: "instance-1", From: 1, To: 2})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != aiapp.EvidenceStatusOK || len(out.Sessions) != 1 {
		t.Fatalf("timezone lookup must not block main evidence: %+v", out)
	}
	if elapsed := time.Since(started); elapsed >= 450*time.Millisecond {
		t.Fatalf("optional timezone lookup consumed the main collection budget: %s", elapsed)
	}
}

func TestPostgresCollectorRecordsTimezoneFallbackLimitation(t *testing.T) {
	history := &fakeRDSHistory{
		sessions: []rdsmodel.Session{{SessionId: historyInt32(42), SampleTime: historyString("2023-11-15 06:10:00")}}, sessionTotal: 1,
	}
	collector := NewPostgresCollector(
		&fakeAccountResolver{snapshot: &obsdomain.AccountSnapshot{AccountID: "acc-1", AuthType: "ak_sk", ProjectID: "proj-1"}},
		&fakeAKSKResolver{cred: huawei.AKSKCredential{AccessKey: "ak", SecretKey: "sk"}}, history, &fakeRDSLogClient{}, nil, time.Second,
	)
	out, err := collector.Collect(context.Background(), "", aiapp.PostgresEvidenceQuery{AccountID: "acc-1", Region: "cn-north-4", InstanceID: "instance-1", From: 1, To: 2})
	if err != nil {
		t.Fatal(err)
	}
	if out.Sessions[0].SampleTime != "2023-11-15 06:10:00" {
		t.Fatalf("fallback must preserve provider timestamp text: %+v", out.Sessions[0])
	}
	found := false
	for _, limitation := range out.Limitations {
		if limitation == postgresSampleTimeTimezoneUnresolved {
			found = true
		}
	}
	if !found || out.SampleTimeTimezone != "" {
		t.Fatalf("timezone fallback limitation missing: timezone=%q limitations=%+v", out.SampleTimeTimezone, out.Limitations)
	}
}
