package application

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"
)

type fakeCollectJobRepo struct {
	jobs    map[string]*EvidenceCollectJob
	byDedup map[string]string
}

func newFakeCollectJobRepo() *fakeCollectJobRepo {
	return &fakeCollectJobRepo{jobs: map[string]*EvidenceCollectJob{}, byDedup: map[string]string{}}
}

func (f *fakeCollectJobRepo) Enqueue(ctx context.Context, job *EvidenceCollectJob) (bool, error) {
	if _, exists := f.byDedup[job.DedupKey]; exists {
		return false, nil
	}
	copied := *job
	f.jobs[job.JobID] = &copied
	f.byDedup[job.DedupKey] = job.JobID
	return true, nil
}

func (f *fakeCollectJobRepo) HasActiveJob(ctx context.Context, alertID, collector string) (bool, error) {
	for _, job := range f.jobs {
		if job.AlertID == alertID && job.Collector == collector &&
			(job.Status == EvidenceCollectStatusPending || job.Status == EvidenceCollectStatusRunning) {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeCollectJobRepo) LatestFinishedAt(ctx context.Context, alertID, collector string) (*time.Time, error) {
	var latest *time.Time
	for _, job := range f.jobs {
		if job.AlertID == alertID && job.Collector == collector && job.FinishedAt != nil &&
			(job.Status == EvidenceCollectStatusDone || job.Status == EvidenceCollectStatusFailed) {
			if latest == nil || job.FinishedAt.After(*latest) {
				latest = job.FinishedAt
			}
		}
	}
	return latest, nil
}

func (f *fakeCollectJobRepo) ListDuePending(ctx context.Context, now time.Time, limit int) ([]*EvidenceCollectJob, error) {
	out := []*EvidenceCollectJob{}
	for _, job := range f.jobs {
		if job.Status == EvidenceCollectStatusPending && (job.RunAfter == nil || !job.RunAfter.After(now)) {
			out = append(out, job)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].JobID < out[j].JobID })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeCollectJobRepo) Claim(ctx context.Context, jobID string, now time.Time) (bool, error) {
	job, ok := f.jobs[jobID]
	if !ok || job.Status != EvidenceCollectStatusPending {
		return false, nil
	}
	job.Status = EvidenceCollectStatusRunning
	job.StartedAt = &now
	job.Attempts++
	return true, nil
}

func (f *fakeCollectJobRepo) Finish(ctx context.Context, jobID, status, reason, evidenceID string, now time.Time) error {
	job, ok := f.jobs[jobID]
	if !ok {
		return nil
	}
	job.Status = status
	job.Reason = reason
	job.EvidenceID = evidenceID
	job.FinishedAt = &now
	return nil
}

func (f *fakeCollectJobRepo) FailStaleRunning(ctx context.Context, staleBefore time.Time, now time.Time) (int, error) {
	n := 0
	for _, job := range f.jobs {
		if job.Status == EvidenceCollectStatusRunning && job.StartedAt != nil && job.StartedAt.Before(staleBefore) {
			job.Status = EvidenceCollectStatusFailed
			job.Reason = "worker_restart"
			n++
		}
	}
	return n, nil
}

func collectTestAlert() *AlertContext {
	alert := longTransactionTestAlert()
	alert.ID = "al-1"
	alert.LifecycleSeq = 1
	alert.OccurrenceCount = 1
	alert.FirstSeenAt = time.Now().Unix() - 600
	alert.LastSeenAt = time.Now().Unix()
	return alert
}

func newCollectService(repo *fakeCollectJobRepo, port PostgresEvidencePort) (*EvidenceCollectService, *fakeEvidenceLinkPort) {
	links := &fakeEvidenceLinkPort{}
	store := &fakePostgresEvidenceStore{}
	svc := NewEvidenceCollectService(repo, port, store, links, 0, 15*time.Minute)
	return svc, links
}

func TestEnqueueAlertTriggerHappyPath(t *testing.T) {
	repo := newFakeCollectJobRepo()
	svc, _ := newCollectService(repo, &fakePostgresEvidencePort{})
	if !svc.EnqueueAlertTrigger(context.Background(), collectTestAlert()) {
		t.Fatal("expected enqueue")
	}
	if len(repo.jobs) != 1 {
		t.Fatalf("expected 1 job, got %d", len(repo.jobs))
	}
	for _, job := range repo.jobs {
		if job.Status != EvidenceCollectStatusPending {
			t.Fatalf("job must be pending: %+v", job)
		}
		if job.Query.InstanceID == "" || job.Query.AccountID == "" {
			t.Fatalf("query must be frozen at enqueue: %+v", job.Query)
		}
		if job.Timing != EvidenceCollectTimingAlert || job.Collector != EvidenceCollectCollectorPostgresV2 {
			t.Fatalf("collector/timing wrong: %+v", job)
		}
		if job.MetricQuery == nil || job.MetricQuery.Metric != postgresLongTransactionMetric || job.MetricQuery.Threshold == nil {
			t.Fatalf("metric query must be frozen for v2 round derivation: %+v", job.MetricQuery)
		}
	}
}

func TestEnqueueAlertTriggerNotApplicable(t *testing.T) {
	repo := newFakeCollectJobRepo()
	svc, _ := newCollectService(repo, &fakePostgresEvidencePort{})
	if svc.EnqueueAlertTrigger(context.Background(), evidenceTestAlert()) {
		t.Fatal("non postgres alert must not enqueue")
	}
	if len(repo.jobs) != 0 {
		t.Fatal("no row expected for non postgres alert")
	}
	// 缺少 RDS 实例定位的 postgres 告警同样不入队。
	alert := collectTestAlert()
	delete(alert.Labels, "rds_cluster_id")
	delete(alert.Labels, "cloud_resource_id")
	if svc.EnqueueAlertTrigger(context.Background(), alert) {
		t.Fatal("alert without instance must not enqueue")
	}
}

func TestEnqueueAlertTriggerRDSConnectionUsage(t *testing.T) {
	repo := newFakeCollectJobRepo()
	svc, _ := newCollectService(repo, &fakePostgresEvidencePort{})
	alert := rdsConnectionTestAlert()
	alert.ID = "al-rds-conn-1"
	alert.LifecycleSeq = 1
	alert.OccurrenceCount = 1
	if !svc.EnqueueAlertTrigger(context.Background(), alert) {
		t.Fatal("rds connection usage alert must enqueue postgres evidence collection")
	}
	if len(repo.jobs) != 1 {
		t.Fatalf("expected 1 job, got %d", len(repo.jobs))
	}
	for _, job := range repo.jobs {
		if job.MetricQuery == nil || job.MetricQuery.Metric != "rds083_conn_usage" {
			t.Fatalf("connection usage metric query must be frozen: %+v", job.MetricQuery)
		}
		if job.Query.InstanceID != "rds-instance-1" {
			t.Fatalf("postgres query must target rds instance: %+v", job.Query)
		}
	}
}

func TestEnqueueAlertTriggerIdempotent(t *testing.T) {
	repo := newFakeCollectJobRepo()
	svc, _ := newCollectService(repo, &fakePostgresEvidencePort{})
	alert := collectTestAlert()
	svc.EnqueueAlertTrigger(context.Background(), alert)
	// 第一单是 pending 活跃作业，重复入队因活跃作业被频率限制（同 dedup 幂等优先）。
	if svc.EnqueueAlertTrigger(context.Background(), alert) {
		t.Fatal("duplicate firing must not enqueue twice")
	}
	if len(repo.jobs) != 1 {
		t.Fatalf("idempotency broken: %d jobs", len(repo.jobs))
	}
}

func TestEnqueueAlertTriggerFrequencyLimitedByActiveJob(t *testing.T) {
	repo := newFakeCollectJobRepo()
	svc, _ := newCollectService(repo, &fakePostgresEvidencePort{})
	alert := collectTestAlert()
	svc.EnqueueAlertTrigger(context.Background(), alert)
	// 新的发生批次（occurrence 2）在活跃作业存在时落 skipped 行。
	alert.OccurrenceCount = 2
	if svc.EnqueueAlertTrigger(context.Background(), alert) {
		t.Fatal("active job must frequency-limit new batch")
	}
	skipped := 0
	for _, job := range repo.jobs {
		if job.Status == EvidenceCollectStatusSkipped && job.Reason == "frequency_limited_active_job" {
			skipped++
		}
	}
	if skipped != 1 {
		t.Fatalf("expected 1 skipped row, got %d: %+v", skipped, repo.jobs)
	}
}

func TestEnqueueAlertTriggerCooldown(t *testing.T) {
	repo := newFakeCollectJobRepo()
	svc, _ := newCollectService(repo, &fakePostgresEvidencePort{})
	alert := collectTestAlert()
	svc.EnqueueAlertTrigger(context.Background(), alert)
	// 把首单终结为 done（5 分钟前），新批次应被冷却期限制。
	finished := time.Now().Add(-5 * time.Minute)
	for _, job := range repo.jobs {
		job.Status = EvidenceCollectStatusDone
		job.FinishedAt = &finished
	}
	alert.OccurrenceCount = 2
	if svc.EnqueueAlertTrigger(context.Background(), alert) {
		t.Fatal("cooldown must frequency-limit")
	}
	found := false
	for _, job := range repo.jobs {
		if job.Reason == "frequency_limited_cooldown" {
			found = true
		}
	}
	if !found {
		t.Fatalf("cooldown skip row missing: %+v", repo.jobs)
	}
	// 冷却期外（20 分钟前）放行。
	for _, job := range repo.jobs {
		if job.Status == EvidenceCollectStatusDone {
			past := time.Now().Add(-20 * time.Minute)
			job.FinishedAt = &past
		}
	}
	alert.OccurrenceCount = 3
	if !svc.EnqueueAlertTrigger(context.Background(), alert) {
		t.Fatal("outside cooldown must enqueue")
	}
}

func TestRunOnceExecutesWithPlatformIdentity(t *testing.T) {
	repo := newFakeCollectJobRepo()
	port := &fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction"}},
	}}
	svc, links := newCollectService(repo, port)
	svc.EnqueueAlertTrigger(context.Background(), collectTestAlert())

	executed := svc.RunOnce(context.Background(), 4)
	if executed != 1 {
		t.Fatalf("expected 1 execution, got %d", executed)
	}
	// 平台触发：userID 必须为空（跳过用户数据范围，目标由冻结查询限定）。
	if port.queryUserID != "" {
		t.Fatalf("platform collection must use empty user, got %q", port.queryUserID)
	}
	for _, job := range repo.jobs {
		if job.Status != EvidenceCollectStatusDone {
			t.Fatalf("job must be done: %+v", job)
		}
		if job.EvidenceID == "" {
			t.Fatalf("evidence id missing on done job: %+v", job)
		}
	}
	// 证据必须关联到告警（context 语义）。
	found := false
	for _, call := range links.calls {
		if call[1] == EvidenceSubjectAlert && call[2] == "al-1" && call[3] == "context" {
			found = true
		}
	}
	if !found {
		t.Fatalf("alert context link missing: %+v", links.calls)
	}
}

func TestRunOnceCollectorErrorStillCompletesPipeline(t *testing.T) {
	repo := newFakeCollectJobRepo()
	port := &fakePostgresEvidencePort{err: errors.New("rds api down")}
	svc, _ := newCollectService(repo, port)
	svc.EnqueueAlertTrigger(context.Background(), collectTestAlert())
	svc.RunOnce(context.Background(), 4)
	for _, job := range repo.jobs {
		// 采集失败进入证据快照状态，作业管道本身 done（design：失败快照可追踪）。
		if job.Status != EvidenceCollectStatusDone {
			t.Fatalf("pipeline failure semantics wrong: %+v", job)
		}
		if job.Reason == "" {
			t.Fatalf("done job must record collection status reason: %+v", job)
		}
	}
}

func TestReapStaleRunning(t *testing.T) {
	repo := newFakeCollectJobRepo()
	svc, _ := newCollectService(repo, &fakePostgresEvidencePort{})
	stale := time.Now().Add(-time.Hour)
	repo.jobs["job-stale"] = &EvidenceCollectJob{
		JobID: "job-stale", Status: EvidenceCollectStatusRunning, StartedAt: &stale,
	}
	if n := svc.ReapStaleRunning(context.Background(), time.Now().Add(-10*time.Minute)); n != 1 {
		t.Fatalf("expected 1 reaped, got %d", n)
	}
	if repo.jobs["job-stale"].Status != EvidenceCollectStatusFailed {
		t.Fatalf("stale job must be failed: %+v", repo.jobs["job-stale"])
	}
}

func TestRunOnceLinksIndependentPostgresEvidenceToAlert(t *testing.T) {
	repo := newFakeCollectJobRepo()
	port := &fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status: EvidenceStatusOK,
		Sessions: []PostgresSession{
			{SessionID: 101, WaitEventType: "Lock", BlockedProcessID: "[102]"},
			{SessionID: 102, SessionStatus: "active"},
		},
	}}
	svc, links := newCollectService(repo, port)
	svc.EnqueueAlertTrigger(context.Background(), collectTestAlert())
	if executed := svc.RunOnce(context.Background(), 4); executed != 1 {
		t.Fatalf("expected 1 execution, got %d", executed)
	}
	ids := map[string]bool{}
	for _, call := range links.calls {
		if call[1] == EvidenceSubjectAlert && call[2] == "al-1" && call[3] == EvidenceRelationContext {
			ids[call[0]] = true
		}
	}
	if len(ids) != 4 {
		t.Fatalf("activity, lock, top-sql and wait-event evidence must all link to alert: ids=%v calls=%+v", ids, links.calls)
	}
}

func TestRunOnceCollectsMetricEvidenceForPostgresRounds(t *testing.T) {
	repo := newFakeCollectJobRepo()
	alert := collectTestAlert()
	alert.FirstSeenAt = 1700000000
	alert.LastSeenAt = 1700000600
	sampleTime := time.Unix(1700000000, 0).UTC().Format("2006-01-02 15:04:05")
	port := &fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: []PostgresSession{{SessionID: 101, SampleTime: sampleTime, SessionStatus: "active", TransactionExecutionTime: 120}},
	}}
	links := &fakeEvidenceLinkPort{}
	postgresStore := &fakePostgresEvidenceStore{}
	svc := NewEvidenceCollectService(repo, port, postgresStore, links, 0, 15*time.Minute)
	threshold := 90.0
	metricPort := &fakeEvidenceCollector{result: &MetricEvidenceResult{
		Status: EvidenceStatusOK, Period: 300,
		Metrics: []MetricEvidence{{Metric: postgresLongTransactionMetric, Operator: ">", Threshold: &threshold, Points: [][2]float64{{1700000000, 120}}}},
	}}
	metricStore := &fakeEvidenceSnapshotStore{}
	svc.SetMetricEvidence(metricPort, metricStore)
	if !svc.EnqueueAlertTrigger(context.Background(), alert) {
		t.Fatal("expected enqueue")
	}
	if executed := svc.RunOnce(context.Background(), 1); executed != 1 {
		t.Fatalf("expected 1 execution, got %d", executed)
	}
	if metricPort.calls != 1 || metricStore.saved == nil {
		t.Fatalf("metric evidence must be collected and persisted for round derivation: calls=%d saved=%+v", metricPort.calls, metricStore.saved)
	}
	if postgresStore.saved == nil || len(postgresStore.saved.SessionRounds) == 0 || postgresStore.saved.SessionRounds[0].Source != postgresRoundSourceMetricBreach {
		t.Fatalf("postgres rounds must use metric breach windows: %+v", postgresStore.saved)
	}
}

func TestRunOnceDerivesRoundsFromFullMetricPointsBeforeDownsample(t *testing.T) {
	repo := newFakeCollectJobRepo()
	base := int64(1700000000)
	pointCount := 1800
	breachIndex := 500 // stride_first_last 降到 288 点时不会保留该下标；轮次必须用裁剪前序列推导。
	lastTS := base + int64(pointCount-1)*300
	alert := collectTestAlert()
	alert.FirstSeenAt = base
	alert.LastSeenAt = lastTS
	breachTS := base + int64(breachIndex)*300
	port := &fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status: EvidenceStatusOK,
		Sessions: []PostgresSession{{
			SessionID: 101, SampleTime: time.Unix(breachTS, 0).UTC().Format("2006-01-02 15:04:05"),
			SessionStatus: "active", TransactionExecutionTime: 120,
		}},
	}}
	postgresStore := &fakePostgresEvidenceStore{}
	svc := NewEvidenceCollectService(repo, port, postgresStore, &fakeEvidenceLinkPort{}, 0, 15*time.Minute)
	threshold := 90.0
	points := make([][2]float64, 0, pointCount)
	for i := 0; i < pointCount; i++ {
		value := 10.0
		if i == breachIndex {
			value = 120
		}
		points = append(points, [2]float64{float64(base + int64(i)*300), value})
	}
	metricPort := &fakeEvidenceCollector{result: &MetricEvidenceResult{
		Status: EvidenceStatusOK, Period: 300,
		Metrics: []MetricEvidence{{Metric: postgresLongTransactionMetric, Operator: ">", Threshold: &threshold, Points: points}},
	}}
	metricStore := &fakeEvidenceSnapshotStore{}
	svc.SetMetricEvidence(metricPort, metricStore)
	if !svc.EnqueueAlertTrigger(context.Background(), alert) {
		t.Fatal("expected enqueue")
	}
	if executed := svc.RunOnce(context.Background(), 1); executed != 1 {
		t.Fatalf("expected 1 execution, got %d", executed)
	}
	if metricStore.saved == nil || len(metricStore.saved.Metrics) != 1 || len(metricStore.saved.Metrics[0].Points) != chatMetricPromptMaxPoints {
		t.Fatalf("persisted metric snapshot must retain a downsampled curve instead of dropping all points: %+v", metricStore.saved)
	}
	for _, point := range metricStore.saved.Metrics[0].Points {
		if point[1] > threshold {
			t.Fatalf("test premise broken: downsampled curve unexpectedly retained the isolated breach point")
		}
	}
	if postgresStore.saved == nil || len(postgresStore.saved.SessionRounds) == 0 || postgresStore.saved.SessionRounds[0].Source != postgresRoundSourceMetricBreach {
		t.Fatalf("round derivation must use full pre-downsample metric points: %+v", postgresStore.saved)
	}
}

func TestRecoveryEnqueueAndExecuteMetricOnly(t *testing.T) {
	repo := newFakeCollectJobRepo()
	svc, links := newCollectService(repo, &fakePostgresEvidencePort{})
	metricStore := &fakeEvidenceSnapshotStore{}
	metricPort := &fakeEvidenceCollector{result: &MetricEvidenceResult{Status: EvidenceStatusOK, Metrics: []MetricEvidence{{Metric: "oldest_transaction_duration", Points: [][2]float64{{1, 2}}}}}}
	svc.SetMetricEvidence(metricPort, metricStore)
	fixedNow := time.Now()
	svc.now = func() time.Time { return fixedNow }
	alert := collectTestAlert()
	alert.Status = "recovered"
	// 手动 recover 不更新 last_seen_at；补记窗口必须锚定 recovered_at，
	// 而不是停留在数小时前的 firing 现场。
	alert.FirstSeenAt = fixedNow.Add(-5 * time.Hour).Unix()
	alert.LastSeenAt = fixedNow.Add(-4 * time.Hour).Unix()
	alert.RecoveredAt = fixedNow.Add(-2 * time.Minute).Unix()
	if !svc.EnqueueRecovery(context.Background(), alert) {
		t.Fatal("expected recovery enqueue")
	}
	var job *EvidenceCollectJob
	for _, item := range repo.jobs {
		job = item
	}
	if job == nil || job.Collector != EvidenceCollectCollectorMetricRecoveryV1 || job.Timing != EvidenceCollectTimingRecovery || job.MetricQuery == nil {
		t.Fatalf("bad recovery job: %+v", job)
	}
	wantTo := alert.RecoveredAt + evidenceWindowAfter
	if fixedNowUnix := fixedNow.Unix(); wantTo > fixedNowUnix {
		wantTo = fixedNowUnix
	}
	if job.MetricQuery.To != wantTo || job.MetricQuery.To <= alert.LastSeenAt+evidenceWindowAfter {
		t.Fatalf("recovery window must anchor at recovered_at: recovered=%d last_seen=%d query=%+v", alert.RecoveredAt, alert.LastSeenAt, job.MetricQuery)
	}
	if job.MetricQuery.From >= job.MetricQuery.To {
		t.Fatalf("recovery window inverted: %+v", job.MetricQuery)
	}
	if executed := svc.RunOnce(context.Background(), 10); executed != 1 {
		t.Fatalf("expected one execution, got %d", executed)
	}
	if metricPort.calls != 1 || metricPort.userID != "" || metricStore.calls != 1 {
		t.Fatalf("metric recovery collection not executed as platform task: port=%+v store=%+v", metricPort, metricStore)
	}
	if job.EvidenceID == "" {
		t.Fatalf("recovery evidence id missing: %+v", job)
	}
	linked := false
	for _, call := range links.calls {
		if call[0] == job.EvidenceID && call[1] == EvidenceSubjectAlert && call[3] == EvidenceRelationContext {
			linked = true
		}
	}
	if !linked {
		t.Fatalf("recovery evidence not linked: %+v", links.calls)
	}
}

func TestPostgresLongTransactionCoverageProfile(t *testing.T) {
	data := &chatContextData{Alert: longTransactionTestAlert(), Postgres: &PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1"}}
	coverage := evaluatePostgresLongTransactionProfile(data)
	if coverage.Profile != PostgresLongTransactionProfileV2 || len(coverage.Items) != 17 {
		t.Fatalf("unexpected coverage profile: %+v", coverage)
	}
	// P2-2 直连证据是可选项：无证据时如实 optional_missing 而非 required 缺口。
	foundHeldLocks := false
	foundK8sEvents := false
	for _, item := range coverage.Items {
		if item.Evidence == "postgres_held_locks" {
			foundHeldLocks = true
			if item.Level != "optional" || item.Status != "optional_missing" {
				t.Fatalf("postgres_held_locks without evidence must be optional_missing: %+v", item)
			}
		}
		if item.Evidence == "k8s_workload_events" {
			foundK8sEvents = true
			if item.Level != "optional" || item.Status != "optional_missing" {
				t.Fatalf("k8s_workload_events without evidence must be optional_missing: %+v", item)
			}
		}
	}
	if !foundHeldLocks {
		t.Fatalf("coverage profile must include postgres_held_locks optional item")
	}
	if !foundK8sEvents {
		t.Fatalf("coverage profile must include k8s_workload_events optional item")
	}
	if coverage.Status == "ok" || len(coverage.RequiredMissing) == 0 {
		t.Fatalf("metric gap must be visible as required missing: %+v", coverage)
	}
	diagnosis := buildPostgresDiagnosis(data)
	if diagnosis.Coverage == nil || diagnosis.Coverage.Profile != PostgresLongTransactionProfileV2 {
		t.Fatalf("diagnosis missing coverage profile: %+v", diagnosis)
	}
}

func TestPostgresLockCoverageNotApplicableWithoutLockWait(t *testing.T) {
	data := withEvidenceEnvelopes(&chatContextData{Alert: longTransactionTestAlert(), Postgres: &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1",
		Sessions: []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction"}},
	}})
	coverage := evaluatePostgresLongTransactionProfile(data)
	for _, item := range coverage.Items {
		if item.Evidence == "postgres_lock" && item.Status != EvidenceCoverageNotApplicable {
			t.Fatalf("postgres_lock without lock wait must be not_applicable: %+v", item)
		}
	}

	data.Postgres.Sessions[0].WaitEventType = "Lock"
	coverage = evaluatePostgresLongTransactionProfile(data)
	for _, item := range coverage.Items {
		if item.Evidence == "postgres_lock" && item.Status != EvidenceCoverageMissing {
			t.Fatalf("postgres_lock with lock wait but no edge must be missing: %+v", item)
		}
	}
}
