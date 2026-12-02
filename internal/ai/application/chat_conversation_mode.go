package application

import (
	"strings"
	"unicode"

	"github.com/734965549/aiops/internal/ai/domain"
)

const (
	chatConversationModeDiagnostic = "diagnostic"
	chatConversationModeCasual     = "casual"
)

// detectChatConversationMode 只把无告警/资源上下文的短问候或明确闲聊放入普通对话。
// 采用保守精确匹配：包含运维对象、指标、告警、排查等长尾请求仍走诊断链路。
func detectChatConversationMode(question string, sessionContext domain.SessionContext, imageCount int) string {
	if imageCount > 0 || strings.TrimSpace(sessionContext.AlertID) != "" || strings.TrimSpace(sessionContext.ResourceID) != "" {
		return chatConversationModeDiagnostic
	}
	normalized := normalizeCasualChatText(question)
	if normalized == "" || len([]rune(normalized)) > 16 {
		return chatConversationModeDiagnostic
	}
	switch normalized {
	case "你好", "您好", "你们好", "hi", "hello", "hey", "hihi", "哈喽", "嗨",
		"在吗", "在么", "早上好", "上午好", "下午好", "晚上好", "晚安",
		"谢谢", "谢谢你", "多谢", "thanks", "thankyou", "ok", "好的", "好", "嗯", "嗯嗯",
		"你是谁", "你能做什么", "你会做什么", "介绍一下你自己":
		return chatConversationModeCasual
	default:
		return chatConversationModeDiagnostic
	}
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
