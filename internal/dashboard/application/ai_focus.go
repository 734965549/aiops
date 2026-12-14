// AI 今日重点风险（批次 W6）：类型 b 结构化单发摘要，证据链口径——
// 输入仅为平台内实时可查证计数与条目摘要，输出为建议性内容不构成事实证据。
// 无可用模型或调用失败时 degraded=true 返回空列表，端点不失败。
package application

import (
	"context"
	"encoding/json"
	"fmt"
	apperr "github.com/734965549/aiops/pkg/errors"
	"strings"
	"sync"
	"time"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	execdomain "github.com/734965549/aiops/internal/execution/domain"
)

const aiFocusCacheTTL = 10 * time.Minute

// FocusModelPort 类型 b 模型端口（与变更风险分析同一先例，平台侧单发不经用户工具网关）。
type FocusModelPort interface {
	Available() bool
	CompleteAnalysis(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// FocusItem 单条重点风险建议。
type FocusItem struct {
	Title           string `json:"title"`
	Severity        string `json:"severity"` // high/medium/low
	Rationale       string `json:"rationale"`
	SuggestedAction string `json:"suggested_action"`
	Link            string `json:"link"`
}

// AIFocusResult 端点响应；Degraded 语义与 Summary 一致——
// 降级时 items 为空但语义是"不可用"而非"无风险"。
type AIFocusResult struct {
	Items       []FocusItem `json:"items"`
	GeneratedAt time.Time   `json:"generated_at"`
	Degraded    bool        `json:"degraded"`
	Reason      string      `json:"reason,omitempty"`
	Cached      bool        `json:"cached"`
}

// AIFocusService 编排重点风险摘要：采集输入 -> 构造 Prompt -> 模型 -> 解析 -> TTL 缓存。
type AIFocusService struct {
	stats          StatsReader
	model          FocusModelPort
	ownerTeamScope OwnerTeamScopeResolver

	mu       sync.Mutex
	cached   *AIFocusResult
	cacheKey string // 批次 2：缓存键含数据范围指纹，不同范围用户不共享摘要
	cachedAt time.Time
	nowFn    func() time.Time
}

// SetOwnerTeamScopeResolver 注入数据范围解析端口（批次 2）；未注入不过滤。
func (s *AIFocusService) SetOwnerTeamScopeResolver(resolver OwnerTeamScopeResolver) {
	s.ownerTeamScope = resolver
}

// NewAIFocusService 构造服务；model 可为 nil（无模型时恒降级）。
func NewAIFocusService(stats StatsReader, model FocusModelPort) *AIFocusService {
	return &AIFocusService{stats: stats, model: model, nowFn: time.Now}
}

// focusInput 模型输入快照（仅平台内可查证事实）。
type focusInput struct {
	ActiveP0       int64    `json:"active_p0_alerts"`
	ActiveP1       int64    `json:"active_p1_alerts"`
	P0Names        []string `json:"p0_alert_names,omitempty"`
	OpenIncidents  []string `json:"open_incidents,omitempty"`
	PendingConfirm int64    `json:"pending_confirm_executions"`
	ActiveChanges  []string `json:"inflight_changes,omitempty"`
}

// GetFocus 生成或返回缓存的重点风险摘要。
// dims 全局维度筛选（adr-global-context-switcher）：缓存键必须纳入维度指纹——
// 不同维度视图的用户绝不共享摘要（契约 §4.2 W11 预留在此决策下提前落地）。
func (s *AIFocusService) GetFocus(ctx context.Context, actorUserID string, dims DimensionFilter) (*AIFocusResult, error) {
	if s == nil || s.stats == nil {
		return &AIFocusResult{Items: []FocusItem{}, Degraded: true, Reason: "service_disabled", GeneratedAt: s.now()}, nil
	}
	scope, scopeErr := resolveOwnerTeamScope(ctx, s.ownerTeamScope, actorUserID)
	if scopeErr != nil {
		return nil, apperr.Wrap(scopeErr, apperr.CodeInternal, "resolve data scope failed")
	}
	stats := dimensionStats(scopedStats(s.stats, scope), dims)
	cacheKey := scope.cacheKey() + "|dim:" + dims.cacheKey()
	s.mu.Lock()
	if s.cached != nil && s.cacheKey == cacheKey && s.now().Sub(s.cachedAt) < aiFocusCacheTTL {
		out := *s.cached
		out.Cached = true
		s.mu.Unlock()
		return &out, nil
	}
	s.mu.Unlock()

	if s.model == nil || !s.model.Available() {
		return &AIFocusResult{Items: []FocusItem{}, Degraded: true, Reason: "no_enabled_chat_model", GeneratedAt: s.now()}, nil
	}

	input, inputErr := s.collectInput(ctx, stats)
	if inputErr != nil {
		return &AIFocusResult{Items: []FocusItem{}, Degraded: true, Reason: "input_collection_failed", GeneratedAt: s.now()}, nil
	}

	systemPrompt, userPrompt := buildFocusPrompts(input)
	raw, err := s.model.CompleteAnalysis(ctx, systemPrompt, userPrompt)
	if err != nil {
		return &AIFocusResult{Items: []FocusItem{}, Degraded: true, Reason: "model_call_failed", GeneratedAt: s.now()}, nil
	}
	items, err := parseFocusItems(raw)
	if err != nil {
		return &AIFocusResult{Items: []FocusItem{}, Degraded: true, Reason: "output_parse_failed", GeneratedAt: s.now()}, nil
	}

	result := &AIFocusResult{Items: items, GeneratedAt: s.now(), Degraded: false}
	s.mu.Lock()
	s.cached = result
	s.cacheKey = cacheKey
	s.cachedAt = s.now()
	s.mu.Unlock()
	return result, nil
}

func (s *AIFocusService) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

// collectInput 采集模型输入；任一关键计数失败即整体失败（输入不完整则摘要不可信）。
func (s *AIFocusService) collectInput(ctx context.Context, stats StatsReader) (*focusInput, error) {
	input := &focusInput{}
	p0, err := stats.CountAlerts(ctx, alertFilterSeverity("p0"))
	if err != nil {
		return nil, err
	}
	input.ActiveP0 = p0
	p1, err := stats.CountAlerts(ctx, alertFilterSeverity("p1"))
	if err != nil {
		return nil, err
	}
	input.ActiveP1 = p1

	p0Rows, err := stats.ListAlerts(ctx, alertdomain.AlertFilter{
		ActiveOnly: true,
		Severities: []alertdomain.AlertSeverity{alertdomain.SeverityP0},
		Limit:      5,
	})
	if err != nil {
		return nil, err
	}
	for _, row := range p0Rows {
		input.P0Names = append(input.P0Names, row.Name)
	}

	incidents, err := stats.ListRecentIncidents(ctx, 5)
	if err != nil {
		return nil, err
	}
	for _, inc := range incidents {
		if inc.Status == "open" || inc.Status == "mitigating" {
			input.OpenIncidents = append(input.OpenIncidents, fmt.Sprintf("%s[%s]", inc.Title, inc.Severity))
		}
	}

	pending, err := stats.CountTasks(ctx, execdomain.TaskFilter{
		Statuses: []execdomain.TaskStatus{execdomain.StatusPendingConfirm},
	})
	if err != nil {
		return nil, err
	}
	input.PendingConfirm = pending

	changes, err := stats.ListRecentChanges(ctx, 5, DimensionFilter{})
	if err != nil {
		return nil, err
	}
	for _, ch := range changes {
		if ch.Status == "releasing" || ch.Status == "verifying" {
			input.ActiveChanges = append(input.ActiveChanges, fmt.Sprintf("%s[%s/%s]", ch.Title, ch.Status, ch.RiskLevel))
		}
	}
	return input, nil
}

const focusSystemPrompt = `你是企业运维平台的风险分析助手。基于输入的平台实时事实数据，输出今日最值得关注的重点风险。
硬性要求：
1. 只依据输入事实推理，不得臆造不存在的告警、事件或指标；
2. 输出严格为 JSON 对象：{"items":[{"title":"...","severity":"high|medium|low","rationale":"...","suggested_action":"...","link":"/alerts|/incidents|/changes|/executions"}]}；
3. items 最多 3 条，按重要性排序；输入事实平静无风险时返回空 items；
4. rationale 必须引用输入中的具体事实（如"P0 告警 xxx 仍处活跃"）；
5. 不输出 JSON 以外的任何文字。`

func buildFocusPrompts(input *focusInput) (string, string) {
	facts, _ := json.Marshal(input)
	return focusSystemPrompt, "平台实时事实数据（JSON）：\n" + string(facts)
}

// parseFocusItems 宽容解析模型输出：提取首个 JSON 对象并校验字段。
func parseFocusItems(raw string) ([]FocusItem, error) {
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("no json object in model output")
	}
	var parsed struct {
		Items []FocusItem `json:"items"`
	}
	if err := json.Unmarshal([]byte(raw[start:end+1]), &parsed); err != nil {
		return nil, err
	}
	out := make([]FocusItem, 0, len(parsed.Items))
	for _, item := range parsed.Items {
		if strings.TrimSpace(item.Title) == "" {
			continue
		}
		if item.Severity != "high" && item.Severity != "medium" && item.Severity != "low" {
			item.Severity = "medium"
		}
		out = append(out, item)
		if len(out) >= 3 {
			break
		}
	}
	return out, nil
}
