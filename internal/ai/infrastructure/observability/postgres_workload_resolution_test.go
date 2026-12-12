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
