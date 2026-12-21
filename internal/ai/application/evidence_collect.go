package application

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

// 告警触发证据采集（P1-2，design §6.3）：
// 告警 firing 后平台异步采集 PostgreSQL 现场，保留告警发生时的证据。
// 幂等键 = 告警业务 ID + 生命周期序号 + 发生批次 + 采集器模板版本 + 采集时机；
// 采集查询在入队时冻结，不受告警后续变更影响；执行不携带用户身份（平台行为），
// 采集目标完全由告警自身标签推导，不存在用户越权通道。

const (
	EvidenceCollectCollectorPostgresV2       = "postgres_activity.v2"
	EvidenceCollectCollectorMetricRecoveryV1 = "metrics_recovery.v1"
	// EvidenceCollectCollectorPostgresDirectV1 只读直连模板采集（P2-2）：
	// 独立作业类型获得框架级 dedup/频率/抢占语义；实例级频率上限由
	// 凭据行 TryMarkCollected 原子闸门另层控制（跨告警维度）。
	EvidenceCollectCollectorPostgresDirectV1 = "postgres_direct.v1"
	EvidenceCollectTimingAlert               = "alert_triggered"
	EvidenceCollectTimingAIQuery             = "ai_query"
	EvidenceCollectTimingRecovery            = "recovery"

	EvidenceCollectStatusPending = "pending"
	EvidenceCollectStatusRunning = "running"
	EvidenceCollectStatusDone    = "done"
	EvidenceCollectStatusFailed  = "failed"
	EvidenceCollectStatusSkipped = "skipped"
)

// EvidenceCollectJob 一次采集作业。Query 为入队时冻结的脱敏查询参数。
type EvidenceCollectJob struct {
	JobID           string
	AlertID         string
	LifecycleSeq    int
	OccurrenceCount int
	Collector       string
	Timing          string
	DedupKey        string
	Query           PostgresEvidenceQuery
	MetricQuery     *MetricEvidenceQuery
	Status          string
	Reason          string
	EvidenceID      string
	Attempts        int
	RunAfter        *time.Time
	StartedAt       *time.Time
	FinishedAt      *time.Time
}

// EvidenceCollectJobRepository 采集作业持久化。
type EvidenceCollectJobRepository interface {
	// Enqueue 按 dedup_key 幂等插入；inserted=false 表示完全相同的批次已存在。
	Enqueue(ctx context.Context, job *EvidenceCollectJob) (inserted bool, err error)
	// HasActiveJob 同告警同采集器存在 pending/running 作业。
	HasActiveJob(ctx context.Context, alertID, collector string) (bool, error)
	// LatestFinishedAt 同告警同采集器最近一次 done/failed 完成时间（频率限制用）。
	LatestFinishedAt(ctx context.Context, alertID, collector string) (*time.Time, error)
	// ListDuePending 取到期的 pending 作业（run_after 为空或已过）。
	ListDuePending(ctx context.Context, now time.Time, limit int) ([]*EvidenceCollectJob, error)
	// Claim 原子抢占 pending -> running；返回 false 表示已被其他实例抢占或状态已变。
	Claim(ctx context.Context, jobID string, now time.Time) (bool, error)
	// Finish 终结作业（done/failed/skipped），记录原因与证据 ID。
	Finish(ctx context.Context, jobID, status, reason, evidenceID string, now time.Time) error
	// FailStaleRunning 把 running 超过阈值的作业标记为 failed（worker 重启自愈）。
	FailStaleRunning(ctx context.Context, staleBefore time.Time, now time.Time) (int, error)
}

// EvidenceCollectService 告警触发采集的入队与执行编排。
type EvidenceCollectService struct {
	jobs        EvidenceCollectJobRepository
	postgres    PostgresEvidencePort
	metric      MetricEvidencePort
	metricStore EvidenceSnapshotStore
	store       PostgresEvidenceStore
	links       EvidenceLinkPort
	direct      *PostgresDirectCollectService
	maxBytes    int
	cooldown    time.Duration
	now         func() time.Time
	newJobID    func() string
}

// SetPostgresDirectCollector 注入只读直连采集编排（P2-2）；nil/未注入时
// 直连作业不入队——功能默认关闭的装配语义。
func (s *EvidenceCollectService) SetPostgresDirectCollector(direct *PostgresDirectCollectService) {
	if s != nil {
		s.direct = direct
	}
}

func NewEvidenceCollectService(
	jobs EvidenceCollectJobRepository,
	postgres PostgresEvidencePort,
	store PostgresEvidenceStore,
	links EvidenceLinkPort,
	maxBytes int,
	cooldown time.Duration,
) *EvidenceCollectService {
	if cooldown <= 0 {
		cooldown = 15 * time.Minute
	}
	return &EvidenceCollectService{
		jobs: jobs, postgres: postgres, store: store, links: links,
		maxBytes: maxBytes, cooldown: cooldown,
		now:      time.Now,
		newJobID: func() string { return "job-" + uuid.NewString() },
	}
}

// EnqueueAlertTrigger 告警 firing 后入队采集（best-effort 调用方不得阻断接入）。
// 返回是否真实入队；不适用/重复/频率受限均为 false。频率受限会落 skipped 行便于审计验收。
func (s *EvidenceCollectService) EnqueueAlertTrigger(ctx context.Context, alert *AlertContext) bool {
	if s == nil || s.jobs == nil || alert == nil {
		return false
	}
	if !scenarioDeclaresEvidenceType(alert, "postgres_activity") {
		return false
	}
	query, skip := derivePostgresEvidenceQuery(alert, nil)
	if skip != "" {
		// 告警本身缺少 RDS 实例定位信息，永久不可采集；不入队不留行。
		logger.From(ctx).Info("evidence collect not applicable",
			logger.String("alert_id", alert.ID), logger.String("reason", skip))
		return false
	}
	collector := EvidenceCollectCollectorPostgresV2
	dedupKey := evidenceCollectDedupKey(alert.ID, alert.LifecycleSeq, alert.OccurrenceCount, collector)
	now := s.now().UTC()
	// 频率限制必须在插入前判定（否则查到的是作业自身）：
	// 存在活跃作业或冷却期内已完成时直接落 skipped 终态行，不消耗数据库连接。
	// 检查与插入之间存在并发窗口，极端下可能多采一次——结果由 dedup 幂等兜底，
	// 且多于一次的现场采集无害，作为已登记边界接受。
	limited, limitReason := s.frequencyLimited(ctx, alert.ID, collector, now)
	status := EvidenceCollectStatusPending
	job := &EvidenceCollectJob{
		JobID: s.newJobID(), AlertID: alert.ID,
		LifecycleSeq: alert.LifecycleSeq, OccurrenceCount: alert.OccurrenceCount,
		Collector: collector, Timing: EvidenceCollectTimingAlert, DedupKey: dedupKey,
		Query: query, Status: status, RunAfter: &now,
	}
	// 冻结同窗同阈值指标查询：触发后台采集时用破限片段划分会话生命周期轮次，
	// 否则 v2 只能退化为单 evidence_window_fallback 轮次。
	if metricQuery, metricSkip := deriveMetricEvidenceQuery(alert); metricSkip == "" {
		job.MetricQuery = &metricQuery
	}
	if limited {
		job.Status = EvidenceCollectStatusSkipped
		job.Reason = limitReason
		job.FinishedAt = &now
	}
	inserted, err := s.jobs.Enqueue(ctx, job)
	if err != nil {
		logger.From(ctx).Warn("evidence collect enqueue failed",
			logger.String("alert_id", alert.ID), logger.String("error", err.Error()))
		return false
	}
	if !inserted {
		return false // 完全相同的批次已入队（重复通知幂等）
	}
	s.enqueuePostgresDirect(ctx, alert, query)
	return !limited
}

// enqueuePostgresDirect 入队只读直连采集作业（P2-2）：独立于 activity 作业，
// 同一冻结坐标。采集编排未注入（功能关闭）或频率受限时按框架口径落 skipped 行。
func (s *EvidenceCollectService) enqueuePostgresDirect(ctx context.Context, alert *AlertContext, query PostgresEvidenceQuery) {
	if s.direct == nil || alert == nil {
		return
	}
	collector := EvidenceCollectCollectorPostgresDirectV1
	now := s.now().UTC()
	dedupKey := evidenceCollectDedupKey(alert.ID, alert.LifecycleSeq, alert.OccurrenceCount, collector)
	limited, limitReason := s.frequencyLimited(ctx, alert.ID, collector, now)
	job := &EvidenceCollectJob{
		JobID: s.newJobID(), AlertID: alert.ID,
		LifecycleSeq: alert.LifecycleSeq, OccurrenceCount: alert.OccurrenceCount,
		Collector: collector, Timing: EvidenceCollectTimingAlert, DedupKey: dedupKey,
		Query: query, Status: EvidenceCollectStatusPending, RunAfter: &now,
	}
	if limited {
		job.Status = EvidenceCollectStatusSkipped
		job.Reason = limitReason
		job.FinishedAt = &now
	}
	if _, err := s.jobs.Enqueue(ctx, job); err != nil {
		logger.From(ctx).Warn("postgres direct collect enqueue failed",
			logger.String("alert_id", alert.ID), logger.String("error", err.Error()))
	}
}

// SetMetricEvidence 注入恢复补记所需的指标采集器/快照存储；nil 时恢复作业按 collector_disabled 终结。
func (s *EvidenceCollectService) SetMetricEvidence(port MetricEvidencePort, store EvidenceSnapshotStore) {
	if s != nil {
		s.metric, s.metricStore = port, store
	}
}

// EnqueueRecovery 恢复后只补记指标与状态，不采集 PostgreSQL 现场。
func (s *EvidenceCollectService) EnqueueRecovery(ctx context.Context, alert *AlertContext) bool {
	if s == nil || s.jobs == nil || alert == nil || alert.RecoveredAt <= 0 {
		return false
	}
	query, skip := deriveMetricEvidenceQuery(alert)
	if skip != "" {
		return false
	}
	collector := EvidenceCollectCollectorMetricRecoveryV1
	now := s.now().UTC()
	anchorRecoveryEvidenceWindow(&query, alert.RecoveredAt, now.Unix())
	limited, reason := s.frequencyLimited(ctx, alert.ID, collector, now)
	job := &EvidenceCollectJob{
		JobID: s.newJobID(), AlertID: alert.ID, LifecycleSeq: alert.LifecycleSeq,
		OccurrenceCount: alert.OccurrenceCount, Collector: collector, Timing: EvidenceCollectTimingRecovery,
		DedupKey:    evidenceCollectTimingDedupKey(alert.ID, alert.LifecycleSeq, alert.OccurrenceCount, collector, EvidenceCollectTimingRecovery),
		MetricQuery: &query, Status: EvidenceCollectStatusPending, RunAfter: &now,
	}
	if limited {
		job.Status, job.Reason, job.FinishedAt = EvidenceCollectStatusSkipped, reason, &now
	}
	inserted, err := s.jobs.Enqueue(ctx, job)
	if err != nil || !inserted {
		return false
	}
	return !limited
}

// anchorRecoveryEvidenceWindow 把补记窗口的结束基准锚定到业务恢复时间。
// 手动 recover 不会改写告警 last_seen_at；若沿用触发窗口，恢复补记可能只覆盖
// 很久以前的 firing 现场。窗口仍冻结在入队时刻，最多延伸到恢复后 10 分钟，
// 且不能超过当前时间；未来是否需要延迟补采由独立策略决定。
func anchorRecoveryEvidenceWindow(query *MetricEvidenceQuery, recoveredAt, now int64) {
	if query == nil || recoveredAt <= 0 {
		return
	}
	to := recoveredAt + evidenceWindowAfter
	if to > now {
		to = now
	}
	if to <= 0 {
		return
	}
	query.To = to
	if query.From >= query.To {
		query.From = query.To - evidenceMinWindow
	}
	if query.To-query.From > evidenceMaxWindow {
		query.From = query.To - evidenceMaxWindow
	}
	if query.From < 0 {
		query.From = 0
	}
}

func evidenceCollectTimingDedupKey(alertID string, lifecycleSeq, occurrenceCount int, collector, timing string) string {
	return fmt.Sprintf("%s:%d:%d:%s:%s", alertID, lifecycleSeq, occurrenceCount, collector, timing)
}

func evidenceCollectDedupKey(alertID string, lifecycleSeq, occurrenceCount int, collector string) string {
	return evidenceCollectTimingDedupKey(alertID, lifecycleSeq, occurrenceCount, collector, EvidenceCollectTimingAlert)
}

func (s *EvidenceCollectService) frequencyLimited(ctx context.Context, alertID, collector string, now time.Time) (bool, string) {
	active, err := s.jobs.HasActiveJob(ctx, alertID, collector)
	if err != nil {
		// 频率限制查询失败时不放行：fail-closed 防止无上限重复连接数据库。
		return true, "frequency_check_failed"
	}
	if active {
		return true, "frequency_limited_active_job"
	}
	finishedAt, err := s.jobs.LatestFinishedAt(ctx, alertID, collector)
	if err != nil {
		return true, "frequency_check_failed"
	}
	if finishedAt != nil && now.Sub(finishedAt.UTC()) < s.cooldown {
		return true, "frequency_limited_cooldown"
	}
	return false, ""
}

// RunOnce 执行一轮到期的 pending 作业；返回执行数。供 worker 周期调用。
func (s *EvidenceCollectService) RunOnce(ctx context.Context, batchSize int) int {
	if s == nil || s.jobs == nil || batchSize <= 0 {
		return 0
	}
	now := s.now().UTC()
	jobs, err := s.jobs.ListDuePending(ctx, now, batchSize)
	if err != nil {
		logger.From(ctx).Warn("evidence collect list pending failed", logger.String("error", err.Error()))
		return 0
	}
	executed := 0
	for _, job := range jobs {
		claimed, err := s.jobs.Claim(ctx, job.JobID, now)
		if err != nil || !claimed {
			continue
		}
		s.executeOne(ctx, job)
		executed++
	}
	return executed
}

// executeOne 执行单个作业：平台身份采集（userID 为空跳过用户范围校验，
// 目标账号完全由入队冻结的告警标签推导）-> 定稿快照 -> 关联告警 -> 终结作业。
// 采集的业务失败（error/skipped/denied）落进证据快照状态，作业本身仍记 done；
// 只有执行管道故障（接口 error）才记 failed。
func (s *EvidenceCollectService) executeOne(ctx context.Context, job *EvidenceCollectJob) {
	if job.Collector == EvidenceCollectCollectorMetricRecoveryV1 {
		s.executeRecovery(ctx, job)
		return
	}
	if job.Collector == EvidenceCollectCollectorPostgresDirectV1 {
		s.executeDirect(ctx, job)
		return
	}
	now := s.now().UTC()
	if s.postgres == nil {
		_ = s.jobs.Finish(ctx, job.JobID, EvidenceCollectStatusFailed, "collector_disabled", "", now)
		return
	}
	metricEvidence := s.collectPostgresRoundMetricEvidence(ctx, job)
	result, err := s.postgres.Collect(ctx, "", job.Query)
	if err != nil {
		result = &PostgresEvidenceResult{Status: EvidenceStatusError, Reason: "postgres evidence collector failed"}
	}
	result = finalizePostgresEvidenceWithMetric(ctx, s.store, job.Query, result, s.maxBytes, metricEvidence)
	evidenceID := strings.TrimSpace(result.EvidenceID)
	if s.links != nil {
		// 告警触发快照与告警的关联语义为 context（上下文触发采集）；
		// 后续诊断实际引用时再追加 supporting 关联。锁阻塞关系是独立证据快照，
		// 与历史会话快照遵循同一触发上下文。
		for _, anchor := range postgresEvidenceAnchors(result) {
			if anchor.ID != "" {
				_ = s.links.Link(ctx, anchor.ID, EvidenceSubjectAlert, job.AlertID, EvidenceRelationContext)
			}
		}
	}
	reason := result.Status
	if result.Reason != "" {
		reason = result.Status + ": " + result.Reason
	}
	if err := s.jobs.Finish(ctx, job.JobID, EvidenceCollectStatusDone, reason, evidenceID, s.now().UTC()); err != nil {
		logger.From(ctx).Warn("evidence collect finish failed",
			logger.String("job_id", job.JobID), logger.String("error", err.Error()))
	}
}

// collectPostgresRoundMetricEvidence 为触发采集补取同一告警指标快照。
// 该快照一方面本身就是告警现场证据，另一方面为 v2 会话轮次提供破限片段；
// 采集器未配置或查询失败时只退回 evidence_window_fallback，不阻断 PostgreSQL 主证据。
func (s *EvidenceCollectService) collectPostgresRoundMetricEvidence(ctx context.Context, job *EvidenceCollectJob) *MetricEvidenceResult {
	if s == nil || s.metric == nil || job == nil || job.MetricQuery == nil {
		return nil
	}
	result, err := s.metric.Collect(ctx, "", *job.MetricQuery)
	if err != nil {
		result = &MetricEvidenceResult{Status: EvidenceStatusError, Reason: "metric evidence collector failed"}
	}
	// 轮次推导必须使用降采样/字节裁剪前的完整点序列；否则长窗口经
	// stride_first_last 后可能恰好丢掉短时破限点，把真实多轮误退化为 fallback。
	// finalizeMetricEvidence 内部会先克隆输入，roundEvidence 仅作为本轮内存输入，
	// 不绕过快照持久化 fail-closed：只有定稿快照仍可用时才返回它参与轮次推导。
	roundEvidence := cloneMetricEvidenceResult(result)
	persisted := finalizeMetricEvidence(ctx, s.metricStore, *job.MetricQuery, result, evidenceSnapshotOptions{
		MaxPointsPerSeries: chatMetricPromptMaxPoints, MaxBytes: s.maxBytes,
	})
	if s.links != nil && persisted != nil && persisted.EvidenceID != "" {
		_ = s.links.Link(ctx, persisted.EvidenceID, EvidenceSubjectAlert, job.AlertID, EvidenceRelationContext)
	}
	if persisted == nil || persisted.Status != EvidenceStatusOK || persisted.EvidenceID == "" {
		return nil
	}
	return roundEvidence
}

// executeDirect 执行只读直连模板采集（P2-2）：平台身份（无用户上下文），
// 目标坐标完全由入队冻结查询推导。采集业务结果（skipped/error）落进证据状态，
// 作业本身仍记 done——与 activity 作业同一口径。
func (s *EvidenceCollectService) executeDirect(ctx context.Context, job *EvidenceCollectJob) {
	now := s.now().UTC()
	if s.direct == nil {
		_ = s.jobs.Finish(ctx, job.JobID, EvidenceCollectStatusFailed, "collector_disabled", "", now)
		return
	}
	result := s.direct.Collect(ctx, job.Query)
	if result == nil {
		result = &PostgresHeldLocksEvidenceResult{Status: EvidenceStatusError, Reason: "postgres direct collector failed"}
	}
	result = finalizePostgresHeldLocksEvidence(ctx, s.store, job.Query, result, s.maxBytes)
	evidenceID := strings.TrimSpace(result.EvidenceID)
	if s.links != nil && evidenceID != "" {
		_ = s.links.Link(ctx, evidenceID, EvidenceSubjectAlert, job.AlertID, EvidenceRelationContext)
	}
	reason := result.Status
	if result.Reason != "" {
		reason = result.Status + ": " + result.Reason
	}
	if err := s.jobs.Finish(ctx, job.JobID, EvidenceCollectStatusDone, reason, evidenceID, s.now().UTC()); err != nil {
		logger.From(ctx).Warn("postgres direct collect finish failed",
			logger.String("job_id", job.JobID), logger.String("error", err.Error()))
	}
}

// executeRecovery 执行恢复补记：只取指标快照并关联告警；不采集数据库现场，
// 因为恢复后的现场不能冒充告警发生时的状态。
func (s *EvidenceCollectService) executeRecovery(ctx context.Context, job *EvidenceCollectJob) {
	now := s.now().UTC()
	if s.metric == nil || job.MetricQuery == nil {
		_ = s.jobs.Finish(ctx, job.JobID, EvidenceCollectStatusFailed, "collector_disabled", "", now)
		return
	}
	result, err := s.metric.Collect(ctx, "", *job.MetricQuery)
	if err != nil {
		result = &MetricEvidenceResult{Status: EvidenceStatusError, Reason: "metric evidence collector failed"}
	}
	result = finalizeMetricEvidence(ctx, s.metricStore, *job.MetricQuery, result, evidenceSnapshotOptions{
		MaxPointsPerSeries: chatMetricPromptMaxPoints, MaxBytes: s.maxBytes,
	})
	evidenceID := strings.TrimSpace(result.EvidenceID)
	if s.links != nil && evidenceID != "" {
		_ = s.links.Link(ctx, evidenceID, EvidenceSubjectAlert, job.AlertID, EvidenceRelationContext)
	}
	reason := result.Status
	if result.Reason != "" {
		reason = result.Status + ": " + result.Reason
	}
	_ = s.jobs.Finish(ctx, job.JobID, EvidenceCollectStatusDone, reason, evidenceID, s.now().UTC())
}

// ReapStaleRunning worker 启动时自愈：running 超时未终结的作业标记 failed。
func (s *EvidenceCollectService) ReapStaleRunning(ctx context.Context, staleBefore time.Time) int {
	if s == nil || s.jobs == nil {
		return 0
	}
	n, err := s.jobs.FailStaleRunning(ctx, staleBefore, s.now().UTC())
	if err != nil {
		logger.From(ctx).Warn("evidence collect reap stale failed", logger.String("error", err.Error()))
		return 0
	}
	return n
}
