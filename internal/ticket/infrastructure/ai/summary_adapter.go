// Package ai 适配工单 AI 摘要模型端口到 toolgateway ProviderRegistry（批次 W2d）。
// 与巡检分析适配器同一先例：平台侧结构化单发，不经用户工具权限网关。
package ai

import (
	"context"
	"time"

	"github.com/734965549/aiops/internal/ai/toolgateway"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// SummaryModelAdapter 工单摘要模型端口实现：取启用中的首个类型 b 模型。
type SummaryModelAdapter struct {
	registry *toolgateway.ProviderRegistry
	timeout  time.Duration
}

func NewSummaryModelAdapter(registry *toolgateway.ProviderRegistry) *SummaryModelAdapter {
	return &SummaryModelAdapter{registry: registry, timeout: 60 * time.Second}
}

// Available 报告当前是否存在启用中的类型 b 模型。
func (a *SummaryModelAdapter) Available() bool {
	return a != nil && a.registry != nil && len(a.registry.ChatModels()) > 0
}

// CompleteAnalysis 执行一次结构化单发，返回模型原始文本；输出校验在调用方。
func (a *SummaryModelAdapter) CompleteAnalysis(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	if a == nil || a.registry == nil {
		return "", apperr.New(apperr.CodeUnavailable, "provider registry is not configured")
	}
	models := a.registry.ChatModels()
	if len(models) == 0 {
		return "", apperr.New(apperr.CodeUnavailable, "no enabled chat model for ticket summary")
	}
	callCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	out, err := a.registry.Complete(callCtx, models[0].ProviderID, systemPrompt, userPrompt)
	if err != nil {
		return "", err
	}
	if out == nil {
		return "", apperr.New(apperr.CodeUnavailable, "ticket summary model returned empty result")
	}
	return out.Content, nil
}
