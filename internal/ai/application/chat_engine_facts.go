package application

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/scenario/elb"
	"github.com/734965549/aiops/internal/ai/scenario/hostsat"
	"github.com/734965549/aiops/internal/ai/scenario/pglongtx"
	"github.com/734965549/aiops/internal/ai/scenario/rdsconn"
)

// 新引擎场景输出到诊断附件的装配（adr 决策 4：平台诊断附件是四分类权威载体）。
// engine.Fact/RootCause 与 ChatDiagnosisFact/ChatRootCause 字段一一对应，
// 转换不增删内容；覆盖度与假设在场景包迁入前保持空集。

// engineEvidenceFromContext 将统一证据信封转换为引擎/场景消费视图。
// 转换只复制元数据与类型化 payload 引用；信封仍是应用层权威账本。
func engineEvidenceFromContext(data *chatContextData) []engine.Evidence {
	if data == nil {
		return nil
	}
	items := make([]engine.Evidence, 0, len(data.EvidenceItems))
	for _, env := range data.EvidenceItems {
		items = append(items, engine.Evidence{
			EvidenceID: env.EvidenceID, Type: env.Type, Subject: env.Subject, Status: env.Status,
			CollectedAt: env.CollectedAt, Purpose: env.Purpose, Payload: env.Payload,
		})
	}
	return items
}

// diagnosisFromEngineOutput 把场景推导结果装配为诊断附件。
// scenario 标记按根因码归属回填，使既有场景专属兜底装配（证据行注入、
// 无事实锚点时的摘要/建议兜底）在新引擎路径同样生效。
func diagnosisFromEngineOutput(facts []engine.Fact, rootCause *engine.RootCause, scenarioCodes ...string) *ChatDiagnosis {
	diagnosis := &ChatDiagnosis{
		Facts:      make([]ChatDiagnosisFact, 0, len(facts)),
		Inferences: []ChatInference{},
		Hypotheses: []ChatHypothesis{},
		RootCause: ChatRootCause{
			Status: "undetermined", Code: "undetermined",
			Statement:   "根因未定：平台确定性规则未确认根因，回答中的推断请对照上述事实核验",
			EvidenceIDs: []string{},
		},
	}
	if len(scenarioCodes) > 0 {
		// 调用方已知场景时代理标记优先于事实启发式：postgres_lock 等证据类型
		// 可被多个 RDS 场景共享，不能反推为 PG 长事务场景。
		switch scenarioCodes[0] {
		case "pglongtx":
			diagnosis.scenario = DiagnosisScenarioPostgresLongTransaction
		case "hostsat":
			diagnosis.scenario = DiagnosisScenarioHostSaturation
		case "rdsconn":
			diagnosis.scenario = DiagnosisScenarioRDSConnection
		case "elb":
			diagnosis.scenario = DiagnosisScenarioELB
		}
	} else if isPostgresRootCauseFacts(facts, rootCause) {
		diagnosis.scenario = DiagnosisScenarioPostgresLongTransaction
	} else if isHostsatRootCauseFacts(rootCause) {
		diagnosis.scenario = DiagnosisScenarioHostSaturation
	} else if isRDSConnectionRootCauseFacts(facts, rootCause) {
		diagnosis.scenario = DiagnosisScenarioRDSConnection
	} else if isELBRootCauseFacts(facts, rootCause) {
		diagnosis.scenario = DiagnosisScenarioELB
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

// diagnosisPlatformRecommendationTexts 提取场景包生成的平台建议文本。
func diagnosisPlatformRecommendationTexts(diagnosis *ChatDiagnosis) []string {
	if diagnosis == nil || len(diagnosis.platformRecommendations) == 0 {
		return nil
	}
	out := make([]string, 0, len(diagnosis.platformRecommendations))
	for _, item := range diagnosis.platformRecommendations {
		if text := strings.TrimSpace(item.Text); text != "" {
			out = append(out, text)
		}
	}
	return out
}

// diagnosisPlatformRecommendationItems 将场景包建议标注为可回放的平台模板。
// source_id 采用场景代码版本化标识，避免与 pglongtx 既有模板版本混淆。
func diagnosisPlatformRecommendationItems(diagnosis *ChatDiagnosis, recommendations []string) []RecommendationItem {
	if diagnosis == nil || len(recommendations) == 0 {
		return nil
	}
	items := make([]RecommendationItem, 0, len(recommendations))
	for _, statement := range recommendations {
		items = append(items, RecommendationItem{
			Statement: statement, SourceType: RecommendationSourcePlatformRule,
			SourceID: diagnosis.scenario + ".v1",
		})
	}
	return items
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

// isRDSConnectionRootCauseFacts 判定引擎输出归属 RDS 连接使用率场景。
// connection_* 事实签名与 rds_connection_saturation 根因码均为场景专属；
// companion resource_context 不参与判定，避免只有伴随指标时误标场景。
func isRDSConnectionRootCauseFacts(facts []engine.Fact, rootCause *engine.RootCause) bool {
	if rootCause != nil && rootCause.Code == "rds_connection_saturation" {
		return true
	}
	for _, fact := range facts {
		if strings.HasPrefix(fact.Kind, "connection_") || fact.Kind == "session_status_distribution" ||
			fact.Kind == "idle_in_transaction_connection" || fact.Kind == "rds_connection_capacity" {
			return true
		}
	}
	return false
}

// fillRDSConnShapingState 为 RDS 连接使用率诊断补齐缺失证据链。
// 与 PG/hostsat 同源：场景包导出函数是唯一实现，uncertainties 能如实说明
// 参数、应用指标、日志、trace、变更或工作负载解析缺口。
func fillRDSConnShapingState(diagnosis *ChatDiagnosis, data *chatContextData) {
	if diagnosis == nil || diagnosis.scenario != DiagnosisScenarioRDSConnection || data == nil {
		return
	}
	items := make([]rdsconn.Evidence, 0, len(data.EvidenceItems))
	for _, env := range evidenceItems(data) {
		items = append(items, rdsconn.Evidence{Type: env.Type, Purpose: env.Purpose, Status: env.Status})
	}
	diagnosis.MissingEvidence = rdsconn.MissingEvidence(items)
}

// isELBRootCauseFacts 判定引擎输出归属 ELB 场景。仅根因码或主指标事实
// 参与判定，避免只有伴随指标时把通用诊断误标为 ELB 场景。
func isELBRootCauseFacts(facts []engine.Fact, rootCause *engine.RootCause) bool {
	if rootCause != nil {
		switch rootCause.Code {
		case "elb_backend_health_abnormal", "elb_backend_health_recovered",
			"elb_bandwidth_saturation", "elb_connection_saturation",
			"elb_qps_saturation", "elb_packet_rate_saturation":
			return true
		}
	}
	for _, fact := range facts {
		switch fact.Kind {
		case "elb_alert_metric_breach", "elb_alert_metric_observation",
			"elb_alert_metric_pattern", "elb_health_event_observation":
			return true
		}
	}
	return false
}

// fillELBShapingState 为 ELB 诊断补齐缺失证据链。与 PG/hostsat/rdsconn 同源：
// 日志/trace/拓扑/变更等未自动采集的可选证据必须显式缺失，不得被静默忽略。
func fillELBShapingState(diagnosis *ChatDiagnosis, data *chatContextData) {
	if diagnosis == nil || diagnosis.scenario != DiagnosisScenarioELB || data == nil {
		return
	}
	items := make([]elb.Evidence, 0, len(data.EvidenceItems))
	for _, env := range evidenceItems(data) {
		items = append(items, elb.Evidence{Type: env.Type, Purpose: env.Purpose, Status: env.Status})
	}
	diagnosis.MissingEvidence = elb.MissingEvidence(items)
}

// fillHostsatShapingState 为 v2 装配的主机饱和诊断补齐缺失证据链：
// 与 PG 同源——场景包导出函数是唯一实现，uncertainties 的"缺失证据：…"
// 行在主机饱和路径不再空转。进程级指标、周期画像与变更源已由采集编排接入；
// 未启用、未授权、agent 未覆盖或采集失败仍必须显式缺失，不得被解释成阴性事实。
func fillHostsatShapingState(diagnosis *ChatDiagnosis, data *chatContextData) {
	if diagnosis == nil || diagnosis.scenario != DiagnosisScenarioHostSaturation || data == nil {
		return
	}
	items := make([]hostsat.Evidence, 0, len(data.EvidenceItems))
	for _, env := range evidenceItems(data) {
		items = append(items, hostsat.Evidence{Type: env.Type, Purpose: env.Purpose, Status: env.Status})
	}
	diagnosis.MissingEvidence = hostsat.MissingEvidence(items)
}
