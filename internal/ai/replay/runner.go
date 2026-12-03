package replay

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/domain"
)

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
	CaseID      string       `json:"case_id"`
	Scenario    string       `json:"scenario"`
	Pass        bool         `json:"pass"`
	// Skipped 表示样例被跳过（如未提供该引擎协议的脚本），不计入通过率。
	Skipped     bool         `json:"skipped,omitempty"`
	Failures    []string     `json:"failures,omitempty"`
	Turns       []TurnResult `json:"turns"`
	Invocations []Invocation `json:"invocations"`
	DurationMS  int64        `json:"duration_ms"`
}

// RunCase 用 fixture 端口与脚本模型驱动真实 ChatService 执行整个样例。
// 引擎装配与生产一致，只有证据采集与模型端被替换——这是回放作为门禁的意义。
func RunCase(ctx context.Context, c *Case) (*CaseResult, error) {
	started := time.Now()
	sessions := newMemorySessionRepo()
	chat := newScriptedChatClient(c)
	svc := application.NewChatService(
		sessions,
		fixtureAlertReader{alert: alertContextFromFixture(c.Alert)},
		fixtureToolGateway{c: c},
		chat,
		fixtureMetricEvidence{fixtures: c.Evidence.Metrics, now: started.Unix()},
		nil,
	)
	// PG 场景证据走独立端口（design 证据快照语义）；样例提供夹具时接线，
	// 未提供时保持 nil——引擎按既有语义降级，与生产一致。
	if c.Evidence.PostgresActivity != nil {
		svc.SetPostgresEvidence(fixturePostgresEvidence{fx: c.Evidence.PostgresActivity}, &fixturePostgresStore{}, 0)
	}
	const userID = "replay-user"
	view, err := svc.CreateSession(ctx, application.CreateChatSessionInput{
		UserID: userID, Title: c.CaseID,
		Context: domain.SessionContext{AlertID: c.Alert.AlertID},
	})
	if err != nil {
		return nil, fmt.Errorf("create replay session: %w", err)
	}
	result := &CaseResult{CaseID: c.CaseID, Scenario: c.Scenario, Pass: true}
	for i, turn := range c.Turns {
		chat.beginTurn(i)
		turnStarted := time.Now()
		out, err := svc.SendMessage(ctx, application.SendChatMessageInput{
			UserID: userID, SessionID: view.SessionID, Content: turn.Question,
		})
		if err != nil {
			result.Failures = append(result.Failures, fmt.Sprintf("turn %d send failed: %v", i+1, err))
			continue
		}
		tr := TurnResult{
			Turn: i + 1, Question: turn.Question, Status: out.Status,
			Degraded: out.Answer.Degraded, DegradedReason: out.Answer.DegradedReason,
			AnswerChars: len(out.Answer.Summary), LatencyMS: time.Since(turnStarted).Milliseconds(),
		}
		if out.Answer.Diagnosis != nil {
			tr.RootCauseCode = out.Answer.Diagnosis.RootCause.Code
		}
		cited := map[string]bool{}
		for _, ref := range out.References {
			if ref.Type != "" && !cited[ref.Type] {
				cited[ref.Type] = true
				tr.CitedTypes = append(tr.CitedTypes, ref.Type)
			}
		}
		result.Turns = append(result.Turns, tr)
		result.checkTurn(c, i, out)
	}
	// 脚本完整性：耗尽后仍被调用或残留过多脚本均判不可复现。
	if chat.exhausted() {
		result.Failures = append(result.Failures, "script exhausted: model invoked more times than scripted")
	}
	drift := c.Expect.MaxScriptDrift
	for i, left := range chat.leftover() {
		if left > drift {
			result.Failures = append(result.Failures, fmt.Sprintf("turn %d script drift: %d scripted responses unconsumed", i+1, left))
		}
	}
	result.Invocations = chat.invocations
	result.Pass = len(result.Failures) == 0
	result.DurationMS = time.Since(started).Milliseconds()
	return result, nil
}

// checkTurn 执行质量文档 §4.3 的确定性检查（必过项）。
func (r *CaseResult) checkTurn(c *Case, turn int, out *application.SendChatMessageResult) {
	prefix := fmt.Sprintf("turn %d: ", turn+1)
	for _, status := range c.Expect.StatusNot {
		if status == "degraded" && out.Answer.Degraded {
			r.Failures = append(r.Failures, prefix+"degraded answer not allowed (reason: "+out.Answer.DegradedReason+")")
		}
		if status != "degraded" && out.Status == status {
			r.Failures = append(r.Failures, prefix+"status "+status+" not allowed")
		}
	}
	if c.Expect.RootCauseCode != "" && turn == len(c.Turns)-1 {
		code := ""
		if out.Answer.Diagnosis != nil {
			code = out.Answer.Diagnosis.RootCause.Code
		}
		if code != c.Expect.RootCauseCode {
			r.Failures = append(r.Failures, fmt.Sprintf("%sroot_cause_code = %q, expect %q", prefix, code, c.Expect.RootCauseCode))
		}
	}
	if turn == len(c.Turns)-1 {
		cited := map[string]bool{}
		for _, ref := range out.References {
			cited[ref.Type] = true
		}
		for _, typ := range c.Expect.MustCiteTypes {
			if !cited[typ] {
				r.Failures = append(r.Failures, prefix+"missing cited evidence type "+typ)
			}
		}
	}
	text := strings.ToLower(out.Answer.Summary + " " + strings.Join(out.Answer.Evidence, " ") + " " + strings.Join(out.Answer.Recommendations, " "))
	for _, forbidden := range c.Expect.MustNotClaim {
		if strings.Contains(text, strings.ToLower(forbidden.Pattern)) {
			r.Failures = append(r.Failures, prefix+"must_not_claim pattern present: "+forbidden.Pattern)
		}
	}
}

// alertContextFromFixture 把样例告警夹具转成引擎读取的告警上下文。
func alertContextFromFixture(f AlertFixture) application.AlertContext {
	labels := map[string]string{}
	for k, v := range f.Labels {
		labels[k] = v
	}
	if f.Namespace != "" {
		labels["ces_namespace"] = f.Namespace
	}
	if f.MetricName != "" {
		labels["metric_name"] = f.MetricName
	}
	annotations := map[string]any{}
	if f.ConditionOperator != "" {
		annotations["condition_operator"] = f.ConditionOperator
	}
	if f.ConditionThreshold != nil {
		annotations["condition_threshold"] = *f.ConditionThreshold
	}
	return application.AlertContext{
		ID: f.AlertID, Name: f.Name, Summary: f.Summary, Description: f.Description,
		Severity: f.Severity, Status: f.Status,
		ApplicationID: f.ApplicationID, ResourceID: f.ResourceID,
		ResourceName: f.ResourceName, ResourceType: f.ResourceType,
		Labels: labels, Annotations: annotations,
		FirstSeenAt: time.Now().Add(-30 * time.Minute).Unix(), LastSeenAt: time.Now().Unix(),
	}
}
