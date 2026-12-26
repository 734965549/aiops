package application

import (
	"strings"
	"time"
	"unicode/utf8"
)

type chatChangeListParams struct {
	ApplicationID string `json:"application_id"`
	Keyword       string `json:"keyword"`
	Status        string `json:"status"`
	RiskLevel     string `json:"risk_level"`
	ChangeType    string `json:"change_type"`
	Days          int    `json:"days"`
	From          *int64 `json:"from"`
	To            *int64 `json:"to"`
	Limit         int    `json:"limit"`
}

// buildChangeListQuery 校验 changes.list 参数（批次 J5b）：自由浏览，枚举校验严格。
func buildChangeListQuery(raw map[string]any) (ChangeListQuery, string, string) {
	return buildChangeListQueryWithWindow(raw, AnalysisWindow{}, time.Now().Unix())
}

// buildChangeListQueryWithWindow 在统一分析窗口基础上校验 changes.list 参数。
func buildChangeListQueryWithWindow(raw map[string]any, window AnalysisWindow, now int64) (ChangeListQuery, string, string) {
	params := chatChangeListParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		return ChangeListQuery{}, chatObservationStatusInvalidArgument, "invalid changes.list params"
	}
	query := ChangeListQuery{
		ApplicationID: strings.TrimSpace(params.ApplicationID),
		Keyword:       strings.TrimSpace(params.Keyword),
		Status:        strings.TrimSpace(params.Status),
		RiskLevel:     strings.TrimSpace(params.RiskLevel),
		ChangeType:    strings.TrimSpace(params.ChangeType),
		Limit:         params.Limit,
	}
	if utf8.RuneCountInString(query.ApplicationID) > chatMetricMaxIdentityRunes {
		return ChangeListQuery{}, chatObservationStatusInvalidArgument, "application_id is too long"
	}
	if utf8.RuneCountInString(query.Keyword) > chatResourceListMaxKeywordRune {
		return ChangeListQuery{}, chatObservationStatusInvalidArgument, "keyword exceeds 100 characters"
	}
	if query.Status != "" && !chatChangeStatusSet[query.Status] {
		return ChangeListQuery{}, chatObservationStatusInvalidArgument, "status must be one of draft/pending_approval/approved/scheduled/releasing/verifying/done/rolled_back/cancelled"
	}
	if query.RiskLevel != "" && !chatChangeRiskLevelSet[query.RiskLevel] {
		return ChangeListQuery{}, chatObservationStatusInvalidArgument, "risk_level must be one of low/medium/high/critical"
	}
	if query.ChangeType != "" && !chatChangeTypeSet[query.ChangeType] {
		return ChangeListQuery{}, chatObservationStatusInvalidArgument, "change_type must be one of normal/standard/emergency"
	}
	if (params.From == nil) != (params.To == nil) {
		return ChangeListQuery{}, chatObservationStatusInvalidArgument, "from and to must be provided together"
	}
	switch {
	case params.From != nil && params.To != nil:
		if params.Days != 0 {
			return ChangeListQuery{}, chatObservationStatusInvalidArgument, "from/to and days are mutually exclusive"
		}
		from, to := *params.From, *params.To
		if from <= 0 || to <= from {
			return ChangeListQuery{}, chatObservationStatusInvalidArgument, "invalid time range"
		}
		if to-from > analysisWindowMaxSeconds {
			return ChangeListQuery{}, chatObservationStatusInvalidArgument, "time range exceeds maximum 30 days"
		}
		query.From, query.To = from, to
		query.TimeSource = "tool"
		query.Timezone = EvidenceLocation(window.Timezone).String()
		query.TimeLabel = formatAnalysisWindowLabel(from, to, window.Timezone)
	case params.Days > 0:
		if params.Days > chatChangeListMaxDays {
			return ChangeListQuery{}, chatObservationStatusInvalidArgument, "days must be at most 30"
		}
		query.Days = params.Days
		query.From, query.To = now-int64(params.Days)*24*3600, now
		query.TimeSource = "tool"
		query.Timezone = EvidenceLocation(window.Timezone).String()
		query.TimeLabel = formatAnalysisWindowLabel(query.From, query.To, window.Timezone)
	default:
		if window.Valid() {
			changeWindow := analysisChangesWindow(window)
			query.From, query.To = changeWindow.From, changeWindow.To
			query.TimeSource = window.Source
			query.Timezone = window.Timezone
			query.TimeLabel = changeWindow.Label()
		} else {
			query.Days = chatChangeListDefaultDays
			query.From, query.To = now-int64(query.Days)*24*3600, now
			query.TimeSource = analysisWindowSourceDefault
			query.Timezone = EvidenceLocation(window.Timezone).String()
			query.TimeLabel = formatAnalysisWindowLabel(query.From, query.To, window.Timezone)
		}
	}
	if query.Limit <= 0 {
		query.Limit = chatChangeListDefaultLimit
	}
	if query.Limit > chatChangeListMaxLimit {
		return ChangeListQuery{}, chatObservationStatusInvalidArgument, "limit must be at most 20"
	}
	return query, "", ""
}

// 变更枚举集合（与 internal/change/domain 状态机/类型/风险枚举对齐；
// 复制字面量避免 AI application 反向依赖变更域——枚举演进时契约评审同步）。
var chatChangeStatusSet = map[string]bool{
	"draft": true, "pending_approval": true, "approved": true, "scheduled": true,
	"releasing": true, "verifying": true, "done": true, "rolled_back": true, "cancelled": true,
}
var chatChangeRiskLevelSet = map[string]bool{"low": true, "medium": true, "high": true, "critical": true}
var chatChangeTypeSet = map[string]bool{"normal": true, "standard": true, "emergency": true}
