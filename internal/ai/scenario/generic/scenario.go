// Package generic 实现 generic 兜底诊断场景（adr 决策 1）：
// 适用于任何指标类告警——指标曲线 + 资源饱和度 + 日志 + 变更 + 周期画像 +
// CMDB/调用拓扑（变更源未接入时记为缺失证据）。事实推导保持保守；
// 更丰富的场景化推导属于专门场景包。
package generic

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	aievidencetypes "github.com/734965549/aiops/internal/ai/evidence"
)

// MetricPayload 是场景消费的指标证据最小视图。
// 装配层把 obs 域证据结构适配到该视图；场景不 import 旧引擎类型。
type MetricPayload struct {
	ResourceID string
	Series     []MetricSeries
}

// MetricSeries 是一条指标序列。
type MetricSeries struct {
	Metric    string
	Unit      string
	Threshold float64
	Peak      float64
	Latest    float64
}

const (
	scenarioCode   = "generic"
	matchBaseScore = 10 // 兜底场景固定低分；任何专门场景得分更高即胜出
)

// Scenario 实现 engine.Scenario 的 generic 兜底场景。
type Scenario struct{}

// New 构造 generic 场景。
func New() *Scenario { return &Scenario{} }

// Code 返回场景代码。
func (s *Scenario) Code() string { return scenarioCode }

// Match 对任何诊断对象返回兜底低分；从不返回 0 保证必然命中。
func (s *Scenario) Match(engine.DiagnosisSubject) int { return matchBaseScore }

// EvidencePlan 返回 generic 证据计划：指标必需，饱和度/日志/变更/周期/拓扑按需。
func (s *Scenario) EvidencePlan(engine.DiagnosisSubject) []engine.EvidenceRequirement {
	return []engine.EvidenceRequirement{
		{Type: "metrics", Required: true, Reason: "告警指标曲线是任何指标类告警诊断的基础", GapTool: "metrics.query"},
		{Type: "resource_saturation", Required: false, Reason: "伴随资源饱和度帮助区分局部与系统性问题", GapTool: "metrics.query"},
		{Type: "logs", Required: false, Reason: "相关日志提供事件级佐证", GapTool: "logs.query"},
		{Type: "application_log", Required: false, Reason: "应用日志佐证告警时刻的错误、超时或异常模式", GapTool: "logs.query"},
		{Type: "trace", Required: false, Reason: "调用链佐证入口错误率、延迟与下游依赖异常", GapTool: "trace.query"},
		{Type: "recent_changes", Required: false, Reason: "近期变更帮助识别变更引入的问题；变更源未接入时记为缺失证据", GapTool: "changes.query"},
		{Type: "metric_periodicity", Required: false, Reason: "同指标长窗画像回答问题是否周期性发生", GapTool: "metrics.query"},
		{Type: "topology", Required: false, Reason: "服务调用拓扑帮助判断上下游影响范围", GapTool: "topology.get"},
		{Type: "cmdb_topology", Required: false, Reason: "CMDB 织网资源关系提供告警资源的依赖上下游与可信度溯源"},
	}
}

// DeriveFacts 从证据推导确定性事实：阈值突破、反复越限/周期画像、
// 近期变更窗口与 CMDB 拓扑规模。事实只陈述可核验事实，不臆断因果。
func (s *Scenario) DeriveFacts(evidence []engine.Evidence) []engine.Fact {
	facts := make([]engine.Fact, 0, 8)
	for _, ev := range evidence {
		if ev.Status != "ok" {
			continue
		}
		switch ev.Type {
		case "recent_changes":
			if fact, ok := recentChangesFact(ev); ok {
				facts = append(facts, fact)
			}
			continue
		case "cmdb_topology":
			if fact, ok := cmdbTopologyFact(ev); ok {
				facts = append(facts, fact)
			}
			continue
		}
		// 伴随/周期画像证据只解释上下文；generic 的 threshold_breach 事实
		// 必须锚定告警主指标，避免同一指标的长窗证据重复生成事实。
		if ev.Purpose != "" && ev.Purpose != "alert_metric" && ev.Purpose != "metric_periodicity" {
			continue
		}
		result := metricPayload(ev.Payload)
		if result == nil {
			continue
		}
		for i := range result.Metrics {
			series := &result.Metrics[i]
			evidenceID := firstMetricEvidenceID(series, result, ev)
			pointer := fmt.Sprintf("/metrics/%d", i)
			if ev.Purpose == "metric_periodicity" {
				if fact, ok := periodicityFact(series, evidenceID, pointer); ok {
					facts = append(facts, fact)
				}
				continue
			}
			if highWatermarkThresholdBreach(series) {
				facts = append(facts, engine.Fact{
					Kind:        "threshold_breach",
					Statement:   "指标 " + series.Metric + " 峰值" + highWatermarkThresholdPhrase(series.Operator),
					EvidenceIDs: evidenceIDs(evidenceID),
					Pointer:     pointer,
				})
			}
			if fact, ok := breachRepeatFact(series, evidenceID, pointer); ok {
				facts = append(facts, fact)
			}
		}
	}
	return facts
}

// highWatermarkThresholdBreach 只承认高水位规则的阈值事实。低水位/等值规则
// 即使峰值高于阈值也不表达“峰值超过阈值”这种方向性事实；operator 缺失同样保守。
func highWatermarkThresholdBreach(series *aievidencetypes.MetricEvidence) bool {
	if series == nil || series.Threshold == nil || series.Peak == nil || *series.Threshold <= 0 {
		return false
	}
	switch strings.TrimSpace(series.Operator) {
	case ">":
		return *series.Peak > *series.Threshold
	case ">=":
		return *series.Peak >= *series.Threshold
	default:
		return false
	}
}

func highWatermarkThresholdPhrase(operator string) string {
	if strings.TrimSpace(operator) == ">=" {
		return "达到或超过阈值"
	}
	return "超过阈值"
}

func breachRepeatFact(series *aievidencetypes.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	if series == nil {
		return engine.Fact{}, false
	}
	if series.BreachDays <= 1 && series.BreachEpisodes <= 1 {
		return engine.Fact{}, false
	}
	parts := []string{fmt.Sprintf("指标 %s 窗口内出现反复越限", series.Metric)}
	if series.BreachDays > 1 {
		parts = append(parts, fmt.Sprintf("跨 %d 个自然日", series.BreachDays))
	}
	if series.BreachEpisodes > 1 {
		parts = append(parts, fmt.Sprintf("%d 个越限片段", series.BreachEpisodes))
	}
	if series.BreachTopHours != "" {
		parts = append(parts, "集中时段 "+series.BreachTopHours)
	}
	return engine.Fact{
		Kind:        "metric_repeated_breach",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}, true
}

func periodicityFact(series *aievidencetypes.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	if series == nil || series.BreachPoints == 0 {
		return engine.Fact{}, false
	}
	parts := []string{fmt.Sprintf("指标 %s 14 天周期画像：命中点 %d", series.Metric, series.BreachPoints)}
	if series.BreachDays > 0 {
		parts = append(parts, fmt.Sprintf("涉及 %d 个自然日", series.BreachDays))
	}
	if series.BreachEpisodes > 0 {
		parts = append(parts, fmt.Sprintf("%d 个越限片段", series.BreachEpisodes))
	}
	if series.BreachTopHours != "" {
		parts = append(parts, "命中集中时段 "+series.BreachTopHours)
	}
	return engine.Fact{
		Kind:        "metric_periodicity",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}, true
}

// recentChangesFact 从变更证据 payload 提取窗口内变更数量（通用场景显式
// 消费变更证据；payload 类型来自应用层，场景包只做脱敏 JSON 投影）。
func recentChangesFact(ev engine.Evidence) (engine.Fact, bool) {
	var payload struct {
		Status string            `json:"status"`
		Reason string            `json:"reason"`
		Items  []json.RawMessage `json:"items"`
	}
	raw, err := json.Marshal(ev.Payload)
	if err != nil || json.Unmarshal(raw, &payload) != nil {
		return engine.Fact{}, false
	}
	if payload.Status != "" && payload.Status != "ok" {
		return engine.Fact{}, false
	}
	if len(payload.Items) == 0 {
		return engine.Fact{
			Kind:        "recent_changes_window",
			Statement:   "告警前窗口内未发现相关变更记录；变更引入假设缺乏支撑",
			EvidenceIDs: evidenceIDs(ev.EvidenceID),
		}, true
	}
	return engine.Fact{
		Kind:        "recent_changes_window",
		Statement:   fmt.Sprintf("告警前窗口内存在 %d 项相关变更候选；是否由变更引入仍需结合变更时间线与影响范围验证", len(payload.Items)),
		EvidenceIDs: evidenceIDs(ev.EvidenceID),
	}, true
}

// cmdbTopologyFact 从 CMDB 拓扑证据提取节点/边规模（T1+ 关系由证据层过滤）。
func cmdbTopologyFact(ev engine.Evidence) (engine.Fact, bool) {
	var payload struct {
		Status string            `json:"status"`
		Nodes  []json.RawMessage `json:"nodes"`
		Edges  []json.RawMessage `json:"edges"`
	}
	raw, err := json.Marshal(ev.Payload)
	if err != nil || json.Unmarshal(raw, &payload) != nil {
		return engine.Fact{}, false
	}
	if payload.Status != "" && payload.Status != "ok" {
		return engine.Fact{}, false
	}
	if len(payload.Nodes) == 0 && len(payload.Edges) == 0 {
		return engine.Fact{}, false
	}
	return engine.Fact{
		Kind:        "cmdb_topology_context",
		Statement:   fmt.Sprintf("CMDB 拓扑证据覆盖 %d 个资源节点、%d 条 T1+ 关系边；上下游传播方向与影响范围需结合告警锚点资源判断", len(payload.Nodes), len(payload.Edges)),
		EvidenceIDs: evidenceIDs(ev.EvidenceID),
	}, true
}

// Classify 基于事实做保守的确定性根因分类：只确认“现象级”根因
// （指标越限/反复越限），具体驱动因交给证据与模型推断；无可确认事实返回 nil。
func (s *Scenario) Classify(facts []engine.Fact, _ []engine.Evidence) *engine.RootCause {
	var breachFact *engine.Fact
	periodic := false
	for i := range facts {
		switch facts[i].Kind {
		case "threshold_breach":
			breachFact = &facts[i]
		case "metric_repeated_breach", "metric_periodicity":
			periodic = true
		}
	}
	if breachFact == nil {
		return nil
	}
	code := "metric_threshold_breach"
	summary := "已确认指标越过规则阈值（现象级根因）；具体驱动因需结合资源饱和度、日志、调用链、拓扑与近期变更证据确认"
	if periodic {
		code = "metric_periodic_breach"
		summary = "已确认指标越限且呈反复/周期性特征（现象级根因）；需结合周期画像、容量趋势、变更与拓扑证据确认驱动因"
	}
	return &engine.RootCause{
		Code: code, Confidence: "medium", Summary: summary,
		EvidenceIDs: breachFact.EvidenceIDs,
	}
}

// Recommendations 返回 generic 场景平台建议模板；措辞保守不含未验证归属。
func (s *Scenario) Recommendations(facts []engine.Fact, _ *engine.RootCause, _ []engine.Evidence) []engine.RecommendationItem {
	items := make([]engine.RecommendationItem, 0, 4)
	hasBreach, periodic, hasChanges, hasTopology := false, false, false, false
	for _, fact := range facts {
		switch fact.Kind {
		case "threshold_breach":
			hasBreach = true
			items = append(items, engine.RecommendationItem{
				Text:   "核查" + strings.TrimPrefix(fact.Statement, "指标 ") + "对应资源的容量与流量变化",
				Source: "platform_rule",
			})
		case "metric_repeated_breach", "metric_periodicity":
			periodic = true
		case "recent_changes_window":
			hasChanges = true
		case "cmdb_topology_context":
			hasTopology = true
		}
	}
	if hasBreach {
		items = append(items, engine.RecommendationItem{
			Text:   "复核告警窗口指标曲线、基线与 7/14 天趋势，必要时创建只读诊断任务采集进程/资源快照定位热点来源",
			Source: "platform_rule",
		})
	}
	if periodic {
		items = append(items, engine.RecommendationItem{
			Text:   "对照周期画像的集中时段与业务峰谷/定时任务，评估容量趋势与周期性负载治理方案",
			Source: "platform_rule",
		})
	}
	if hasChanges {
		items = append(items, engine.RecommendationItem{
			Text:   "核对告警前变更时间线（发布、扩缩容、配置调整）与异常出现时间是否吻合，验证变更引入假设",
			Source: "platform_rule",
		})
	}
	if hasTopology {
		items = append(items, engine.RecommendationItem{
			Text:   "结合 CMDB/调用拓扑确认告警资源的上下游依赖与潜在影响传播范围，区分单点异常与系统性故障",
			Source: "platform_rule",
		})
	}
	if len(items) == 0 {
		items = append(items, engine.RecommendationItem{
			Text:   "结合指标、日志、调用链、拓扑与近期变更补充证据，确认异常范围与驱动因",
			Source: "platform_rule",
		})
	}
	items = append(items, engine.RecommendationItem{
		Text:   "先形成带证据、影响面、验证与回滚步骤的处置计划，不直接变更生产配置；任何执行只生成待人工确认的任务",
		Source: "platform_rule",
	})
	return items
}

// PromptAppendix 返回 generic 场景知识段。
func (s *Scenario) PromptAppendix() string {
	return "通用诊断约束：结论必须由证据支撑；严格区分现象（指标越限/事件触发）、驱动因（可解释异常的机制）与根因（经证据确认的因果链），不得把现象当根因；" +
		"区分阈值内波动与真实异常，结合 7/14 天趋势、周期画像、变更时间线与拓扑判断；" +
		"无证据支撑的归属判断必须标注为待验证假设。"
}

func metricPayload(payload any) *aievidencetypes.MetricEvidenceResult {
	switch typed := payload.(type) {
	case *aievidencetypes.MetricEvidenceResult:
		if typed != nil && typed.Status == aievidencetypes.EvidenceStatusOK {
			return typed
		}
	case aievidencetypes.MetricEvidenceResult:
		if typed.Status == aievidencetypes.EvidenceStatusOK {
			return &typed
		}
	}
	return nil
}

func firstMetricEvidenceID(series *aievidencetypes.MetricEvidence, result *aievidencetypes.MetricEvidenceResult, ev engine.Evidence) string {
	if series != nil && series.EvidenceID != "" {
		return series.EvidenceID
	}
	if result != nil && result.EvidenceID != "" {
		return result.EvidenceID
	}
	return ev.EvidenceID
}

func evidenceIDs(id string) []string {
	if id == "" {
		return nil
	}
	return []string{id}
}
