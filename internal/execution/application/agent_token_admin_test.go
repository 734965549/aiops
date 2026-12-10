package application

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
)

func TestListAgentTokensNeverLeaksHash(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	svc, _, _, _, _ := setupRotationSvc(now)
	reg, err := svc.Register(context.Background(), RegisterAgentInput{AgentID: "agent-1", MediumID: "med-1"})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	out, err := svc.ListAgentTokens(context.Background(), "agent-1")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("expected 1 token, got %d", len(out))
	}
	dto := out[0]
	if dto.Status != string(domain.TokenStatusActive) || dto.TokenRefID == "" {
		t.Fatalf("unexpected dto: %+v", dto)
	}
	// DTO 类型结构上无 hash 字段——同时断言序列化面不含哈希值碎片。
	if strings.Contains(dto.TokenRefID, hashAgentToken(reg.AgentToken)[:8]) {
		t.Fatal("token ref must not embed hash material")
	}
	if dto.ExpiresAt-dto.IssuedAt != int64(AgentTokenTTL/time.Second) {
		t.Fatal("expiry semantics drifted")
	}
}

func TestRevokeAgentTokenSemantics(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	svc, _, _, tokens, _ := setupRotationSvc(now)
	reg, row := registerAndGetToken(t, svc, tokens)

	// 不存在 token → NotFound。
	if _, err := svc.RevokeAgentToken(context.Background(), "agent-1", "agtok-bogus", "test", "u-1"); err == nil {
		t.Fatal("unknown token ref must be rejected")
	}

	// 吊销成功：状态/reason/时间戳齐全，remaining=0（唯一 token）。
	res, err := svc.RevokeAgentToken(context.Background(), "agent-1", row.TokenRefID, "suspected compromise", "u-1")
	if err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if res.Status != string(domain.TokenStatusRevoked) || res.RemainingActive != 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if _, _, err := svc.AuthenticateByToken(context.Background(), reg.AgentToken); err == nil {
		t.Fatal("revoked token must not authenticate")
	}
	stored, _ := tokens.GetByTokenHash(context.Background(), hashAgentToken(reg.AgentToken))
	if stored.RevokeReason != "suspected compromise" || stored.RevokedAt == nil {
		t.Fatalf("revoke material incomplete: %+v", stored)
	}

	// 幂等：重复吊销返回成功而非错误。
	res2, err := svc.RevokeAgentToken(context.Background(), "agent-1", row.TokenRefID, "retry", "u-1")
	if err != nil {
		t.Fatalf("idempotent re-revoke: %v", err)
	}
	if res2.Status != string(domain.TokenStatusRevoked) {
		t.Fatal("idempotent result drifted")
	}
	// 幂等路径不覆盖原始 reason。
	stored2, _ := tokens.GetByTokenHash(context.Background(), hashAgentToken(reg.AgentToken))
	if stored2.RevokeReason != "suspected compromise" {
		t.Fatal("idempotent re-revoke must not overwrite original reason")
	}
}

func TestRevokeAgentTokenRemainingCount(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	svc, _, _, tokens, cur := setupRotationSvc(now)
	reg, row := registerAndGetToken(t, svc, tokens)

	// 触发轮换制造第二个 active token。
	*cur = row.ExpiresAt.Add(-5 * 24 * time.Hour)
	agent, presented, _ := svc.AuthenticateByToken(context.Background(), reg.AgentToken)
	_, rotation, err := svc.Heartbeat(context.Background(), agent.AgentID, presented, HeartbeatInput{Status: "online"})
	if err != nil || rotation == nil {
		t.Fatalf("rotation fixture: %v", err)
	}
	_ = rotation

	// 吊销旧 token（已 superseded）——remaining 只数其他 active=1。
	res, err := svc.RevokeAgentToken(context.Background(), "agent-1", row.TokenRefID, "", "u-1")
	if err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if res.RemainingActive != 1 {
		t.Fatalf("expected 1 remaining active, got %d", res.RemainingActive)
	}
	// 空 reason 落 manual_revoke 默认。
	stored, _ := tokens.GetByTokenHash(context.Background(), hashAgentToken(reg.AgentToken))
	if stored.RevokeReason != "manual_revoke" {
		t.Fatalf("default reason expected, got %q", stored.RevokeReason)
	}
}
