package application

import (
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
)

func TestAnnotateRecommendationItemsSources(t *testing.T) {
	recommendations := []string{
		"平台建议",
		"根据 ev-11111111-1111-1111-1111-111111111111 扩容",
		"按 item-1 的建议检查连接池",
		"稍后继续观察",
	}
	existing := []RecommendationItem{{Statement: "平台建议", SourceType: RecommendationSourcePlatformRule, SourceID: "template.v1"}}
	data := withEvidenceEnvelopes(&chatContextData{
		Evidence: &MetricEvidenceResult{
			Status: EvidenceStatusOK, EvidenceID: validEvidenceID,
			Metrics: []MetricEvidence{{Metric: "cpu_util", EvidenceID: validEvidenceID}},
		},
		KnowledgeItems: []domain.KnowledgeItem{{ItemID: "item-1", Title: "连接池", Content: "检查连接池"}},
	})

	items := annotateRecommendationItems(recommendations, existing, data)
	if len(items) != len(recommendations) {
		t.Fatalf("items must align with recommendations: %+v", items)
	}
	if items[0].SourceType != RecommendationSourcePlatformRule || items[0].SourceID != "template.v1" {
		t.Fatalf("platform source must be preserved: %+v", items[0])
	}
	if items[1].SourceType != RecommendationSourceEvidence || items[1].SourceID != validEvidenceID {
		t.Fatalf("evidence source wrong: %+v", items[1])
	}
	if items[2].SourceType != RecommendationSourceKnowledgeItem || items[2].SourceID != "item-1" {
		t.Fatalf("knowledge source wrong: %+v", items[2])
	}
	if items[3].SourceType != RecommendationSourceGeneralPractice || items[3].SourceID != "" {
		t.Fatalf("general practice source wrong: %+v", items[3])
	}
}

func TestAnnotateRecommendationItemsDoesNotInferKnowledgeFromTextOverlap(t *testing.T) {
	data := &chatContextData{KnowledgeItems: []domain.KnowledgeItem{{ItemID: "item-1", Title: "连接池", Content: "检查连接池"}}}
	items := annotateRecommendationItems([]string{"检查连接池"}, nil, data)
	if len(items) != 1 || items[0].SourceType != RecommendationSourceGeneralPractice {
		t.Fatalf("knowledge attribution must require explicit item_id, got %+v", items)
	}
}
