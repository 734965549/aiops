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

// partitionWeaveBatches 活跃云资源按（账号,Region）分区切块。
// 确定性排序：分区键升序、块内资源 id 升序——同输入同分区，批次可重放对比。
// stale/缺账号/缺 Region 的资源不参与（验证器同账号同 Region 才背书，stale 不背书）。
func partitionWeaveBatches(resources []domain.Resource, batchSize int) []weaveBatch {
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
		sort.Slice(members, func(i, j int) bool { return members[i].ID < members[j].ID })
		parts := strings.SplitN(key, "\x00", 2)
		for start := 0; start < len(members); start += batchSize {
			end := start + batchSize
			if end > len(members) {
				end = len(members)
			}
			batches = append(batches, weaveBatch{
				accountID: parts[0], region: parts[1],
				resources: members[start:end],
			})
		}
	}
	return batches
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

func filterWeaveBatchEdges(edgeIndex map[string]domain.ResourceRelation, batchIDs map[string]bool) []domain.ResourceRelation {
	var out []domain.ResourceRelation
	for _, edge := range edgeIndex {
		if batchIDs[edge.SourceResourceID] && batchIDs[edge.TargetResourceID] {
			out = append(out, edge)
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
