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

type countingAppLogPort struct{ calls int }

func (f *countingAppLogPort) CollectApplicationLogs(context.Context, string, aiapp.ApplicationLogCollectQuery) (*aiapp.ApplicationLogEvidenceResult, error) {
	f.calls++
	return &aiapp.ApplicationLogEvidenceResult{Status: aiapp.EvidenceStatusOK}, nil
}

type countingTracePort struct{ calls int }

func (f *countingTracePort) CollectTraces(context.Context, string, aiapp.TraceEvidenceCollectQuery) (*aiapp.TraceEvidenceResult, error) {
	f.calls++
	return &aiapp.TraceEvidenceResult{Status: aiapp.EvidenceStatusOK}, nil
}

func newSkipLogsCollector() *PostgresCollector {
	return NewPostgresCollector(
		&fakeAccountResolver{snapshot: &obsdomain.AccountSnapshot{AccountID: "acc-1", AuthType: "ak_sk", ProjectID: "proj-1"}},
		&fakeAKSKResolver{cred: huawei.AKSKCredential{AccessKey: "ak", SecretKey: "sk"}},
		&fakeRDSHistory{sessions: []rdsmodel.Session{{
			SessionId: historyInt32(1), AppName: historyString("payment-service"),
		}}},
		&fakeRDSLogClient{},
		&fakeAccountAccess{},
		time.Second,
	)
}

func TestPostgresCollectorSkipLogsSkipsLogsAndTrace(t *testing.T) {
	collector := newSkipLogsCollector()
	logs := &countingAppLogPort{}
	traces := &countingTracePort{}
	collector.SetApplicationLogEvidence(logs)
	collector.SetTraceEvidence(traces)

	out, err := collector.Collect(context.Background(), "user-1", aiapp.PostgresEvidenceQuery{
		AccountID: "acc-1", Region: "cn-north-4", InstanceID: "instance-1",
		From: 1700000000, To: 1700003600, SkipLogs: true,
	})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if logs.calls != 0 || traces.calls != 0 {
		t.Fatalf("skip_logs must skip app log and trace collection: logs=%d traces=%d", logs.calls, traces.calls)
	}
	if out.ApplicationLogEvidence != nil || out.TraceEvidence != nil || out.DBLogEvidence != nil {
		t.Fatalf("skip_logs must not populate log/trace evidence: %+v", out)
	}
}

func TestPostgresCollectorDefaultStillCollectsLogsAndTrace(t *testing.T) {
	collector := newSkipLogsCollector()
	logs := &countingAppLogPort{}
	traces := &countingTracePort{}
	collector.SetApplicationLogEvidence(logs)
	collector.SetTraceEvidence(traces)

	if _, err := collector.Collect(context.Background(), "user-1", aiapp.PostgresEvidenceQuery{
		AccountID: "acc-1", Region: "cn-north-4", InstanceID: "instance-1",
		From: 1700000000, To: 1700003600,
	}); err != nil {
		t.Fatalf("collect: %v", err)
	}
	if logs.calls != 1 || traces.calls != 1 {
		t.Fatalf("default query must keep collecting logs/trace: logs=%d traces=%d", logs.calls, traces.calls)
	}
}
