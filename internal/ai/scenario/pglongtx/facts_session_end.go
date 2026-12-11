package pglongtx

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// maxSessionEndFacts 限制进入模型输入的结束方式事实条数，避免日志证据放大后挤占提示词预算。
const maxSessionEndFacts = 3

// sessionEndFacts 为 Top pid 的结束方式生成平台确定性事实（锚点 /session_end_events/{i}）。
// 措辞只陈述数据库日志说了什么，不确认应用侧原因。
func sessionEndFacts(dbLog *evidence.PostgresDBLogEvidenceResult) []engine.Fact {
	if dbLog == nil || dbLog.Status != evidence.EvidenceStatusOK || dbLog.EvidenceID == "" {
		return nil
	}
	facts := make([]engine.Fact, 0, maxSessionEndFacts)
	for i, event := range dbLog.SessionEndEvents {
		if len(facts) >= maxSessionEndFacts {
			break
		}
		facts = append(facts, engine.Fact{
			Kind:        "postgres_session_end",
			Statement:   sessionEndStatement(event),
			EvidenceIDs: []string{dbLog.EvidenceID},
			Pointer:     fmt.Sprintf("/session_end_events/%d", i),
		})
	}
	return facts
}

func sessionEndStatement(event evidence.PostgresSessionEndEvent) string {
	parts := []string{fmt.Sprintf("会话 %d 的结束方式（按 pid 关联的数据库错误日志）：%s", event.PID, sessionEndLabel(event.EndClass))}
	if event.Time != "" {
		parts = append(parts, "日志时间 "+event.Time)
	}
	if event.SessionDurationSeconds > 0 {
		parts = append(parts, fmt.Sprintf("会话时长 %d 秒（disconnection 日志）", event.SessionDurationSeconds))
	}
	if event.EndClass == evidence.SessionEndUnknown && event.Summary != "" {
		parts = append(parts, "脱敏摘要 "+event.Summary)
	}
	parts = append(parts, "该日志只说明会话如何结束，不确认应用侧原因")
	return strings.Join(parts, "；")
}

func sessionEndLabel(class string) string {
	switch class {
	case evidence.SessionEndClientEOFOpenTx:
		return "客户端在事务未结束时断开连接（unexpected EOF with an open transaction）"
	case evidence.SessionEndConnectionReset:
		return "连接被重置或客户端异常断开"
	case evidence.SessionEndIdleInTxTimeout:
		return "被库侧 idle-in-transaction 超时终止"
	case evidence.SessionEndIdleSessionTO:
		return "被库侧 idle-session 超时终止"
	case evidence.SessionEndAdminTerminate:
		return "被管理员命令终止"
	case evidence.SessionEndDisconnection:
		return "正常断开连接（log_disconnections 记录）"
	default:
		return "出现 FATAL/PANIC 级日志但无法归类"
	}
}
