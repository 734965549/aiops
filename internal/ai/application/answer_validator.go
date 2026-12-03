package application

import (
	"regexp"
	"sort"
	"strings"
)

// 服务端回答校验（P0-3 切片 3，design §5.4）：
// 模型输出中的 ev-<uuid> 证据引用必须属于本次运行且 status=ok；
// 未知/失败证据引用不得原样展示。统一策略是先带校验反馈重试一次；
// 重试失败或仍违规时降级清洗：叙述文本原位替换为移除标记、证据行整行剔除，并记录校验审计。

// evidenceCitationPattern 匹配 ev-<uuid> 证据引用。
var evidenceCitationPattern = regexp.MustCompile(`ev-[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)

const redactedCitationPlaceholder = "〈无效证据引用已移除〉"

// answerValidation 是一次校验的结果统计（不携带原文，避免敏感内容进审计）。
type answerValidation struct {
	// Violations 是按字段统计的违规引用次数：summary/evidence/impact/recommendations/uncertainties。
	Violations map[string]int
	// UnknownIDs / FailedIDs 是被引用的无效证据 ID 集合（ID 本身非敏感）。
	UnknownIDs []string
	FailedIDs  []string
	// InvalidPointers 是未通过结构真实性校验的 evidence_id+pointer 锚点。
	InvalidPointers []string
	// DroppedStructured 是因证据/锚点/置信度非法而剔除的 facts+inferences 条数。
	DroppedStructured int
	// TrustWordingViolations 是低信任候选名与确定性归属措辞同现的次数（决策 4 护栏，
	// 不进 Violations、不触发重试）；TrustWordingNames 记录 名称:级别 供审计。
	TrustWordingViolations int
	TrustWordingNames      []string
}

func (v *answerValidation) failed() bool {
	if v == nil {
		return false
	}
	for _, n := range v.Violations {
		if n > 0 {
			return true
		}
	}
	return v.DroppedStructured > 0
}

// runEvidenceClassify 把本次运行证据分为可支撑（ok）与失败两类。
// 与 filterAnswerEvidence 共用同一口径：observations / metric / postgres。
func runEvidenceClassify(data *chatContextData) (supported, failed map[string]struct{}) {
	supported = map[string]struct{}{}
	failed = map[string]struct{}{}
	if data == nil {
		return supported, failed
	}
	for _, obs := range data.Observations {
		if obs.EvidenceID == "" {
			continue
		}
		if obs.Status == EvidenceStatusOK {
			supported[obs.EvidenceID] = struct{}{}
		} else {
			failed[obs.EvidenceID] = struct{}{}
		}
	}
	if data.Evidence != nil {
		for _, id := range evidenceIDs(data.Evidence) {
			if data.Evidence.Status == EvidenceStatusOK {
				supported[id] = struct{}{}
			} else {
				failed[id] = struct{}{}
			}
		}
	}
	if data.ResourceEvidence != nil {
		for _, id := range evidenceIDs(data.ResourceEvidence) {
			if data.ResourceEvidence.Status == EvidenceStatusOK {
				supported[id] = struct{}{}
			} else {
				failed[id] = struct{}{}
			}
		}
	}
	if data.Postgres != nil {
		for _, anchor := range postgresEvidenceAnchors(data.Postgres) {
			if anchor.Status == EvidenceStatusOK {
				supported[anchor.ID] = struct{}{}
			} else {
				failed[anchor.ID] = struct{}{}
			}
		}
	}
	return supported, failed
}

func (v *answerValidation) record(field, id string, isFailed bool) {
	if v.Violations == nil {
		v.Violations = map[string]int{}
	}
	v.Violations[field]++
	if isFailed {
		v.FailedIDs = appendUniqueString(v.FailedIDs, id)
	} else {
		v.UnknownIDs = appendUniqueString(v.UnknownIDs, id)
	}
}

func appendUniqueString(list []string, value string) []string {
	for _, item := range list {
		if item == value {
			return list
		}
	}
	return append(list, value)
}

// scrubCitations 把文本中的无效证据引用替换为移除标记；返回新文本与违规 ID 列表。
func scrubCitations(text string, supported, failed map[string]struct{}, field string, result *answerValidation) string {
	return evidenceCitationPattern.ReplaceAllStringFunc(text, func(match string) string {
		if _, ok := supported[match]; ok {
			return match
		}
		_, isFailed := failed[match]
		result.record(field, match, isFailed)
		return redactedCitationPlaceholder
	})
}

// validateAnswerReferencesPreview 在不修改原回答的前提下执行同一套引用校验。
// 返回清洗后的副本，供“先重试一次、失败再降级清洗”的统一策略使用。
func validateAnswerReferencesPreview(answer ChatAnswer, data *chatContextData) (ChatAnswer, *answerValidation) {
	answer.Summary = strings.Clone(answer.Summary)
	answer.Rollback = strings.Clone(answer.Rollback)
	answer.Evidence = append([]string(nil), answer.Evidence...)
	answer.Impact = append([]string(nil), answer.Impact...)
	answer.Recommendations = append([]string(nil), answer.Recommendations...)
	answer.Uncertainties = append([]string(nil), answer.Uncertainties...)
	validation := validateAnswerReferences(&answer, data)
	return answer, validation
}

// validateAnswerReferences 校验并清洗回答文本字段的证据引用（design §5.4.3/5.4.4/5.4.9）。
// 规则：引用必须属于本次运行且 status=ok；证据行整行剔除，其余文本原位替换。
func validateAnswerReferences(answer *ChatAnswer, data *chatContextData) *answerValidation {
	result := &answerValidation{}
	if answer == nil {
		return result
	}
	supported, failed := runEvidenceClassify(data)
	answer.Summary = scrubCitations(answer.Summary, supported, failed, "summary", result)
	answer.Rollback = scrubCitations(answer.Rollback, supported, failed, "summary", result)
	scrubLines := func(lines []string, field string, dropOnViolation bool) []string {
		out := make([]string, 0, len(lines))
		for _, line := range lines {
			before := result.Violations[field]
			cleaned := scrubCitations(line, supported, failed, field, result)
			if dropOnViolation && result.Violations[field] > before {
				// 证据分区行整行剔除，避免"半句引用"误导。
				continue
			}
			out = append(out, cleaned)
		}
		return out
	}
	answer.Evidence = scrubLines(answer.Evidence, "evidence", true)
	answer.Impact = scrubLines(answer.Impact, "impact", false)
	answer.Recommendations = scrubLines(answer.Recommendations, "recommendations", false)
	answer.Uncertainties = scrubLines(answer.Uncertainties, "uncertainties", false)
	answer.Inferences = validateInferenceList(answer.Inferences, data, result)
	validateStructuredDiagnosisReferences(answer.Diagnosis, data, result)
	if result.failed() {
		sort.Strings(result.UnknownIDs)
		sort.Strings(result.FailedIDs)
		sort.Strings(result.InvalidPointers)
		note := "模型部分证据引用未通过服务端校验，已移除；请以诊断事实分区为准"
		if !containsString(answer.Uncertainties, note) {
			answer.Uncertainties = append(answer.Uncertainties, note)
		}
	}
	return result
}

func validateInferenceList(items []ChatInference, data *chatContextData, result *answerValidation) []ChatInference {
	if len(items) == 0 {
		return items
	}
	d := &ChatDiagnosis{Inferences: items}
	validateStructuredDiagnosisReferences(d, data, result)
	return d.Inferences
}

func recordInvalidPointer(result *answerValidation, evidenceID, pointer string) {
	if result == nil {
		return
	}
	value := evidenceID + pointer
	result.InvalidPointers = appendUniqueString(result.InvalidPointers, value)
	if result.Violations == nil {
		result.Violations = map[string]int{}
	}
	result.Violations["structured_pointers"]++
}

// validateStructuredDiagnosisReferences 校验平台/模型结构化对象中的证据锚点。
// 结构化对象不能像普通文本一样原位遮蔽；任一必需锚点无效时整条剔除，避免半句残留。
func validateStructuredDiagnosisReferences(diagnosis *ChatDiagnosis, data *chatContextData, result *answerValidation) {
	if diagnosis == nil || result == nil {
		return
	}
	supported, failed := runEvidenceClassify(data)
	payloads := buildEvidencePayloadIndex(data)
	facts := make([]ChatDiagnosisFact, 0, len(diagnosis.Facts))
	for _, fact := range diagnosis.Facts {
		valid := true
		if fact.EvidenceID != "" {
			if _, ok := supported[fact.EvidenceID]; !ok {
				_, isFailed := failed[fact.EvidenceID]
				result.record("facts", fact.EvidenceID, isFailed)
				valid = false
			} else if fact.Pointer != "" && !resolveEvidencePointer(payloads[fact.EvidenceID], fact.Pointer) {
				recordInvalidPointer(result, fact.EvidenceID, fact.Pointer)
				valid = false
			}
		}
		if valid {
			facts = append(facts, fact)
		} else {
			result.DroppedStructured++
		}
	}
	diagnosis.Facts = facts

	inferences := make([]ChatInference, 0, len(diagnosis.Inferences))
	for _, inference := range diagnosis.Inferences {
		valid := inference.Statement != "" && validInferenceConfidence(inference.Confidence) && len(inference.Evidence) > 0
		for _, anchor := range inference.Evidence {
			if _, ok := supported[anchor.EvidenceID]; !ok {
				_, isFailed := failed[anchor.EvidenceID]
				result.record("inferences", anchor.EvidenceID, isFailed)
				valid = false
				continue
			}
			if !evidenceAnchorValid(anchor, supported, payloads) {
				recordInvalidPointer(result, anchor.EvidenceID, anchor.Pointer)
				valid = false
			}
		}
		if valid {
			inferences = append(inferences, inference)
		} else {
			result.DroppedStructured++
		}
	}
	diagnosis.Inferences = inferences
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// validationAuditPayload 组装校验审计载荷：只含计数、字段名与证据 ID，不含原文。
func validationAuditPayload(result *answerValidation) map[string]any {
	fields := make([]string, 0, len(result.Violations))
	total := 0
	for field, n := range result.Violations {
		if n > 0 {
			fields = append(fields, field)
			total += n
		}
	}
	sort.Strings(fields)
	return map[string]any{
		"violation_count":         total,
		"fields":                  fields,
		"unknown_ids":             result.UnknownIDs,
		"failed_ids":              result.FailedIDs,
		"invalid_pointers":        result.InvalidPointers,
		"dropped_structured": result.DroppedStructured,
		"strategy":           "redact",
	}
}

// stripValidationPlaceholder 供测试与 replay 校验识别移除标记。
func hasRedactedCitation(text string) bool {
	return strings.Contains(text, redactedCitationPlaceholder)
}
