package pglongtx

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/evidence"
)

// PG 长事务平台推断（迁移自 postgres_inference.go，adr 决策 4：
// 推断措辞只覆盖证据直接支持的分类，应用级最终原因不得确认）。
// 场景包自含类型避免依赖 application；application 装配时映射为 ChatInference。

// Inference 是场景推导的结构化推断（confidence 是校准标签不是概率）。
type Inference struct {
	Statement  string
	Confidence string
	Anchors    []InferenceAnchor
}

// InferenceAnchor 是推断引用的证据锚点（JSON Pointer 子集）。
type InferenceAnchor struct {
	EvidenceID string
	Pointer    string
}

// PlatformInferences 按根因码产出确定性推断；无匹配返回空集。
// 已形成分类（非 undetermined）时，再追加数据驱动的时间模式推断（同时开启簇、时长上限）。
func PlatformInferences(rootCauseCode string, activity *evidence.PostgresEvidenceResult) []Inference {
	if activity == nil || activity.Status != evidence.EvidenceStatusOK {
		return []Inference{}
	}
	out := rootCauseInferences(rootCauseCode, activity)
	if rootCauseCode != "" && rootCauseCode != "undetermined" {
		out = append(out, derivedInferences(activity)...)
	}
	return out
}

func rootCauseInferences(rootCauseCode string, activity *evidence.PostgresEvidenceResult) []Inference {
	switch rootCauseCode {
	case "idle_in_transaction":
		for _, occurrence := range activity.ClassificationOccurrences() {
			session := occurrence.Session
			if session.TransactionExecutionTime > 0 && strings.EqualFold(session.SessionStatus, "idle in transaction") {
				inferences := []Inference{{
					Statement:  fmt.Sprintf("会话 %d 是空闲长事务；这只确认事务长期未结束，不确认应用代码级最终根因", session.SessionID),
					Confidence: "high",
					Anchors: []InferenceAnchor{
						{EvidenceID: activity.EvidenceID, Pointer: occurrence.PointerBase + "/session_status"},
						{EvidenceID: activity.EvidenceID, Pointer: occurrence.PointerBase + "/transaction_execution_time"},
					},
				}}
				if sig := idleSessionTimeoutSignal(activity); sig != nil {
					inferences = append(inferences, *sig)
				}
				return inferences
			}
		}
	case "active_long_query":
		for _, occurrence := range activity.ClassificationOccurrences() {
			session := occurrence.Session
			if session.TransactionExecutionTime > 0 && strings.EqualFold(session.SessionStatus, "active") && !sessionHasLockWait(session) {
				return []Inference{{
					Statement:  fmt.Sprintf("会话 %d 更可能是活跃长 SQL；SQL 慢因和执行计划变化仍未证实", session.SessionID),
					Confidence: "medium",
					Anchors: []InferenceAnchor{
						{EvidenceID: activity.EvidenceID, Pointer: occurrence.PointerBase + "/session_status"},
						{EvidenceID: activity.EvidenceID, Pointer: occurrence.PointerBase + "/transaction_execution_time"},
					},
				}}
			}
		}
	case "lock_wait":
		lock := activity.LockEvidence
		if lock != nil && lock.Status == evidence.EvidenceStatusOK && len(lock.Edges) > 0 {
			edge := lock.Edges[0]
			return []Inference{{
				Statement:  fmt.Sprintf("会话 %d 的锁等待由会话 %d 直接阻塞；阻塞者根因和是否应处置仍需人工复核", edge.Blocked.PID, edge.Blocking.PID),
				Confidence: "medium",
				Anchors: []InferenceAnchor{
					{EvidenceID: lock.EvidenceID, Pointer: "/edges/0/blocked/pid"},
					{EvidenceID: lock.EvidenceID, Pointer: "/edges/0/blocking/pid"},
				},
			}}
		}
	}
	return []Inference{}
}

// idleSessionTimeoutSignal 识别数据库侧主动清理空闲会话的证据。
// 命中说明实例配置了 idle-session 类超时保护：长事务最终会被数据库终止，
// 但被 kill 的连接对应用而言就是连接中断故障；该推断只陈述日志证据直接支持的内容。
func idleSessionTimeoutSignal(activity *evidence.PostgresEvidenceResult) *Inference {
	dblog := activity.DBLogEvidence
	if dblog == nil || dblog.Status != evidence.EvidenceStatusOK || dblog.EvidenceID == "" {
		return nil
	}
	count := 0
	firstIndex := -1
	for i, entry := range dblog.ErrorLogs {
		if entry.ErrorClass != "idle_session_timeout" {
			continue
		}
		count++
		if firstIndex < 0 {
			firstIndex = i
		}
	}
	if count == 0 {
		return nil
	}
	return &Inference{
		Statement:  fmt.Sprintf("数据库在窗口内主动终止了 %d 个空闲连接（idle-session timeout）：实例存在库侧超时保护，长事务最终会被数据库清理，但被终止的连接对应用表现为连接中断", count),
		Confidence: "high",
		Anchors: []InferenceAnchor{
			{EvidenceID: dblog.EvidenceID, Pointer: fmt.Sprintf("/error_logs/%d", firstIndex)},
		},
	}
}

// Hypothesis 是根因未定时的待验证假设（missing 为各假设共同的缺失证据）。
type Hypothesis struct {
	Code            string
	Statement       string
	MissingEvidence []string
}

// UndeterminedHypotheses 迁移自 postgresUndeterminedHypotheses：
// 三个候选根因的静态模板，缺失证据逐份拷贝防共享底层数组。
func UndeterminedHypotheses(missing []string) []Hypothesis {
	missing = append([]string{}, missing...)
	return []Hypothesis{
		{Code: "idle_in_transaction", Statement: "可能存在空闲事务，尚未证实", MissingEvidence: append([]string{}, missing...)},
		{Code: "active_long_query", Statement: "可能存在活跃长 SQL，尚未证实", MissingEvidence: append([]string{}, missing...)},
		{Code: "lock_wait", Statement: "可能存在锁等待，尚未证实", MissingEvidence: append([]string{}, missing...)},
	}
}
