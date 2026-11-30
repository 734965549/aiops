package application

import "strings"

// annotateRecommendationItems 为每条最终展示建议补齐服务端可核验的来源标注。
// 优先级：平台模板（保持原有逐条对齐）> 本次 ok 证据显式引用 > 本轮注入知识条目显式 item_id > general_practice。
// 不做语义猜测；没有可核验证据/知识锚点的模型建议统一标为通用实践，而不是伪造来源。
func annotateRecommendationItems(recommendations []string, existing []RecommendationItem, data *chatContextData) []RecommendationItem {
	if len(recommendations) == 0 {
		return nil
	}
	supported, _ := runEvidenceClassify(data)
	items := make([]RecommendationItem, 0, len(recommendations))
	for i, statement := range recommendations {
		if i < len(existing) && existing[i].Statement == statement && existing[i].SourceType == RecommendationSourcePlatformRule {
			items = append(items, existing[i])
			continue
		}
		if evidenceID := firstSupportedEvidenceCitation(statement, supported); evidenceID != "" {
			items = append(items, RecommendationItem{
				Statement: statement, SourceType: RecommendationSourceEvidence, SourceID: evidenceID,
			})
			continue
		}
		if knowledgeID := citedKnowledgeItemID(statement, data); knowledgeID != "" {
			items = append(items, RecommendationItem{
				Statement: statement, SourceType: RecommendationSourceKnowledgeItem, SourceID: knowledgeID,
			})
			continue
		}
		items = append(items, RecommendationItem{
			Statement: statement, SourceType: RecommendationSourceGeneralPractice,
		})
	}
	return items
}

func firstSupportedEvidenceCitation(statement string, supported map[string]struct{}) string {
	for _, match := range evidenceCitationPattern.FindAllString(statement, -1) {
		if _, ok := supported[match]; ok {
			return match
		}
	}
	return ""
}

func citedKnowledgeItemID(statement string, data *chatContextData) string {
	if data == nil {
		return ""
	}
	for _, item := range data.KnowledgeItems {
		if item.ItemID != "" && strings.Contains(statement, item.ItemID) {
			return item.ItemID
		}
	}
	return ""
}
