package application

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/asset/domain"
)

// 规则表唯一权威定义在 domain.CloudRelationRules（拓扑批量派生与编织字段匹配验证器共享）。

type cloudDerivationResult struct {
	relations  []domain.ResourceRelation
	unresolved []string
}

func deriveCloudRelations(resources []domain.Resource) cloudDerivationResult {
	targets := make(map[string][]domain.Resource)
	for _, row := range resources {
		if row.Source != domain.ResourceSourceCloudSync || row.IntegrationAccountID == "" || row.Region == "" || row.CloudResourceID == "" {
			continue
		}
		key := cloudTargetKey(row.IntegrationAccountID, row.Region, row.CloudResourceType, row.CloudResourceID)
		targets[key] = append(targets[key], row)
	}
	result := cloudDerivationResult{relations: []domain.ResourceRelation{}, unresolved: []string{}}
	seen := make(map[string]struct{})
	for _, source := range resources {
		if source.Source != domain.ResourceSourceCloudSync || source.IntegrationAccountID == "" || source.Region == "" {
			continue
		}
		sourceType := strings.ToLower(strings.TrimSpace(source.CloudResourceType))
		for _, rule := range domain.CloudRelationRules {
			if _, ok := rule.SourceTypes[sourceType]; !ok {
				continue
			}
			references := []string{strings.TrimSpace(source.Labels[rule.LabelKey])}
			if rule.Multi {
				references = domain.SplitCloudReferenceList(source.Labels[rule.LabelKey])
			}
			for _, reference := range references {
				if reference == "" {
					continue
				}
				candidates := targets[cloudTargetKey(source.IntegrationAccountID, source.Region, rule.TargetType, reference)]
				if len(candidates) != 1 {
					result.unresolved = append(result.unresolved, source.ID)
					continue
				}
				target := candidates[0]
				sourceID, targetID := source.ID, target.ID
				if rule.Reverse {
					sourceID, targetID = targetID, sourceID
				}
				if sourceID == targetID {
					continue
				}
				key := fmt.Sprintf("%s|%s|%s", sourceID, targetID, rule.RelationType)
				if _, ok := seen[key]; ok {
					continue
				}
				seen[key] = struct{}{}
				result.relations = append(result.relations, domain.ResourceRelation{
					ID:               "cloud:" + key,
					SourceResourceID: sourceID,
					TargetResourceID: targetID,
					RelationType:     rule.RelationType,
					Origin:           domain.RelationOriginCloudSync,
				})
			}
		}
		// 结构前缀规则派生（W-fix-1）：源资源自身 cloud_resource_id 的复合结构
		// （EVS「<服务器ID>-<盘符>」/「<服务器ID>-volume-<卷ID>」）是确定性挂载证据。
		// 非复合 ID（纯卷名/纯 UUID）不产生候选，静默跳过——多数 EVS 行皆如此，
		// 不能进 unresolved 计数污染统计。
		for _, prefixRule := range domain.CloudIDPrefixRules {
			if prefixRule.SourceType != sourceType {
				continue
			}
			matched := map[string]domain.Resource{}
			for _, candidate := range cloudIDPrefixCandidates(source.CloudResourceID) {
				for _, target := range targets[cloudTargetKey(source.IntegrationAccountID, source.Region, prefixRule.TargetType, candidate)] {
					matched[target.ID] = target
				}
			}
			if len(matched) == 0 {
				continue
			}
			if len(matched) != 1 {
				result.unresolved = append(result.unresolved, source.ID)
				continue
			}
			for _, target := range matched {
				if source.ID == target.ID {
					continue
				}
				key := fmt.Sprintf("%s|%s|%s", source.ID, target.ID, prefixRule.RelationType)
				if _, ok := seen[key]; ok {
					continue
				}
				seen[key] = struct{}{}
				result.relations = append(result.relations, domain.ResourceRelation{
					ID:               "cloud:" + key,
					SourceResourceID: source.ID,
					TargetResourceID: target.ID,
					RelationType:     prefixRule.RelationType,
					Origin:           domain.RelationOriginCloudSync,
				})
			}
		}
	}
	return result
}

// cloudIDPrefixCandidates 提取复合 cloud_resource_id 的候选服务器前缀：
// 每个位置 ≥32 的连字符边界前的子串都是候选（华为实例 UUID 为 36 字符，
// 复合格式的边界连字符在 36 位；纯 UUID 的连字符在 8/12/16/20 位不产生候选，
// 因此纯 UUID 卷 ID 天然零候选、静默跳过）。
func cloudIDPrefixCandidates(cloudResourceID string) []string {
	out := []string{}
	for i := 32; i < len(cloudResourceID); i++ {
		if cloudResourceID[i] == '-' {
			out = append(out, cloudResourceID[:i])
		}
	}
	return out
}

func cloudTargetKey(accountID, region, resourceType, cloudResourceID string) string {
	return fmt.Sprintf("%s|%s|%s|%s", accountID, region, strings.ToLower(strings.TrimSpace(resourceType)), cloudResourceID)
}
