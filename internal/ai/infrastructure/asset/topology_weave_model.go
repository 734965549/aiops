package asset

import (
	"context"
	"time"

	"github.com/734965549/aiops/internal/ai/toolgateway"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// TopologyWeaveModelAdapter 编织模型调用适配器（adr-huawei-native-first-sync W3）。
//
// 与服务身份双判（service_identity_judge）同一先例：编织是平台发起的自动化分析
// （手动/周期触发），定时触发没有可继承的用户身份，因此不经用户工具权限网关；
// 安全边界由「只读分析 + 边按信任级分级入图 + 执行只消费 verified」承载。
// 单发结构化推理（非 Agent 循环）：Prompt 只含脱敏资产投影，输出严格 JSON 解析。

type TopologyWeaveModelAdapter struct {
	registry *toolgateway.ProviderRegistry
	// pinnedProviderID 是 config 钉住的编织专用 provider；空则取启用中首个类型 b。
	pinnedProviderID string
	timeout          time.Duration
}

func NewTopologyWeaveModelAdapter(registry *toolgateway.ProviderRegistry, pinnedProviderID string) *TopologyWeaveModelAdapter {
	return &TopologyWeaveModelAdapter{registry: registry, pinnedProviderID: pinnedProviderID, timeout: 120 * time.Second}
}

// Available 报告当前是否有可用编织模型。
func (a *TopologyWeaveModelAdapter) Available() bool {
	if a == nil || a.registry == nil {
		return false
	}
	_, ok := a.resolveModel()
	return ok
}

// resolveModel 解析目标模型：钉住优先（必须启用且为类型 b），否则取启用中首个。
func (a *TopologyWeaveModelAdapter) resolveModel() (toolgateway.ChatModel, bool) {
	if a.pinnedProviderID != "" {
		return a.registry.ChatProviderByID(a.pinnedProviderID)
	}
	models := a.registry.ChatModels()
	if len(models) == 0 {
		return toolgateway.ChatModel{}, false
	}
	return models[0], true
}

// CompleteWeave 执行一次结构化单发推理。超时独立包裹（编织批次不继承触发方
// 的时限——手动触发请求早已返回，后台执行需要自己的完成时限兜底）。
func (a *TopologyWeaveModelAdapter) CompleteWeave(ctx context.Context, systemPrompt, userPrompt string) (assetapp.WeaveModelResult, error) {
	if a == nil || a.registry == nil {
		return assetapp.WeaveModelResult{}, apperr.New(apperr.CodeUnavailable, "topology weave model adapter is not configured")
	}
	model, ok := a.resolveModel()
	if !ok {
		return assetapp.WeaveModelResult{}, apperr.New(apperr.CodeFailedPrecondition, "no enabled chat model available for topology weave")
	}
	callCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	out, err := a.registry.Complete(callCtx, model.ProviderID, systemPrompt, userPrompt)
	if err != nil {
		return assetapp.WeaveModelResult{}, err
	}
	result := assetapp.WeaveModelResult{ProviderID: model.ProviderID, Model: model.Model}
	if out != nil {
		result.Content = out.Content
		result.Tokens = out.Tokens
	}
	return result, nil
}
