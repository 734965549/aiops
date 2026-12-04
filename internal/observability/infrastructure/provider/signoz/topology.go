package signoz

import (
	"sort"

	"github.com/734965549/aiops/internal/observability/domain"
)

// topologySpan 是拓扑派生所需的最小 span 元组（trace 内父子关系 + 服务归属 + 延迟/错误）。
type topologySpan struct {
	TraceID      string
	SpanID       string
	ParentSpanID string
	Service      string
	DurationMS   float64
	Error        bool
}

// deriveTopology 从窗口内采样的 span 集合派生服务调用拓扑（纯函数便于测试）。
//
// 派生口径（诚实最小实现，与 SigNoz/Jaeger 依赖图同源）：
//   - 边：span 的 parentSpanID 在同一 trace 内解析到父 span，且父子 service 不同，
//     记一条 parent.service -> span.service 调用；父 span 不在采样窗口内（截断/跨窗）
//     时不臆造边。
//   - 节点：service 粒度聚合，error_rate=错误 span 占比，p95 用最近秩百分位。
//   - 同 service 内部调用不产生边（与 Jaeger 依赖图一致）。
//
// 结果按键排序保证证据哈希与测试确定性。采样上限由调用方控制，
// 截断对派生图的影响（缺失远端子图）在契约中如实登记。
func deriveTopology(spans []topologySpan) *domain.TopologySnapshot {
	type nodeAgg struct {
		count     int64
		errors    int64
		durations []float64
	}
	type edgeAgg struct {
		count  int64
		errors int64
	}
	nodes := map[string]*nodeAgg{}
	edges := map[[2]string]*edgeAgg{}
	// traceID+spanID 索引（spanID 仅 trace 内唯一）。
	index := map[string]topologySpan{}
	for _, sp := range spans {
		index[sp.TraceID+"/"+sp.SpanID] = sp
	}
	for _, sp := range spans {
		service := sp.Service
		if service == "" {
			service = "unknown"
		}
		na := nodes[service]
		if na == nil {
			na = &nodeAgg{}
			nodes[service] = na
		}
		na.count++
		na.durations = append(na.durations, sp.DurationMS)
		if sp.Error {
			na.errors++
		}
		if sp.ParentSpanID == "" {
			continue
		}
		parent, ok := index[sp.TraceID+"/"+sp.ParentSpanID]
		if !ok || parent.Service == "" || parent.Service == sp.Service {
			continue
		}
		key := [2]string{parent.Service, sp.Service}
		ea := edges[key]
		if ea == nil {
			ea = &edgeAgg{}
			edges[key] = ea
		}
		ea.count++
		if sp.Error {
			ea.errors++
		}
	}
	snapshot := &domain.TopologySnapshot{Nodes: []domain.TopologyNode{}, Edges: []domain.TopologyEdge{}}
	names := make([]string, 0, len(nodes))
	for name := range nodes {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		na := nodes[name]
		node := domain.TopologyNode{NodeID: name, Name: name, Type: "service", P95MS: percentile95(na.durations)}
		if na.count > 0 {
			node.ErrorRate = float64(na.errors) / float64(na.count)
		}
		snapshot.Nodes = append(snapshot.Nodes, node)
	}
	keys := make([][2]string, 0, len(edges))
	for key := range edges {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i][0] != keys[j][0] {
			return keys[i][0] < keys[j][0]
		}
		return keys[i][1] < keys[j][1]
	})
	for _, key := range keys {
		ea := edges[key]
		edge := domain.TopologyEdge{From: key[0], To: key[1], CallCount: ea.count}
		if ea.count > 0 {
			edge.ErrorRate = float64(ea.errors) / float64(ea.count)
		}
		snapshot.Edges = append(snapshot.Edges, edge)
	}
	return snapshot
}

// percentile95 最近秩百分位；空输入返回 0。
func percentile95(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := make([]float64, len(values))
	copy(sorted, values)
	sort.Float64s(sorted)
	rank := (95*len(sorted) + 99) / 100 // ceil(0.95*n)
	if rank < 1 {
		rank = 1
	}
	return sorted[rank-1]
}
