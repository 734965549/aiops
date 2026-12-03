package application

import (
	"strings"
	"unicode"

	"github.com/734965549/aiops/internal/ai/domain"
)

const (
	chatConversationModeDiagnostic = "diagnostic"
	chatConversationModeCasual     = "casual"
	// chatConversationModeFollowup 是追问对话模式：会话已有首轮诊断后，
	// 后续提问由模型用自然语言自由作答（chat.system.v3），不再强制四段式报告结构。
	chatConversationModeFollowup = "followup"
)

// detectChatConversationMode 只把无告警/资源上下文的短问候或明确闲聊放入普通对话。
// 采用保守精确匹配：包含运维对象、指标、告警、排查等长尾请求仍走诊断链路。
func detectChatConversationMode(question string, sessionContext domain.SessionContext, imageCount int, hasAssistantHistory ...bool) string {
	if imageCount > 0 || strings.TrimSpace(sessionContext.AlertID) != "" || strings.TrimSpace(sessionContext.ResourceID) != "" {
		return followupOrDiagnostic(hasAssistantHistory)
	}
	normalized := normalizeCasualChatText(question)
	if normalized == "" || len([]rune(normalized)) > 16 {
		return followupOrDiagnostic(hasAssistantHistory)
	}
	switch normalized {
	case "你好", "您好", "你们好", "hi", "hello", "hey", "hihi", "哈喽", "嗨",
		"在吗", "在么", "早上好", "上午好", "下午好", "晚上好", "晚安",
		"谢谢", "谢谢你", "多谢", "thanks", "thankyou", "ok", "好的", "好", "嗯", "嗯嗯",
		"你是谁", "你能做什么", "你会做什么", "介绍一下你自己":
		return chatConversationModeCasual
	default:
		return followupOrDiagnostic(hasAssistantHistory)
	}
}

// followupOrDiagnostic 会话内已有 assistant 回答时按追问模式处理：
// 追问往往是针对首轮结论的澄清（"那边日志看到什么了吗"），强制报告体会把
// 简单问答写成模板化诊断卡片。首个提问仍走诊断模式产出结构化卡片。
func followupOrDiagnostic(hasAssistantHistory []bool) string {
	if len(hasAssistantHistory) > 0 && hasAssistantHistory[0] {
		return chatConversationModeFollowup
	}
	return chatConversationModeDiagnostic
}

func normalizeCasualChatText(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var out []rune
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			out = append(out, r)
		}
	}
	return string(out)
}
