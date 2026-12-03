package application

import (
	"github.com/734965549/aiops/internal/ai/engine"
)

// 新引擎场景输出到诊断附件的装配（adr 决策 4：平台诊断附件是四分类权威载体）。
// engine.Fact/RootCause 与 ChatDiagnosisFact/ChatRootCause 字段一一对应，
// 转换不增删内容；覆盖度与假设在场景包迁入前保持空集。

// diagnosisFromEngineOutput 把场景推导结果装配为诊断附件。
func diagnosisFromEngineOutput(facts []engine.Fact, rootCause *engine.RootCause) *ChatDiagnosis {
	diagnosis := &ChatDiagnosis{
		Facts:       make([]ChatDiagnosisFact, 0, len(facts)),
		Inferences:  []ChatInference{},
		Hypotheses:  []ChatHypothesis{},
		RootCause:   ChatRootCause{Status: "undetermined", Code: "undetermined", EvidenceIDs: []string{}},
	}
	for _, fact := range facts {
		evidenceID := ""
		if len(fact.EvidenceIDs) > 0 {
			evidenceID = fact.EvidenceIDs[0]
		}
		diagnosis.Facts = append(diagnosis.Facts, ChatDiagnosisFact{
			Statement: fact.Statement, EvidenceID: evidenceID, Pointer: fact.Pointer,
		})
	}
	if rootCause != nil {
		diagnosis.RootCause.Code = rootCause.Code
		diagnosis.RootCause.Statement = rootCause.Summary
		diagnosis.RootCause.EvidenceIDs = append([]string{}, rootCause.EvidenceIDs...)
		switch rootCause.Confidence {
		case "high":
			diagnosis.RootCause.Status = "confirmed"
		case "medium", "low":
			diagnosis.RootCause.Status = "suspected"
		}
	}
	return diagnosis
}
