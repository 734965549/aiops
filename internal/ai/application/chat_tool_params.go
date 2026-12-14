package application

import (
	"encoding/json"
	"regexp"
)

// 工具参数边界（ops/ai-contract.md §10.12.1）。
const (
	chatObservationStatusInvalidArgument = "invalid_argument"

	chatMetricDefaultPeriod          = 300
	chatMetricMinPeriod              = 10
	chatMetricMaxWindowSec           = 7 * 24 * 3600
	chatMetricMaxLongWindowSec       = 30 * 24 * 3600
	chatMetricLongWindowMinPeriodSec = 3600
	chatMetricMaxPoints              = 1440
	chatMetricMaxDimensions          = 20
	chatMetricMaxDimensionKeyRunes   = 64
	chatMetricMaxDimensionValueRunes = 128
	chatMetricMaxIdentityRunes       = 128

	chatRulesDefaultLimit      = 50
	chatRulesMaxLimit          = 50
	chatRulesMaxKeywordRune    = 100
	chatRuleDescriptionRune    = 300
	chatRuleMaxLabels          = 20
	chatRuleMaxResourceSamples = 3

	chatResourceListDefaultLimit   = 20
	chatResourceListMaxLimit       = 50
	chatResourceListMaxKeywordRune = 100
	chatAssetsGetDefaultLimit      = 5
	chatAssetsGetMaxLimit          = 10
	chatLogSearchDefaultMinutes    = 60
	chatLogSearchMaxMinutes        = 1440
	chatLogSearchDefaultLimit      = 10
	chatLogSearchMaxLimit          = 20
	chatChangeListDefaultLimit     = 10
	chatChangeListMaxLimit         = 20
	chatChangeListDefaultDays      = 7
	chatChangeListMaxDays          = 30
)

var (
	chatNamespacePattern    = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)
	chatResourceTypePattern = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
)

func decodeToolParams(raw map[string]any, out any) (bool, error) {
	if len(raw) == 0 {
		return false, nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return true, err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return true, err
	}
	return true, nil
}
