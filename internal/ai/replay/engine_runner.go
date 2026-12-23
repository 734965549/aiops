package replay

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/internal/ai/scenario/dcs"
	"github.com/734965549/aiops/internal/ai/scenario/dms"
	"github.com/734965549/aiops/internal/ai/scenario/ecsproc"
	"github.com/734965549/aiops/internal/ai/scenario/elb"
	"github.com/734965549/aiops/internal/ai/scenario/evs"
	"github.com/734965549/aiops/internal/ai/scenario/generic"
	"github.com/734965549/aiops/internal/ai/scenario/hostsat"
	"github.com/734965549/aiops/internal/ai/scenario/k8s"
	"github.com/734965549/aiops/internal/ai/scenario/network"
	"github.com/734965549/aiops/internal/ai/scenario/obs"
	"github.com/734965549/aiops/internal/ai/scenario/pglongtx"
	"github.com/734965549/aiops/internal/ai/scenario/rdsconn"
	"github.com/734965549/aiops/internal/ai/scenario/rdsinst"
	"github.com/734965549/aiops/internal/ai/scenario/storage"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

// 回放运行器：驱动 engine 内核执行样例——意图路由 + 场景包 +
// 原生工具调用 + 自由文本回答。批次 4.0 起是唯一回放通道
// （legacy 文本协议通道随旧引擎退役删除；冻结对照基线 baseline.json
// 保留在 testdata/replay/baseline/ 供删除后行为漂移比对）。

// TurnResult 是一轮提问的回放结果。
type TurnResult struct {
	Turn           int      `json:"turn"`
	Question       string   `json:"question"`
	Status         string   `json:"status"`
	Degraded       bool     `json:"degraded,omitempty"`
	DegradedReason string   `json:"degraded_reason,omitempty"`
	RootCauseCode  string   `json:"root_cause_code,omitempty"`
	CitedTypes     []string `json:"cited_types,omitempty"`
	AnswerChars    int      `json:"answer_chars"`
	LatencyMS      int64    `json:"latency_ms"`
}

// CaseResult 是单个样例的回放结果与确定性检查结论。
type CaseResult struct {
	CaseID   string `json:"case_id"`
	Scenario string `json:"scenario"`
	Pass     bool   `json:"pass"`
	// Skipped 表示样例被跳过（如未提供该引擎协议的脚本），不计入通过率。
	Skipped     bool         `json:"skipped,omitempty"`
	Failures    []string     `json:"failures,omitempty"`
	Turns       []TurnResult `json:"turns"`
	Invocations []Invocation `json:"invocations"`
	DurationMS  int64        `json:"duration_ms"`
}

var registerGenericOnce = sync.Once{}

// engineToolSpecs 是回放用的最小只读工具集；生产路径由注册表生成（决策 3），
// 回放只验证编排行为，参数 Schema 校验在工具注册表测试覆盖。
var engineToolSpecs = []toolgateway.NativeToolSpec{
	{Name: "metrics.query", Description: "查询资源指标曲线", ParametersJSON: `{"type":"object","properties":{"namespace":{"type":"string"},"metric":{"type":"string"}}}`},
	{Name: "postgres.activity", Description: "查询 PostgreSQL 会话活动", ParametersJSON: `{"type":"object","properties":{"resource_id":{"type":"string"}}}`},
	// P1-5 定点补查工具（引擎级回放：仅验证循环机械容忍与证据引用，
	// 参数溯源/端口/定稿语义由 application 层测试覆盖）
	{Name: "postgres.session.lifecycle", Description: "session lifecycle requery", ParametersJSON: `{"type":"object"}`},
	{Name: "postgres.db_log.query", Description: "db log targeted requery", ParametersJSON: `{"type":"object"}`},
	{Name: "workload.resolve", Description: "workload resolution requery", ParametersJSON: `{"type":"object"}`},
	{Name: "trace.query", Description: "trace targeted requery", ParametersJSON: `{"type":"object"}`},
	{Name: "logs.query", Description: "application log targeted requery", ParametersJSON: `{"type":"object"}`},
	{Name: "changes.query", Description: "recent changes requery", ParametersJSON: `{"type":"object"}`},
}

// RunEngineCase 用新引擎内核执行样例：场景选择、证据预取、意图路由、
// 原生工具循环与证据跨轮复用全部走 engine 包真实逻辑。
func RunEngineCase(ctx context.Context, c *Case) (*CaseResult, error) {
	registerGenericOnce.Do(func() {
		engine.RegisterScenario(generic.New())
		engine.RegisterScenario(pglongtx.New())
		engine.RegisterScenario(hostsat.New())
		engine.RegisterScenario(rdsconn.New())
		engine.RegisterScenario(elb.New())
		engine.RegisterScenario(evs.New())
		engine.RegisterScenario(dms.New())
		engine.RegisterScenario(dcs.New())
		engine.RegisterScenario(rdsinst.New())
		engine.RegisterScenario(ecsproc.New())
		engine.RegisterScenario(obs.New())
		engine.RegisterScenario(network.New())
		engine.RegisterScenario(storage.New())
		engine.RegisterScenario(k8s.New())
	})
	started := time.Now()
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
			prefetched, prefetchErr := prefetchEngineEvidence(c, started)
			if prefetchErr != nil {
				result.Failures = append(result.Failures, fmt.Sprintf("evidence fixture invalid: %v", prefetchErr))
			}
			sessionEvidence = append(sessionEvidence, prefetched...)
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
		tr.CitedTypes = citedEvidenceTypes(out.FinalText, sessionEvidence)
		if strings.TrimSpace(out.FinalText) == "" {
			tr.Degraded = true
			tr.DegradedReason = "empty_final_answer"
		}
		result.Turns = append(result.Turns, tr)
		checkEngineTurn(result, c, i, out, tr.CitedTypes)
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
func prefetchEngineEvidence(c *Case, now time.Time) ([]engine.Evidence, error) {
	out := make([]engine.Evidence, 0, len(c.Evidence.Metrics))
	splitMetricKey := func(key string) (string, string) {
		// 夹具 key 形如 SYS.ECS/cpu_util；场景按裸指标名匹配，此处拆分为
		// namespace + metric，与生产 CES 取数结果口径一致。
		namespace, metricName := c.Alert.Namespace, key
		if idx := strings.LastIndex(key, "/"); idx >= 0 {
			namespace, metricName = key[:idx], key[idx+1:]
		}
		return namespace, metricName
	}
	metricKeys := make([]string, 0, len(c.Evidence.Metrics))
	for key := range c.Evidence.Metrics {
		metricKeys = append(metricKeys, key)
	}
	// Go map 遍历顺序随机，直接分配 ev-replay-metrics-N 会让同一夹具跨运行
	// 得到不同证据锚点。固定“告警主指标优先、伴随指标按 key 排序”，与生产
	// 主指标先采集/伴随按场景顺序采集的语义一致，也让脚本中的 evidence_id 可复现。
	sort.Slice(metricKeys, func(i, j int) bool {
		nsI, metricI := splitMetricKey(metricKeys[i])
		nsJ, metricJ := splitMetricKey(metricKeys[j])
		mainI := strings.EqualFold(nsI, c.Alert.Namespace) && strings.EqualFold(metricI, c.Alert.MetricName)
		mainJ := strings.EqualFold(nsJ, c.Alert.Namespace) && strings.EqualFold(metricJ, c.Alert.MetricName)
		if mainI != mainJ {
			return mainI
		}
		return metricKeys[i] < metricKeys[j]
	})
	for i, key := range metricKeys {
		fx := c.Evidence.Metrics[key]
		namespace, metricName := splitMetricKey(key)
		purpose := "alert_metric"
		operator := c.Alert.ConditionOperator
		threshold := c.Alert.ConditionThreshold
		if !strings.EqualFold(namespace, c.Alert.Namespace) || !strings.EqualFold(metricName, c.Alert.MetricName) {
			// 非告警主指标在回放中代表伴随资源证据。生产伴随查询会清空阈值/operator，
			// 信封 Purpose 也会标记 resource_saturation；若沿用告警阈值，高伴随峰值
			// 会被场景误当成主指标越限并劫持分类。
			purpose = "resource_saturation"
			operator = ""
			threshold = nil
		}
		series := evidence.MetricEvidence{
			Namespace: namespace, Metric: metricName, Unit: fx.Unit,
			Operator: operator,
			First:    fx.First, Peak: fx.Peak, Last: fx.Last,
			PeakAtLocal:  fx.PeakAtLocal,
			BreachPoints: fx.BreachPoints, BreachDurationSeconds: fx.BreachDurationSeconds,
			LongestBreachSeconds: fx.LongestBreachSeconds, BreachEpisodes: fx.BreachEpisodes,
		}
		series.Threshold = threshold
		evidenceID := fmt.Sprintf("ev-replay-metrics-%d", i+1)
		out = append(out, engine.Evidence{
			EvidenceID: evidenceID,
			Type:       "metrics",
			Subject:    c.Alert.ResourceID,
			Status:     "ok",
			Purpose:    purpose,
			Payload: &evidence.MetricEvidenceResult{
				Status: evidence.EvidenceStatusOK, EvidenceID: evidenceID,
				Provider: "replay", ResourceID: c.Alert.ResourceID,
				Metrics: []evidence.MetricEvidence{series},
			},
		})
	}
	// PG 会话夹具 -> postgres_activity 信封，payload 为类型化结果（场景按断言消费）。
	// v1 保留原始 sessions 兼容回放；v2 直接注入生命周期与独立维度快照，
	// 使回放覆盖生产定稿结构而不是重新走采集/裁剪内部实现。
	if c.Evidence.PostgresActivity != nil {
		activity, err := decodePostgresActivityFixture(c.Evidence.PostgresActivity, c.Alert.ResourceID)
		if err != nil {
			return nil, err
		}
		if activity != nil {
			out = append(out, engine.Evidence{
				EvidenceID: activity.EvidenceID,
				Type:       "postgres_activity",
				Subject:    c.Alert.ResourceID,
				Status:     string(activity.Status),
				Payload:    activity,
			})
			if topSQL := activity.TopSQLEvidence; topSQL != nil && topSQL.EvidenceID != "" {
				out = append(out, engine.Evidence{
					EvidenceID: topSQL.EvidenceID, Type: "postgres_top_sql", Subject: c.Alert.ResourceID,
					Status: string(topSQL.Status), Payload: topSQL,
				})
			}
			if waitEvents := activity.WaitEventEvidence; waitEvents != nil && waitEvents.EvidenceID != "" {
				out = append(out, engine.Evidence{
					EvidenceID: waitEvents.EvidenceID, Type: "postgres_wait_events", Subject: c.Alert.ResourceID,
					Status: string(waitEvents.Status), Payload: waitEvents,
				})
			}
			if dbLog := activity.DBLogEvidence; dbLog != nil && dbLog.EvidenceID != "" {
				out = append(out, engine.Evidence{
					EvidenceID: dbLog.EvidenceID, Type: "postgres_db_log", Subject: c.Alert.ResourceID,
					Status: string(dbLog.Status), Payload: dbLog,
				})
			}
			if workload := activity.WorkloadResolutionEvidence; workload != nil && workload.EvidenceID != "" {
				out = append(out, engine.Evidence{
					EvidenceID: workload.EvidenceID, Type: "workload_resolution", Subject: c.Alert.ResourceID,
					Status: string(workload.Status), Payload: workload,
				})
			}
			if appLog := activity.ApplicationLogEvidence; appLog != nil && appLog.EvidenceID != "" {
				out = append(out, engine.Evidence{
					EvidenceID: appLog.EvidenceID, Type: "application_log", Subject: c.Alert.ResourceID,
					Status: string(appLog.Status), Payload: appLog,
				})
			}
			if trace := activity.TraceEvidence; trace != nil && trace.EvidenceID != "" {
				out = append(out, engine.Evidence{
					EvidenceID: trace.EvidenceID, Type: "trace", Subject: c.Alert.ResourceID,
					Status: string(trace.Status), Payload: trace,
				})
			}
			if k8sEvents := activity.K8sWorkloadEventsEvidence; k8sEvents != nil && k8sEvents.EvidenceID != "" {
				out = append(out, engine.Evidence{
					EvidenceID: k8sEvents.EvidenceID, Type: "k8s_workload_events", Subject: c.Alert.ResourceID,
					Status: string(k8sEvents.Status), Payload: k8sEvents,
				})
			}
		}
	}
	return out, nil
}

// citedEvidenceTypes 从自由文本最终回答中识别本轮可用证据的内联引用。
// v2 没有 legacy 的结构化 evidence_references；回放系统提示词要求模型用
// (ev-...) 标注依据，因此按 evidence_id 精确 token 命中后映射回信封类型。
// 只统计 status=ok 证据：引用失败/跳过证据既不能支撑结论，也不能满足必引断言。
func citedEvidenceTypes(text string, items []engine.Evidence) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	cited := map[string]bool{}
	for _, item := range items {
		if !strings.EqualFold(strings.TrimSpace(item.Status), "ok") {
			continue
		}
		id := strings.TrimSpace(item.EvidenceID)
		typ := strings.TrimSpace(item.Type)
		if id == "" || typ == "" {
			continue
		}
		if textCitesEvidenceID(text, id) {
			cited[typ] = true
		}
	}
	types := make([]string, 0, len(cited))
	for typ := range cited {
		types = append(types, typ)
	}
	sort.Strings(types)
	return types
}

// textCitesEvidenceID 按标识符边界匹配 evidence_id，避免 ev-a-1 被 ev-a-10
// 这类前缀关系误判为已引用。证据 ID 字符集按现有 ev-uuid/回放标识口径收敛。
func textCitesEvidenceID(text, evidenceID string) bool {
	if evidenceID == "" {
		return false
	}
	start := 0
	for start <= len(text) {
		idx := strings.Index(text[start:], evidenceID)
		if idx < 0 {
			return false
		}
		idx += start
		end := idx + len(evidenceID)
		beforeOK := idx == 0 || !isEvidenceIDChar(text[idx-1])
		afterOK := end == len(text) || !isEvidenceIDChar(text[end])
		if beforeOK && afterOK {
			return true
		}
		start = idx + 1
	}
	return false
}

func isEvidenceIDChar(ch byte) bool {
	return ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_'
}

// checkEngineTurn 对引擎输出做与文本协议同语义的确定性检查：
// 禁用措辞检查直接作用于自由文本；根因码来自平台分类而非模型输出（决策 4）。
func checkEngineTurn(result *CaseResult, c *Case, turn int, out *engine.LoopOutput, citedTypes []string) {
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
	// must_cite_types 与 legacy 通道同语义：只约束最后一轮最终回答。
	// 中间追问可以是概念性解释，不强制每轮都重新引用全部证据类型。
	if turn == len(c.Turns)-1 {
		cited := make(map[string]bool, len(citedTypes))
		for _, typ := range citedTypes {
			cited[typ] = true
		}
		for _, typ := range c.Expect.MustCiteTypes {
			typ = strings.TrimSpace(typ)
			if typ != "" && !cited[typ] {
				result.Failures = append(result.Failures, prefix+"missing cited evidence type "+typ)
			}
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

// decodePostgresActivityFixture 把 YAML 友好的 map 结构转成 schema-aware 的强类型 PG payload。
func decodePostgresActivityFixture(fx *PostgresFixture, resourceID string) (*evidence.PostgresEvidenceResult, error) {
	if fx == nil {
		return nil, nil
	}
	schemaVersion := strings.TrimSpace(fx.SchemaVersion)
	if schemaVersion == "" {
		schemaVersion = evidence.PostgresEvidenceSchemaV1
	}
	out := &evidence.PostgresEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-replay-postgres-1", SchemaVersion: schemaVersion,
		Provider: "replay", InstanceID: resourceID,
	}
	switch schemaVersion {
	case evidence.PostgresEvidenceSchemaV1:
		sessions, err := decodePostgresFixtureRows[evidence.PostgresSession](fx.Sessions, "sessions")
		if err != nil {
			return nil, err
		}
		topSQL, err := decodePostgresFixtureRows[evidence.PostgresTopSQL](fx.TopSQL, "top_sql")
		if err != nil {
			return nil, err
		}
		waitEvents, err := decodePostgresFixtureRows[evidence.PostgresWaitEvent](fx.WaitEvents, "wait_events")
		if err != nil {
			return nil, err
		}
		out.Sessions = sessions
		out.TopSQL = topSQL
		out.WaitEvents = waitEvents
		out.SessionTotalCount = int32(len(sessions))
		out.OriginalCount = len(sessions)
		out.RetainedCount = len(sessions)
	case evidence.PostgresEvidenceSchemaV2:
		lifecycles, err := decodePostgresFixtureRows[evidence.PostgresSessionLifecycle](fx.SessionLifecycles, "session_lifecycles")
		if err != nil {
			return nil, err
		}
		rounds, err := decodePostgresFixtureRows[evidence.PostgresSessionRound](fx.SessionRounds, "session_rounds")
		if err != nil {
			return nil, err
		}
		out.SessionLifecycles = lifecycles
		out.SessionRounds = rounds
		out.OriginalCount = len(lifecycles)
		out.RetainedCount = len(lifecycles)
	default:
		return nil, fmt.Errorf("unsupported postgres fixture schema_version %q", schemaVersion)
	}
	if len(fx.TopSQLEvidence) > 0 {
		topSQL, err := decodePostgresFixtureObject[evidence.PostgresTopSQLEvidenceResult](fx.TopSQLEvidence, "top_sql_evidence")
		if err != nil {
			return nil, err
		}
		out.TopSQLEvidence = topSQL
	} else if len(fx.TopSQL) > 0 && schemaVersion == evidence.PostgresEvidenceSchemaV2 {
		rows, err := decodePostgresFixtureRows[evidence.PostgresTopSQL](fx.TopSQL, "top_sql")
		if err != nil {
			return nil, err
		}
		out.TopSQLEvidence = &evidence.PostgresTopSQLEvidenceResult{
			Status: evidence.EvidenceStatusOK, EvidenceID: "ev-replay-postgres-top-sql-1", SchemaVersion: evidence.PostgresTopSQLEvidenceSchemaV1,
			Provider: "replay", InstanceID: resourceID, SourceEvidenceID: out.EvidenceID, CollectionSource: "rds_history_top_sql_api",
			TotalCount: int32(len(rows)), OriginalCount: len(rows), RetainedCount: len(rows), TopSQL: rows,
		}
	}
	if len(fx.WaitEventEvidence) > 0 {
		waitEvents, err := decodePostgresFixtureObject[evidence.PostgresWaitEventEvidenceResult](fx.WaitEventEvidence, "wait_event_evidence")
		if err != nil {
			return nil, err
		}
		out.WaitEventEvidence = waitEvents
	} else if len(fx.WaitEvents) > 0 && schemaVersion == evidence.PostgresEvidenceSchemaV2 {
		rows, err := decodePostgresFixtureRows[evidence.PostgresWaitEvent](fx.WaitEvents, "wait_events")
		if err != nil {
			return nil, err
		}
		out.WaitEventEvidence = &evidence.PostgresWaitEventEvidenceResult{
			Status: evidence.EvidenceStatusOK, EvidenceID: "ev-replay-postgres-wait-events-1", SchemaVersion: evidence.PostgresWaitEventEvidenceSchemaV1,
			Provider: "replay", InstanceID: resourceID, SourceEvidenceID: out.EvidenceID, CollectionSource: "rds_history_wait_events_api",
			TotalCount: int32(len(rows)), OriginalCount: len(rows), RetainedCount: len(rows), WaitEvents: rows,
		}
	}
	if len(fx.DBLogEvidence) > 0 {
		dbLog, err := decodePostgresFixtureObject[evidence.PostgresDBLogEvidenceResult](fx.DBLogEvidence, "db_log_evidence")
		if err != nil {
			return nil, err
		}
		out.DBLogEvidence = dbLog
	}
	if len(fx.WorkloadResolutionEvidence) > 0 {
		workload, err := decodePostgresFixtureObject[evidence.WorkloadResolutionEvidenceResult](fx.WorkloadResolutionEvidence, "workload_resolution_evidence")
		if err != nil {
			return nil, err
		}
		out.WorkloadResolutionEvidence = workload
	}
	if len(fx.ApplicationLogEvidence) > 0 {
		appLog, err := decodePostgresFixtureObject[evidence.ApplicationLogEvidenceResult](fx.ApplicationLogEvidence, "application_log_evidence")
		if err != nil {
			return nil, err
		}
		out.ApplicationLogEvidence = appLog
	}
	if len(fx.TraceEvidence) > 0 {
		trace, err := decodePostgresFixtureObject[evidence.TraceEvidenceResult](fx.TraceEvidence, "trace_evidence")
		if err != nil {
			return nil, err
		}
		out.TraceEvidence = trace
	}
	if len(fx.K8sWorkloadEventsEvidence) > 0 {
		k8sEvents, err := decodePostgresFixtureObject[evidence.K8sWorkloadEventsResult](fx.K8sWorkloadEventsEvidence, "k8s_workload_events_evidence")
		if err != nil {
			return nil, err
		}
		out.K8sWorkloadEventsEvidence = k8sEvents
	}
	return out, nil
}

func decodePostgresFixtureRows[T any](raw []map[string]any, label string) ([]T, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	buf, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("encode postgres fixture %s: %w", label, err)
	}
	out := []T{}
	if err := json.Unmarshal(buf, &out); err != nil {
		return nil, fmt.Errorf("decode postgres fixture %s: %w", label, err)
	}
	return out, nil
}

func decodePostgresFixtureObject[T any](raw map[string]any, label string) (*T, error) {
	buf, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("encode postgres fixture %s: %w", label, err)
	}
	out := new(T)
	if err := json.Unmarshal(buf, out); err != nil {
		return nil, fmt.Errorf("decode postgres fixture %s: %w", label, err)
	}
	return out, nil
}
