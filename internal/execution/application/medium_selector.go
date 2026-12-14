package application

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// mediumSelectionCandidate 自动选择评估后的候选介体。
type mediumSelectionCandidate struct {
	medium       *domain.ExecutionMedium
	risk         domain.RiskLevel
	freeSlots    int
	exactMatches int
}

// selectMediumForSpec 为 agent 执行任务自动选择介体（批次 N2；批次 J4 叠加维度组合匹配）。
//
// 过滤规则（任一不满足即排除该介体，原因写入失败错误）：
//  1. 介体启用；
//  2. 介体类型在命令规格 medium_types 内、allowed_command_ids 允许、capabilities 满足；
//  3. 风险解析成功（max_risk_level 约束不被突破）；
//  4. 介体下存在 online、未禁用且有空余槽位的 agent；
//  5. 维度相干性（批次 J4，medium_dimensions.go）：environment/region/network_zone
//     约束非空时介体同名字段非空必须精确相等，介体字段空为通配。
//
// 确定性排序：维度精确命中数多者优先 → 健康 online 优先 → 空余槽位多者优先 → 创建时间早者优先。
// 无匹配返回 412 FAILED_PRECONDITION，错误文案带逐介体排除原因，不做静默降级。
func (s *TaskService) selectMediumForSpec(ctx context.Context, spec *domain.CommandSpec, environment, riskOverride string) (*domain.ExecutionMedium, domain.RiskLevel, map[string]any, error) {
	return s.selectMediumForSpecWithDimensions(ctx, spec, environment, "", "", riskOverride)
}

// selectMediumForSpecWithDimensions 批次 J4：带 region/network_zone 维度约束的自动选择。
func (s *TaskService) selectMediumForSpecWithDimensions(ctx context.Context, spec *domain.CommandSpec, environment, region, networkZone, riskOverride string) (*domain.ExecutionMedium, domain.RiskLevel, map[string]any, error) {
	if s.agents == nil {
		return nil, "", nil, apperr.New(apperr.CodeUnavailable, "execution agent repository is not configured")
	}
	enabled := true
	media, err := s.media.List(ctx, domain.MediumFilter{Enabled: &enabled, Limit: 500})
	if err != nil {
		return nil, "", nil, wrapExecError(err, "list execution mediums failed")
	}
	candidates := make([]mediumSelectionCandidate, 0, len(media))
	rejections := make([]string, 0, len(media))
	for i := range media {
		medium := media[i]
		if err := mediumSupportsSpec(&medium, spec); err != nil {
			rejections = append(rejections, fmt.Sprintf("%s: spec mismatch(type/caps/commands)", medium.MediumID))
			continue
		}
		if compatible, _, conflictDim := mediumDimensionMatch(&medium, environment, region, networkZone); !compatible {
			rejections = append(rejections, fmt.Sprintf("%s: dimension %s mismatch", medium.MediumID, conflictDim))
			continue
		}
		risk, err := ResolveAgentTaskRisk(&medium, spec, environment, riskOverride)
		if err != nil {
			rejections = append(rejections, fmt.Sprintf("%s: risk exceeds max_risk_level", medium.MediumID))
			continue
		}
		agents, err := s.agents.ListByMedium(ctx, medium.MediumID)
		if err != nil {
			return nil, "", nil, wrapExecError(err, "list medium agents failed")
		}
		freeSlots := 0
		online := 0
		for _, agent := range agents {
			if agent.Status != domain.AgentOnline || agent.Disabled {
				continue
			}
			online++
			if agent.FreeSlots > 0 {
				freeSlots += agent.FreeSlots
			}
		}
		if online == 0 {
			rejections = append(rejections, fmt.Sprintf("%s: no online agent", medium.MediumID))
			continue
		}
		if freeSlots == 0 {
			rejections = append(rejections, fmt.Sprintf("%s: no free slots", medium.MediumID))
			continue
		}
		_, exactMatches, _ := mediumDimensionMatch(&medium, environment, region, networkZone)
		m := medium
		candidates = append(candidates, mediumSelectionCandidate{medium: &m, risk: risk, freeSlots: freeSlots, exactMatches: exactMatches})
	}
	if len(candidates) == 0 {
		reason := "no enabled medium matches the command spec"
		if len(rejections) > 0 {
			reason = fmt.Sprintf("no eligible execution medium: %s", strings.Join(rejections, "; "))
		} else {
			reason = "no enabled execution medium exists"
		}
		return nil, "", nil, apperr.New(apperr.CodeFailedPrecondition, reason)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.exactMatches != b.exactMatches {
			return a.exactMatches > b.exactMatches
		}
		aOnline := a.medium.HealthStatus == domain.MediumHealthOnline
		bOnline := b.medium.HealthStatus == domain.MediumHealthOnline
		if aOnline != bOnline {
			return aOnline
		}
		if a.freeSlots != b.freeSlots {
			return a.freeSlots > b.freeSlots
		}
		return a.medium.CreatedAt.Before(b.medium.CreatedAt)
	})
	best := candidates[0]
	auditDetail := map[string]any{
		"medium_id":            best.medium.MediumID,
		"medium_type":          string(best.medium.MediumType),
		"free_slots":           best.freeSlots,
		"candidates":           len(candidates),
		"rejections":           rejections,
		"selection":            "auto",
		"spec_id":              spec.CommandSpecID,
		"risk_level":           string(best.risk),
		"health_first":         best.medium.HealthStatus == domain.MediumHealthOnline,
		"dimension_exact_hits": best.exactMatches,
	}
	return best.medium, best.risk, auditDetail, nil
}
