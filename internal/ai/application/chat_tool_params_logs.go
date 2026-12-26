package application

import (
	"strings"
	"time"
	"unicode/utf8"
)

type chatLogSearchParams struct {
	AccountID   string `json:"account_id"`
	Service     string `json:"service"`
	Keyword     string `json:"keyword"`
	TraceID     string `json:"trace_id"`
	MinSeverity string `json:"min_severity"`
	Minutes     int    `json:"minutes"`
	From        *int64 `json:"from"`
	To          *int64 `json:"to"`
	Limit       int    `json:"limit"`
}

// buildLogSearchQuery 校验 logs.search 参数（批次 J5c）；account_id 可回退资源上下文。
func buildLogSearchQuery(resource *AssetContext, raw map[string]any) (LogSearchQuery, string, string) {
	return buildLogSearchQueryWithWindow(resource, raw, AnalysisWindow{}, time.Now().Unix())
}

// buildLogSearchQueryWithWindow 在统一分析窗口基础上校验 logs.search 参数。
func buildLogSearchQueryWithWindow(resource *AssetContext, raw map[string]any, window AnalysisWindow, now int64) (LogSearchQuery, string, string) {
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
	if (params.From == nil) != (params.To == nil) {
		return LogSearchQuery{}, chatObservationStatusInvalidArgument, "from and to must be provided together"
	}
	switch {
	case params.From != nil && params.To != nil:
		if params.Minutes != 0 {
			return LogSearchQuery{}, chatObservationStatusInvalidArgument, "from/to and minutes are mutually exclusive"
		}
		from, to := *params.From, *params.To
		if from <= 0 || to <= from {
			return LogSearchQuery{}, chatObservationStatusInvalidArgument, "invalid time range"
		}
		if to-from > analysisWindowMaxSeconds {
			return LogSearchQuery{}, chatObservationStatusInvalidArgument, "time range exceeds maximum 30 days"
		}
		query.From, query.To = from, to
		query.TimeSource = "tool"
		query.Timezone = EvidenceLocation(window.Timezone).String()
		query.TimeLabel = formatAnalysisWindowLabel(from, to, window.Timezone)
	case params.Minutes > 0:
		if params.Minutes > chatLogSearchMaxMinutes {
			return LogSearchQuery{}, chatObservationStatusInvalidArgument, "minutes must be at most 1440"
		}
		query.Minutes = params.Minutes
		query.From, query.To = now-int64(params.Minutes)*60, now
		query.TimeSource = "tool"
		query.Timezone = EvidenceLocation(window.Timezone).String()
		query.TimeLabel = formatAnalysisWindowLabel(query.From, query.To, window.Timezone)
	default:
		if window.Valid() {
			query.From, query.To = window.From, window.To
			query.TimeSource = window.Source
			query.Timezone = window.Timezone
			query.TimeLabel = window.Label()
		} else {
			query.Minutes = chatLogSearchDefaultMinutes
			query.From, query.To = now-int64(query.Minutes)*60, now
			query.TimeSource = analysisWindowSourceDefault
			query.Timezone = EvidenceLocation(window.Timezone).String()
			query.TimeLabel = formatAnalysisWindowLabel(query.From, query.To, window.Timezone)
		}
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
