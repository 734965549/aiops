package toolgateway

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
)

// embed_client.go 批次 14A：OpenAI 兼容嵌入（/embeddings）能力。
//
// 嵌入供应链复用类型 b provider 基建——同一 base_url/api_key 的 OpenAI 兼容
// 端点通常同时暴露 chat/completions 与 embeddings，不引入第二套凭据管理。
// 嵌入模型与对话模型独立配置（ai.embedding.model），维度由部署方与模型对齐
// （ai.embedding.dimension，写入 pgvector 列型宽）；两者不一致时嵌入写失败
// 降级关键词检索——fail-soft 不阻塞记忆主链路。

// EmbeddingResult 单次嵌入结果；Vector 维度与模型/配置对齐，调用方负责校验。
type EmbeddingResult struct {
	Vector []float32
	Tokens int
}

// EmbedCompleter 是支持文本嵌入的执行器可选能力（类型 b OpenAI 兼容端点）。
type EmbedCompleter interface {
	Embed(ctx context.Context, cfg ProviderConfig, model, input string, policy OutboundPolicy) (*EmbeddingResult, error)
}

// EmbedClient 是 application 层使用的嵌入端口，由 ProviderRegistry 实现。
type EmbedClient interface {
	// Embed 通过指定 provider 生成文本嵌入；provider 不支持/未启用/出站非法即错误。
	Embed(ctx context.Context, providerID, model, input string) (*EmbeddingResult, error)
}

type embeddingRequest struct {
	Model string `json:"model"`
	Input string `json:"input"`
}

type embeddingResponse struct {
	Data []struct {
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Usage struct {
		TotalTokens int `json:"total_tokens"`
	} `json:"usage"`
}

// Embed 是 EmbedCompleter 在类型 b 执行器上的实现：单次请求不重试——
// 嵌入是 best-effort 旁路（记忆写路径/回填），失败由调用方降级，
// 重试放大成本无收益（与对话主链路的重试纪律刻意不同，契约登记）。
func (e *ChatCompletionExecutor) Embed(ctx context.Context, cfg ProviderConfig, model, input string, policy OutboundPolicy) (*EmbeddingResult, error) {
	model = strings.TrimSpace(model)
	input = strings.TrimSpace(input)
	if model == "" || input == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "embedding model and input are required")
	}
	// 输入体积保护：嵌入计费按 token，超限输入既贵又慢——4K 字符截断
	// （约 1-2K token 的中文/混合文本量级，记忆案例摘要远低于此）。
	if len([]rune(input)) > 4000 {
		input = string([]rune(input)[:4000])
	}
	body, err := json.Marshal(embeddingRequest{Model: model, Input: input})
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "build embedding request failed")
	}
	targetURL := strings.TrimRight(cfg.BaseURL, "/") + "/embeddings"
	timeout := time.Duration(cfg.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	data, _, err := e.doChatRequest(ctx, cfg, policy, timeout, targetURL, body)
	if err != nil {
		return nil, err
	}
	var parsed embeddingResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeUnavailable, "decode embedding response failed")
	}
	if len(parsed.Data) == 0 || len(parsed.Data[0].Embedding) == 0 {
		return nil, apperr.New(apperr.CodeUnavailable, "empty embedding response")
	}
	return &EmbeddingResult{Vector: parsed.Data[0].Embedding, Tokens: parsed.Usage.TotalTokens}, nil
}

// Embed 通过指定 provider 执行嵌入——provider 解析/启用校验/出站校验
// 与对话补全同链（chatCompleter 的类型检查不限制嵌入能力复用）。
func (r *ProviderRegistry) Embed(ctx context.Context, providerID, model, input string) (*EmbeddingResult, error) {
	cfg, completer, policy, err := r.chatCompleter(providerID)
	if err != nil {
		return nil, err
	}
	embedder, ok := completer.(EmbedCompleter)
	if !ok {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "provider does not support embedding")
	}
	if err := ValidateOutboundURL(ctx, cfg.BaseURL, policy); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeFailedPrecondition, "provider base_url is invalid")
	}
	return embedder.Embed(ctx, cfg, model, input, policy)
}
