package application

import "strings"

// 可信度措辞校验（adr-cmdb-trust-provenance 决策 4）：
// T1/T2 候选名（会话自报/名称互证，未验证归属）在回答中与确定性归属措辞同现，
// 必须追加不确定性说明并记录审计计数。不阻断、不触发重试——措辞校验是护栏而非门槛，
// 门槛侧已由 Prompt 规则与证据标注承担。

// trustOwnershipKeywords 是确定性归属/责任措辞；与低信任名同句出现即视为违规。
var trustOwnershipKeywords = []string{"导致", "引起", "负责团队", "责任方", "归属", "请其排查", "团队排查"}

// collectLowTrustNames 汇总本次上下文中可信度 <T3 的服务候选名。
// 来源：应用日志证据 query.service_candidate_trust_levels 中 T0/T1/T2 的候选。
func collectLowTrustNames(data *chatContextData) map[string]string {
	out := map[string]string{}
	if data == nil || data.Postgres == nil || data.Postgres.ApplicationLogEvidence == nil {
		return out
	}
	query := data.Postgres.ApplicationLogEvidence.Query
	if query == nil {
		return out
	}
	for name, level := range query.ServiceCandidateTrustLevels {
		switch level {
		case "T0", "T1", "T2":
			out[name] = level
		}
	}
	return out
}

// validateTrustWording 扫描回答文本字段：低信任候选名与确定性归属措辞同现时，
// 追加统一不确定性说明并计数（不进 Violations，不影响重试决策）。
func validateTrustWording(answer *ChatAnswer, data *chatContextData, result *answerValidation) {
	if answer == nil || result == nil {
		return
	}
	lowTrust := collectLowTrustNames(data)
	if len(lowTrust) == 0 {
		return
	}
	flag := func(text string) {
		if text == "" {
			return
		}
		for name, level := range lowTrust {
			if !strings.Contains(text, name) {
				continue
			}
			for _, keyword := range trustOwnershipKeywords {
				if strings.Contains(text, keyword) {
					result.TrustWordingViolations++
					result.TrustWordingNames = appendUniqueString(result.TrustWordingNames, name+":"+level)
					return
				}
			}
		}
	}
	flag(answer.Summary)
	for _, line := range answer.Impact {
		flag(line)
	}
	for _, line := range answer.Recommendations {
		flag(line)
	}
	if result.TrustWordingViolations == 0 {
		return
	}
	note := "部分服务名来自未验证的客户端自报或名称互证（T1/T2），其归属仅为待确认线索，不代表已验证的应用责任方；请以人工确认或平台观测验证后再定责"
	if !containsString(answer.Uncertainties, note) {
		answer.Uncertainties = append(answer.Uncertainties, note)
	}
}
