// Package generic 实现 generic 兜底诊断场景（adr 决策 1）：
// 适用于任何指标类告警——指标曲线 + 资源饱和度 + 日志 + 近期变更
// （变更源未接入时记为缺失证据）。事实推导保持简单保守；
// 更丰富的场景化推导属于专门场景包（如 pglongtx，阶段 4 迁入）。
package generic

import (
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

// EvidencePlan 返回 generic 证据计划：指标必需，饱和度/日志/变更按级。
func (s *Scenario) EvidencePlan(engine.DiagnosisSubject) []engine.EvidenceRequirement {
	return []engine.EvidenceRequirement{
		{Type: "metrics", Required: true, Reason: "告警指标曲线是任何指标类告警诊断的基础"},
		{Type: "resource_saturation", Required: false, Reason: "伴随资源饱和度帮助区分局部与系统性问题"},
		{Type: "logs", Required: false, Reason: "相关日志提供事件级佐证"},
		{Type: "recent_changes", Required: false, Reason: "近期变更帮助识别变更引入的问题；变更源未接入时记为缺失证据"},
		{Type: "metric_periodicity", Required: false, Reason: "同指标长窗画像回答告警是否周期性发生（P1-6 L10）"},
		{Type: "cmdb_topology", Required: false, Reason: "CMDB 织网资源关系提供告警资源的依赖上下游与可信度溯源"},
	}
}

// DeriveFacts 从证据推导确定性事实：阈值突破与饱和度。
// 消费生产真实 payload（*evidence.MetricEvidenceResult）——信封权威载体。
func (s *Scenario) DeriveFacts(evidence []engine.Evidence) []engine.Fact {
	facts := make([]engine.Fact, 0, 4)
	for _, ev := range evidence {
		if ev.Status != "ok" {
			continue
		}
		// 伴随/周期画像证据只解释上下文；generic 的 threshold_breach 事实
		// 必须锚定告警主指标，避免同一指标的长窗证据重复生成事实。
		if ev.Purpose != "" && ev.Purpose != "alert_metric" {
			continue
		}
		result := metricPayload(ev.Payload)
		if result == nil {
			continue
		}
		for i := range result.Metrics {
			series := &result.Metrics[i]
			if highWatermarkThresholdBreach(series) {
				facts = append(facts, engine.Fact{
					Kind:        "threshold_breach",
					Statement:   "指标 " + series.Metric + " 峰值" + highWatermarkThresholdPhrase(series.Operator),
					EvidenceIDs: []string{ev.EvidenceID},
				})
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

// Classify generic 场景不做确定性根因分类，交给模型推断。
func (s *Scenario) Classify([]engine.Fact, []engine.Evidence) *engine.RootCause { return nil }

// Recommendations 返回平台建议模板；措辞保守不含未验证归属。
func (s *Scenario) Recommendations(facts []engine.Fact, _ *engine.RootCause, _ []engine.Evidence) []engine.RecommendationItem {
	items := make([]engine.RecommendationItem, 0, 2)
	for _, fact := range facts {
		if fact.Kind == "threshold_breach" {
			items = append(items, engine.RecommendationItem{
				Text:   "核查" + strings.TrimPrefix(fact.Statement, "指标 ") + "对应资源的容量与流量变化",
				Source: "platform_rule",
			})
		}
	}
	return items
}

// PromptAppendix 返回 generic 场景知识段。
func (s *Scenario) PromptAppendix() string {
	return "通用诊断约束：结论必须由证据支撑；区分阈值内波动与真实异常；" +
		"无证据支撑的归属判断必须标注为待验证假设。"
}
