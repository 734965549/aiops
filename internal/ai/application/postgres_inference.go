package application

import (
	"github.com/734965549/aiops/internal/ai/scenario/pglongtx"
)

// buildPostgresPlatformInferences 委托场景包推断实现（adr 决策 4 单一实现：
// pglongtx.PlatformInferences）；application 只做类型映射。
// 推断措辞只覆盖证据直接支持的分类，应用级最终原因不得确认。
func buildPostgresPlatformInferences(diagnosis *ChatDiagnosis, evidence *PostgresEvidenceResult) []ChatInference {
	if diagnosis == nil {
		return []ChatInference{}
	}
	out := []ChatInference{}
	for _, inference := range pglongtx.PlatformInferences(diagnosis.RootCause.Code, evidence) {
		anchors := make([]ChatEvidenceAnchor, 0, len(inference.Anchors))
		for _, anchor := range inference.Anchors {
			anchors = append(anchors, ChatEvidenceAnchor{EvidenceID: anchor.EvidenceID, Pointer: anchor.Pointer})
		}
		out = append(out, ChatInference{
			Statement: inference.Statement, Confidence: inference.Confidence, Evidence: anchors,
		})
	}
	return out
}
