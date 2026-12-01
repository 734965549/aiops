package asset

import (
	"context"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	assetapp "github.com/734965549/aiops/internal/asset/application"
)

// AlertMatcher 是 AI 告警兜底解析依赖的最小 asset 匹配面。
type AlertMatcher interface {
	Match(ctx context.Context, in assetapp.MatchInput) (assetapp.MatchResult, error)
}

// AlertAssetMatcherAdapter 复用告警接入的 CMDB 匹配规则，为历史告警提供读时兜底。
type AlertAssetMatcherAdapter struct {
	matcher AlertMatcher
}

func NewAlertAssetMatcherAdapter(matcher AlertMatcher) *AlertAssetMatcherAdapter {
	return &AlertAssetMatcherAdapter{matcher: matcher}
}

var _ aiapp.AlertAssetMatcher = (*AlertAssetMatcherAdapter)(nil)

func (a *AlertAssetMatcherAdapter) MatchAlertAsset(ctx context.Context, alert *aiapp.AlertContext) (*aiapp.AlertAssetMatch, error) {
	if a == nil || a.matcher == nil || alert == nil {
		return nil, nil
	}
	matched, err := a.matcher.Match(ctx, assetapp.MatchInput{
		SourceType:      alert.Source,
		ApplicationName: alert.ApplicationName,
		ResourceName:    alert.ResourceName,
		ResourceType:    alert.ResourceType,
		Environment:     alert.Environment,
		Labels:          alert.Labels,
	})
	if err != nil {
		return nil, err
	}
	return &aiapp.AlertAssetMatch{
		ApplicationID: matched.ApplicationID, ApplicationName: matched.ApplicationName,
		ResourceID: matched.ResourceID, ResourceName: matched.ResourceName,
	}, nil
}
