package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/734965549/aiops/pkg/logger"
)

// 巡检发现拓扑上下文富化（3.6d）：把 3.6b/3.6c 派生的 cloud_sync 拓扑边
// 以只读方式接入证据链——finding Detail 附加上下文行，不改动持久化模型。

// topologyEdgesPerFinding 单发现最多引用的拓扑边数（上下文行是可读摘要，
// 不是完整拓扑导出；完整拓扑在资产拓扑页）。
const topologyEdgesPerFinding = 3

// enrichTopologyContext 为服务归因的分析结果追加拓扑上下文。
// 归属应用无派生边、服务无归属映射、端口未装配时结果原样返回——
// 拓扑是增强上下文，不是发现成立的前提。
func (s *RunService) enrichTopologyContext(ctx context.Context, results []AnalysisResult, serviceOwner map[string]string) []AnalysisResult {
	if s.topology == nil || len(results) == 0 || len(serviceOwner) == 0 {
		return results
	}
	edgesCache := map[string][]TopologyEdgeView{}
	edgesFor := func(appID string) []TopologyEdgeView {
		if edges, ok := edgesCache[appID]; ok {
			return edges
		}
		edges, err := s.topology.CloudTopologyEdges(ctx, appID)
		if err != nil {
			logger.From(ctx).Warn("inspection topology context resolution failed",
				logger.String("application_id", appID), logger.Error(err))
			edges = nil
		}
		edgesCache[appID] = edges
		return edges
	}
	for i := range results {
		line := topologyContextLine(results[i].AffectedResources, serviceOwner, edgesFor)
		if line != "" {
			results[i].Detail = strings.TrimSpace(results[i].Detail) + "；" + line
		}
	}
	return results
}

// topologyContextLine 按发现的受影响服务构建一行拓扑上下文；无适用边返回空。
func topologyContextLine(affected []AffectedResourceDTO, serviceOwner map[string]string,
	edgesFor func(string) []TopologyEdgeView) string {
	seen := map[string]bool{}
	var edges []TopologyEdgeView
	for _, res := range affected {
		if res.Type != "service" {
			continue
		}
		appID, ok := serviceOwner[res.ID]
		if !ok {
			continue
		}
		for _, edge := range edgesFor(appID) {
			key := edge.SourceType + edge.SourceName + edge.RelationType + edge.TargetType + edge.TargetName
			if seen[key] {
				continue
			}
			seen[key] = true
			edges = append(edges, edge)
		}
	}
	if len(edges) == 0 {
		return ""
	}
	shown := edges
	more := 0
	if len(edges) > topologyEdgesPerFinding {
		shown = edges[:topologyEdgesPerFinding]
		more = len(edges) - topologyEdgesPerFinding
	}
	parts := make([]string, 0, len(shown))
	for _, edge := range shown {
		parts = append(parts, fmt.Sprintf("%s/%s %s %s/%s",
			edge.SourceType, edge.SourceName, edge.RelationType, edge.TargetType, edge.TargetName))
	}
	line := "拓扑上下文（cloud_sync 派生）：" + strings.Join(parts, "；")
	if more > 0 {
		line += fmt.Sprintf("；等 %d 条边", len(edges))
	}
	return line
}
