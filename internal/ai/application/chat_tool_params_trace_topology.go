package application

import (
	"strings"
	"time"
	"unicode/utf8"
)

type chatTraceSearchParams struct {
	AccountID    string `json:"account_id"`
	Service      string `json:"service"`
	Operation    string `json:"operation"`
	TraceID      string `json:"trace_id"`
	ErrorOnly    bool   `json:"error_only"`
	MinLatencyMS int    `json:"min_latency_ms"`
	Minutes      int    `json:"minutes"`
	From         *int64 `json:"from"`
	To           *int64 `json:"to"`
	Limit        int    `json:"limit"`
}

type chatTopologyGetParams struct {
	AccountID     string `json:"account_id"`
	ApplicationID string `json:"application_id"`
	Minutes       int    `json:"minutes"`
	From          *int64 `json:"from"`
	To            *int64 `json:"to"`
}

// buildTraceSearchQuery 校验 traces.search 参数（批次 J5d）；account_id 可回退资源上下文。
func buildTraceSearchQuery(resource *AssetContext, raw map[string]any) (TraceSearchQuery, string, string) {
	return buildTraceSearchQueryWithWindow(resource, raw, AnalysisWindow{}, time.Now().Unix())
}

// buildTraceSearchQueryWithWindow 在统一分析窗口基础上校验 traces.search 参数。
func buildTraceSearchQueryWithWindow(resource *AssetContext, raw map[string]any, window AnalysisWindow, now int64) (TraceSearchQuery, string, string) {
	params := chatTraceSearchParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		return TraceSearchQuery{}, chatObservationStatusInvalidArgument, "invalid traces.search params"
	}
	query := TraceSearchQuery{
		AccountID:    strings.TrimSpace(params.AccountID),
		Service:      strings.TrimSpace(params.Service),
		Operation:    strings.TrimSpace(params.Operation),
		TraceID:      strings.TrimSpace(params.TraceID),
		ErrorOnly:    params.ErrorOnly,
		MinLatencyMS: params.MinLatencyMS,
		Limit:        params.Limit,
	}
	if query.AccountID == "" && resource != nil {
		query.AccountID = strings.TrimSpace(resource.AccountID)
	}
	if query.AccountID == "" {
		return TraceSearchQuery{}, "skipped", "no_account"
	}
	if utf8.RuneCountInString(query.AccountID) > chatMetricMaxIdentityRunes ||
		utf8.RuneCountInString(query.TraceID) > chatMetricMaxIdentityRunes {
		return TraceSearchQuery{}, chatObservationStatusInvalidArgument, "account_id or trace_id is too long"
	}
	if utf8.RuneCountInString(query.Service) > chatResourceListMaxKeywordRune ||
		utf8.RuneCountInString(query.Operation) > chatResourceListMaxKeywordRune {
		return TraceSearchQuery{}, chatObservationStatusInvalidArgument, "service or operation exceeds 100 characters"
	}
	if query.MinLatencyMS < 0 {
		return TraceSearchQuery{}, chatObservationStatusInvalidArgument, "min_latency_ms must be non-negative"
	}
	if (params.From == nil) != (params.To == nil) {
		return TraceSearchQuery{}, chatObservationStatusInvalidArgument, "from and to must be provided together"
	}
	switch {
	case params.From != nil && params.To != nil:
		if params.Minutes != 0 {
			return TraceSearchQuery{}, chatObservationStatusInvalidArgument, "from/to and minutes are mutually exclusive"
		}
		from, to := *params.From, *params.To
		if from <= 0 || to <= from {
			return TraceSearchQuery{}, chatObservationStatusInvalidArgument, "invalid time range"
		}
		if to-from > analysisWindowMaxSeconds {
			return TraceSearchQuery{}, chatObservationStatusInvalidArgument, "time range exceeds maximum 30 days"
		}
		query.From, query.To = from, to
		query.TimeSource = "tool"
		query.Timezone = EvidenceLocation(window.Timezone).String()
		query.TimeLabel = formatAnalysisWindowLabel(from, to, window.Timezone)
	case params.Minutes > 0:
		if params.Minutes > chatLogSearchMaxMinutes {
			return TraceSearchQuery{}, chatObservationStatusInvalidArgument, "minutes must be at most 1440"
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
		return TraceSearchQuery{}, chatObservationStatusInvalidArgument, "limit must be at most 20"
	}
	return query, "", ""
}

// buildTopologyGetQuery 校验 topology.get 参数（批次 J5d）。
func buildTopologyGetQuery(resource *AssetContext, raw map[string]any) (TopologyGetQuery, string, string) {
	return buildTopologyGetQueryWithWindow(resource, raw, AnalysisWindow{}, time.Now().Unix())
}

// buildTopologyGetQueryWithWindow 在统一分析窗口基础上校验 topology.get 参数。
func buildTopologyGetQueryWithWindow(resource *AssetContext, raw map[string]any, window AnalysisWindow, now int64) (TopologyGetQuery, string, string) {
	params := chatTopologyGetParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		return TopologyGetQuery{}, chatObservationStatusInvalidArgument, "invalid topology.get params"
	}
	query := TopologyGetQuery{
		AccountID:     strings.TrimSpace(params.AccountID),
		ApplicationID: strings.TrimSpace(params.ApplicationID),
	}
	if query.AccountID == "" && resource != nil {
		query.AccountID = strings.TrimSpace(resource.AccountID)
	}
	if query.AccountID == "" {
		return TopologyGetQuery{}, "skipped", "no_account"
	}
	if utf8.RuneCountInString(query.AccountID) > chatMetricMaxIdentityRunes ||
		utf8.RuneCountInString(query.ApplicationID) > chatMetricMaxIdentityRunes {
		return TopologyGetQuery{}, chatObservationStatusInvalidArgument, "account_id or application_id is too long"
	}
	if (params.From == nil) != (params.To == nil) {
		return TopologyGetQuery{}, chatObservationStatusInvalidArgument, "from and to must be provided together"
	}
	switch {
	case params.From != nil && params.To != nil:
		if params.Minutes != 0 {
			return TopologyGetQuery{}, chatObservationStatusInvalidArgument, "from/to and minutes are mutually exclusive"
		}
		from, to := *params.From, *params.To
		if from <= 0 || to <= from {
			return TopologyGetQuery{}, chatObservationStatusInvalidArgument, "invalid time range"
		}
		if to-from > analysisWindowMaxSeconds {
			return TopologyGetQuery{}, chatObservationStatusInvalidArgument, "time range exceeds maximum 30 days"
		}
		query.From, query.To = from, to
		query.TimeSource = "tool"
		query.Timezone = EvidenceLocation(window.Timezone).String()
		query.TimeLabel = formatAnalysisWindowLabel(from, to, window.Timezone)
	case params.Minutes > 0:
		if params.Minutes > chatLogSearchMaxMinutes {
			return TopologyGetQuery{}, chatObservationStatusInvalidArgument, "minutes must be at most 1440"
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
	return query, "", ""
}
