package engine

import (
	"testing"
	"time"
)

func TestReuseHistoricalEvidenceAlwaysReusable(t *testing.T) {
	ev := ReusableEvidence{EvidenceID: "ev-1", Type: "metrics", Status: "ok",
		CollectedAt: time.Now().Add(-72 * time.Hour)}
	d := EvaluateEvidenceReuse(ev, time.Now())
	if !d.Reusable || d.Reason != "historical" {
		t.Fatalf("historical evidence must always reuse: %+v", d)
	}
}

func TestReuseCurrentStateWithinTTL(t *testing.T) {
	now := time.Now()
	ev := ReusableEvidence{EvidenceID: "ev-2", Type: "postgres_activity", Status: "ok",
		CollectedAt: now.Add(-3 * time.Minute)}
	d := EvaluateEvidenceReuse(ev, now)
	if !d.Reusable || d.Reason != "fresh" {
		t.Fatalf("fresh current-state evidence must reuse: %+v", d)
	}
}

func TestReuseCurrentStateExpired(t *testing.T) {
	now := time.Now()
	ev := ReusableEvidence{EvidenceID: "ev-3", Type: "postgres_activity", Status: "ok",
		CollectedAt: now.Add(-6 * time.Minute)}
	d := EvaluateEvidenceReuse(ev, now)
	if d.Reusable || d.Reason != "expired" {
		t.Fatalf("expired current-state evidence must not reuse: %+v", d)
	}
}

func TestPostgresDimensionEvidenceUsesCurrentStateTTL(t *testing.T) {
	now := time.Now()
	for _, evidenceType := range []string{"postgres_top_sql", "postgres_wait_events", "postgres_db_log", "workload_resolution", "application_log"} {
		d := EvaluateEvidenceReuse(ReusableEvidence{
			EvidenceID: "ev-" + evidenceType, Type: evidenceType, Status: "ok", CollectedAt: now.Add(-6 * time.Minute),
		}, now)
		if d.Reusable || d.Reason != "expired" {
			t.Fatalf("%s must follow current-state ttl: %+v", evidenceType, d)
		}
	}
}

func TestReuseNonOKNeverReusable(t *testing.T) {
	ev := ReusableEvidence{EvidenceID: "ev-4", Type: "metrics", Status: "error",
		CollectedAt: time.Now()}
	d := EvaluateEvidenceReuse(ev, time.Now())
	if d.Reusable || d.Reason != "non_ok" {
		t.Fatalf("non-ok evidence must never reuse: %+v", d)
	}
}

func TestFilterReusableEvidencePartitions(t *testing.T) {
	now := time.Now()
	reusable, decisions := FilterReusableEvidence([]ReusableEvidence{
		{EvidenceID: "ev-ok", Type: "metrics", Status: "ok", CollectedAt: now.Add(-time.Hour)},
		{EvidenceID: "ev-expired", Type: "postgres_lock", Status: "ok", CollectedAt: now.Add(-time.Hour)},
	}, now)
	if !reusable["ev-ok"] || reusable["ev-expired"] {
		t.Fatalf("partition wrong: %+v", reusable)
	}
	if len(decisions) != 2 {
		t.Fatalf("decisions must cover all evidence: %+v", decisions)
	}
}
