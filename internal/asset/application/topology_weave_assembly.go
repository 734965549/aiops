package application

import (
	"context"
	"sort"
	"strings"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// 编织装配纯函数（W3）：分区切块、内存索引与批内投影过滤。
// 全部纯函数——同输入同输出，批次可重放对比；排序确定性是审计对比的前提。

// partitionWeaveBatches 活跃云资源按（账号,Region）分区、亲和分组切块（W-fix-2）。
//
// 修复的缺陷（adr §4.1 W-fix-2，W6 验收错例 3/4 根因）：id 升序切批把相关资源
// 拆散到不同批——模型在批内找不到真实对端时退而选批内相似替代目标产出幻觉边；
// 真实对端不在批内时边根本不会被提议（验证器无法验证未被提议的边），召回与
// 精确率双损。
//
// 方法：分区内按确定性亲和信号建无向图，BFS 遍历序让连通簇在序中相邻，
// 再按 batchSize 顺序切片——批次利用率与批数不变（成本纪律不受影响），
// 分裂只发生在簇边缘（局部性最优近似），且纯函数可重放。亲和信号分层：
//   - 权重 3 云字段证据：label 引用（CloudRelationRules 同表）与复合 ID 前缀
//     （CloudIDPrefixRules 同表）——验证器同源证据，同批后提议可被验证升档；
//   - 权重 2 观测证据候选对：证据对切散后会从两批 prompt 同时消失
//     （filterWeaveBatchCandidates 要求两端同批），同一缺陷类一并修复；
//   - 权重 1 名称家族：连字符边界前缀链（如 server 与 server-volume-0000）——
//     华为命名规律的推断线索，弱于证据但仍有区分度。
//
// 确定性排序：分区键升序、种子按 id 升序、邻居按（权重降序,id 升序）展开——
// 同输入同分区，批次可重放对比。stale/缺账号/缺 Region 的资源不参与
// （验证器同账号同 Region 才背书，stale 不背书）。
func partitionWeaveBatches(resources []domain.Resource, candidateIndex map[string]*domain.DependencyCandidate, batchSize int) []weaveBatch {
	groups := make(map[string][]domain.Resource)
	for _, res := range resources {
		if res.Source != domain.ResourceSourceCloudSync || res.SyncStatus == domain.SyncStatusStale {
			continue
		}
		accountID := strings.TrimSpace(res.IntegrationAccountID)
		region := strings.TrimSpace(res.Region)
		if accountID == "" || region == "" {
			continue
		}
		key := accountID + "\x00" + region
		groups[key] = append(groups[key], res)
	}
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var batches []weaveBatch
	for _, key := range keys {
		members := groups[key]
		parts := strings.SplitN(key, "\x00", 2)
		ordered := orderWeaveMembersByAffinity(members, candidateIndex)
		for start := 0; start < len(ordered); start += batchSize {
			end := start + batchSize
			if end > len(ordered) {
				end = len(ordered)
			}
			batches = append(batches, weaveBatch{
				accountID: parts[0], region: parts[1],
				resources: ordered[start:end],
			})
		}
	}
	return batches
}

// 亲和信号权重——BFS 邻居展开按（权重降序, id 升序），强证据优先同批。
const (
	weaveAffinityCloudField = 3 // 云字段证据：label 引用 + 复合 ID 前缀
	weaveAffinityEvidence   = 2 // 观测证据候选对（会话/trace）
	weaveAffinityName       = 1 // 名称家族前缀链
)

// orderWeaveMembersByAffinity 分区内资源按亲和图 BFS 遍历排序——连通簇在序中相邻。
// 纯函数：种子按 id 升序、邻居按（权重降序, id 升序）展开，同输入同输出。
func orderWeaveMembersByAffinity(members []domain.Resource, candidateIndex map[string]*domain.DependencyCandidate) []domain.Resource {
	adjacency := buildWeaveAffinity(members, candidateIndex)
	ids := make([]string, 0, len(members))
	byID := make(map[string]domain.Resource, len(members))
	for _, res := range members {
		ids = append(ids, res.ID)
		byID[res.ID] = res
	}
	sort.Strings(ids)
	visited := make(map[string]bool, len(members))
	ordered := make([]domain.Resource, 0, len(members))
	for _, seed := range ids {
		if visited[seed] {
			continue
		}
		queue := []string{seed}
		for len(queue) > 0 {
			current := queue[0]
			queue = queue[1:]
			if visited[current] {
				continue
			}
			visited[current] = true
			ordered = append(ordered, byID[current])
			type neighbor struct {
				id     string
				weight int
			}
			neighbors := make([]neighbor, 0, len(adjacency[current]))
			for id, weight := range adjacency[current] {
				if !visited[id] {
					neighbors = append(neighbors, neighbor{id: id, weight: weight})
				}
			}
			sort.Slice(neighbors, func(i, j int) bool {
				if neighbors[i].weight != neighbors[j].weight {
					return neighbors[i].weight > neighbors[j].weight
				}
				return neighbors[i].id < neighbors[j].id
			})
			for _, n := range neighbors {
				queue = append(queue, n.id)
			}
		}
	}
	return ordered
}

// buildWeaveAffinity 构建分区内无向亲和图（同对多信号取最大权重）。
func buildWeaveAffinity(members []domain.Resource, candidateIndex map[string]*domain.DependencyCandidate) map[string]map[string]int {
	adjacency := make(map[string]map[string]int, len(members))
	add := func(a, b string, weight int) {
		if a == b {
			return
		}
		if adjacency[a] == nil {
			adjacency[a] = map[string]int{}
		}
		if adjacency[b] == nil {
			adjacency[b] = map[string]int{}
		}
		if adjacency[a][b] < weight {
			adjacency[a][b] = weight
			adjacency[b][a] = weight
		}
	}
	// 云坐标索引：（类型小写|cloud_resource_id）→ 成员 id 清单，供引用/前缀解析。
	cloudIndex := make(map[string][]string)
	memberIDs := make(map[string]bool, len(members))
	for _, res := range members {
		memberIDs[res.ID] = true
		cloudID := strings.TrimSpace(res.CloudResourceID)
		cloudType := strings.ToLower(strings.TrimSpace(res.CloudResourceType))
		if cloudID == "" || cloudType == "" {
			continue
		}
		cloudIndex[cloudType+"|"+cloudID] = append(cloudIndex[cloudType+"|"+cloudID], res.ID)
	}
	for _, res := range members {
		sourceType := strings.ToLower(strings.TrimSpace(res.CloudResourceType))
		// 信号一：label 引用（CloudRelationRules 同表，Reverse 只影响边方向不影响亲和）。
		for _, rule := range domain.CloudRelationRules {
			if _, ok := rule.SourceTypes[sourceType]; !ok {
				continue
			}
			references := []string{strings.TrimSpace(res.Labels[rule.LabelKey])}
			if rule.Multi {
				references = domain.SplitCloudReferenceList(res.Labels[rule.LabelKey])
			}
			for _, reference := range references {
				if reference == "" {
					continue
				}
				for _, targetID := range cloudIndex[strings.ToLower(rule.TargetType)+"|"+reference] {
					add(res.ID, targetID, weaveAffinityCloudField)
				}
			}
		}
		// 信号二：复合 cloud_resource_id 前缀（CloudIDPrefixRules 同表）。
		for _, prefixRule := range domain.CloudIDPrefixRules {
			if prefixRule.SourceType != sourceType {
				continue
			}
			for _, candidate := range domain.CloudIDPrefixCandidates(strings.TrimSpace(res.CloudResourceID)) {
				for _, targetID := range cloudIndex[strings.ToLower(prefixRule.TargetType)+"|"+candidate] {
					add(res.ID, targetID, weaveAffinityCloudField)
				}
			}
		}
	}
	// 信号三：观测证据候选对——切散后证据从两批 prompt 同时消失，必须同批。
	// 只连结两端都在本分区的候选（跨分区候选本就不进任何批的 prompt）。
	for _, candidate := range candidateIndex {
		if candidate == nil {
			continue
		}
		if memberIDs[candidate.SourceResourceID] && memberIDs[candidate.TargetResourceID] {
			add(candidate.SourceResourceID, candidate.TargetResourceID, weaveAffinityEvidence)
		}
	}
	// 信号四：名称家族——连字符边界前缀链（server 与 server-volume-0000）。
	// 逐段剥离尾部 segment，剥出的前缀若是分区内另一资源的名称则亲和。
	nameIndex := make(map[string][]string)
	for _, res := range members {
		name := strings.TrimSpace(res.Name)
		if name != "" {
			nameIndex[name] = append(nameIndex[name], res.ID)
		}
	}
	for _, res := range members {
		name := strings.TrimSpace(res.Name)
		for prefix := weaveStripNameSegment(name); prefix != ""; prefix = weaveStripNameSegment(prefix) {
			for _, targetID := range nameIndex[prefix] {
				add(res.ID, targetID, weaveAffinityName)
			}
		}
	}
	return adjacency
}

// weaveStripNameSegment 剥去名称尾部一个连字符分段；无连字符或剥空时返回空。
func weaveStripNameSegment(name string) string {
	cut := strings.LastIndex(name, "-")
	if cut <= 0 {
		return ""
	}
	return name[:cut]
}

func countWeaveBatchResources(batches []weaveBatch) int {
	total := 0
	for _, batch := range batches {
		total += len(batch.resources)
	}
	return total
}

func indexWeaveResources(batches []weaveBatch) map[string]domain.Resource {
	out := make(map[string]domain.Resource)
	for _, batch := range batches {
		for _, res := range batch.resources {
			out[res.ID] = res
		}
	}
	return out
}

func filterWeaveBatchCandidates(candidateIndex map[string]*domain.DependencyCandidate, batchIDs map[string]bool) []domain.DependencyCandidate {
	var out []domain.DependencyCandidate
	for _, candidate := range candidateIndex {
		if batchIDs[candidate.SourceResourceID] && batchIDs[candidate.TargetResourceID] {
			out = append(out, *candidate)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SourceResourceID != out[j].SourceResourceID {
			return out[i].SourceResourceID < out[j].SourceResourceID
		}
		return out[i].TargetResourceID < out[j].TargetResourceID
	})
	return out
}

func weavePairKey(source, target, relationType string) string {
	return source + "\x00" + target + "\x00" + relationType
}

// loadWeaveCandidateIndex 装载活体证据候选（proposed/confirmed）建 pair+type 索引。
// 编织产出定级与生命周期重验共用同一证据口径——定级一致性要求同一个真相源；
// 装载失败降级为部分索引（少证据提示/少背书，不阻断主流程）。
func loadWeaveCandidateIndex(ctx context.Context, candidates domain.DependencyCandidateRepository) map[string]*domain.DependencyCandidate {
	out := make(map[string]*domain.DependencyCandidate)
	if candidates == nil {
		return out
	}
	for _, status := range []string{domain.DependencyCandidateStatusProposed, domain.DependencyCandidateStatusConfirmed} {
		rows, _, err := candidates.List(ctx, domain.DependencyCandidateFilter{
			Status: status, Limit: weaveCandidateScanLimit,
		})
		if err != nil {
			logger.From(ctx).Warn("weave dependency candidates load failed, degrade to partial index", logger.Error(err))
			continue
		}
		for i := range rows {
			candidate := rows[i]
			out[weavePairKey(candidate.SourceResourceID, candidate.TargetResourceID, candidate.RelationType)] = &candidate
		}
	}
	return out
}

// weavePartitionNameCounts 统计各分区内名称 → 出现次数（W-fix-3 同名歧义清单的数据源）。
// 必须在成本上限裁剪前对全量批次统计——歧义是世界事实而非编织范围事实：
// 裁剪掉的批次中的同名资源同样构成歧义。
func weavePartitionNameCounts(batches []weaveBatch) map[string]map[string]int {
	out := make(map[string]map[string]int, len(batches))
	for _, batch := range batches {
		key := batch.accountID + "\x00" + batch.region
		if out[key] == nil {
			out[key] = map[string]int{}
		}
		for _, res := range batch.resources {
			name := strings.TrimSpace(res.Name)
			if name != "" {
				out[key][name]++
			}
		}
	}
	return out
}

// weaveBatchAmbiguousNames 提取本批资源中在分区内同名的名称清单（计数 ≥2）。
// 确定性升序——同输入同输出。
func weaveBatchAmbiguousNames(batch weaveBatch, partitionCounts map[string]int) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, res := range batch.resources {
		name := strings.TrimSpace(res.Name)
		if name == "" || seen[name] {
			continue
		}
		if partitionCounts[name] >= 2 {
			seen[name] = true
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// ---- W-fix-4：派生覆盖注入与 pair 级权威覆盖 ----

// weaveProposableTypes 是模型可提议的四种关系类型——pair 覆盖判定只计这些类型：
// contains 等结构归属边占据另一语义维度（层级而非关系），不参与覆盖判定。
var weaveProposableTypes = map[string]bool{
	"depends_on": true, "routes_to": true, "attached_to": true, "located_in": true,
}

// projectWeaveBatchEdges 合并持久化边与派生边的批内投影（W-fix-4b）。
// 派生边是确定性事实但此前对模型不可见——模型因而复述确定性规则（复验 813/813
// verified 全部与派生同 triple），浪费 token 且引入类型噪音。注入后 rule 3 的
// 防重复约束对派生覆盖生效。同 triple 去重（持久化优先，信息更全）；确定性排序。
func projectWeaveBatchEdges(edgeIndex, derivedIndex map[string]domain.ResourceRelation, batchIDs map[string]bool) []domain.ResourceRelation {
	inBatch := func(edge domain.ResourceRelation) bool {
		return batchIDs[edge.SourceResourceID] && batchIDs[edge.TargetResourceID]
	}
	merged := map[string]domain.ResourceRelation{}
	for _, edge := range derivedIndex {
		if inBatch(edge) {
			merged[weavePairKey(edge.SourceResourceID, edge.TargetResourceID, edge.RelationType)] = edge
		}
	}
	for _, edge := range edgeIndex {
		if inBatch(edge) {
			merged[weavePairKey(edge.SourceResourceID, edge.TargetResourceID, edge.RelationType)] = edge
		}
	}
	out := make([]domain.ResourceRelation, 0, len(merged))
	for _, edge := range merged {
		out = append(out, edge)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SourceResourceID != out[j].SourceResourceID {
			return out[i].SourceResourceID < out[j].SourceResourceID
		}
		if out[i].TargetResourceID != out[j].TargetResourceID {
			return out[i].TargetResourceID < out[j].TargetResourceID
		}
		return out[i].RelationType < out[j].RelationType
	})
	return out
}

// weavePairOnlyKey 是 pair 级覆盖键（不含类型——同对单一关系语义判定用）。
func weavePairOnlyKey(sourceID, targetID string) string {
	return sourceID + "\x00" + targetID
}

// buildWeaveAuthoritativePairs 构建 pair 级权威覆盖集合（W-fix-4b 服务端强制）。
// 权威口径：派生边全部（确定性事实按构造权威）+ 持久化边中 manual（人工权威）
// 或 TrustLevel ≥ T3（verified 事实）。T0/T1/T2 编织边不构成覆盖——
// 低信任推断不阻塞对同对的重新推理。只计四种可提议类型。
// 服务端强制的价值：prompt 纪律只是建议，覆盖强制机械杀死"同对异型冗余"
// 通道（复验 57 条 depends_on 类型错配的根因通道），不依赖模型守纪律。
func buildWeaveAuthoritativePairs(edgeIndex, derivedIndex map[string]domain.ResourceRelation) map[string]bool {
	pairs := map[string]bool{}
	for _, edge := range derivedIndex {
		if weaveProposableTypes[edge.RelationType] {
			pairs[weavePairOnlyKey(edge.SourceResourceID, edge.TargetResourceID)] = true
		}
	}
	for _, edge := range edgeIndex {
		if !weaveProposableTypes[edge.RelationType] {
			continue
		}
		if edge.Origin == domain.RelationOriginManual || (edge.TrustLevel == domain.TrustT3 || edge.TrustLevel == domain.TrustT4) {
			pairs[weavePairOnlyKey(edge.SourceResourceID, edge.TargetResourceID)] = true
		}
	}
	return pairs
}
