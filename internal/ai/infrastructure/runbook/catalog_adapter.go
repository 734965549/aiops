// Package runbook 将 Runbook 模板目录适配给 AI Agent Loop 的 runbooks.list 工具（批次 L5h）。
package runbook

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	rbapp "github.com/734965549/aiops/internal/runbook/application"
)

const (
	// maxDetailFetch 单次目录查询最多展开详情的模板数（防 N+1 放大；超出按 truncated 如实披露）。
	maxDetailFetch = 50
	// maxStepsPerTemplate 单模板返回给模型的步骤摘要上限。
	maxStepsPerTemplate = 12
	// maxSchemaBytes 单步参数 Schema 序列化后超过该体积即压缩为属性名清单。
	maxSchemaBytes = 1024
	// maxCatalogBytes 整个目录结果序列化体积软顶：超过即停止追加模板并 truncated=true，
	// 防止一次 runbooks.list 独占模型输入预算（观测裁剪是整条丢弃，无法部分保留）。
	maxCatalogBytes = 48 * 1024
)

// templateReader 是适配器依赖的 Runbook 应用层窄接口（*rbapp.TemplateService 满足）。
type templateReader interface {
	List(ctx context.Context, q rbapp.TemplateListQuery) ([]rbapp.TemplateDTO, int64, error)
	GetDetail(ctx context.Context, templateID string) (*rbapp.TemplateDetailDTO, error)
	Recommend(ctx context.Context, actor rbapp.Actor, alertID string) ([]rbapp.RecommendationDTO, error)
}

// CatalogAdapter 实现 aiapp.RunbookCatalogPort。
type CatalogAdapter struct {
	reader templateReader
}

func NewCatalogAdapter(reader templateReader) *CatalogAdapter {
	return &CatalogAdapter{reader: reader}
}

// List 返回可被提议执行的模板：仅 enabled 且全部步骤可展开为 Agent 执行（command + command_spec_id）。
// 告警上下文先给匹配推荐，再补关键词/全量启用模板；不可展开的模板计数披露而不静默过滤。
// 默认参数值不进入结果（只给键名）——模板作者写入的默认值不应因"AI 可读"而扩大暴露面。
func (a *CatalogAdapter) List(ctx context.Context, userID string, q aiapp.RunbookCatalogQuery) (*aiapp.RunbookCatalogResult, error) {
	if a == nil || a.reader == nil {
		return nil, nil
	}
	reasons := map[string]string{}
	var order []string
	if alertID := strings.TrimSpace(q.AlertID); alertID != "" {
		// 推荐失败（告警不存在/范围/规则异常）不阻断目录：降级为无推荐的全量列表。
		if recs, err := a.reader.Recommend(ctx, rbapp.Actor{UserID: userID}, alertID); err == nil {
			for _, rec := range recs {
				if _, dup := reasons[rec.TemplateID]; !dup {
					reasons[rec.TemplateID] = rec.MatchedReason
					order = append(order, rec.TemplateID)
				}
			}
		}
	}
	enabled := true
	listed, _, err := a.reader.List(ctx, rbapp.TemplateListQuery{Page: 1, PageSize: 100, Keyword: q.Keyword, Enabled: &enabled})
	if err != nil {
		return nil, err
	}
	// 关键词过滤时，推荐项也必须满足关键词（通过 List 结果集交集），否则会绕过过滤。
	listedSet := map[string]bool{}
	for _, tpl := range listed {
		listedSet[tpl.ID] = true
	}
	ids := make([]string, 0, len(order)+len(listed))
	for _, id := range order {
		if strings.TrimSpace(q.Keyword) == "" || listedSet[id] {
			ids = append(ids, id)
		}
	}
	seen := map[string]bool{}
	for _, id := range ids {
		seen[id] = true
	}
	for _, tpl := range listed {
		if !seen[tpl.ID] {
			ids = append(ids, tpl.ID)
			seen[tpl.ID] = true
		}
	}

	result := &aiapp.RunbookCatalogResult{Status: aiapp.EvidenceStatusOK}
	fetched, size := 0, 0
	for _, id := range ids {
		if len(result.Templates) >= q.Limit {
			result.Truncated = true
			break
		}
		if fetched >= maxDetailFetch {
			result.Truncated = true
			break
		}
		fetched++
		detail, err := a.reader.GetDetail(ctx, id)
		if err != nil || detail == nil || !detail.Template.Enabled {
			continue
		}
		candidate, ready := buildCandidate(detail, reasons)
		if !ready {
			result.ExcludedNotAgentReady++
			continue
		}
		if raw, err := json.Marshal(candidate); err == nil {
			if size += len(raw); size > maxCatalogBytes && len(result.Templates) > 0 {
				result.Truncated = true
				break
			}
		}
		result.Templates = append(result.Templates, candidate)
	}
	return result, nil
}

func buildCandidate(detail *rbapp.TemplateDetailDTO, reasons map[string]string) (aiapp.RunbookCandidate, bool) {
	steps := append([]rbapp.StepDTO(nil), detail.Steps...)
	sort.Slice(steps, func(i, j int) bool { return steps[i].StepOrder < steps[j].StepOrder })
	if len(steps) == 0 {
		return aiapp.RunbookCandidate{}, false
	}
	candidate := aiapp.RunbookCandidate{
		TemplateID:  detail.Template.ID,
		Name:        detail.Template.Name,
		Description: truncateRunes(detail.Template.Description, 200),
		RiskLevel:   detail.Template.RiskLevel,
		MaxParallel: detail.Template.MaxParallel,
	}
	if reason, ok := reasons[detail.Template.ID]; ok {
		candidate.Recommended = true
		candidate.MatchedReason = reason
	}
	for _, st := range steps {
		// 与 Execution 的 Agent 展开约束同口径（runbook_agent_expansion.go）：仅 command 步骤且必须带 command_spec_id。
		if !strings.EqualFold(strings.TrimSpace(st.ActionType), "command") || strings.TrimSpace(st.CommandSpecID) == "" {
			return aiapp.RunbookCandidate{}, false
		}
		if len(candidate.Steps) >= maxStepsPerTemplate {
			candidate.StepsTruncated = true
			continue
		}
		candidate.Steps = append(candidate.Steps, aiapp.RunbookCandidateStep{
			StepID:               st.StepID,
			Order:                st.StepOrder,
			Name:                 st.Name,
			RiskLevel:            st.RiskLevel,
			DependsOn:            st.DependsOn,
			ContinueOnFail:       st.ContinueOnFail,
			HasCondition:         len(st.Condition) > 0,
			DryRunSupported:      st.DryRunSupported,
			ParameterSchema:      compactSchema(st.ParameterSchema),
			DefaultParameterKeys: sortedKeys(st.DefaultParameters),
			MediumRequirement:    mediumRequirementOf(st.MediumSelector),
		})
	}
	return candidate, true
}

// mediumRequirementOf 把模板步骤的 medium_selector 映射为模型可读的介体要求摘要；
// 空 selector 返回 nil（该步无介体约束，回退任务级显式 medium_id 语义）。
func mediumRequirementOf(sel *rbapp.MediumSelectorDTO) *aiapp.RunbookMediumRequirement {
	if sel == nil {
		return nil
	}
	req := &aiapp.RunbookMediumRequirement{
		MediumType:   sel.MediumType,
		Environment:  sel.Environment,
		Region:       sel.Region,
		NetworkZone:  sel.NetworkZone,
		Capabilities: append([]string(nil), sel.Capabilities...),
	}
	if req.MediumType == "" && req.Environment == "" && req.Region == "" && req.NetworkZone == "" && len(req.Capabilities) == 0 {
		return nil
	}
	return req
}

// compactSchema 小 Schema 原样返回；超过体积上限时压缩为属性名清单并标注 truncated。
func compactSchema(schema map[string]any) map[string]any {
	if len(schema) == 0 {
		return nil
	}
	if raw, err := json.Marshal(schema); err == nil && len(raw) <= maxSchemaBytes {
		return schema
	}
	out := map[string]any{"truncated": true}
	if props, ok := schema["properties"].(map[string]any); ok {
		out["properties"] = sortedKeys(props)
	}
	return out
}

func sortedKeys(m map[string]any) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func truncateRunes(value string, limit int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}
