// Package ai 适配变更风险分析模型端口到 toolgateway ProviderRegistry（批次 W4e）。
// 与工单摘要适配器同一先例：平台侧结构化单发，不经用户工具权限网关。
package ai

import (
	"context"
	"time"

	"github.com/734965549/aiops/internal/ai/toolgateway"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type RiskModelAdapter struct {
	registry *toolgateway.ProviderRegistry
	timeout  time.Duration
}

func NewRiskModelAdapter(registry *toolgateway.ProviderRegistry) *RiskModelAdapter {
	return &RiskModelAdapter{registry: registry, timeout: 60 * time.Second}
}

func (a *RiskModelAdapter) Available() bool {
	return a != nil && a.registry != nil && len(a.registry.ChatModels()) > 0
}

func (a *RiskModelAdapter) CompleteAnalysis(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	if a == nil || a.registry == nil {
		return "", apperr.New(apperr.CodeUnavailable, "provider registry is not configured")
	}
	models := a.registry.ChatModels()
	if len(models) == 0 {
		return "", apperr.New(apperr.CodeUnavailable, "no enabled chat model for risk analysis")
	}
	callCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	out, err := a.registry.Complete(callCtx, models[0].ProviderID, systemPrompt, userPrompt)
	if err != nil {
		return "", err
	}
	if out == nil {
		return "", apperr.New(apperr.CodeUnavailable, "risk analysis model returned empty result")
	}
	return out.Content, nil
}
