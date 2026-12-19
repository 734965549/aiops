package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// 编织批次回滚（adr-huawei-native-first-sync W5）：任何 AI 边可回滚。
//
// 语义（评审裁定）：
//   - 回滚=物理删除该批次产出的全部编织边（ai_run_id 匹配）。边本身无外部副作用，
//     删除即完整撤销；产出时事实（批次记录/审计）保留——回滚不改变历史，只是消除当前图中的边。
//   - running 批次拒绝回滚（FAILED_PRECONDITION）——批次仍在产出，回滚会与执行竞态；
//     等终态后再回滚。failed/success 批次均可回滚（failed 也可能有部分产出）。
//   - 重复回滚幂等返回已回滚状态（edges_deleted=0），**不重刷首次回滚的时间与操作者**——
//     首次回滚才是有意义的审计事件；幂等 no-op 不重复写审计防噪音。
//   - 已被生命周期升降档的边照样删除——回滚语义是"撤销该批次的产出"，与后续重验无关。

// AuditRollbackWeaveRun 回滚审计动作。
const AuditRollbackWeaveRun AuditAction = "rollback"

// WeaveRollbackResult 回滚结果：批次当前状态 + 实际删除边数。
type WeaveRollbackResult struct {
	Run          *domain.TopologyWeaveRun
	EdgesDeleted int64
	// AlreadyRolledBack 表示本次是幂等重复回滚（未产生新的删除/审计）。
	AlreadyRolledBack bool
}

// RollbackWeaveRun 按批次回滚编织边集合。
func (s *TopologyWeaveService) RollbackWeaveRun(ctx context.Context, runID string, actor Actor) (*WeaveRollbackResult, error) {
	if s == nil || s.runs == nil || s.relations == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "topology weave is not enabled")
	}
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "run_id is required")
	}
	run, err := s.runs.GetByID(ctx, runID)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeNotFound, "topology weave run not found")
	}
	if run.Status == domain.WeaveRunStatusRunning {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "cannot rollback a running weave run; wait for it to finish")
	}
	if run.RolledBackAt != nil {
		return &WeaveRollbackResult{Run: run, AlreadyRolledBack: true}, nil
	}
	deleted, err := s.relations.DeleteByAIRunID(ctx, runID)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "rollback weave edges failed")
	}
	// 单次取时：持久化留痕与返回投影共用同一时刻——避免双次调用的纳秒级漂移。
	now := s.now().UTC()
	if err := s.runs.MarkRolledBack(ctx, runID, strings.TrimSpace(actor.UserID), now); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "mark weave run rolled back failed")
	}
	s.recordRollbackAudit(ctx, run, deleted, actor.UserID)
	run.RolledBackBy = strings.TrimSpace(actor.UserID)
	run.RolledBackAt = &now
	return &WeaveRollbackResult{Run: run, EdgesDeleted: deleted}, nil
}

// recordRollbackAudit 回滚审计：一次回滚一条，含删除边数与操作者。
func (s *TopologyWeaveService) recordRollbackAudit(ctx context.Context, run *domain.TopologyWeaveRun, deleted int64, userID string) {
	if s.audit == nil {
		return
	}
	if err := s.audit.Record(ctx, AuditRecord{
		ResourceType: "topology_weave_run",
		ResourceID:   run.RunID,
		Action:       AuditRollbackWeaveRun,
		UserID:       strings.TrimSpace(userID),
		Payload: map[string]any{
			"run_id":           run.RunID,
			"trigger_type":     run.TriggerType,
			"edges_deleted":    deleted,
			"edges_verified":   run.EdgesVerified,
			"edges_inferred":   run.EdgesInferred,
			"edges_hypothesis": run.EdgesHypothesis,
			"rolled_back_at":   time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		},
	}); err != nil {
		logger.From(ctx).Warn("weave rollback audit record failed", logger.Error(err))
	}
}
