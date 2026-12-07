// Package inspection 提供巡检模块 AI 分析端口的 toolgateway 实现。
//
// 与服务身份双判（internal/ai/infrastructure/asset）同一先例：平台发起的
// 自动化 AI 分析（无用户身份可继承）经 ProviderRegistry 结构化单发通道，
// 不经用户工具权限网关；执行安全边界由消费方（巡检）不变量承载。
package inspection

import (
	"context"
	"time"

	"github.com/734965549/aiops/internal/ai/toolgateway"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// AnalysisModelAdapter 巡检 AI 分析模型端口实现：取启用中的首个类型 b
// 模型（provider_id 升序，与 ChatModels 口径一致）做文本单发补全。
type AnalysisModelAdapter struct {
	registry *toolgateway.ProviderRegistry
	timeout  time.Duration
}

func NewAnalysisModelAdapter(registry *toolgateway.ProviderRegistry) *AnalysisModelAdapter {
	return &AnalysisModelAdapter{registry: registry, timeout: 90 * time.Second}
}

// Available 报告当前是否存在启用中的类型 b 模型。
func (a *AnalysisModelAdapter) Available() bool {
	return a != nil && a.registry != nil && len(a.registry.ChatModels()) > 0
}

// CompleteAnalysis 执行一次结构化单发分析，返回模型原始文本。
// 输出校验与降级决策在调用方（inspection application），适配器不解释内容。
func (a *AnalysisModelAdapter) CompleteAnalysis(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	if a == nil || a.registry == nil {
		return "", apperr.New(apperr.CodeUnavailable, "provider registry is not configured")
	}
	models := a.registry.ChatModels()
	if len(models) == 0 {
		return "", apperr.New(apperr.CodeUnavailable, "no enabled chat model for inspection analysis")
	}
	callCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	out, err := a.registry.Complete(callCtx, models[0].ProviderID, systemPrompt, userPrompt)
	if err != nil {
		return "", err
	}
	if out == nil {
		return "", apperr.New(apperr.CodeUnavailable, "inspection analysis model returned empty result")
	}
	return out.Content, nil
}
