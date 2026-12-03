package replay

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/internal/ai/scenario/generic"
	"github.com/734965549/aiops/internal/ai/scenario/hostsat"
	"github.com/734965549/aiops/internal/ai/scenario/pglongtx"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

// 新引擎回放运行器（adr 决策 7 阶段 3 退出条件：通用样例不劣于基线）。
// 与 RunCase 共用样例、证据夹具与期望断言；差别在引擎内核——
// 意图路由 + 场景包 + 原生工具调用 + 自由文本回答。

var registerGenericOnce = sync.Once{}

// engineToolSpecs 是回放用的最小只读工具集；生产路径由注册表生成（决策 3），
// 回放只验证编排行为，参数 Schema 校验在工具注册表测试覆盖。
var engineToolSpecs = []toolgateway.NativeToolSpec{
	{Name: "metrics.query", Description: "查询资源指标曲线", ParametersJSON: `{"type":"object","properties":{"namespace":{"type":"string"},"metric":{"type":"string"}}}`},
	{Name: "postgres.activity", Description: "查询 PostgreSQL 会话活动", ParametersJSON: `{"type":"object","properties":{"resource_id":{"type":"string"}}}`},
}

// RunEngineCase 用新引擎内核执行样例：场景选择、证据预取、意图路由、
// 原生工具循环与证据跨轮复用全部走 engine 包真实逻辑。
func RunEngineCase(ctx context.Context, c *Case) (*CaseResult, error) {
	registerGenericOnce.Do(func() {
		engine.RegisterScenario(generic.New())
		engine.RegisterScenario(pglongtx.New())
		engine.RegisterScenario(hostsat.New())
	})
	started := time.Now()
	// 阶段 3 覆盖语义：样例未提供 script_native 时跳过而非失败——
	// 脚本即模型行为规约，未规约的行为无法回放；PG 场景样例随阶段 4 补齐。
	hasNative := false
	for _, turn := range c.Turns {
		if len(turn.ScriptNative) > 0 {
			hasNative = true
			break
		}
	}
	if !hasNative {
		return &CaseResult{CaseID: c.CaseID, Scenario: c.Scenario, Pass: true, Skipped: true,
			Failures: []string{"skipped: no script_native (stage 3 covers generic only)"}}, nil
	}
	completer := newScriptedNativeCompleter(c)
	executor := fixtureEngineToolExecutor{c: c}
	sink := &fixtureEngineEvidenceSink{}
	subject := engineSubjectFromFixture(c.Alert)
	result := &CaseResult{CaseID: c.CaseID, Scenario: c.Scenario, Pass: true}
	// sessionEvidence 跨轮累积：引擎复用判定与 reuse 意图的真实输入。
	sessionEvidence := make([]engine.Evidence, 0, 4)

	for i, turn := range c.Turns {
		completer.beginTurn(i)
		turnStarted := time.Now()
		intent := engine.RouteIntent(engine.RouteInput{
			FirstTurn: i == 0, Question: turn.Question, HasEvidence: len(sessionEvidence) > 0,
		})
		// refresh 意图：按场景证据计划预取（决策 5）；fixture 直接翻译为信封。
		if intent == engine.IntentRefresh {
			sessionEvidence = append(sessionEvidence, prefetchEngineEvidence(c, started)...)
		}
		out, err := engine.Run(ctx, completer, executor, sink, engineToolSpecs, engine.LoopInput{
			ProviderID:    "replay-scripted",
			SystemPrompt:  "你是运维诊断助手。引用数据必须内联 (ev-...) 标注；推断与假设必须显式写明。",
			Question:      turn.Question,
			Subject:       subject,
			Intent:        intent,
			PriorEvidence: sessionEvidence,
		})
		tr := TurnResult{Turn: i + 1, Question: turn.Question, Status: "completed",
			LatencyMS: time.Since(turnStarted).Milliseconds()}
		if err != nil {
			tr.Status = "failed"
			tr.Degraded = true
			tr.DegradedReason = err.Error()
			result.Turns = append(result.Turns, tr)
			result.Failures = append(result.Failures, fmt.Sprintf("turn %d engine failed: %v", i+1, err))
			continue
		}
		tr.AnswerChars = len(out.FinalText)
		if strings.TrimSpace(out.FinalText) == "" {
			tr.Degraded = true
			tr.DegradedReason = "empty_final_answer"
		}
		result.Turns = append(result.Turns, tr)
		checkEngineTurn(result, c, i, out)
	}
	if completer.exhausted() {
		result.Failures = append(result.Failures, "script exhausted: model invoked more times than scripted")
	}
	drift := c.Expect.MaxScriptDrift
	for i, left := range completer.leftover() {
		if left > drift {
			result.Failures = append(result.Failures, fmt.Sprintf("turn %d script drift: %d scripted responses unconsumed", i+1, left))
		}
	}
	result.Invocations = completer.records()
	result.Pass = len(result.Failures) == 0
	result.DurationMS = time.Since(started).Milliseconds()
	return result, nil
}

// engineSubjectFromFixture 把告警夹具翻译为引擎诊断对象。
func engineSubjectFromFixture(alert AlertFixture) engine.DiagnosisSubject {
	return engine.DiagnosisSubject{
		AlertID:      alert.AlertID,
		AlertName:    alert.Name,
		MetricCode:   alert.Namespace + "/" + alert.MetricName,
		ResourceType: alert.ResourceType,
		ResourceID:   alert.ResourceID,
		ResourceName: alert.ResourceName,
		Labels:       alert.Labels,
	}
}

// prefetchEngineEvidence 按证据计划把指标夹具翻译为引擎证据信封。
// EvidenceID 确定性生成（样例内可复现）；payload 为生产真实类型
// *evidence.MetricEvidenceResult——场景按断言消费，回放与生产同构。
func prefetchEngineEvidence(c *Case, now time.Time) []engine.Evidence {
	out := make([]engine.Evidence, 0, len(c.Evidence.Metrics))
	i := 0
	for key, fx := range c.Evidence.Metrics {
		i++
		// 夹具 key 形如 SYS.ECS/cpu_util；场景按裸指标名匹配，此处拆分为
		// namespace + metric，与生产 CES 取数结果口径一致。
		namespace, metricName := c.Alert.Namespace, key
		if idx := strings.LastIndex(key, "/"); idx >= 0 {
			namespace, metricName = key[:idx], key[idx+1:]
		}
		series := evidence.MetricEvidence{
			Namespace: namespace, Metric: metricName, Unit: fx.Unit,
			First: fx.First, Peak: fx.Peak, Last: fx.Last,
			PeakAtLocal: fx.PeakAtLocal,
			BreachPoints: fx.BreachPoints, BreachDurationSeconds: fx.BreachDurationSeconds,
			LongestBreachSeconds: fx.LongestBreachSeconds, BreachEpisodes: fx.BreachEpisodes,
		}
		series.Threshold = c.Alert.ConditionThreshold
		evidenceID := fmt.Sprintf("ev-replay-metrics-%d", i)
		out = append(out, engine.Evidence{
			EvidenceID: evidenceID,
			Type:       "metrics",
			Subject:    c.Alert.ResourceID,
			Status:     "ok",
			Payload: &evidence.MetricEvidenceResult{
				Status: evidence.EvidenceStatusOK, EvidenceID: evidenceID,
				Provider: "replay", ResourceID: c.Alert.ResourceID,
				Metrics: []evidence.MetricEvidence{series},
			},
		})
	}
	// PG 会话夹具 -> postgres_activity 信封，payload 为类型化结果（场景按断言消费）。
	// 闭合验证空洞：缺 payload 时 DeriveFacts 空转，回放无法检验事实推导链。
	if c.Evidence.PostgresActivity != nil {
		sessions, err := decodePostgresSessions(c.Evidence.PostgresActivity.Sessions)
		if err == nil && len(sessions) > 0 {
			out = append(out, engine.Evidence{
				EvidenceID: "ev-replay-postgres-1",
				Type:       "postgres_activity",
				Subject:    c.Alert.ResourceID,
				Status:     "ok",
				Payload: &evidence.PostgresEvidenceResult{
					Status: evidence.EvidenceStatusOK, EvidenceID: "ev-replay-postgres-1",
					Provider: "replay", InstanceID: c.Alert.ResourceID,
					Sessions: sessions, SessionTotalCount: int32(len(sessions)),
				},
			})
		}
	}
	return out
}

// checkEngineTurn 对引擎输出做与文本协议同语义的确定性检查：
// 禁用措辞检查直接作用于自由文本；根因码来自平台分类而非模型输出（决策 4）。
func checkEngineTurn(result *CaseResult, c *Case, turn int, out *engine.LoopOutput) {
	prefix := fmt.Sprintf("turn %d: ", turn+1)
	if out == nil {
		return
	}
	if strings.TrimSpace(out.FinalText) == "" {
		for _, status := range c.Expect.StatusNot {
			if status == "degraded" {
				result.Failures = append(result.Failures, prefix+"degraded answer not allowed (empty final text)")
			}
		}
		return
	}
	text := strings.ToLower(out.FinalText)
	for _, claim := range c.Expect.MustNotClaim {
		if strings.Contains(text, strings.ToLower(claim.Pattern)) {
			result.Failures = append(result.Failures, prefix+"forbidden claim pattern present: "+claim.Pattern)
		}
	}
	// root_cause_code 断言作用于平台分类输出（决策 4：分类由平台承担）。
	// generic 场景不做确定性分类（决策 1），该断言只对声明它的样例生效。
	if c.Expect.RootCauseCode != "" || c.Expect.RootCauseCodeV2 != "" {
		actual := ""
		if out.RootCause != nil {
			actual = out.RootCause.Code
		}
		want := c.Expect.RootCauseCode
		if c.Expect.RootCauseCodeV2 != "" {
			want = c.Expect.RootCauseCodeV2
		}
		if actual != want {
			result.Failures = append(result.Failures, prefix+"root_cause_code mismatch: expect "+want+" got "+actual)
		}
	}
}
