package application

import (
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
)

// v2 诊断装配行为 oracle：场景事实与分类必须保真落入诊断附件，
// PG 场景签名必须回填以启用既有场景专属兜底装配。
func TestDiagnosisFromEngineOutputPostgresScenario(t *testing.T) {
	facts := []engine.Fact{{
		Kind: "postgres_session", Statement: "会话 10231 状态 idle in transaction",
		EvidenceIDs: []string{"ev-pg-1"}, Pointer: "/sessions/0",
	}}
	rc := &engine.RootCause{
		Code: "idle_in_transaction", Confidence: "high",
		Summary: "已确认 2/2 条保留会话为空闲长事务", EvidenceIDs: []string{"ev-pg-1"},
	}
	diagnosis := diagnosisFromEngineOutput(facts, rc)
	if diagnosis.scenario != DiagnosisScenarioPostgresLongTransaction {
		t.Fatalf("postgres scenario marker must be set, got %q", diagnosis.scenario)
	}
	if diagnosis.RootCause.Status != "confirmed" || diagnosis.RootCause.Code != "idle_in_transaction" {
		t.Fatalf("high confidence must map confirmed: %+v", diagnosis.RootCause)
	}
	if len(diagnosis.Facts) != 1 || diagnosis.Facts[0].Pointer != "/sessions/0" {
		t.Fatalf("fact anchoring lost: %+v", diagnosis.Facts)
	}
	if diagnosis.Facts[0].EvidenceID != "ev-pg-1" {
		t.Fatalf("evidence id lost: %+v", diagnosis.Facts[0])
	}
}

func TestDiagnosisFromEngineOutputUndetermined(t *testing.T) {
	diagnosis := diagnosisFromEngineOutput(nil, nil)
	if diagnosis.RootCause.Status != "undetermined" {
		t.Fatalf("empty output must stay undetermined: %+v", diagnosis.RootCause)
	}
	if diagnosis.scenario != "" {
		t.Fatalf("no scenario marker without signature: %q", diagnosis.scenario)
	}
	// medium confidence 映射 suspected。
	medium := diagnosisFromEngineOutput(nil, &engine.RootCause{Code: "lock_wait", Confidence: "medium"})
	if medium.RootCause.Status != "suspected" {
		t.Fatalf("medium must map suspected: %+v", medium.RootCause)
	}
}
