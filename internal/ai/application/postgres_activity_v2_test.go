package application

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestFinalizePostgresEvidenceMultiRoundTruncationRetainsEveryRound(t *testing.T) {
	base := int64(1700000000)
	threshold := 1.0
	metric := &MetricEvidenceResult{Status: EvidenceStatusOK, Period: 300, Metrics: []MetricEvidence{{
		Operator: ">", Threshold: &threshold,
		Points: [][2]float64{{float64(base), 2}, {float64(base + 7200), 2}},
	}}}
	sample := func(ts int64) string { return time.Unix(ts, 0).UTC().Format("2006-01-02 15:04:05") }
	sessions := []PostgresSession{}
	pid := int32(1)
	for _, ts := range []int64{base, base + 7200} {
		for i := 0; i < 8; i++ {
			sessions = append(sessions, PostgresSession{
				SessionID: pid, SampleTime: sample(ts + int64(i)*10), SessionStatus: "active",
				TransactionExecutionTime: int32(100 - i), QueryID: "q-round",
			})
			pid++
		}
	}
	out := finalizePostgresEvidenceWithMetric(context.Background(), &fakePostgresEvidenceStore{}, PostgresEvidenceQuery{From: base - 3600, To: base + 8400}, &PostgresEvidenceResult{
		Status: EvidenceStatusOK, Sessions: sessions, WindowStart: base - 3600, WindowEnd: base + 8400,
	}, 3000, metric)
	if out.Status != EvidenceStatusOK || !out.Truncated || len(out.SessionRounds) != 2 {
		t.Fatalf("unexpected multi-round finalized evidence: %+v", out)
	}
	for i, round := range out.SessionRounds {
		if round.LifecycleCount != 8 || round.RetainedLifecycleCount == 0 {
			t.Fatalf("round %d must retain at least one lifecycle after balanced truncation: %+v", i, out.SessionRounds)
		}
	}
	if out.SessionRounds[0].Source != postgresRoundSourceMetricBreach {
		t.Fatalf("metric breach rounds must not be mislabeled as fallback: %+v", out.SessionRounds)
	}
}

func TestDropPostgresLifecycleRoundBalancedAlternatesRounds(t *testing.T) {
	evidence := &PostgresEvidenceResult{
		SessionRounds: []PostgresSessionRound{{RoundID: "round-1"}, {RoundID: "round-2"}},
		SessionLifecycles: []PostgresSessionLifecycle{
			{SessionID: 1, RoundIDs: []string{"round-1"}},
			{SessionID: 2, RoundIDs: []string{"round-1"}},
			{SessionID: 3, RoundIDs: []string{"round-2"}},
			{SessionID: 4, RoundIDs: []string{"round-2"}},
		},
	}
	if !dropPostgresLifecycleRoundBalanced(evidence) || !dropPostgresLifecycleRoundBalanced(evidence) {
		t.Fatalf("balanced drop must make progress: %+v", evidence.SessionLifecycles)
	}
	remaining := map[int32]bool{}
	for _, lifecycle := range evidence.SessionLifecycles {
		remaining[lifecycle.SessionID] = true
	}
	if len(remaining) != 2 || !remaining[1] || !remaining[3] {
		t.Fatalf("two drops must leave the higher-priority lifecycle of each round: %+v", evidence.SessionLifecycles)
	}
}

func TestFinalizePostgresEvidenceRecordsPullLimitAndCoverageWindow(t *testing.T) {
	out := finalizePostgresEvidence(context.Background(), &fakePostgresEvidenceStore{}, PostgresEvidenceQuery{Limit: 150}, &PostgresEvidenceResult{
		Status: EvidenceStatusOK,
		Sessions: []PostgresSession{
			{SessionID: 1, SampleTime: "2023-11-14 22:20:00"},
			{SessionID: 1, SampleTime: "2023-11-14 22:10:00"},
			{SessionID: 2, SampleTime: "2023-11-14 22:15:00"},
		},
	}, 0)
	start, _ := time.ParseInLocation("2006-01-02 15:04:05", "2023-11-14 22:10:00", time.UTC)
	end, _ := time.ParseInLocation("2006-01-02 15:04:05", "2023-11-14 22:20:00", time.UTC)
	if out.PullLimit != 150 || out.CoveredWindowStart != start.Unix() || out.CoveredWindowEnd != end.Unix() {
		t.Fatalf("pull limit/coverage window not recorded: %+v", out)
	}
}

func TestFinalizePostgresEvidenceUsesTimezoneNormalizedSamplesForRounds(t *testing.T) {
	breach := time.Date(2023, 11, 14, 22, 0, 0, 0, time.UTC)
	threshold := 1.0
	metric := &MetricEvidenceResult{Status: EvidenceStatusOK, Period: 300, Metrics: []MetricEvidence{{
		Operator: ">", Threshold: &threshold, Points: [][2]float64{{float64(breach.Unix()), 2}},
	}}}
	// 同一时刻在 UTC+08:00 实例本地时间是次日 06:00。若仍按 UTC 解释无时区文本，
	// 样本会比真实时间晚 8 小时，无法落入本次指标越限轮次。
	out := finalizePostgresEvidenceWithMetric(context.Background(), &fakePostgresEvidenceStore{}, PostgresEvidenceQuery{
		From: breach.Add(-time.Hour).Unix(), To: breach.Add(time.Hour).Unix(), Limit: 2000,
	}, &PostgresEvidenceResult{
		Status: EvidenceStatusOK,
		Sessions: []PostgresSession{{
			SessionID: 42, SampleTime: "2023-11-15T06:00:00+08:00", SessionStatus: "active", TransactionExecutionTime: 120,
		}},
	}, 0, metric)
	if out.Status != EvidenceStatusOK || len(out.SessionRounds) != 1 || out.SessionRounds[0].Source != postgresRoundSourceMetricBreach {
		t.Fatalf("metric round missing: %+v", out)
	}
	if len(out.SessionLifecycles) != 1 || len(out.SessionLifecycles[0].RoundIDs) != 1 {
		t.Fatalf("timezone-normalized sample must join metric round: %+v", out.SessionLifecycles)
	}
	if out.CoveredWindowStart != breach.Unix() || out.CoveredWindowEnd != breach.Unix() {
		t.Fatalf("covered window must use absolute time: start=%d end=%d want=%d", out.CoveredWindowStart, out.CoveredWindowEnd, breach.Unix())
	}
}

func TestPostgresMetricBreachWindowsCloseAtRecoveryPoint(t *testing.T) {
	base := int64(1700000000)
	threshold := 90.0
	windows := postgresMetricBreachWindows(&MetricEvidenceResult{
		Status: EvidenceStatusOK, Period: 300,
		Metrics: []MetricEvidence{{
			Operator: ">", Threshold: &threshold,
			Points: [][2]float64{
				{float64(base), 120},       // 第一次越限
				{float64(base + 300), 10},  // 已恢复，必须关闭第一片段
				{float64(base + 600), 120}, // 很近的第二次越限，不得并入第一次
			},
		}},
	})
	if len(windows) != 2 {
		t.Fatalf("recovery point must split nearby breach episodes: %+v", windows)
	}
}

func TestFinalizedMetricEvidenceKeepsFullBreachWindowsForPostgresRounds(t *testing.T) {
	base := int64(1700000000)
	pointCount := 1800
	breachIndex := 500 // stride_first_last 到 288 点时不会保留该孤立破限点。
	threshold := 90.0
	points := make([][2]float64, 0, pointCount)
	for i := 0; i < pointCount; i++ {
		value := 10.0
		if i == breachIndex {
			value = 120
		}
		points = append(points, [2]float64{float64(base + int64(i)*300), value})
	}
	out := finalizeMetricEvidence(context.Background(), &fakeEvidenceSnapshotStore{}, MetricEvidenceQuery{
		From: base, To: base + int64(pointCount-1)*300, Period: 300, Operator: ">", Threshold: &threshold,
	}, &MetricEvidenceResult{
		Status: EvidenceStatusOK, Period: 300,
		Metrics: []MetricEvidence{{Operator: ">", Threshold: &threshold, Points: points}},
	}, evidenceSnapshotOptions{MaxPointsPerSeries: chatMetricPromptMaxPoints, MaxBytes: maxEvidencePayloadBytes})
	if out.Status != EvidenceStatusOK || len(out.Metrics) != 1 {
		t.Fatalf("metric evidence must remain ok: %+v", out)
	}
	if len(out.Metrics[0].Points) != chatMetricPromptMaxPoints {
		t.Fatalf("test premise requires downsampled points, got %d", len(out.Metrics[0].Points))
	}
	for _, point := range out.Metrics[0].Points {
		if point[1] > threshold {
			t.Fatalf("test premise broken: downsampled points unexpectedly contain the isolated breach")
		}
	}
	if len(out.Metrics[0].BreachWindows) != 1 {
		t.Fatalf("full breach window must survive point downsampling in memory: %+v", out.Metrics[0].BreachWindows)
	}
	windows := postgresMetricBreachWindows(out)
	if len(windows) != 1 {
		t.Fatalf("postgres rounds must use the pre-downsample breach window: %+v", windows)
	}
}

func TestCompressPostgresLifecycleDetailsPreservesDiagnosticTransition(t *testing.T) {
	lifecycle := []PostgresSessionLifecycle{{
		SessionID:   42,
		FirstSample: PostgresSession{SessionID: 42, SessionStatus: "idle", SampleTime: "2023-11-14 22:10:00"},
		LastSample:  PostgresSession{SessionID: 42, SessionStatus: "idle", SampleTime: "2023-11-14 22:13:00"},
		StateTransitions: []PostgresSessionStateTransition{
			{SampleTime: "2023-11-14 22:10:00", SessionStatus: "idle"},
			{SampleTime: "2023-11-14 22:12:00", SessionStatus: "active", TransactionExecutionTime: 300, QueryID: "q-tx"},
			{SampleTime: "2023-11-14 22:13:00", SessionStatus: "idle"},
		},
	}}
	compressPostgresLifecycleDetails(lifecycle, 0)
	if len(lifecycle[0].StateTransitions) != 1 || lifecycle[0].StateTransitions[0].SessionStatus != "active" || lifecycle[0].StateTransitions[0].QueryID != "q-tx" {
		t.Fatalf("diagnostic transition must survive detail compression: %+v", lifecycle[0].StateTransitions)
	}
	occurrences := (&PostgresEvidenceResult{SessionLifecycles: lifecycle}).ClassificationOccurrences()
	if len(occurrences) != 1 || occurrences[0].Session.SessionStatus != "active" || occurrences[0].Session.TransactionExecutionTime != 300 {
		t.Fatalf("compressed lifecycle must still support active transaction classification: %+v", occurrences)
	}
}

func TestCompressPostgresLifecycleDetailsPreservesLockTransition(t *testing.T) {
	lifecycle := []PostgresSessionLifecycle{{
		SessionID: 42,
		StateTransitions: []PostgresSessionStateTransition{
			{SampleTime: "2023-11-14 22:10:00", SessionStatus: "active", TransactionExecutionTime: 900},
			{SampleTime: "2023-11-14 22:11:00", SessionStatus: "active", WaitEventType: "Lock", TransactionExecutionTime: 100, BlockedProcessID: "7"},
			{SampleTime: "2023-11-14 22:12:00", SessionStatus: "idle"},
		},
	}}
	compressPostgresLifecycleDetails(lifecycle, 0)
	if len(lifecycle[0].StateTransitions) != 1 || lifecycle[0].StateTransitions[0].WaitEventType != "Lock" {
		t.Fatalf("lock transition must outrank longer non-lock transition during compression: %+v", lifecycle[0].StateTransitions)
	}
}

func TestPostgresDimensionSnapshotsExposeTimeoutAndPullTruncation(t *testing.T) {
	activity := &PostgresEvidenceResult{
		Status: EvidenceStatusOK, PullLimit: 2,
		CollectionErrors:    []string{"top_sql:rds history top sql query timeout"},
		TopSQLTotalCount:    1,
		TopSQL:              []PostgresTopSQL{{QueryID: "q-1"}},
		WaitEventTotalCount: -1,
		WaitEvents:          []PostgresWaitEvent{{WaitEventName: "lock"}, {WaitEventName: "io"}},
	}
	topSQL := buildPostgresTopSQLEvidence(activity)
	waitEvents := buildPostgresWaitEventEvidence(activity)
	if topSQL == nil || !topSQL.Truncated {
		t.Fatalf("top sql timeout after partial collection must be explicit truncation: %+v", topSQL)
	}
	if waitEvents == nil || !waitEvents.Truncated {
		t.Fatalf("unknown-total wait events at pull limit must be explicit truncation: %+v", waitEvents)
	}
}

func TestCompressPostgresLifecycleDetailsDoesNotLetUnprovenLockHideActiveTransition(t *testing.T) {
	lifecycle := []PostgresSessionLifecycle{{
		SessionID: 42,
		StateTransitions: []PostgresSessionStateTransition{
			{SampleTime: "2023-11-14 22:10:00", SessionStatus: "active", TransactionExecutionTime: 900},
			{SampleTime: "2023-11-14 22:11:00", SessionStatus: "active", WaitEventType: "Lock", TransactionExecutionTime: 100},
		},
	}}
	compressPostgresLifecycleDetails(lifecycle, 0)
	if len(lifecycle[0].StateTransitions) != 1 || lifecycle[0].StateTransitions[0].WaitEventType == "Lock" {
		t.Fatalf("unproven lock signal must not hide direct active evidence: %+v", lifecycle[0].StateTransitions)
	}
}

func TestPostgresLockSourceTruncationIgnoresDimensionOnlyTruncation(t *testing.T) {
	activity := &PostgresEvidenceResult{
		Status: EvidenceStatusOK, Truncated: true, PullLimit: 10,
		SessionTotalCount: 1, TopSQLTotalCount: 2,
		Sessions: []PostgresSession{{SessionID: 1, WaitEventType: "Lock", BlockedProcessID: "2"}},
		TopSQL:   []PostgresTopSQL{{QueryID: "q-1"}},
	}
	out := finalizePostgresEvidence(context.Background(), &fakePostgresEvidenceStore{}, PostgresEvidenceQuery{}, activity, 0)
	if out.LockEvidence == nil || len(out.LockEvidence.Edges) != 1 {
		t.Fatalf("lock evidence missing: %+v", out.LockEvidence)
	}
	for _, limitation := range out.LockEvidence.Limitations {
		if limitation == postgresLockSourceTruncatedLimitation {
			t.Fatalf("dimension-only truncation must not mark session source truncated: %+v", out.LockEvidence.Limitations)
		}
	}
}

func TestPostgresLockSourceTruncationIncludesSessionPullTruncation(t *testing.T) {
	activity := &PostgresEvidenceResult{
		Status: EvidenceStatusOK, PullLimit: 10, SessionTotalCount: 2,
		Sessions: []PostgresSession{{SessionID: 1, WaitEventType: "Lock", BlockedProcessID: "2"}},
	}
	out := finalizePostgresEvidence(context.Background(), &fakePostgresEvidenceStore{}, PostgresEvidenceQuery{}, activity, 0)
	if out.LockEvidence == nil {
		t.Fatalf("lock evidence missing: %+v", out)
	}
	found := false
	for _, limitation := range out.LockEvidence.Limitations {
		if limitation == postgresLockSourceTruncatedLimitation {
			found = true
		}
	}
	if !found {
		t.Fatalf("session pull truncation must be explicit in lock limitations: %+v", out.LockEvidence.Limitations)
	}
}

func TestFinalizePostgresEvidenceDimensionFailureIsPartialAndFailClosed(t *testing.T) {
	store := &fakePostgresEvidenceStore{topSQLErr: errors.New("db down")}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: []PostgresSession{{SessionID: 1, SessionStatus: "active", TransactionExecutionTime: 100}},
		TopSQL:   []PostgresTopSQL{{QueryID: "q-1", SQLSummary: "SELECT ?"}},
	}, 0)
	if out.Status != EvidenceStatusOK {
		t.Fatalf("dimension failure must not fail activity evidence: %+v", out)
	}
	if out.TopSQLEvidence == nil || out.TopSQLEvidence.Status != EvidenceStatusError || out.TopSQLEvidence.EvidenceID != "" || len(out.TopSQLEntries()) != 0 {
		t.Fatalf("unpersisted top sql must fail closed: %+v", out.TopSQLEvidence)
	}
	found := false
	for _, missing := range out.MissingEvidence {
		if missing == "postgres_top_sql" {
			found = true
		}
	}
	if !found {
		t.Fatalf("dimension persist failure must enter missing evidence: %+v", out.MissingEvidence)
	}
}
