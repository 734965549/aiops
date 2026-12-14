package application

import (
	"strings"
	"unicode/utf8"
)

type chatResourceListParams struct {
	AccountID    string `json:"account_id"`
	ResourceType string `json:"resource_type"`
	Region       string `json:"region"`
	Keyword      string `json:"keyword"`
	Limit        int    `json:"limit"`
}

// buildResourceListQuery 校验 resources.list 参数；account_id 必填，可回退当前资源上下文。
func buildResourceListQuery(resource *AssetContext, raw map[string]any) (ResourceQuery, string, string) {
	params := chatResourceListParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		return ResourceQuery{}, chatObservationStatusInvalidArgument, "invalid resources.list params"
	}
	query := ResourceQuery{
		AccountID:    strings.TrimSpace(params.AccountID),
		ResourceType: strings.ToLower(strings.TrimSpace(params.ResourceType)),
		Region:       strings.TrimSpace(params.Region),
		Keyword:      strings.TrimSpace(params.Keyword),
		Limit:        params.Limit,
	}
	if resource != nil {
		if query.AccountID == "" {
			query.AccountID = strings.TrimSpace(resource.AccountID)
		}
		if query.Region == "" {
			query.Region = strings.TrimSpace(resource.Region)
		}
	}
	if query.AccountID == "" {
		return ResourceQuery{}, "skipped", "no_account"
	}
	if utf8.RuneCountInString(query.AccountID) > chatMetricMaxIdentityRunes ||
		utf8.RuneCountInString(query.Region) > chatMetricMaxIdentityRunes {
		return ResourceQuery{}, chatObservationStatusInvalidArgument, "account_id or region is too long"
	}
	if query.ResourceType != "" && !chatResourceTypePattern.MatchString(query.ResourceType) {
		return ResourceQuery{}, chatObservationStatusInvalidArgument, "invalid resource_type"
	}
	if utf8.RuneCountInString(query.Keyword) > chatResourceListMaxKeywordRune {
		return ResourceQuery{}, chatObservationStatusInvalidArgument, "keyword exceeds 100 characters"
	}
	if query.Limit <= 0 {
		query.Limit = chatResourceListDefaultLimit
	}
	if query.Limit > chatResourceListMaxLimit {
		return ResourceQuery{}, chatObservationStatusInvalidArgument, "limit must be at most 50"
	}
	return query, "", ""
}
