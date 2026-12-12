// 变更 AI 风险分析（批次 W4e）：结构化输入（变更事实 + 同应用历史失败率 + 关联告警状态）
// 类型 b 单发分析，结论入变更详情。证据链口径——只输入可查证数据，不臆造依赖拓扑/负载指标。
package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/change/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// RiskAnalysisModelPort 风险分析模型端口（类型 b 结构化单发，与工单摘要同一先例）。
type RiskAnalysisModelPort interface {
	Available() bool
	CompleteAnalysis(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// ChangeRiskStatsRepository 历史统计端口（同应用变更失败率）。
type ChangeRiskStatsRepository interface {
	// StatsByApplication 返回同应用历史变更总数与回滚数（不含当前变更）。
	StatsByApplication(ctx context.Context, applicationID, excludeChangeID string) (total int64, rolledBack int64, err error)
}

// AlertRiskPort 告警状态端口（应用当前 firing 告警计数；best-effort 可选注入）。
type AlertRiskPort interface {
	CountFiringByApplication(ctx context.Context, applicationID string) (int64, error)
}

func (s *Service) SetRiskStatsRepository(repo ChangeRiskStatsRepository) { s.riskStats = repo }

func (s *Service) SetAlertRiskPort(port AlertRiskPort) { s.alertRisk = port }

const riskAnalysisSystemPrompt = `你是变更风险分析助手。基于提供的结构化输入评估变更风险，输出：
1. 风险评级建议（low/medium/high/critical）与申报等级是否匹配
2. 主要风险点（逐条，引用输入中的证据）
3. 缓解建议（逐条可操作）
4. 发布节奏建议
约束：只能引用输入中给出的证据，不得臆造输入之外的事实；输入缺失的维度明确说明"无数据"。中文输出。`

// AnalyzeRisk 执行变更 AI 风险分析：结构化输入 -> 模型单发 -> 结论落库 + 事件 + 审计。
func (s *Service) AnalyzeRisk(ctx context.Context, actor Actor, changeID string, model RiskAnalysisModelPort) (*domain.Change, error) {
	if model == nil || !model.Available() {
		return nil, apperr.New(apperr.CodeUnavailable, "no enabled chat model for risk analysis")
	}
	c, err := s.repo.GetByID(ctx, strings.TrimSpace(changeID))
	if err != nil {
		return nil, mapError(err)
	}
	userPrompt := s.buildRiskPrompt(ctx, c)
	content, err := model.CompleteAnalysis(ctx, riskAnalysisSystemPrompt, userPrompt)
	if err != nil {
		return nil, mapError(err)
	}
	if strings.TrimSpace(content) == "" {
		return nil, apperr.New(apperr.CodeUnavailable, "risk analysis model returned empty content")
	}
	now := s.now().UTC()
	c.AIRiskAnalysis = content
	c.AIRiskAnalyzedAt = &now
	c.UpdatedAt = now
	if err := s.repo.Update(ctx, c); err != nil {
		return nil, mapError(err)
	}
	s.addEvent(ctx, c.ChangeID, domain.EventRiskAnalyzed, actor, "")
	s.recordAudit(ctx, "analyze_risk", c.ChangeID, actor, nil)
	return c, nil
}

// buildRiskPrompt 组装结构化输入：变更事实 + 历史失败率 + 告警状态（缺失维度标注无数据）。
func (s *Service) buildRiskPrompt(ctx context.Context, c *domain.Change) string {
	var b strings.Builder
	b.WriteString("## 变更事实\n")
	b.WriteString(fmt.Sprintf("- 标题：%s\n- 类型：%s\n- 申报风险等级：%s\n", c.Title, c.ChangeType, c.RiskLevel))
	b.WriteString(fmt.Sprintf("- 应用：%s（%s）\n- 版本：%s\n", orDash(c.ApplicationName), orDash(c.ApplicationID), orDash(c.Version)))
	b.WriteString(fmt.Sprintf("- 关联资源：%s\n", orDash(c.ResourceIDs)))
	b.WriteString(fmt.Sprintf("- 发布计划：%s\n- 回滚方案：%s\n- 验证清单：%s\n",
		orDash(c.ReleasePlan), orDash(c.RollbackPlan), orDash(c.VerifyChecklist)))

	b.WriteString("\n## 同应用历史变更\n")
	if s.riskStats != nil && c.ApplicationID != "" {
		total, rolledBack, err := s.riskStats.StatsByApplication(ctx, c.ApplicationID, c.ChangeID)
		if err == nil {
			rate := 0.0
			if total > 0 {
				rate = float64(rolledBack) / float64(total) * 100
			}
			b.WriteString(fmt.Sprintf("- 历史变更总数：%d\n- 回滚次数：%d\n- 回滚率：%.1f%%\n", total, rolledBack, rate))
		} else {
			b.WriteString("- 统计查询失败：无数据\n")
		}
	} else {
		b.WriteString("- 无数据（未关联应用或未配置统计端口）\n")
	}

	b.WriteString("\n## 应用当前告警状态\n")
	if s.alertRisk != nil && c.ApplicationID != "" {
		count, err := s.alertRisk.CountFiringByApplication(ctx, c.ApplicationID)
		if err == nil {
			b.WriteString(fmt.Sprintf("- firing 告警数：%d\n", count))
		} else {
			b.WriteString("- 查询失败：无数据\n")
		}
	} else {
		b.WriteString("- 无数据（未关联应用或未配置告警端口）\n")
	}
	return b.String()
}

func orDash(v string) string {
	if strings.TrimSpace(v) == "" {
		return "-"
	}
	return v
}
