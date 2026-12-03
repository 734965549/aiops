package pglongtx

import (
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
)

func TestMatchRDSlongTransactionMetric(t *testing.T) {
	s := New()
	score := s.Match(engine.DiagnosisSubject{MetricCode: "SYS.RDS/oldest_transaction_duration"})
	if score < 80 {
		t.Fatalf("rds long transaction metric must score high: %d", score)
	}
}

func TestMatchLabelsFallback(t *testing.T) {
	s := New()
	score := s.Match(engine.DiagnosisSubject{
		Labels: map[string]string{"ces_namespace": "SYS.RDS", "metric_name": "oldest_transaction_duration"},
	})
	if score < 80 {
		t.Fatalf("label-based match must score high: %d", score)
	}
}

func TestMatchUnrelatedReturnsZero(t *testing.T) {
	s := New()
	if score := s.Match(engine.DiagnosisSubject{MetricCode: "SYS.ECS/cpu_util"}); score != 0 {
		t.Fatalf("unrelated subject must score zero: %d", score)
	}
}

func TestEvidencePlanRequiresPostgresActivity(t *testing.T) {
	plan := New().EvidencePlan(engine.DiagnosisSubject{})
	found := false
	for _, req := range plan {
		if req.Type == "postgres_activity" && req.Required {
			found = true
		}
	}
	if !found {
		t.Fatal("postgres_activity must be required in pglongtx plan")
	}
}
