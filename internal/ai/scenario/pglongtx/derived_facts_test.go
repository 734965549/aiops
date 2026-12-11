package pglongtx

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func inTxLifecycle(pid int32, xactStart, queryStart, stateChange string, maxSeconds int32, rounds ...string) evidence.PostgresSessionLifecycle {
	return evidence.PostgresSessionLifecycle{
		SessionID: pid, FirstSeen: xactStart, LastSeen: stateChange, SampleCount: 3,
		TransactionStartTimes: []string{xactStart}, MaxTransactionExecutionTime: maxSeconds, RoundIDs: rounds,
		StateTransitions: []evidence.PostgresSessionStateTransition{{
			SampleTime: stateChange, SessionStatus: "idle in transaction",
			TransactionStartTime: xactStart, QueryStartTime: queryStart, StateChangeTime: stateChange,
			TransactionExecutionTime: maxSeconds,
		}},
		LastSample: evidence.PostgresSession{SessionID: pid, SampleTime: stateChange, SessionStatus: "idle in transaction", TransactionExecutionTime: maxSeconds},
	}
}

func endedLifecycle(pid int32, xactStart string, maxSeconds int32, rounds ...string) evidence.PostgresSessionLifecycle {
	lifecycle := inTxLifecycle(pid, xactStart, xactStart, xactStart, maxSeconds, rounds...)
	lifecycle.LastSample = evidence.PostgresSession{SessionID: pid, SessionStatus: "idle", TransactionExecutionTime: 0}
	return lifecycle
}

func activityWith(lifecycles ...evidence.PostgresSessionLifecycle) *evidence.PostgresEvidenceResult {
	return &evidence.PostgresEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-pg-v2", SessionLifecycles: lifecycles,
	}
}

func timelineStatements(facts []engine.Fact) []string {
	out := []string{}
	for _, fact := range facts {
		if fact.Kind == "postgres_transaction_timeline" {
			out = append(out, fact.Statement)
		}
	}
	return out
}

func TestFirstStatementFactDistinguishesSingleStatementTransactions(t *testing.T) {
	single := activityWith(inTxLifecycle(101, "2026-12-09 15:45:50", "2026-12-09 15:45:50", "2026-12-09 15:45:51", 600))
	statements := timelineStatements(deriveActivityFacts(single))
	if len(statements) == 0 || !strings.Contains(statements[0], "仅相差 0 秒") || !strings.Contains(statements[0], "只出现过当前这一条语句") {
		t.Fatalf("query_start == xact_start must report a single-statement transaction: %v", statements)
	}
	multi := activityWith(inTxLifecycle(102, "2026-12-09 15:45:50", "2026-12-09 15:50:00", "2026-12-09 15:50:01", 900))
	statements = timelineStatements(deriveActivityFacts(multi))
	if len(statements) == 0 || !strings.Contains(statements[0], "晚 250 秒") || !strings.Contains(statements[0], "已执行过其他语句") {
		t.Fatalf("query_start well after xact_start must report earlier statements: %v", statements)
	}
	for _, fact := range deriveActivityFacts(multi) {
		if fact.Kind == "postgres_transaction_timeline" && fact.Pointer == "" {
			t.Fatalf("timeline facts must carry anchors: %+v", fact)
		}
	}
}

func TestIdleStartFactUsesStateChange(t *testing.T) {
	activity := activityWith(inTxLifecycle(101, "2026-12-09 15:45:50", "2026-12-09 15:45:50", "2026-12-09 15:46:10", 600))
	facts := deriveActivityFacts(activity)
	found := false
	for _, fact := range facts {
		if strings.Contains(fact.Statement, "自 2026-12-09 15:46:10（state_change）起处于 idle in transaction") {
			found = true
			if fact.Pointer != "/session_lifecycles/0/state_transitions/0/state_change_time" {
				t.Fatalf("idle start anchor: %s", fact.Pointer)
			}
		}
	}
	if !found {
		t.Fatalf("idle start fact missing: %v", timelineStatements(facts))
	}
}

func TestTimelineFactsSkipUnparsableTimestamps(t *testing.T) {
	lifecycle := inTxLifecycle(101, "garbage", "2026-12-09 15:45:50", "", 600)
	if facts := timelineFacts(activityWith(lifecycle)); len(facts) != 0 {
		t.Fatalf("unparsable xact_start and empty state_change must derive nothing: %+v", facts)
	}
	if facts := timelineFacts(&evidence.PostgresEvidenceResult{Status: evidence.EvidenceStatusOK, EvidenceID: "e", Sessions: []evidence.PostgresSession{{SessionID: 1}}}); facts != nil {
		t.Fatalf("v1 payload has no lifecycles: %+v", facts)
	}
}

func TestRoundsFactNeedsMultipleRounds(t *testing.T) {
	activity := activityWith(endedLifecycle(1, "2026-12-09 15:00:00", 300))
	activity.SessionRounds = []evidence.PostgresSessionRound{{RoundID: "round-1", WindowStart: 1796304600, WindowEnd: 1796308800, LifecycleCount: 2}}
	if _, ok := roundsFact(activity); ok {
		t.Fatalf("single round must not produce a rounds fact")
	}
	activity.SessionRounds = append(activity.SessionRounds, evidence.PostgresSessionRound{RoundID: "round-2", WindowStart: 1796310000, WindowEnd: 1796312400, LifecycleCount: 1})
	fact, ok := roundsFact(activity)
	if !ok || !strings.Contains(fact.Statement, "共越限 2 轮") || !strings.Contains(fact.Statement, "round-2") || fact.Pointer != "/session_rounds/0" {
		t.Fatalf("rounds fact: %+v ok=%v", fact, ok)
	}
}

func TestSimultaneousStartInference(t *testing.T) {
	activity := activityWith(
		inTxLifecycle(101, "2026-12-09 15:45:50", "2026-12-09 15:45:50", "2026-12-09 15:46:00", 600),
		inTxLifecycle(102, "2026-12-09 15:45:52", "2026-12-09 15:45:52", "2026-12-09 15:46:00", 598),
		inTxLifecycle(103, "2026-12-09 15:45:54", "2026-12-09 15:45:54", "2026-12-09 15:46:00", 596),
		inTxLifecycle(104, "2026-12-09 16:30:00", "2026-12-09 16:30:00", "2026-12-09 16:31:00", 60),
	)
	inference, ok := simultaneousStartInference(activity)
	if !ok || inference.Confidence != "medium" || !strings.Contains(inference.Statement, "3 个会话（101、102、103）在 4 秒内") {
		t.Fatalf("cluster inference: %+v ok=%v", inference, ok)
	}
	if len(inference.Anchors) != 3 || inference.Anchors[0].Pointer != "/session_lifecycles/0/transaction_start_times/0" {
		t.Fatalf("anchors must point at transaction start times: %+v", inference.Anchors)
	}
	scattered := activityWith(
		inTxLifecycle(101, "2026-12-09 15:00:00", "2026-12-09 15:00:00", "2026-12-09 15:01:00", 60),
		inTxLifecycle(102, "2026-12-09 15:30:00", "2026-12-09 15:30:00", "2026-12-09 15:31:00", 60),
	)
	if _, ok := simultaneousStartInference(scattered); ok {
		t.Fatalf("far apart starts must not form a cluster")
	}
}

func TestDurationCapInference(t *testing.T) {
	activity := activityWith(
		endedLifecycle(201, "2026-12-09 15:00:00", 1790, "round-1"),
		endedLifecycle(202, "2026-12-09 16:00:00", 1810, "round-2"),
		endedLifecycle(203, "2026-12-09 17:00:00", 120, "round-2"),
		inTxLifecycle(204, "2026-12-09 18:00:00", "2026-12-09 18:00:00", "2026-12-09 18:30:00", 1800, "round-3"),
	)
	inference, ok := durationCapInference(activity)
	if !ok || !strings.Contains(inference.Statement, "2 个已结束的长事务（会话 201、202）") || !strings.Contains(inference.Statement, "1790 ~ 1810 秒") || inference.Confidence != "low" {
		t.Fatalf("duration cap inference: %+v ok=%v", inference, ok)
	}
	for _, anchor := range inference.Anchors {
		if !strings.HasSuffix(anchor.Pointer, "/max_transaction_execution_time") {
			t.Fatalf("anchor pointer: %+v", anchor)
		}
	}
	sameRound := activityWith(
		endedLifecycle(201, "2026-12-09 15:00:00", 1790, "round-1"),
		endedLifecycle(202, "2026-12-09 16:00:00", 1810, "round-1"),
	)
	if _, ok := durationCapInference(sameRound); ok {
		t.Fatalf("two ended transactions in one round are not enough evidence of a shared cap")
	}
	spread := activityWith(
		endedLifecycle(201, "2026-12-09 15:00:00", 100, "round-1"),
		endedLifecycle(202, "2026-12-09 16:00:00", 900, "round-2"),
		endedLifecycle(203, "2026-12-09 17:00:00", 5000, "round-3"),
	)
	if _, ok := durationCapInference(spread); ok {
		t.Fatalf("dispersed durations must not suggest a cap")
	}
}

func TestPlatformInferencesAppendDerivedOnlyWhenClassified(t *testing.T) {
	activity := activityWith(
		endedLifecycle(201, "2026-12-09 15:00:00", 1790, "round-1"),
		endedLifecycle(202, "2026-12-09 15:00:02", 1810, "round-2"),
	)
	if got := PlatformInferences("undetermined", activity); len(got) != 0 {
		t.Fatalf("undetermined root cause must not receive inferred patterns: %+v", got)
	}
	got := PlatformInferences("idle_in_transaction", activity)
	var cluster, duration bool
	for _, inference := range got {
		cluster = cluster || strings.Contains(inference.Statement, "先后开启事务")
		duration = duration || strings.Contains(inference.Statement, "时长趋同")
	}
	if !cluster || !duration {
		t.Fatalf("classified diagnosis must append cluster and duration cap inferences: %+v", got)
	}
}
