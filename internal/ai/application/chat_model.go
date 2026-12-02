package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/toolgateway"
	httpx "github.com/734965549/aiops/pkg/transport/http"
)

// ChatModelOption 是前端可选的对话模型摘要（不含 base_url、api_key、headers 等运维字段）。
type ChatModelOption struct {
	ProviderID string `json:"provider_id"`
	Name       string `json:"name"`
	Model      string `json:"model"`
	// VisionEnabled 表示该模型接受图片输入；前端据此开放/禁用图片入口。
	VisionEnabled bool `json:"vision_enabled"`
}

// ListChatModels 返回启用中的类型 b 模型；实现未提供模型目录时返回空列表。
func (s *ChatService) ListChatModels() []ChatModelOption {
	if s == nil || s.chat == nil {
		return []ChatModelOption{}
	}
	catalog, ok := s.chat.(toolgateway.ChatModelCatalog)
	if !ok {
		return []ChatModelOption{}
	}
	models := catalog.ChatModels()
	out := make([]ChatModelOption, 0, len(models))
	for _, model := range models {
		out = append(out, ChatModelOption{
			ProviderID:    model.ProviderID,
			Name:          model.Name,
			Model:         model.Model,
			VisionEnabled: model.VisionEnabled,
		})
	}
	return out
}

// resolveChatProvider 解析本次对话使用的模型：
// 请求/会话指定的 provider 可用时直接使用；不可用/禁用时回退默认模型并返回提示文案。
func (s *ChatService) resolveChatProvider(requested string) (providerID, fallbackNote string, ok bool) {
	if s == nil || s.chat == nil {
		return "", "", false
	}
	requested = strings.TrimSpace(requested)
	catalog, hasCatalog := s.chat.(toolgateway.ChatModelCatalog)
	if requested != "" && hasCatalog {
		if model, found := catalog.ChatProviderByID(requested); found {
			return model.ProviderID, "", true
		}
	}
	defaultID, found := s.chat.ChatProviderID()
	if !found {
		return "", "", false
	}
	if requested == "" || strings.EqualFold(requested, defaultID) {
		return defaultID, "", true
	}
	fallbackName := defaultID
	if hasCatalog {
		if model, found := catalog.ChatProviderByID(defaultID); found && strings.TrimSpace(model.Name) != "" {
			fallbackName = model.Name
		}
	}
	return defaultID, "所选模型 " + requested + " 不可用，已回退 " + fallbackName, true
}

// chatAnalysisMeta 组装本次回答的模型/Prompt/trace 回放元数据。
// 元数据随 answer JSON 落库，历史重放与当前回答使用同一口径。
func (s *ChatService) chatAnalysisMeta(ctx context.Context, providerID string, at time.Time, versions ...string) *ChatAnalysisMeta {
	promptVersion := chatPromptVersion
	if len(versions) > 0 && strings.TrimSpace(versions[0]) != "" {
		promptVersion = strings.TrimSpace(versions[0])
	}
	meta := &ChatAnalysisMeta{
		ProviderID: strings.TrimSpace(providerID), PromptVersion: promptVersion,
		TraceID: httpx.TraceIDFromCtx(ctx),
	}
	if !at.IsZero() {
		meta.AnalyzedAt = at.Unix()
	}
	if catalog, ok := s.chat.(toolgateway.ChatModelCatalog); ok && meta.ProviderID != "" {
		if model, found := catalog.ChatProviderByID(meta.ProviderID); found {
			meta.ProviderName = model.Name
			meta.Model = model.Model
		}
	}
	return meta
}
