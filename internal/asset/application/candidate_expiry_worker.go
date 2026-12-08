package application

// 依赖候选 decay/expiry worker（批次 W9b）。
//
// 语义口径（入 ops/cloud-observability-contract.md §5.5.7）：
//   - 仅 proposed 候选参与衰减：confirmed/rejected 是人工或自动判定通道的决策结果，不衰减。
//   - 长期未观测（last_seen_at 早于 now-days）的 proposed 候选批量迁移 expired。
//   - expired 不是终态：新观测到达时自动复活 proposed（upsert 路径实现）——decay 是被动衰减，
//     与 rejected 的人工决策语义根本不同（rejected 永不自动恢复）。
//   - 每轮迁移写一条汇总审计（含数量与候选 ID 前若干个），不逐条写防止审计洪泛。

import (
	"context"
	"sync"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// AuditExpireDependencyCandidate decay worker 批量过期动作。
const AuditExpireDependencyCandidate AuditAction = "expire"

// CandidateExpiryWorker 依赖候选衰减 worker。
type CandidateExpiryWorker struct {
	candidates domain.DependencyCandidateRepository
	audit      AuditRecorder
	days       int
	batchSize  int
	now        func() time.Time
	cancel     context.CancelFunc
	wg         sync.WaitGroup
}

func NewCandidateExpiryWorker(candidates domain.DependencyCandidateRepository, audit AuditRecorder, days int) *CandidateExpiryWorker {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	return &CandidateExpiryWorker{candidates: candidates, audit: audit, days: days, batchSize: 200, now: time.Now}
}

func (w *CandidateExpiryWorker) Start(ctx context.Context, interval time.Duration) {
	if w == nil || w.candidates == nil || w.days <= 0 {
		return
	}
	if interval <= 0 {
		interval = time.Hour
	}
	ctx, cancel := context.WithCancel(ctx)
	w.cancel = cancel
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.RunOnce(ctx)
			}
		}
	}()
}

// WaitContext 停止 worker 并在 ctx 期限内等待退出；对齐平台 worker 停机惯例。
func (w *CandidateExpiryWorker) WaitContext(ctx context.Context) bool {
	if w == nil {
		return true
	}
	if w.cancel != nil {
		w.cancel()
	}
	done := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// RunOnce 执行一轮衰减扫描；返回迁移数量。仓储故障只记日志（下轮重试），
// 单条更新失败不阻断其余候选（部分进展优于整轮放弃）。
func (w *CandidateExpiryWorker) RunOnce(ctx context.Context) (int, error) {
	if w == nil || w.candidates == nil || w.days <= 0 {
		return 0, nil
	}
	cutoff := w.now().UTC().Add(-time.Duration(w.days) * 24 * time.Hour)
	filter := domain.DependencyCandidateFilter{
		Status:         domain.DependencyCandidateStatusProposed,
		LastSeenBefore: &cutoff,
		Limit:          w.batchSize,
	}
	stale, _, err := w.candidates.List(ctx, filter)
	if err != nil {
		logger.From(ctx).Warn("candidate expiry scan failed", logger.Error(err))
		return 0, err
	}
	expired := make([]string, 0, len(stale))
	for i := range stale {
		candidate := stale[i]
		candidate.Status = domain.DependencyCandidateStatusExpired
		if err := w.candidates.Update(ctx, &candidate); err != nil {
			logger.From(ctx).Warn("candidate expiry update failed",
				logger.String("candidate_id", candidate.ID), logger.Error(err))
			continue
		}
		expired = append(expired, candidate.ID)
	}
	if len(expired) > 0 {
		// 汇总审计：数量 + 前 20 个 ID（审计载荷有界，全量可经列表接口按 status=expired 回溯）。
		sample := expired
		if len(sample) > 20 {
			sample = sample[:20]
		}
		_ = w.audit.Record(ctx, AuditRecord{
			ResourceType: "dependency_candidate", ResourceID: "batch",
			Action: AuditExpireDependencyCandidate, UserID: "system",
			Payload: map[string]any{
				"expired_count": len(expired), "candidate_ids": sample,
				"cutoff": cutoff.Format(time.RFC3339), "days": w.days,
			},
		})
		logger.From(ctx).Info("stale dependency candidates expired",
			logger.Int("expired_count", len(expired)), logger.Int("days", w.days))
	}
	return len(expired), nil
}

// StartCandidateExpiryWorker lifecycle 轻量启动（对齐 assetSyncSvc.StartReaper 先例）：
// 随 ctx 取消停止，无 WaitContext 优雅停机——单轮最多 batchSize 次状态翻转，中途取消
// 幂等可重入（下轮继续），无损于一致性。days<=0 不启动（默认关闭，契约口径）。
func StartCandidateExpiryWorker(ctx context.Context, candidates domain.DependencyCandidateRepository, audit AuditRecorder, days int, interval time.Duration) {
	if days <= 0 || candidates == nil {
		return
	}
	w := NewCandidateExpiryWorker(candidates, audit, days)
	ctx, cancel := context.WithCancel(ctx)
	w.cancel = cancel
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		if interval <= 0 {
			interval = time.Hour
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.RunOnce(ctx)
			}
		}
	}()
	logger.From(ctx).Info("candidate expiry worker started", logger.Int("days", days))
}
