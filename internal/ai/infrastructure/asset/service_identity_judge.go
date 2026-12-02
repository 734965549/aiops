package asset

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/734965549/aiops/internal/ai/toolgateway"
	assetapp "github.com/734965549/aiops/internal/asset/application"
)

// ServiceIdentityDualJudgeAdapter 使用两个已启用的类型 b provider 做独立结构化判定。
type ServiceIdentityDualJudgeAdapter struct {
	registry *toolgateway.ProviderRegistry
	timeout  time.Duration
}

func NewServiceIdentityDualJudgeAdapter(registry *toolgateway.ProviderRegistry) *ServiceIdentityDualJudgeAdapter {
	return &ServiceIdentityDualJudgeAdapter{registry: registry, timeout: 90 * time.Second}
}

func (a *ServiceIdentityDualJudgeAdapter) JudgeServiceIdentity(ctx context.Context, input assetapp.ServiceIdentityJudgeInput) []assetapp.ServiceIdentityModelRawJudgment {
	if a == nil || a.registry == nil {
		return nil
	}
	models := a.registry.ChatModels()
	if len(models) < 2 {
		return nil
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return nil
	}
	systemPrompt := "你是企业 CMDB 服务身份审核器。只根据给定结构化证据判断 application_name 是否代表可登记的真实业务服务，以及其访问目标 RDS 的证据是否足以形成低风险依赖边。不得臆造证据，不得输出 SQL、用户名、IP 或凭据。只输出 JSON 对象，格式必须是 {\"decision\":\"accept|reject|uncertain\",\"confidence\":0.0,\"reason\":\"简短中文理由\",\"cited_evidence_ids\":[\"必须来自输入 evidence_refs.evidence_id\"]}。证据不足、身份像通用客户端/驱动/系统进程、或引用不了输入证据时不得 accept。"
	userPrompt := fmt.Sprintf("请审核该服务身份是否可自动登记为业务资产；accept 同时表示其被引用证据支撑的高置信 PG 依赖边可自动确认。输入 JSON：\n%s", payload)
	type result struct {
		model toolgateway.ChatModel
		out   *toolgateway.ChatCompletionResult
		err   error
	}
	ch := make(chan result, 2)
	for _, model := range models[:2] {
		model := model
		go func() {
			callCtx, cancel := context.WithTimeout(ctx, a.timeout)
			defer cancel()
			out, err := a.registry.Complete(callCtx, model.ProviderID, systemPrompt, userPrompt)
			ch <- result{model: model, out: out, err: err}
		}()
	}
	out := make([]assetapp.ServiceIdentityModelRawJudgment, 0, 2)
	for i := 0; i < 2; i++ {
		item := <-ch
		raw := ""
		if item.out != nil {
			raw = item.out.Content
		}
		out = append(out, assetapp.ServiceIdentityModelRawJudgment{
			ProviderID: item.model.ProviderID, ProviderName: item.model.Name, Model: item.model.Model, Raw: raw, Err: item.err,
		})
	}
	return out
}
