package application

import (
	"strings"
	"unicode/utf8"
)

type chatLogSearchParams struct {
	AccountID   string `json:"account_id"`
	Service     string `json:"service"`
	Keyword     string `json:"keyword"`
	TraceID     string `json:"trace_id"`
	MinSeverity string `json:"min_severity"`
	Minutes     int    `json:"minutes"`
	Limit       int    `json:"limit"`
}

// buildLogSearchQuery 校验 logs.search 参数（批次 J5c）；account_id 可回退资源上下文。
func buildLogSearchQuery(resource *AssetContext, raw map[string]any) (LogSearchQuery, string, string) {
	params := chatLogSearchParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		return LogSearchQuery{}, chatObservationStatusInvalidArgument, "invalid logs.search params"
	}
	query := LogSearchQuery{
		AccountID:   strings.TrimSpace(params.AccountID),
		Service:     strings.TrimSpace(params.Service),
		Keyword:     strings.TrimSpace(params.Keyword),
		TraceID:     strings.TrimSpace(params.TraceID),
		MinSeverity: strings.ToUpper(strings.TrimSpace(params.MinSeverity)),
		Minutes:     params.Minutes,
		Limit:       params.Limit,
	}
	if query.AccountID == "" && resource != nil {
		query.AccountID = strings.TrimSpace(resource.AccountID)
	}
	if query.AccountID == "" {
		return LogSearchQuery{}, "skipped", "no_account"
	}
	if utf8.RuneCountInString(query.AccountID) > chatMetricMaxIdentityRunes {
		return LogSearchQuery{}, chatObservationStatusInvalidArgument, "account_id is too long"
	}
	if utf8.RuneCountInString(query.Service) > chatResourceListMaxKeywordRune {
		return LogSearchQuery{}, chatObservationStatusInvalidArgument, "service exceeds 100 characters"
	}
	if utf8.RuneCountInString(query.Keyword) > chatResourceListMaxKeywordRune {
		return LogSearchQuery{}, chatObservationStatusInvalidArgument, "keyword exceeds 100 characters"
	}
	if utf8.RuneCountInString(query.TraceID) > chatMetricMaxIdentityRunes {
		return LogSearchQuery{}, chatObservationStatusInvalidArgument, "trace_id is too long"
	}
	if query.MinSeverity != "" && !chatLogSeveritySet[query.MinSeverity] {
		return LogSearchQuery{}, chatObservationStatusInvalidArgument, "min_severity must be one of TRACE/DEBUG/INFO/WARN/ERROR/FATAL"
	}
	if query.Minutes <= 0 {
		query.Minutes = chatLogSearchDefaultMinutes
	}
	if query.Minutes > chatLogSearchMaxMinutes {
		return LogSearchQuery{}, chatObservationStatusInvalidArgument, "minutes must be at most 1440"
	}
	if query.Limit <= 0 {
		query.Limit = chatLogSearchDefaultLimit
	}
	if query.Limit > chatLogSearchMaxLimit {
		return LogSearchQuery{}, chatObservationStatusInvalidArgument, "limit must be at most 20"
	}
	return query, "", ""
}

var chatLogSeveritySet = map[string]bool{
	"TRACE": true, "DEBUG": true, "INFO": true, "WARN": true, "ERROR": true, "FATAL": true,
}
