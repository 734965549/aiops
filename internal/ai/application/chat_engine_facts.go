package application

import (
	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/scenario/hostsat"
	"github.com/734965549/aiops/internal/ai/scenario/pglongtx"
)

// 新引擎场景输出到诊断附件的装配（adr 决策 4：平台诊断附件是四分类权威载体）。
// engine.Fact/RootCause 与 ChatDiagnosisFact/ChatRootCause 字段一一对应，
// 转换不增删内容；覆盖度与假设在场景包迁入前保持空集。

// diagnosisFromEngineOutput 把场景推导结果装配为诊断附件。
// scenario 标记按根因码归属回填，使既有场景专属兜底装配（证据行注入、
// 无事实锚点时的摘要/建议兜底）在新引擎路径同样生效。
func diagnosisFromEngineOutput(facts []engine.Fact, rootCause *engine.RootCause) *ChatDiagnosis {
	diagnosis := &ChatDiagnosis{
		Facts:      make([]ChatDiagnosisFact, 0, len(facts)),
		Inferences: []ChatInference{},
		Hypotheses: []ChatHypothesis{},
		RootCause:  ChatRootCause{Status: "undetermined", Code: "undetermined", EvidenceIDs: []string{}},
	}
	if isPostgresRootCauseFacts(facts, rootCause) {
		diagnosis.scenario = DiagnosisScenarioPostgresLongTransaction
	} else if isHostsatRootCauseFacts(rootCause) {
		diagnosis.scenario = DiagnosisScenarioHostSaturation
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

// fillPostgresShapingState 为 v2 装配的诊断补齐 PG 兜底整形依赖的状态：
// 会话统计（摘要/证据行模板依赖）与事实锚点（模型文本事实锚点检查依赖）。
// 缺省时兜底模板会无条件覆盖含事实的模型文本、且统计维度降级——均属编排
// 关注点，不进场景包。仅 PG 场景标记存在时填充。
func fillPostgresShapingState(diagnosis *ChatDiagnosis, data *chatContextData) {
	if diagnosis == nil || diagnosis.scenario != DiagnosisScenarioPostgresLongTransaction {
		return
	}
	activity := postgresEvidencePayload(data)
	if activity == nil {
		return
	}
	diagnosis.idleTransactions = summarizePostgresIdleTransactions(activity)
	diagnosis.activeTransactions = summarizePostgresSessionsByStatus(activity, "active", true)
	diagnosis.postgresEvidence = activity
	// 缺失证据同源：与旧引擎共享场景包单一实现，uncertainties 的
	// "缺失证据：…"行在 v2 路径不再缺失。
	diagnosis.MissingEvidence = pglongtx.MissingEvidence(activity)
	// 平台推断与未定假设同源：旧引擎在 buildPostgresDiagnosis 内装配，
	// v2 在此补齐——诊断附件内容对双引擎语义一致。
	for _, inference := range pglongtx.PlatformInferences(diagnosis.RootCause.Code, activity) {
		anchors := make([]ChatEvidenceAnchor, 0, len(inference.Anchors))
		for _, anchor := range inference.Anchors {
			anchors = append(anchors, ChatEvidenceAnchor{EvidenceID: anchor.EvidenceID, Pointer: anchor.Pointer})
		}
		diagnosis.Inferences = append(diagnosis.Inferences, ChatInference{
			Statement: inference.Statement, Confidence: inference.Confidence, Evidence: anchors,
		})
	}
	if diagnosis.RootCause.Status == "undetermined" {
		diagnosis.Hypotheses = postgresUndeterminedHypotheses(diagnosis.MissingEvidence)
	}
	for i, occurrence := range activity.ClassificationOccurrences() {
		if i >= 6 {
			break
		}
		diagnosis.factAnchors = appendPostgresSessionAnchors(diagnosis.factAnchors, occurrence.Session)
	}
}

// isHostsatRootCauseFacts 判定引擎输出归属主机饱和场景：根因码为
// cpu/memory/disk_saturation。事实 kind 不参与判定——饱和场景的
// 事实签名（越限/模式）与 generic 指标事实同源，只有分类码是场景专属。
func isHostsatRootCauseFacts(rootCause *engine.RootCause) bool {
	if rootCause == nil {
		return false
	}
	switch rootCause.Code {
	case "cpu_saturation", "memory_saturation", "disk_saturation":
		return true
	}
	return false
}

// fillHostsatShapingState 为 v2 装配的主机饱和诊断补齐缺失证据链：
// 与 PG 同源——场景包导出函数是唯一实现，uncertainties 的"缺失证据：…"
// 行在主机饱和路径不再空转。进程级指标/变更源在采集编排接入前恒缺失，
// 是有意的诚实语义（区分容量饱和与负载异常的关键证据缺席必须显式）。
func fillHostsatShapingState(diagnosis *ChatDiagnosis, data *chatContextData) {
	if diagnosis == nil || diagnosis.scenario != DiagnosisScenarioHostSaturation {
		return
	}
	items := make([]hostsat.Evidence, 0, len(data.EvidenceItems))
	for _, env := range evidenceItems(data) {
		items = append(items, hostsat.Evidence{Type: env.Type, Purpose: env.Purpose, Status: env.Status})
	}
	diagnosis.MissingEvidence = hostsat.MissingEvidence(items)
}
