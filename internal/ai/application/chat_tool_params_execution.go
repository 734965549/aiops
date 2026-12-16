package application

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 批次 L5h：runbooks.list / execution.tasks.propose 参数校验。
// propose 的参数 Schema 是闭集——未知键（如 risk_level/environment/execution_mode/source_type）
// 一律拒绝，而不是静默忽略：模型不能通过任何参数影响风险派生与准入。

var chatProposeIDPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

type chatRunbooksListParams struct {
	Keyword string `json:"keyword"`
	Limit   int    `json:"limit"`
}

// buildRunbooksListQuery 校验 runbooks.list 参数；alertID 由服务端从会话上下文注入。
func buildRunbooksListQuery(raw map[string]any, alertID string) (RunbookCatalogQuery, string, string) {
	params := chatRunbooksListParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		return RunbookCatalogQuery{}, chatObservationStatusInvalidArgument, "invalid runbooks.list params"
	}
	query := RunbookCatalogQuery{
		Keyword: strings.TrimSpace(params.Keyword),
		AlertID: strings.TrimSpace(alertID),
		Limit:   params.Limit,
	}
	if utf8.RuneCountInString(query.Keyword) > chatRunbooksKeywordMaxRunes {
		return RunbookCatalogQuery{}, chatObservationStatusInvalidArgument, "keyword exceeds 100 characters"
	}
	if query.Limit <= 0 {
		query.Limit = chatRunbooksListDefaultLimit
	}
	if query.Limit > chatRunbooksListMaxLimit {
		return RunbookCatalogQuery{}, chatObservationStatusInvalidArgument, "limit must be at most 20"
	}
	return query, "", ""
}

type chatExecutionProposeParams struct {
	RunbookTemplateID string                    `json:"runbook_template_id"`
	Parameters        map[string]map[string]any `json:"parameters"`
	MediumID          string                    `json:"medium_id"`
	DryRun            bool                      `json:"dry_run"`
	Name              string                    `json:"name"`
	Reason            string                    `json:"reason"`
}

// buildExecutionProposal 校验 execution.tasks.propose 参数并转为提议入参（SessionID 由调用方填充）。
func buildExecutionProposal(raw map[string]any) (ExecutionProposalInput, string, string) {
	invalid := func(reason string) (ExecutionProposalInput, string, string) {
		return ExecutionProposalInput{}, chatObservationStatusInvalidArgument, reason
	}
	body, err := json.Marshal(raw)
	if err != nil {
		return invalid("invalid execution.tasks.propose params")
	}
	params := chatExecutionProposeParams{}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&params); err != nil {
		return invalid("invalid execution.tasks.propose params (unknown or mistyped field; allowed: runbook_template_id, parameters, medium_id, dry_run, name, reason)")
	}
	in := ExecutionProposalInput{
		TemplateID: strings.TrimSpace(params.RunbookTemplateID),
		MediumID:   strings.TrimSpace(params.MediumID),
		DryRun:     params.DryRun,
		Name:       singleLine(params.Name),
		Reason:     singleLine(params.Reason),
		Parameters: params.Parameters,
	}
	if !chatProposeIDPattern.MatchString(in.TemplateID) {
		return invalid("runbook_template_id is required (take it from runbooks.list)")
	}
	if in.MediumID != "" && !chatProposeIDPattern.MatchString(in.MediumID) {
		return invalid("medium_id is malformed")
	}
	if in.Reason == "" {
		return invalid("reason is required: state why this plan is proposed, citing evidence ids")
	}
	if utf8.RuneCountInString(in.Reason) > chatProposeMaxReasonRunes {
		return invalid("reason exceeds 500 characters")
	}
	if utf8.RuneCountInString(in.Name) > chatProposeMaxNameRunes {
		return invalid("name exceeds 100 characters")
	}
	if reason := validateProposalParameters(in.Parameters); reason != "" {
		return invalid(reason)
	}
	return in, "", ""
}

// validateProposalParameters 约束 step_id → 覆盖参数 的形状与体积。
// 键与值的语义校验（步骤存在、规格 argument_schema、shell 元字符闭集）由 Execution 展开期完成。
func validateProposalParameters(parameters map[string]map[string]any) string {
	if len(parameters) == 0 {
		return ""
	}
	if len(parameters) > chatProposeMaxSteps {
		return "parameters covers too many steps"
	}
	for stepID, overrides := range parameters {
		if !chatProposeIDPattern.MatchString(stepID) || strings.HasPrefix(stepID, "_") {
			return "parameters keys must be step_id values from runbooks.list"
		}
		if len(overrides) > chatProposeMaxStepKeys {
			return "too many parameter overrides for one step"
		}
		for key := range overrides {
			if key == "" || strings.HasPrefix(key, "_") {
				return "parameter names must not be empty or start with underscore"
			}
		}
	}
	if encoded, err := json.Marshal(parameters); err != nil || len(encoded) > chatProposeMaxParamsBytes {
		return "parameters payload is too large"
	}
	return ""
}

// singleLine 折叠空白与控制字符为单行文本（reason/name 进入任务参数、审计与 UI，防注入多行/控制字符）。
func singleLine(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
	return strings.Join(strings.Fields(value), " ")
}
