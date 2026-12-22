package engine

import "sort"

// 场景包接口按 adr 决策 1 定义。engine 包自含最小类型集，
// 不 import 旧引擎（internal/ai/application）；装配层负责类型映射。

// DiagnosisSubject 是诊断对象摘要。
type DiagnosisSubject struct {
	AlertID      string
	AlertName    string
	MetricCode   string
	ResourceType string
	ResourceID   string
	ResourceName string
	Labels       map[string]string
}

// Evidence 是提交给场景的证据视图（信封的最小投影）。
type Evidence struct {
	EvidenceID  string
	Type        string
	Subject     string
	Status      string
	TrustLevel  string
	CollectedAt int64
	// Purpose 区分同类型证据角色（alert_metric/resource_saturation/process_metrics/...）；
	// 回放或旧测试未填充时场景按 type/payload 形态兼容处理。
	Purpose string
	// Payload 由场景按 type 断言为具体证据结构；引擎不解释内容。
	Payload any
}

// EvidenceRequirement 描述证据计划中的一条需求。
type EvidenceRequirement struct {
	Type     string // 证据类型，如 metrics/postgres_activity/logs
	Required bool   // false 为可选证据，缺失记 not_applicable 而非 missing
	Reason   string // 人读的需求说明，进入覆盖度报告
	// GapTool 是该项证据缺失时可在 Agent 循环内补查的登记只读工具代码
	//（证据完备性 design §7.1 计划 v2 缺口→工具映射）；空表示无补查工具。
	// 工具是否可用仍受工具权限/数据范围/参数溯源三重校验约束。
	GapTool string
}

// Fact 是平台推导的确定性事实；模型只消费事实，不生产事实。
type Fact struct {
	Kind        string   // 事实分类，如 threshold_breach/lock_wait
	Statement   string   // 人读的事实陈述
	EvidenceIDs []string // 支撑证据引用
	// Pointer 是证据 payload 内深链（如 /sessions/0），供证据抽屉定位；空表示整件证据。
	Pointer string
}

// RootCause 是确定性根因分类结果；nil 表示无法确定，交给模型推断。
type RootCause struct {
	Code        string
	Confidence  string // high/medium/low
	Summary     string
	EvidenceIDs []string
}

// RecommendationItem 是平台建议模板条目。
type RecommendationItem struct {
	Text      string
	Source    string // platform_rule/runbook/knowledge
	RunbookID string
}

// Scenario 是诊断场景包接口（adr 决策 1）。
// 能声明式表达的部分（匹配规则、证据计划、建议模板）由场景包内部以数据驱动；
// 事实推导与根因分类才写代码。
type Scenario interface {
	// Code 返回场景代码，如 generic/pglongtx。
	Code() string
	// Match 按指标代码、资源类型、告警标签打分，0 表示不适用。
	Match(subject DiagnosisSubject) int
	// EvidencePlan 返回该场景的证据需求计划。
	EvidencePlan(subject DiagnosisSubject) []EvidenceRequirement
	// DeriveFacts 从证据推导确定性事实。
	DeriveFacts(evidence []Evidence) []Fact
	// Classify 基于事实与原始证据做确定性根因分类；无法确定返回 nil。
	// 接口较 adr 草案调整：分类规则常需 payload 结构化字段（如会话状态），
	// 命题式事实陈述不足以承载——决策 1 注明"实现时以评审为准"。
	Classify(facts []Fact, evidence []Evidence) *RootCause
	// Recommendations 返回平台建议模板；降级回答不得套用（决策 6）。
	// 接口较 adr 草案调整：建议模板引用会话样本（Query ID/脱敏 SQL），
	// 需 payload 结构化字段——与 Classify 同一调整理由。
	Recommendations(facts []Fact, rootCause *RootCause, evidence []Evidence) []RecommendationItem
	// PromptAppendix 返回注入系统提示词的场景知识段。
	PromptAppendix() string
}

// registry 是场景注册表。场景包由装配层显式注册，不使用 init() 隐式注册，
// 与项目显式装配风格一致。
type registry struct {
	scenarios []Scenario
}

var defaultRegistry = &registry{}

// RegisterScenario 注册场景包；重复注册同代码场景视为编程错误。
func RegisterScenario(s Scenario) {
	for _, existing := range defaultRegistry.scenarios {
		if existing.Code() == s.Code() {
			panic("duplicate scenario registration: " + s.Code())
		}
	}
	defaultRegistry.scenarios = append(defaultRegistry.scenarios, s)
}

// SelectScenario 按匹配分选场景：取得分最高者，同分按注册顺序；
// 全部 0 分时返回 nil——调用方必须注册 generic 兜底场景保证命中。
func SelectScenario(subject DiagnosisSubject) Scenario {
	best := 0
	var picked Scenario
	for _, s := range defaultRegistry.scenarios {
		if score := s.Match(subject); score > best {
			best = score
			picked = s
		}
	}
	return picked
}

// RegisteredScenarios 返回已注册场景代码（审计与调试用）。
func RegisteredScenarios() []string {
	out := make([]string, 0, len(defaultRegistry.scenarios))
	for _, s := range defaultRegistry.scenarios {
		out = append(out, s.Code())
	}
	sort.Strings(out)
	return out
}
