package engine

import (
	"fmt"

	toolgateway "github.com/734965549/aiops/internal/ai/toolgateway"
)

// native 协议逐轮裁剪（3.7c）：与文本协议 buildChatUserPromptWithBudget
// 同口径的降级顺序——最旧历史优先丢弃，其后最旧工具结果截断。
// 协议不变量：循环内 assistant/tool 配对消息只截内容不整条丢弃，
// 配对断裂会导致 provider 拒绝；初始历史经应用层治理只含 user/assistant
// 文本（无工具配对），最旧优先整条丢弃安全。

// nativeEstimateBytesPerToken 与应用层 chatEstimateBytesPerToken 同值口径；
// 引擎不 import 应用层，此处镜像常量并在变更时同步。
const nativeEstimateBytesPerToken = 3

// nativeToolTruncatedBody 截断后保留的字节数上限（含标记前正文）。
const nativeToolTruncatedBody = 256

// trimNativeMessagesToBudget 把消息列裁剪进 token 预算。
// historyCount 是初始历史消息数（messages[1:1+historyCount] 区间可整条丢弃）。
// 返回裁剪后消息、本轮是否发生历史丢弃/工具截断、以及裁到最小仍超限的耗尽标记。
// 每轮至多执行一步动作（丢一条或截一条）的判断留给循环逐轮调用——
// 此处一次裁到预算内，计数语义是"本轮是否发生"。
func trimNativeMessagesToBudget(messages []toolgateway.NativeMessage, historyCount, budget int) ([]toolgateway.NativeMessage, bool, bool, bool) {
	droppedHistory := false
	truncatedTools := false
	for estimateNativeTokens(messages) > budget {
		// 1) 最旧历史整条丢弃（无工具配对，安全）。
		if historyCount > 0 {
			messages = append(messages[:1], messages[2:]...)
			historyCount--
			droppedHistory = true
			continue
		}
		// 2) 最旧未截断工具消息截断（保留 pairing，内容降级）。
		idx := oldestUntruncatedToolMessage(messages)
		if idx >= 0 {
			messages[idx].Content = truncateNativeToolContent(messages[idx].Content)
			truncatedTools = true
			continue
		}
		// 3) 裁到最小仍超限：如实报告耗尽。
		return messages, droppedHistory, truncatedTools, true
	}
	return messages, droppedHistory, truncatedTools, false
}

// estimateNativeTokens 按字节数保守估算消息列 token（与应用层同口径）。
func estimateNativeTokens(messages []toolgateway.NativeMessage) int {
	total := 0
	for _, message := range messages {
		total += len(message.Content)
		for _, call := range message.ToolCalls {
			total += len(call.ArgumentsJSON) + len(call.Name)
		}
	}
	return (total + nativeEstimateBytesPerToken - 1) / nativeEstimateBytesPerToken
}

// oldestUntruncatedToolMessage 找最旧的未截断且仍有裁剪余地的 tool 消息下标；
// 没有可裁工具消息返回 -1。
func oldestUntruncatedToolMessage(messages []toolgateway.NativeMessage) int {
	for i, message := range messages {
		if message.Role != "tool" {
			continue
		}
		if len(message.Content) > nativeToolTruncatedBody && !isNativeTruncated(message.Content) {
			return i
		}
	}
	return -1
}

// truncateNativeToolContent 保留前缀并附加诚实截断标记——模型可见降级事实，
// 不得静默丢弃字节。
func truncateNativeToolContent(content string) string {
	if len(content) <= nativeToolTruncatedBody {
		return content
	}
	return fmt.Sprintf("%s…[truncated original_bytes=%d by prompt budget]", content[:nativeToolTruncatedBody], len(content))
}

// isNativeTruncated 判断内容是否已是截断产物（幂等保护）。
func isNativeTruncated(content string) bool {
	const marker = "[truncated original_bytes="
	for i := len(content) - 1; i >= 0 && i >= len(content)-64; i-- {
		if content[i] == '[' {
			return len(content)-i >= len(marker) && content[i:i+len(marker)] == marker
		}
	}
	return false
}
