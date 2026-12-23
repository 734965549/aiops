package application

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/inspection/domain"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/734965549/aiops/pkg/metricstats"
)

// 巡检上下文证据采集：把调用拓扑与 CMDB T1+ 拓扑引入分析输入（而不只是
// 结果 Detail 附注），使 AI 分析能基于上下游关系判断爆炸半径与传播方向。

func (s *RunService) collectContextEvidence(ctx context.Context, actor Actor, policy *domain.InspectionPolicy, from, to int64) []EvidenceSummary {
	if s == nil || policy == nil {
		return nil
	}
	var out []EvidenceSummary
	// 调用拓扑（Observability 查询端口经分析器可选接口暴露）。
	if collector, ok := s.analyzer.(ContextEvidenceCollector); ok && len(policy.Scope.ApplicationIDs) > 0 {
		evs, err := collector.CollectContextEvidence(ctx, actor, ContextEvidenceInput{
			AccountID: policy.Scope.AccountID, Provider: policy.Scope.Provider,
			Region:         s.resolveRegion(ctx, policy.Scope.AccountID),
			ApplicationIDs: policy.Scope.ApplicationIDs, From: from, To: to,
		})
		if err != nil {
			logger.From(ctx).Warn("inspection call topology context collection failed", logger.Error(err))
		} else {
			out = append(out, evs...)
		}
	}
	out = append(out, s.collectCMDBTopologyEvidence(ctx, policy.Scope.ApplicationIDs)...)
	out = append(out, s.collectChangeEvidence(ctx, policy, to)...)
	return out
}

// collectChangeEvidence 把窗口内近期变更压缩为上下文证据：
// 趋势类检查看 7 天，其余看最近 24 小时；无变更也保留显式上下文，
// 便于分析器区分“无变更支撑”与“变更源缺失”。
func (s *RunService) collectChangeEvidence(ctx context.Context, policy *domain.InspectionPolicy, anchor int64) []EvidenceSummary {
	if s.changes == nil || policy == nil || len(policy.Scope.ApplicationIDs) == 0 {
		return nil
	}
	windowEnd := anchor
	if windowEnd <= 0 {
		windowEnd = time.Now().Unix()
	}
	lookback := int64(24 * 3600)
	for _, check := range policy.Checks {
		if domain.IsTrendCheck(check) {
			lookback = 7 * 24 * 3600
			break
		}
	}
	windowStart := windowEnd - lookback
	seenApp := map[string]bool{}
	out := make([]EvidenceSummary, 0, len(policy.Scope.ApplicationIDs))
	for _, appID := range policy.Scope.ApplicationIDs {
		appID = strings.TrimSpace(appID)
		if appID == "" || seenApp[appID] || strings.HasPrefix(appID, "cloud-") {
			continue
		}
		seenApp[appID] = true
		if len(out) >= 8 {
			break
		}
		items, err := s.changes.RecentChanges(ctx, appID, windowStart, windowEnd)
		if err != nil {
			logger.From(ctx).Warn("inspection recent changes evidence failed",
				logger.String("application_id", appID), logger.Error(err))
			continue
		}
		out = append(out, EvidenceSummary{
			Type:    "recent_changes",
			Context: formatRecentChangesContext(appID, lookback, items),
		})
	}
	return out
}

func formatRecentChangesContext(appID string, lookback int64, items []ChangeEvidenceItem) string {
	hours := lookback / 3600
	if len(items) == 0 {
		return fmt.Sprintf("应用 %s 最近 %d 小时内无执行中/已完成变更", appID, hours)
	}
	shown := items
	if len(shown) > maxContextEdges {
		shown = shown[:maxContextEdges]
	}
	parts := make([]string, 0, len(shown))
	for _, item := range shown {
		itemText := fmt.Sprintf("[%s] %s（%s/%s/%s",
			item.ChangeID, item.Title, item.ChangeType, item.RiskLevel, item.Status)
		if item.FinishedAt > 0 {
			itemText += fmt.Sprintf(", finished=%s", metricstats.LocalTime(item.FinishedAt, nil))
		}
		itemText += ")"
		parts = append(parts, itemText)
	}
	line := fmt.Sprintf("应用 %s 最近 %d 小时内相关变更 %d 条：%s", appID, hours, len(items), strings.Join(parts, "；"))
	if len(items) > len(shown) {
		line += fmt.Sprintf("；等 %d 条", len(items))
	}
	return line
}

// collectCMDBTopologyEvidence 按应用读取 T1+ CMDB 拓扑边并压缩为上下文证据。
// 边无独立的 observability evidence_id，因此 EvidenceID 留空（Prompt 中不可引用）。
func (s *RunService) collectCMDBTopologyEvidence(ctx context.Context, applicationIDs []string) []EvidenceSummary {
	if s.topology == nil || len(applicationIDs) == 0 {
		return nil
	}
	seenApp := map[string]bool{}
	out := make([]EvidenceSummary, 0, len(applicationIDs))
	for _, appID := range applicationIDs {
		appID = strings.TrimSpace(appID)
		if appID == "" || seenApp[appID] || strings.HasPrefix(appID, "cloud-") {
			continue
		}
		seenApp[appID] = true
		if len(out) >= 8 {
			break
		}
		edges, err := s.topology.CloudTopologyEdges(ctx, appID)
		if err != nil {
			logger.From(ctx).Warn("inspection cmdb topology context resolution failed",
				logger.String("application_id", appID), logger.Error(err))
			continue
		}
		if len(edges) == 0 {
			continue
		}
		out = append(out, EvidenceSummary{
			Type:    "cmdb_topology",
			Context: formatCMDBTopologyContext(appID, edges),
		})
	}
	return out
}

func formatCMDBTopologyContext(appID string, edges []TopologyEdgeView) string {
	shown := edges
	if len(shown) > maxContextEdges {
		shown = shown[:maxContextEdges]
	}
	parts := make([]string, 0, len(shown))
	for _, edge := range shown {
		item := fmt.Sprintf("%s/%s %s %s/%s",
			edge.SourceType, edge.SourceName, edge.RelationType, edge.TargetType, edge.TargetName)
		if edge.Origin != "" || edge.TrustLevel != "" {
			item += fmt.Sprintf("[%s/%s]", edge.Origin, edge.TrustLevel)
		}
		parts = append(parts, item)
	}
	line := fmt.Sprintf("应用 %s CMDB 拓扑（T1+，共 %d 条边）：%s", appID, len(edges), strings.Join(parts, "；"))
	if len(edges) > len(shown) {
		line += fmt.Sprintf("；等 %d 条边", len(edges))
	}
	return line
}

// buildEvidenceDetails 按发现引用的 evidence_id 组装持久化证据快照。
func buildEvidenceDetails(evidence []EvidenceSummary, refs []string) []domain.EvidenceDetail {
	if len(refs) == 0 {
		return nil
	}
	byID := make(map[string]EvidenceSummary, len(evidence))
	for _, ev := range evidence {
		if ev.EvidenceID != "" {
			byID[ev.EvidenceID] = ev
		}
	}
	out := make([]domain.EvidenceDetail, 0, len(refs))
	seen := map[string]bool{}
	for _, ref := range refs {
		if ref == "" || seen[ref] {
			continue
		}
		ev, ok := byID[ref]
		if !ok {
			continue
		}
		seen[ref] = true
		out = append(out, domain.EvidenceDetail{
			EvidenceID: ev.EvidenceID, Check: ev.Check, Type: ev.Type,
			Metric: ev.Metric, Unit: ev.Unit, Service: ev.Service,
			DimensionTarget: ev.DimensionTarget, Operator: ev.Operator,
			Threshold: ev.Threshold, Stats: ev.Stats, Series: ev.Series,
			Context: ev.Context,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
