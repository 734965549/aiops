package observability

import (
	"context"
	"strings"
	"testing"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	huawei "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

func newTargetedTestCollector(history *fakeRDSHistory, logs *fakeRDSLogClient) *PostgresCollector {
	return NewPostgresCollector(
		&fakeAccountResolver{snapshot: &obsdomain.AccountSnapshot{AccountID: "acc-1", Provider: "huawei_cloud", AuthType: "ak_sk", ProjectID: "proj-1", OwnerTeam: "sre"}},
		&fakeAKSKResolver{cred: huawei.AKSKCredential{AccessKey: "ak", SecretKey: "sk"}},
		history,
		logs,
		&fakeAccountAccess{},
		time.Second,
	)
}

func targetedTestQuery() aiapp.PostgresEvidenceQuery {
	return aiapp.PostgresEvidenceQuery{
		AccountID: "acc-1", Region: "cn-north-4", InstanceID: "30715ce0000000000000000000000000in03",
		From: 1700000000, To: 1700003600, Limit: 100,
	}
}

// CollectSessionActivity 只拉取会话/等待事件/Top SQL：db 日志与检索子链全部为 nil。
func TestCollectSessionActivitySkipsSubEvidenceChain(t *testing.T) {
	history := &fakeRDSHistory{
		sessions:     []rdsmodel.Session{workloadTestSession(11, "10.51.12.7", "2026-12-09 15:46:00", "2026-12-09 15:45:50", 10)},
		sessionTotal: 1,
		events:       []rdsmodel.Event{{WaitEventType: historyString("Lock"), Count: historyInt32(1)}}, eventTotal: 1,
		topSQL: []rdsmodel.TopSql{{QueryId: historyString("q-1")}}, topTotal: 1,
	}
	logs := &fakeRDSLogClient{slowTotal: 3, errorTotal: 2}
	collector := newTargetedTestCollector(history, logs)
	out, err := collector.CollectSessionActivity(context.Background(), "user-1", targetedTestQuery())
	if err != nil {
		t.Fatalf("collect session activity: %v", err)
	}
	if out.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("unexpected status: %s reason=%s", out.Status, out.Reason)
	}
	if len(out.Sessions) != 1 || len(out.WaitEvents) != 1 || len(out.TopSQL) != 1 {
		t.Fatalf("expected session activity evidence: %+v", out)
	}
	if out.DBLogEvidence != nil || out.WorkloadResolutionEvidence != nil || out.ApplicationLogEvidence != nil || out.TraceEvidence != nil {
		t.Fatalf("activity-only collection must skip sub evidence chain: %+v", out)
	}
}

// CollectDBLogsTargeted 用调用方窄窗口查询慢/错误日志。
func TestCollectDBLogsTargetedUsesNarrowWindow(t *testing.T) {
	history := &fakeRDSHistory{}
	logs := &fakeRDSLogClient{
		slowLogs:  []rdsmodel.SlowLog{{}},
		slowTotal: 1, errorTotal: 0,
	}
	collector := newTargetedTestCollector(history, logs)
	query := targetedTestQuery()
	query.From, query.To = 1700001000, 1700001600
	out, err := collector.CollectDBLogsTargeted(context.Background(), "user-1", query)
	if err != nil {
		t.Fatalf("collect db logs: %v", err)
	}
	if out.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("unexpected status: %s reason=%s", out.Status, out.Reason)
	}
	if out.WindowStart != 1700001000 || out.WindowEnd != 1700001600 {
		t.Fatalf("narrow window not applied: %+v", out)
	}
}

// CollectDBLogsTargeted 在账号不可用时降级为 error 证据而非硬错误（与全量链一致）。
func TestCollectDBLogsTargetedDegradesOnMissingAccount(t *testing.T) {
	collector := NewPostgresCollector(
		&fakeAccountResolver{snapshot: nil},
		&fakeAKSKResolver{cred: huawei.AKSKCredential{AccessKey: "ak", SecretKey: "sk"}},
		&fakeRDSHistory{}, &fakeRDSLogClient{}, &fakeAccountAccess{}, time.Second,
	)
	out, err := collector.CollectDBLogsTargeted(context.Background(), "user-1", targetedTestQuery())
	if err != nil {
		t.Fatalf("expected degraded result not error: %v", err)
	}
	if out.Status != aiapp.EvidenceStatusError || !strings.Contains(out.Reason, "integration account") {
		t.Fatalf("unexpected degradation: %+v", out)
	}
}

// ResolveSessionWorkloads 只为请求 pid 构造解析客户端，完整 IP 只出现在内存查询中。
func TestResolveSessionWorkloadsFiltersToRequestedPids(t *testing.T) {
	history := &fakeRDSHistory{
		sessions: []rdsmodel.Session{
			workloadTestSession(11, "10.51.12.7", "2026-12-09 15:46:00", "2026-12-09 15:45:50", 10),
			workloadTestSession(22, "10.99.1.3", "2026-12-09 15:50:00", "2026-12-09 15:49:00", 900),
			workloadTestSession(33, "10.88.2.5", "2026-12-09 15:51:00", "2026-12-09 15:49:30", 800),
		},
		sessionTotal: 3,
	}
	collector := newTargetedTestCollector(history, &fakeRDSLogClient{})
	resolver := &captureWorkloadResolver{result: &aiapp.WorkloadResolutionEvidenceResult{
		Status: aiapp.EvidenceStatusOK, SchemaVersion: aiapp.WorkloadResolutionEvidenceSchemaV1,
		Resolutions: []aiapp.WorkloadResolution{{PID: 22, ClientNetwork: "10.99.1.0/24", Granularity: "workload", WorkloadName: "reporting"}},
	}}
	collector.SetWorkloadResolver(resolver)
	out, err := collector.ResolveSessionWorkloads(context.Background(), "user-1", targetedTestQuery(), []int32{22, 33})
	if err != nil {
		t.Fatalf("resolve session workloads: %v", err)
	}
	if resolver.calls != 1 {
		t.Fatalf("expected exactly one resolver call, got %d", resolver.calls)
	}
	if len(resolver.query.Clients) != 2 {
		t.Fatalf("expected only requested pids resolved: %+v", resolver.query.Clients)
	}
	for _, client := range resolver.query.Clients {
		if client.PID != 22 && client.PID != 33 {
			t.Fatalf("unrequested pid %d leaked into resolution query", client.PID)
		}
	}
	if out == nil || out.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("unexpected resolution result: %+v", out)
	}
}

// ResolveSessionWorkloads 未配置解析器时如实降级 skipped。
func TestResolveSessionWorkloadsSkippedWithoutResolver(t *testing.T) {
	history := &fakeRDSHistory{
		sessions:     []rdsmodel.Session{workloadTestSession(11, "10.51.12.7", "2026-12-09 15:46:00", "2026-12-09 15:45:50", 10)},
		sessionTotal: 1,
	}
	collector := newTargetedTestCollector(history, &fakeRDSLogClient{})
	out, err := collector.ResolveSessionWorkloads(context.Background(), "user-1", targetedTestQuery(), []int32{11})
	if err != nil {
		t.Fatalf("expected degraded result not error: %v", err)
	}
	if out.Status != aiapp.EvidenceStatusSkipped {
		t.Fatalf("expected skipped without resolver: %+v", out)
	}
}

// ResolveSessionWorkloads 对窗口内无客户端地址的 pid 如实降级，不构造空解析。
func TestResolveSessionWorkloadsSkipsWhenNoClientAddress(t *testing.T) {
	history := &fakeRDSHistory{
		sessions:     []rdsmodel.Session{workloadTestSession(11, "", "2026-12-09 15:46:00", "2026-12-09 15:45:50", 10)},
		sessionTotal: 1,
	}
	collector := newTargetedTestCollector(history, &fakeRDSLogClient{})
	resolver := &captureWorkloadResolver{}
	collector.SetWorkloadResolver(resolver)
	out, err := collector.ResolveSessionWorkloads(context.Background(), "user-1", targetedTestQuery(), []int32{11})
	if err != nil {
		t.Fatalf("expected degraded result not error: %v", err)
	}
	if out.Status != aiapp.EvidenceStatusSkipped {
		t.Fatalf("expected skipped for missing client addresses: %+v", out)
	}
	if resolver.calls != 0 {
		t.Fatalf("resolver must not be called without client addresses")
	}
}
