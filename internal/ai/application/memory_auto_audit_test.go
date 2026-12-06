package application

import (
	"context"
	"testing"
)

// W3b：自动 valid/invalid 引起的记忆变化写 memory_review 审计，
// actor 为反馈用户；action 字段区分自动流转类型。
func TestMemoryAutoCreateWritesAudit(t *testing.T) {
	repo := &fakeMemoryRepo{}
	audit := &capturingAIAudit{}
	svc := NewMemoryService(repo, &fakeAnalyzeAlertReader{alert: &AlertContext{
		ID: "a1", Name: "HighCPU", Labels: map[string]string{"metric_name": "cpu_util", "instance_id": "i-1"},
	}})
	svc.SetAudit(audit)

	if err := svc.RecordValidFeedback(context.Background(), memoryTestSession(), memoryTestAssistantMessage("m-1", "CPU 持续升高")); err != nil {
		t.Fatalf("record valid: %v", err)
	}
	if len(audit.rows) != 1 {
		t.Fatalf("expected one audit row, got %d", len(audit.rows))
	}
	row := audit.rows[0]
	if row.Action != AuditMemoryReview || row.UserID != "u-1" {
		t.Fatalf("unexpected audit: %+v", row)
	}
	if row.Payload["action"] != "auto_create" || row.Payload["message_id"] != "m-1" {
		t.Fatalf("unexpected payload: %+v", row.Payload)
	}
	if row.Payload["alert_signature"] == nil || row.Payload["alert_signature"] == "" {
		t.Fatalf("signature missing in payload: %+v", row.Payload)
	}

	// 幂等重放不再写审计（案例未新建）。
	if err := svc.RecordValidFeedback(context.Background(), memoryTestSession(), memoryTestAssistantMessage("m-1", "CPU 持续升高")); err != nil {
		t.Fatalf("repeat: %v", err)
	}
	if len(audit.rows) != 1 {
		t.Fatalf("idempotent replay must not audit again, got %d rows", len(audit.rows))
	}
}

func TestMemoryAutoInvalidWritesAudit(t *testing.T) {
	repo := &fakeMemoryRepo{}
	audit := &capturingAIAudit{}
	svc := NewMemoryService(repo, nil)
	svc.SetAudit(audit)
	session := memoryTestSession()
	message := memoryTestAssistantMessage("m-1", "CPU 持续升高")

	_ = svc.RecordValidFeedback(context.Background(), session, message)
	audit.rows = nil // 只关注 invalid 流转审计
	if err := svc.RecordInvalidFeedback(context.Background(), session, message); err != nil {
		t.Fatalf("record invalid: %v", err)
	}
	if len(audit.rows) != 1 {
		t.Fatalf("expected one audit row, got %d", len(audit.rows))
	}
	row := audit.rows[0]
	if row.Payload["action"] != "auto_invalid_feedback" {
		t.Fatalf("unexpected payload: %+v", row.Payload)
	}
	if _, ok := row.Payload["quality_score"]; !ok {
		t.Fatalf("quality_score missing: %+v", row.Payload)
	}
	if row.Payload["status"] == nil {
		t.Fatalf("status missing: %+v", row.Payload)
	}
}

// 未注入审计器时自动流转不报错（记忆是降级链路，审计缺失不阻断）。
func TestMemoryAutoTransitionWithoutAuditRecorder(t *testing.T) {
	repo := &fakeMemoryRepo{}
	svc := NewMemoryService(repo, nil) // 不 SetAudit
	session := memoryTestSession()
	message := memoryTestAssistantMessage("m-1", "CPU 持续升高")
	if err := svc.RecordValidFeedback(context.Background(), session, message); err != nil {
		t.Fatalf("valid without audit recorder must not fail: %v", err)
	}
	if err := svc.RecordInvalidFeedback(context.Background(), session, message); err != nil {
		t.Fatalf("invalid without audit recorder must not fail: %v", err)
	}
}
