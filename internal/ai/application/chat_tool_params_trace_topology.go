package application

import (
	"strings"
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
	Limit        int    `json:"limit"`
}

type chatTopologyGetParams struct {
	AccountID     string `json:"account_id"`
	ApplicationID string `json:"application_id"`
	Minutes       int    `json:"minutes"`
}

// buildTraceSearchQuery 校验 traces.search 参数（批次 J5d）；account_id 可回退资源上下文。
func buildTraceSearchQuery(resource *AssetContext, raw map[string]any) (TraceSearchQuery, string, string) {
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
		Minutes:      params.Minutes,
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
	if query.Minutes <= 0 {
		query.Minutes = chatLogSearchDefaultMinutes
	}
	if query.Minutes > chatLogSearchMaxMinutes {
		return TraceSearchQuery{}, chatObservationStatusInvalidArgument, "minutes must be at most 1440"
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
	params := chatTopologyGetParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		return TopologyGetQuery{}, chatObservationStatusInvalidArgument, "invalid topology.get params"
	}
	query := TopologyGetQuery{
		AccountID:     strings.TrimSpace(params.AccountID),
		ApplicationID: strings.TrimSpace(params.ApplicationID),
		Minutes:       params.Minutes,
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
	if query.Minutes <= 0 {
		query.Minutes = chatLogSearchDefaultMinutes
	}
	if query.Minutes > chatLogSearchMaxMinutes {
		return TopologyGetQuery{}, chatObservationStatusInvalidArgument, "minutes must be at most 1440"
	}
	return query, "", ""
}
