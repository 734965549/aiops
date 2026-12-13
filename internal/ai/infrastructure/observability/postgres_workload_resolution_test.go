package observability

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

type captureWorkloadResolver struct {
	query  aiapp.WorkloadResolveQuery
	result *aiapp.WorkloadResolutionEvidenceResult
	err    error
	calls  int
}

func (c *captureWorkloadResolver) ResolveWorkloads(_ context.Context, _ string, q aiapp.WorkloadResolveQuery) (*aiapp.WorkloadResolutionEvidenceResult, error) {
	c.calls++
	c.query = q
	return c.result, c.err
}

func workloadTestSession(pid int32, ip, sample, txStart string, tx int32) rdsmodel.Session {
	status := "idle in transaction"
	app := "legacy-report"
	return rdsmodel.Session{
		SessionId: &pid, ClientIpAddress: &ip, SampleTime: &sample, TransactionStartTime: &txStart,
		TransactionExecutionTime: &tx, SessionStatus: &status, AppName: &app,
	}
}

func mapWorkloadTestSessions(raw []rdsmodel.Session) []aiapp.PostgresSession {
	out := make([]aiapp.PostgresSession, 0, len(raw))
	for _, item := range raw {
		out = append(out, mapPostgresSession(item, time.UTC))
	}
	return out
}

func TestCollectWorkloadResolutionUsesFullIPOnlyInMemory(t *testing.T) {
	raw := []rdsmodel.Session{
		workloadTestSession(11, "10.51.12.7", "2026-12-09 15:46:00", "2026-12-09 15:45:50", 10),
		workloadTestSession(11, "10.51.12.7", "2026-12-09 15:57:00", "2026-12-09 15:45:50", 670),
		workloadTestSession(22, "10.99.1.3", "2026-12-09 15:50:00", "2026-12-09 15:49:00", 900),
	}
	resolver := &captureWorkloadResolver{result: &aiapp.WorkloadResolutionEvidenceResult{
		Status: aiapp.EvidenceStatusOK, Resolutions: []aiapp.WorkloadResolution{{PID: 11, ClientNetwork: "10.51.12.0/24", Granularity: "workload"}},
	}}
	collector := &PostgresCollector{workloads: resolver}
	out := collector.collectWorkloadResolution(context.Background(), "u1", aiapp.PostgresEvidenceQuery{AccountID: "acc-1", Region: "cn-north-4"}, raw, mapWorkloadTestSessions(raw), "huawei_cloud")
	if out == nil || out.Status != aiapp.EvidenceStatusOK || out.Provider != "huawei_cloud" {
		t.Fatalf("result: %+v", out)
	}
	if resolver.query.AccountID != "acc-1" || resolver.query.Region != "cn-north-4" || len(resolver.query.Clients) != 2 {
		t.Fatalf("one client per pid scoped to the account: %+v", resolver.query)
	}
	byPID := map[int32]aiapp.WorkloadResolveClient{}
	for _, client := range resolver.query.Clients {
		byPID[client.PID] = client
	}
	if byPID[11].IP != "10.51.12.7" || byPID[11].ClientNetwork != "10.51.12.0/24" {
		t.Fatalf("the resolver receives the full ip in memory and the masked network for the evidence: %+v", byPID[11])
	}
	wantAnchor := time.Date(2026, 12, 9, 15, 45, 50, 0, time.UTC).Unix()
	if byPID[11].AtUnix != wantAnchor {
		t.Fatalf("the anchor is the transaction start, got %d want %d", byPID[11].AtUnix, wantAnchor)
	}
	encoded := strings.Join([]string{out.Reason, strings.Join(out.Limitations, ","), strings.Join(out.CollectionErrors, ",")}, " ")
	for _, resolution := range out.Resolutions {
		encoded += " " + resolution.ClientNetwork
	}
	if strings.Contains(encoded, "10.51.12.7") || strings.Contains(encoded, "10.99.1.3") {
		t.Fatalf("a full client ip must never appear in the evidence: %s", encoded)
	}
}

func TestCollectWorkloadResolutionDegradesWithoutBreakingCollection(t *testing.T) {
	raw := []rdsmodel.Session{workloadTestSession(11, "10.51.12.7", "2026-12-09 15:46:00", "2026-12-09 15:45:50", 10)}
	mapped := mapWorkloadTestSessions(raw)
	query := aiapp.PostgresEvidenceQuery{AccountID: "acc-1"}

	failing := &PostgresCollector{workloads: &captureWorkloadResolver{err: errors.New("pq: password authentication failed")}}
	out := failing.collectWorkloadResolution(context.Background(), "u", query, raw, mapped, "huawei_cloud")
	if out == nil || out.Status != aiapp.EvidenceStatusError || strings.Contains(out.Reason, "password") {
		t.Fatalf("resolver failure must become a redacted error evidence: %+v", out)
	}
	if none := (&PostgresCollector{}).collectWorkloadResolution(context.Background(), "u", query, raw, mapped, "x"); none != nil {
		t.Fatalf("no resolver configured => evidence absent: %+v", none)
	}
	noIP := []rdsmodel.Session{workloadTestSession(11, "", "2026-12-09 15:46:00", "2026-12-09 15:45:50", 10)}
	resolver := &captureWorkloadResolver{}
	skipped := (&PostgresCollector{workloads: resolver}).collectWorkloadResolution(context.Background(), "u", query, noIP, mapWorkloadTestSessions(noIP), "x")
	if skipped == nil || skipped.Status != aiapp.EvidenceStatusSkipped || resolver.calls != 0 {
		t.Fatalf("sessions without client addresses are skipped without calling the resolver: %+v calls=%d", skipped, resolver.calls)
	}
	if mismatch := (&PostgresCollector{workloads: resolver}).collectWorkloadResolution(context.Background(), "u", query, raw, nil, "x"); mismatch != nil {
		t.Fatalf("raw/mapped misalignment must not guess pid-to-ip pairs: %+v", mismatch)
	}
}

func TestBuildWorkloadClientsCapsAndFallsBackToFirstSeen(t *testing.T) {
	raw := make([]rdsmodel.Session, 0, 15)
	for pid := int32(1); pid <= 15; pid++ {
		raw = append(raw, workloadTestSession(pid, "10.0.0.5", "2026-12-09 15:46:00", "", 10+pid))
	}
	clients := buildWorkloadClients(raw, mapWorkloadTestSessions(raw))
	if len(clients) != workloadResolveMaxPIDs {
		t.Fatalf("clients must be capped at %d: %d", workloadResolveMaxPIDs, len(clients))
	}
	wantFirstSeen := time.Date(2026, 12, 9, 15, 46, 0, 0, time.UTC).Unix()
	for _, client := range clients {
		if client.AtUnix != wantFirstSeen {
			t.Fatalf("without a transaction start time the anchor falls back to the first sample: %+v", client)
		}
		if client.AppName != "legacy-report" {
			t.Fatalf("self-reported application_name must ride along for the binding comparison: %+v", client)
		}
	}
}

func TestDeriveApplicationLogWorkloadScopes(t *testing.T) {
	resolution := &aiapp.WorkloadResolutionEvidenceResult{
		Status: aiapp.EvidenceStatusOK,
		Resolutions: []aiapp.WorkloadResolution{
			{PID: 1, Granularity: "workload", Namespace: "billing", WorkloadKind: "Deployment", WorkloadName: "usage", PodName: "usage-a"},
			// 同一工作负载的另一个 pid：按工作负载去重。
			{PID: 2, Granularity: "workload", Namespace: "billing", WorkloadKind: "Deployment", WorkloadName: "usage", PodName: "usage-b"},
			// 节点级、歧义与未解析不产生范围。
			{PID: 3, Granularity: "node", Namespace: "billing", WorkloadKind: "Deployment", WorkloadName: "node-only"},
			{PID: 4, Granularity: "workload", Ambiguous: true, Namespace: "billing", WorkloadKind: "Deployment", WorkloadName: "ambiguous"},
			{PID: 5, Granularity: "workload", Namespace: "billing", WorkloadKind: "StatefulSet", WorkloadName: "db-proxy", PodName: "db-proxy-0"},
			// 超出上限的第三个工作负载被裁剪。
			{PID: 6, Granularity: "workload", Namespace: "billing", WorkloadKind: "Deployment", WorkloadName: "third", PodName: "third-a"},
		},
	}
	scopes := deriveApplicationLogWorkloadScopes(resolution)
	if len(scopes) != 2 {
		t.Fatalf("dedupe+cap: %+v", scopes)
	}
	if scopes[0].Label() != "billing/Deployment/usage" || scopes[0].PodName != "usage-a" {
		t.Fatalf("first scope: %+v", scopes[0])
	}
	if scopes[1].WorkloadKind != "StatefulSet" {
		t.Fatalf("second scope: %+v", scopes[1])
	}
	attrs := scopes[0].ResourceAttributes()
	if attrs["k8s.namespace.name"] != "billing" || attrs["k8s.deployment.name"] != "usage" || len(attrs) != 2 {
		t.Fatalf("resource attributes: %+v", attrs)
	}
	if got := deriveApplicationLogWorkloadScopes(nil); got != nil {
		t.Fatalf("nil evidence: %+v", got)
	}
	if got := deriveApplicationLogWorkloadScopes(&aiapp.WorkloadResolutionEvidenceResult{Status: aiapp.EvidenceStatusError}); got != nil {
		t.Fatalf("failed evidence must not yield scopes: %+v", got)
	}
}

func TestWorkloadScopeResourceAttributesKindMapping(t *testing.T) {
	for kind, key := range map[string]string{
		"Deployment": "k8s.deployment.name", "StatefulSet": "k8s.statefulset.name",
		"DaemonSet": "k8s.daemonset.name", "Job": "k8s.job.name", "CronJob": "k8s.cronjob.name",
	} {
		scope := aiapp.ApplicationLogWorkloadScope{Namespace: "ns", WorkloadKind: kind, WorkloadName: "w"}
		if attrs := scope.ResourceAttributes(); attrs[key] != "w" {
			t.Fatalf("kind %s must map to %s: %+v", kind, key, attrs)
		}
	}
	unknown := aiapp.ApplicationLogWorkloadScope{Namespace: "ns", WorkloadKind: "BarePod", WorkloadName: "w"}
	if attrs := unknown.ResourceAttributes(); len(attrs) != 0 {
		t.Fatalf("unknown workload kinds are not retrievable: %+v", attrs)
	}
}

// P1-7 共现候选生成测试（design §5.5）：账号名只在内存阶段使用，
// 候选只取无歧义工作负载级解析；证据链路绝不携带账号名。

type captureDBAccountRecorder struct {
	observations []aiapp.DBAccountCooccurrence
	calls        int
}

func (c *captureDBAccountRecorder) RecordDBAccountCooccurrence(_ context.Context, observations []aiapp.DBAccountCooccurrence) error {
	c.calls++
	c.observations = append(c.observations, observations...)
	return nil
}

func workloadTestSessionWithUser(pid int32, ip, user, db, sample, txStart string) rdsmodel.Session {
	session := workloadTestSession(pid, ip, sample, txStart, 10)
	session.UserName = &user
	session.DatabaseName = &db
	return session
}

func TestCooccurrenceReportedFromMemoryPhase(t *testing.T) {
	raw := []rdsmodel.Session{
		workloadTestSessionWithUser(11, "10.51.12.7", "payment_app", "payment", "2026-12-09 15:46:00", "2026-12-09 15:45:50"),
		workloadTestSessionWithUser(22, "10.51.12.8", "report_readonly", "report", "2026-12-09 15:47:00", "2026-12-09 15:46:00"),
		workloadTestSessionWithUser(33, "10.51.12.9", "shared_ops", "ops", "2026-12-09 15:48:00", "2026-12-09 15:47:00"),
	}
	mapped := mapWorkloadTestSessions(raw)
	// 证据侧：账号名已哈希，绝不出现明文。
	for _, session := range mapped {
		if session.UserHash == "" || session.UserHash == "payment_app" || session.UserHash == "report_readonly" {
			t.Fatalf("evidence sessions must carry hash only: %+v", session)
		}
	}
	resolver := &captureWorkloadResolver{result: &aiapp.WorkloadResolutionEvidenceResult{
		Status: aiapp.EvidenceStatusOK, Resolutions: []aiapp.WorkloadResolution{
			{PID: 11, Granularity: "workload", Namespace: "payment", WorkloadKind: "Deployment", WorkloadName: "payment-service", ClusterName: "cce-prod"},
			{PID: 22, Granularity: "workload", Namespace: "report", WorkloadKind: "Deployment", WorkloadName: "report-service", Ambiguous: true},
			{PID: 33, Granularity: "node"},
		},
	}}
	recorder := &captureDBAccountRecorder{}
	collector := &PostgresCollector{workloads: resolver, dbAccounts: recorder}
	out := collector.collectWorkloadResolution(context.Background(), "u1", aiapp.PostgresEvidenceQuery{AccountID: "acc-1", Region: "cn-north-4", InstanceID: "inst-1"}, raw, mapped, "huawei_cloud")
	if out == nil || out.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("resolution: %+v", out)
	}
	// 只有 pid 11 产生候选：pid 22 歧义、pid 33 节点级都不得上报。
	if recorder.calls != 1 || len(recorder.observations) != 1 {
		t.Fatalf("only unambiguous workload-level resolution produces candidates: %+v", recorder.observations)
	}
	obs := recorder.observations[0]
	if obs.AccountName != "payment_app" || obs.DatabaseName != "payment" ||
		obs.Namespace != "payment" || obs.WorkloadName != "payment-service" ||
		obs.InstanceID != "inst-1" || obs.ClusterName != "cce-prod" {
		t.Fatalf("cooccurrence malformed: %+v", obs)
	}
}

func TestCooccurrenceSkippedWithoutRecorderOrUsernames(t *testing.T) {
	raw := []rdsmodel.Session{
		workloadTestSession(11, "10.51.12.7", "2026-12-09 15:46:00", "2026-12-09 15:45:50", 10),
	}
	mapped := mapWorkloadTestSessions(raw)
	resolver := &captureWorkloadResolver{result: &aiapp.WorkloadResolutionEvidenceResult{
		Status: aiapp.EvidenceStatusOK, Resolutions: []aiapp.WorkloadResolution{
			{PID: 11, Granularity: "workload", Namespace: "payment", WorkloadName: "payment-service"},
		},
	}}
	recorder := &captureDBAccountRecorder{}
	collector := &PostgresCollector{workloads: resolver, dbAccounts: recorder}
	// raw 无用户名（rds 未返回）：不产生候选。
	collector.collectWorkloadResolution(context.Background(), "u1", aiapp.PostgresEvidenceQuery{AccountID: "acc-1"}, raw, mapped, "huawei_cloud")
	if recorder.calls != 0 {
		t.Fatalf("no username in memory must skip candidates")
	}
	// 未注入 recorder：不 panic。
	collectorNoRecorder := &PostgresCollector{workloads: resolver}
	raw2 := []rdsmodel.Session{
		workloadTestSessionWithUser(11, "10.51.12.7", "payment_app", "payment", "2026-12-09 15:46:00", "2026-12-09 15:45:50"),
	}
	collectorNoRecorder.collectWorkloadResolution(context.Background(), "u1", aiapp.PostgresEvidenceQuery{AccountID: "acc-1"}, raw2, mapWorkloadTestSessions(raw2), "huawei_cloud")
}
