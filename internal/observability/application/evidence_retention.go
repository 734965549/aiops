package application

import (
	"context"
	"time"

	"github.com/734965549/aiops/internal/observability/domain"
	"github.com/734965549/aiops/pkg/logger"
)

const (
	EvidencePurgeReasonRetentionExpired = "retention_expired"
	EvidencePurgeReasonStorageBudget    = "storage_budget"
	AuditEvidenceRetentionCleanup       = AuditAction("evidence_retention_cleanup")
)

// EvidenceRetentionPolicy 证据 payload 留存治理策略。
type EvidenceRetentionPolicy struct {
	Retention   time.Duration
	BudgetBytes int64
	BatchSize   int
}

// EvidenceRetentionStats 一轮清理结果。
type EvidenceRetentionStats struct {
	ExpiredPurged int
	BudgetPurged  int
	PayloadBytes  int64
}

// EvidenceRetentionService 周期清理证据 payload；证据行、hash、查询、窗口和状态保留。
type EvidenceRetentionService struct {
	repo   domain.EvidenceRetentionRepository
	audit  AuditRecorder
	policy EvidenceRetentionPolicy
	now    func() time.Time
}

func NewEvidenceRetentionService(repo domain.EvidenceRetentionRepository, audit AuditRecorder, policy EvidenceRetentionPolicy) *EvidenceRetentionService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	if policy.Retention <= 0 {
		policy.Retention = 180 * 24 * time.Hour
	}
	if policy.BudgetBytes <= 0 {
		policy.BudgetBytes = 5 << 30
	}
	if policy.BatchSize <= 0 || policy.BatchSize > 1000 {
		policy.BatchSize = 200
	}
	return &EvidenceRetentionService{repo: repo, audit: audit, policy: policy, now: time.Now}
}

// RunOnce 执行一轮保留期与容量预算清理。容量口径是 payload::text 字节数近似值。
func (s *EvidenceRetentionService) RunOnce(ctx context.Context) EvidenceRetentionStats {
	stats := EvidenceRetentionStats{}
	if s == nil || s.repo == nil {
		return stats
	}
	now := s.now().UTC()
	// 单次运行最多 20 批，避免大量过期/超预算数据只能按 worker 周期缓慢收敛；
	// 上限防止异常数据或并发实例导致 worker 长时间占用。
	for batch := 0; batch < 20; batch++ {
		expired, err := s.repo.ListExpiredPayloads(ctx, now.Add(-s.policy.Retention), s.policy.BatchSize)
		if err != nil {
			logger.From(ctx).Warn("evidence retention list expired failed", logger.Error(err))
			break
		}
		if len(expired) == 0 {
			break
		}
		n := s.purge(ctx, expired, EvidencePurgeReasonRetentionExpired, now)
		stats.ExpiredPurged += n
		if n == 0 || len(expired) < s.policy.BatchSize {
			break
		}
	}
	for round := 0; round < 20; round++ {
		total, err := s.repo.PayloadBytes(ctx)
		if err != nil {
			logger.From(ctx).Warn("evidence retention payload size failed", logger.Error(err))
			return stats
		}
		stats.PayloadBytes = total
		if total <= s.policy.BudgetBytes {
			break
		}
		excess := total - s.policy.BudgetBytes
		candidates, listErr := s.repo.ListOldestPayloads(ctx, s.policy.BatchSize)
		if listErr != nil {
			logger.From(ctx).Warn("evidence retention list budget candidates failed", logger.Error(listErr))
			break
		}
		if len(candidates) == 0 {
			break
		}
		selected := make([]domain.EvidencePayloadCandidate, 0, len(candidates))
		var covered int64
		for _, candidate := range candidates {
			selected = append(selected, candidate)
			covered += candidate.Bytes
			if covered >= excess {
				break
			}
		}
		n := s.purge(ctx, selected, EvidencePurgeReasonStorageBudget, now)
		stats.BudgetPurged += n
		if n == 0 {
			break
		}
	}
	if stats.ExpiredPurged > 0 || stats.BudgetPurged > 0 {
		logger.From(ctx).Info("evidence payload retention cleanup finished",
			logger.Int("expired_purged", stats.ExpiredPurged),
			logger.Int("budget_purged", stats.BudgetPurged),
			logger.Int64("payload_bytes", stats.PayloadBytes))
		_ = s.audit.Record(ctx, AuditRecord{
			ResourceType: "observability_evidence", ResourceID: "retention",
			Action: AuditEvidenceRetentionCleanup,
			Payload: map[string]any{
				"expired_purged": stats.ExpiredPurged,
				"budget_purged":  stats.BudgetPurged,
				"payload_bytes":  stats.PayloadBytes,
				"budget_bytes":   s.policy.BudgetBytes,
				"retention_days": int(s.policy.Retention.Hours() / 24),
				"result":         "success",
			},
		})
	}
	return stats
}

func (s *EvidenceRetentionService) purge(ctx context.Context, candidates []domain.EvidencePayloadCandidate, reason string, now time.Time) int {
	if len(candidates) == 0 {
		return 0
	}
	ids := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.EvidenceID != "" {
			ids = append(ids, candidate.EvidenceID)
		}
	}
	n, err := s.repo.PurgePayloads(ctx, ids, reason, now)
	if err != nil {
		logger.From(ctx).Warn("evidence payload purge failed", logger.String("reason", reason), logger.Error(err))
		return 0
	}
	return n
}
