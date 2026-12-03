// Package engine 实现场景无关的诊断引擎（adr-ai-diagnosis-engine-v2）。
// 引擎按"选场景 -> 按证据计划取数 -> Agent 循环 -> 收尾 -> 校验 -> 审计"编排，
// 不出现任何场景名；场景逻辑全部在 internal/ai/scenario/<code>/ 包中注册。
// 阶段 3 交付骨架：意图路由、会话级证据复用、原生工具调用 + 自由文本回答，
// 仅 generic 场景；与旧引擎并行，按灰度开关切换（决策 7）。
package engine

import "strings"

// Intent 是单轮对话的路由意图（adr 决策 5）。
type Intent string

const (
	// IntentCasual 闲聊：不涉及证据取数。
	IntentCasual Intent = "casual"
	// IntentReuse 基于本会话已有证据作答，不触发新采集。
	IntentReuse Intent = "reuse"
	// IntentRefresh 需要新数据：首轮或分析对象变化时执行证据计划预取。
	IntentRefresh Intent = "refresh"
)

// RouteInput 是意图判定的输入摘要。
type RouteInput struct {
	// FirstTurn 是否为会话首轮。
	FirstTurn bool
	// SubjectChanged 分析对象（alert/resource/时间窗口）相对上一轮是否变化。
	SubjectChanged bool
	// Question 是本轮用户问题原文。
	Question string
	// HasEvidence 会话内是否已有可复用证据。
	HasEvidence bool
}

// casualPatterns 是闲聊判定的保守模式：明确不涉及诊断数据的简短交互。
var casualPatterns = []string{
	"你好", "您好", "谢谢", "多谢", "再见", "hello", "hi ", "thanks",
	"你是谁", "你能做什么", "帮助",
}

// RouteIntent 按 adr 决策 5 判定单轮意图：
// 首轮或分析对象变化 -> refresh（执行证据计划预取）；
// 明确闲聊 -> casual；其余默认 reuse（复用会话证据，模型按需工具补采）。
// 判定必须是确定性的，不调用模型——路由成本不能高于取数成本。
func RouteIntent(in RouteInput) Intent {
	if in.FirstTurn || in.SubjectChanged {
		return IntentRefresh
	}
	question := strings.ToLower(strings.TrimSpace(in.Question))
	if question == "" {
		return IntentReuse
	}
	// 短句闲聊判定：长问题一律按诊断意图处理，避免误伤真实追问。
	if len(question) <= 20 {
		for _, pattern := range casualPatterns {
			if strings.Contains(question, pattern) {
				return IntentCasual
			}
		}
	}
	return IntentReuse
}
