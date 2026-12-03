package application

import (
	"github.com/734965549/aiops/internal/ai/engine"
)

// 新引擎场景输出到诊断附件的装配（adr 决策 4：平台诊断附件是四分类权威载体）。
// engine.Fact/RootCause 与 ChatDiagnosisFact/ChatRootCause 字段一一对应，
// 转换不增删内容；覆盖度与假设在场景包迁入前保持空集。

// diagnosisFromEngineOutput 把场景推导结果装配为诊断附件。
// scenario 标记按根因码归属回填，使既有场景专属兜底装配（证据行注入、
// 无事实锚点时的摘要/建议兜底）在新引擎路径同样生效。
func diagnosisFromEngineOutput(facts []engine.Fact, rootCause *engine.RootCause) *ChatDiagnosis {
	diagnosis := &ChatDiagnosis{
		Facts:       make([]ChatDiagnosisFact, 0, len(facts)),
		Inferences:  []ChatInference{},
		Hypotheses:  []ChatHypothesis{},
		RootCause:   ChatRootCause{Status: "undetermined", Code: "undetermined", EvidenceIDs: []string{}},
	}
	if isPostgresRootCauseFacts(facts, rootCause) {
		diagnosis.scenario = DiagnosisScenarioPostgresLongTransaction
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

// isPostgresRootCauseFacts 判定引擎输出归属 PG 长事务场景：
// 事实或根因码带 postgres/lock_wait/idle_in_transaction 场景签名。
func isPostgresRootCauseFacts(facts []engine.Fact, rootCause *engine.RootCause) bool {
	if rootCause != nil {
		switch rootCause.Code {
		case "idle_in_transaction", "lock_wait", "active_long_query":
			return true
		}
	}
	for _, fact := range facts {
		if len(fact.Kind) > 9 && fact.Kind[:9] == "postgres_" {
			return true
		}
	}
	return false
}
