package application

import (
	"strings"
	"unicode/utf8"
)

type chatAssetsGetParams struct {
	AssetID string `json:"asset_id"`
	Keyword string `json:"keyword"`
	Limit   int    `json:"limit"`
}

type chatResourceAnalyzeParams struct {
	ResourceID string `json:"resource_id"`
}

// buildAssetsGetQuery 校验 assets.get 参数（批次 J5a）：asset_id/keyword 恰好一个。
func buildAssetsGetQuery(raw map[string]any) (AssetDetailQuery, string, string) {
	params := chatAssetsGetParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		return AssetDetailQuery{}, chatObservationStatusInvalidArgument, "invalid assets.get params"
	}
	query := AssetDetailQuery{
		AssetID: strings.TrimSpace(params.AssetID),
		Keyword: strings.TrimSpace(params.Keyword),
		Limit:   params.Limit,
	}
	if (query.AssetID == "") == (query.Keyword == "") {
		return AssetDetailQuery{}, chatObservationStatusInvalidArgument, "exactly one of asset_id or keyword is required"
	}
	if utf8.RuneCountInString(query.AssetID) > chatMetricMaxIdentityRunes {
		return AssetDetailQuery{}, chatObservationStatusInvalidArgument, "asset_id is too long"
	}
	if utf8.RuneCountInString(query.Keyword) > chatResourceListMaxKeywordRune {
		return AssetDetailQuery{}, chatObservationStatusInvalidArgument, "keyword exceeds 100 characters"
	}
	if query.Limit <= 0 {
		query.Limit = chatAssetsGetDefaultLimit
	}
	if query.Limit > chatAssetsGetMaxLimit {
		return AssetDetailQuery{}, chatObservationStatusInvalidArgument, "limit must be at most 10"
	}
	return query, "", ""
}
