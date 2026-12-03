package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
)

const (
	validEvidenceID   = "ev-11111111-1111-1111-1111-111111111111"
	failedEvidenceID  = "ev-22222222-2222-2222-2222-222222222222"
	unknownEvidenceID = "ev-99999999-9999-9999-9999-999999999999"
)

// withEvidenceEnvelopes 按生产 wiring 从场景字段同步信封集合：
// 校验器只认信封后，测试夹具必须与生产点同样登记信封。
func withEvidenceEnvelopes(data *chatContextData) *chatContextData {
	for _, env := range envelopesFromMetricEvidence(data.Evidence) {
		appendEvidenceEnvelope(data, env)
	}
	for _, env := range envelopesFromMetricEvidence(data.ResourceEvidence) {
		appendEvidenceEnvelope(data, env)
	}
	for _, env := range envelopesFromPostgresEvidence(data.Postgres) {
		appendEvidenceEnvelope(data, env)
	}
	// 观测类证据与 appendToolResult 同口径登记信封。
	for _, obs := range data.Observations {
		if obs.EvidenceID == "" {
			continue
		}
		subject, _ := obs.Data["resource_id"].(string)
		envType := obs.ToolCode
		if spec, ok := lookupChatTool(obs.ToolCode); ok && spec.EvidenceType != "" {
			envType = spec.EvidenceType
		}
		if envType == "" {
			envType = "observation"
		}
		appendEvidenceEnvelope(data, EvidenceEnvelope{EvidenceID: obs.EvidenceID, Type: envType, Status: obs.Status, Subject: subject})
	}
	return data
}

func validationTestData() *chatContextData {
	return withEvidenceEnvelopes(&chatContextData{
		Evidence: &MetricEvidenceResult{
			Status: EvidenceStatusOK, EvidenceID: validEvidenceID,
			Metrics: []MetricEvidence{{Metric: "cpu_util", EvidenceID: validEvidenceID}},
		},
		Postgres: &PostgresEvidenceResult{Status: EvidenceStatusError, EvidenceID: failedEvidenceID},
	})
}

func TestValidateAnswerRedactsUnknownCitation(t *testing.T) {
	answer := &ChatAnswer{
		Summary:         "根据 " + unknownEvidenceID + " 显示 CPU 超标",
		Evidence:        []string{"observability evidence " + validEvidenceID},
		Impact:          []string{},
		Recommendations: []string{"建议扩容，参考 " + unknownEvidenceID},
		Uncertainties:   []string{},
	}
	result := validateAnswerReferences(answer, validationTestData())
	if !result.failed() {
		t.Fatal("expected validation failure")
	}
	if strings.Contains(answer.Summary, unknownEvidenceID) {
		t.Fatalf("unknown citation not redacted: %q", answer.Summary)
	}
	if !hasRedactedCitation(answer.Summary) {
		t.Fatalf("redaction placeholder missing: %q", answer.Summary)
	}
	if strings.Contains(answer.Recommendations[0], unknownEvidenceID) {
		t.Fatalf("recommendation citation not redacted: %q", answer.Recommendations[0])
	}
	// 有效引用必须保留。
	if answer.Evidence[0] != "observability evidence "+validEvidenceID {
		t.Fatalf("valid citation must be preserved: %+v", answer.Evidence)
	}
	// 校验说明进入 uncertainties。
	found := false
	for _, line := range answer.Uncertainties {
		if strings.Contains(line, "未通过服务端校验") {
			found = true
		}
	}
	if !found {
		t.Fatalf("validation note missing: %+v", answer.Uncertainties)
	}
	if len(result.UnknownIDs) != 1 || result.UnknownIDs[0] != unknownEvidenceID {
		t.Fatalf("unknown ids wrong: %+v", result.UnknownIDs)
	}
}

func TestValidateAnswerDropsEvidenceLineWithInvalidCitation(t *testing.T) {
	answer := &ChatAnswer{
		Evidence: []string{
			"observability evidence " + validEvidenceID,
			"observability evidence " + failedEvidenceID,
		},
		Impact: []string{}, Recommendations: []string{}, Uncertainties: []string{},
	}
	result := validateAnswerReferences(answer, validationTestData())
	if len(answer.Evidence) != 1 || answer.Evidence[0] != "observability evidence "+validEvidenceID {
		t.Fatalf("invalid evidence line must be dropped: %+v", answer.Evidence)
	}
	if len(result.FailedIDs) != 1 || result.FailedIDs[0] != failedEvidenceID {
		t.Fatalf("failed ids wrong: %+v", result.FailedIDs)
	}
}

func TestValidateAnswerCleanOutputUntouched(t *testing.T) {
	answer := &ChatAnswer{
		Summary:         "根据 " + validEvidenceID + " 显示 CPU 超标",
		Evidence:        []string{"observability evidence " + validEvidenceID},
		Impact:          []string{"无"},
		Recommendations: []string{"扩容"},
		Uncertainties:   []string{},
	}
	result := validateAnswerReferences(answer, validationTestData())
	if result.failed() {
		t.Fatalf("clean answer must not fail validation: %+v", result.Violations)
	}
	if answer.Summary != "根据 "+validEvidenceID+" 显示 CPU 超标" {
		t.Fatalf("clean summary mutated: %q", answer.Summary)
	}
	if len(answer.Uncertainties) != 0 {
		t.Fatalf("clean answer must not gain notes: %+v", answer.Uncertainties)
	}
}

func TestValidateAnswerNilAndEmptySafe(t *testing.T) {
	if validateAnswerReferences(nil, nil).failed() {
		t.Fatal("nil answer must not fail")
	}
	answer := &ChatAnswer{Summary: "没有任何引用"}
	if validateAnswerReferences(answer, nil).failed() {
		t.Fatal("citation-free answer must not fail")
	}
	// 无证据运行时任何 ev- 引用都是未知引用。
	answer.Summary = "参考 " + validEvidenceID
	if !validateAnswerReferences(answer, nil).failed() {
		t.Fatal("citation without run evidence must fail")
	}
}

func TestSendMessageScrubsFabricatedCitationAndAudits(t *testing.T) {
	svc, repo, _, chat, audit, _ := newChatTestService(t)
	// 模型编造一个不存在于本次运行的证据 ID。
	chat.content = `{"summary":"根据 ev-99999999-9999-9999-9999-999999999999 显示 CPU 超标","evidence":[],"impact":[],"recommendations":[],"risk_level":"low","uncertainties":[]}`
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "CPU 为什么高",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if strings.Contains(result.Answer.Summary, "ev-99999999") {
		t.Fatalf("fabricated citation must not be displayed: %q", result.Answer.Summary)
	}
	if !hasRedactedCitation(result.Answer.Summary) {
		t.Fatalf("redaction placeholder missing: %q", result.Answer.Summary)
	}
	foundAudit := false
	for _, record := range audit.rows {
		if record.Action == AuditAnswerValidation {
			foundAudit = true
			if count, _ := record.Payload["violation_count"].(int); count != 1 {
				t.Fatalf("unexpected violation count: %+v", record.Payload)
			}
			if text, _ := record.Payload["summary"].(string); strings.Contains(text, "根据") {
				t.Fatalf("audit must not contain original text: %+v", record.Payload)
			}
		}
	}
	if !foundAudit {
		t.Fatalf("validation audit missing: %+v", audit.rows)
	}
}

func TestSendMessageCleanCitationNoValidationAudit(t *testing.T) {
	svc, repo, _, chat, audit, _ := newChatTestService(t)
	// 模型引用本轮真实证据 ID（ev-1 来自 newChatTestService 种子）。
	chat.content = `{"summary":"根据 ev-1 显示 CPU 超标","evidence":[],"impact":[],"recommendations":[],"risk_level":"low","uncertainties":[]}`
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})

	if _, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "CPU 为什么高",
	}); err != nil {
		t.Fatalf("send message: %v", err)
	}
	for _, record := range audit.rows {
		if record.Action == AuditAnswerValidation {
			t.Fatalf("clean answer must not write validation audit: %+v", record.Payload)
		}
	}
}

func TestSendMessageRetriesInvalidCitationOnceAndUsesCleanRetry(t *testing.T) {
	svc, repo, _, chat, audit, _ := newChatTestService(t)
	chat.script = []string{
		`{"summary":"根据 ev-99999999-9999-9999-9999-999999999999 显示 CPU 超标","evidence":[],"impact":[],"recommendations":["扩容"],"risk_level":"low","uncertainties":[]}`,
		chatAnswerJSON("重试后的结论"),
	}
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "CPU 为什么高",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if result.Answer.Summary != "重试后的结论" {
		t.Fatalf("retry answer must replace invalid first answer: %+v", result.Answer)
	}
	if chat.calls != 2 {
		t.Fatalf("validation retry must call model exactly once more, got %d", chat.calls)
	}
	if !strings.Contains(chat.user, "validation_feedback") || !strings.Contains(chat.user, unknownEvidenceID) {
		t.Fatalf("retry prompt must carry structured validation feedback: %s", chat.user)
	}
	if strings.Contains(chat.user, "显示 CPU 超标") {
		t.Fatalf("retry prompt must not replay the invalid first answer: %s", chat.user)
	}
	foundAudit := false
	for _, record := range audit.rows {
		if record.Action == AuditAnswerValidation && record.Payload["retry_outcome"] == chatValidationRetryPassed {
			foundAudit = true
		}
		if record.Action == AuditChatMessage && record.Payload["validation_retry"] != chatValidationRetryPassed {
			t.Fatalf("chat audit missing retry outcome: %+v", record.Payload)
		}
	}
	if !foundAudit {
		t.Fatalf("answer validation retry audit missing: %+v", audit.rows)
	}
}

func TestSendMessageFallsBackToScrubbedAnswerWhenRetryStillInvalid(t *testing.T) {
	svc, repo, _, chat, audit, _ := newChatTestService(t)
	chat.script = []string{
		`{"summary":"根据 ev-99999999-9999-9999-9999-999999999999 显示 CPU 超标","evidence":[],"impact":[],"recommendations":["扩容"],"risk_level":"low","uncertainties":[]}`,
		`{"summary":"仍然引用 ev-99999999-9999-9999-9999-999999999999","evidence":[],"impact":[],"recommendations":["重试扩容"],"risk_level":"low","uncertainties":[]}`,
	}
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "CPU 为什么高",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if strings.Contains(result.Answer.Summary, unknownEvidenceID) || !hasRedactedCitation(result.Answer.Summary) {
		t.Fatalf("failed retry must fall back to scrubbed first answer: %+v", result.Answer)
	}
	if chat.calls != 2 {
		t.Fatalf("only one validation retry is allowed, got %d calls", chat.calls)
	}
	foundFailedAudit := false
	for _, record := range audit.rows {
		if record.Action == AuditAnswerValidation && record.Payload["retry_outcome"] == chatValidationRetryFailed {
			foundFailedAudit = true
		}
	}
	if !foundFailedAudit {
		t.Fatalf("failed retry audit missing: %+v", audit.rows)
	}
}
