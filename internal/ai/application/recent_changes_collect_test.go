package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
)

type fakeRecentChangesPort struct {
	result *RecentChangesResult
	err    error
	gotQ   RecentChangesQuery
}

func (f *fakeRecentChangesPort) CollectRecentChanges(_ context.Context, _ string, q RecentChangesQuery) (*RecentChangesResult, error) {
	f.gotQ = q
	if f.result != nil {
		return f.result, f.err
	}
	return &RecentChangesResult{Status: EvidenceStatusOK, ApplicationID: q.ApplicationID, WindowStart: q.WindowStart, WindowEnd: q.WindowEnd, Items: []RecentChangeItem{}}, f.err
}

func testAlert() *AlertContext {
	return &AlertContext{
		ID: "a1", Name: "cpu high", ApplicationID: "app-1", ResourceType: "ecs", ResourceName: "ecs-1",
		LastSeenAt: 100000, Labels: map[string]string{},
	}
}

func TestCollectRecentChangesNilPortNoOp(t *testing.T) {
	obs, result := collectRecentChanges(context.Background(), nil, "u", testAlert())
	if obs != nil || result != nil {
		t.Fatal("nil port must be no-op")
	}
}

func TestCollectRecentChangesWindowCentered(t *testing.T) {
	fake := &fakeRecentChangesPort{}
	obs, result := collectRecentChanges(context.Background(), fake, "u", testAlert())
	if result == nil || obs == nil {
		t.Fatal("expected collection for generic scenario")
	}
	// 窗口 = [last_seen - 24h, last_seen]
	if fake.gotQ.WindowEnd != 100000 || fake.gotQ.WindowStart != 100000-24*3600 {
		t.Fatalf("window = [%d,%d]", fake.gotQ.WindowStart, fake.gotQ.WindowEnd)
	}
	if fake.gotQ.ApplicationID != "app-1" || fake.gotQ.Limit != recentChangesLimit {
		t.Fatalf("query = %+v", fake.gotQ)
	}
}

func TestCollectRecentChangesErrorStillProducesObservation(t *testing.T) {
	fake := &fakeRecentChangesPort{err: context.DeadlineExceeded}
	obs, result := collectRecentChanges(context.Background(), fake, "u", testAlert())
	if result.Status != EvidenceStatusError || obs == nil || obs.Status != EvidenceStatusError {
		t.Fatalf("expected error evidence, got %+v", result)
	}
}

func TestEnvelopesFromRecentChangesTypeAlignsPlan(t *testing.T) {
	result := &RecentChangesResult{Status: EvidenceStatusOK, ApplicationID: "app-1", WindowStart: 1, WindowEnd: 2}
	envs := envelopesFromRecentChanges(result)
	if len(envs) != 1 {
		t.Fatalf("expected 1 envelope, got %d", len(envs))
	}
	env := envs[0]
	// Type 必须与 EvidencePlan 需求类型一致——缺失推导按类型判定覆盖。
	if env.Type != "recent_changes" || env.Status != EvidenceStatusOK || env.Subject != "app-1" {
		t.Fatalf("envelope = %+v", env)
	}
	// 与 generic 场景 EvidencePlan 声明类型对齐验证。
	for _, req := range engine.SelectScenario(engine.DiagnosisSubject{}).EvidencePlan(engine.DiagnosisSubject{}) {
		if req.Type == "recent_changes" {
			return
		}
	}
	t.Fatal("generic scenario must declare recent_changes requirement")
}

func TestBuildRecentChangesObservationZeroIsNegativeFinding(t *testing.T) {
	result := &RecentChangesResult{Status: EvidenceStatusOK, ApplicationID: "app-1", Items: []RecentChangeItem{}}
	obs := buildRecentChangesObservation(testAlert(), result)
	if obs.Summary == "" || obs.Status != EvidenceStatusOK {
		t.Fatalf("obs = %+v", obs)
	}
}
