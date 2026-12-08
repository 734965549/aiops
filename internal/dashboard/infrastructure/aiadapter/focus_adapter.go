// Package aiadapter 适配 Dashboard AI 重点风险模型端口到 toolgateway ProviderRegistry（批次 W6）。
// 与变更风险分析适配器同一先例：平台侧结构化单发，不经用户工具权限网关。
package aiadapter

import (
	"context"
	"time"

	"github.com/734965549/aiops/internal/ai/toolgateway"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type FocusModelAdapter struct {
	registry *toolgateway.ProviderRegistry
	timeout  time.Duration
}

func NewFocusModelAdapter(registry *toolgateway.ProviderRegistry) *FocusModelAdapter {
	return &FocusModelAdapter{registry: registry, timeout: 60 * time.Second}
}

func (a *FocusModelAdapter) Available() bool {
	return a != nil && a.registry != nil && len(a.registry.ChatModels()) > 0
}

func (a *FocusModelAdapter) CompleteAnalysis(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	if a == nil || a.registry == nil {
		return "", apperr.New(apperr.CodeUnavailable, "provider registry is not configured")
	}
	models := a.registry.ChatModels()
	if len(models) == 0 {
		return "", apperr.New(apperr.CodeUnavailable, "no enabled chat model for focus analysis")
	}
	callCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	out, err := a.registry.Complete(callCtx, models[0].ProviderID, systemPrompt, userPrompt)
	if err != nil {
		return "", err
	}
	if out == nil {
		return "", apperr.New(apperr.CodeUnavailable, "focus model returned empty result")
	}
	return out.Content, nil
}
