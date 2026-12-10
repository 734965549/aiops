package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
)

func setupRotationSvc(now time.Time) (*AgentService, *fakeAgentRepo, *fakeMediumRepo, *fakeAgentTokenRepo, *time.Time) {
	agents := newFakeAgentRepo()
	media := newFakeMediumRepo()
	media.byID["med-1"] = &domain.ExecutionMedium{MediumID: "med-1", Enabled: true}
	tokens := newFakeAgentTokenRepo()
	svc := NewAgentService(agents, media, tokens, nil)
	cur := new(time.Time)
	*cur = now
	svc.now = func() time.Time { return *cur }
	return svc, agents, media, tokens, cur
}

func registerAndGetToken(t *testing.T, svc *AgentService, tokens *fakeAgentTokenRepo) (*RegisterAgentResult, *domain.AgentToken) {
	t.Helper()
	reg, err := svc.Register(context.Background(), RegisterAgentInput{AgentID: "agent-1", MediumID: "med-1"})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	rows, err := tokens.ListByAgent(context.Background(), "agent-1")
	if err != nil || len(rows) != 1 {
		t.Fatalf("expected exactly one token row, got %d err=%v", len(rows), err)
	}
	return reg, &rows[0]
}

func TestRegisterMintsActiveTokenWithTTL(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	svc, _, _, tokens, _ := setupRotationSvc(now)
	reg, row := registerAndGetToken(t, svc, tokens)

	if row.Status != domain.TokenStatusActive {
		t.Fatalf("expected active, got %s", row.Status)
	}
	if got := row.ExpiresAt.Sub(row.IssuedAt); got != AgentTokenTTL {
		t.Fatalf("expected TTL %v, got %v", AgentTokenTTL, got)
	}
	if row.TokenHash == "" || row.TokenHash == reg.AgentToken {
		t.Fatal("token hash must be stored, never plaintext")
	}
}

func TestAuthRejectsExpiredAndRevokedTokens(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	svc, _, _, tokens, cur := setupRotationSvc(now)
	reg, row := registerAndGetToken(t, svc, tokens)

	if _, _, err := svc.AuthenticateByToken(context.Background(), reg.AgentToken); err != nil {
		t.Fatalf("fresh token should authenticate: %v", err)
	}

	// 过期：硬期限之后拒绝。
	*cur = row.ExpiresAt.Add(time.Second)
	if _, _, err := svc.AuthenticateByToken(context.Background(), reg.AgentToken); err == nil {
		t.Fatal("expired token must be rejected")
	}

	// 吊销：即使未过期也拒绝。
	*cur = now
	row.Status = domain.TokenStatusRevoked
	if err := tokens.Update(context.Background(), row); err != nil {
		t.Fatalf("revoke fixture: %v", err)
	}
	if _, _, err := svc.AuthenticateByToken(context.Background(), reg.AgentToken); err == nil {
		t.Fatal("revoked token must be rejected")
	}
}

func TestHeartbeatRotatesWithinWindow(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	svc, _, _, tokens, cur := setupRotationSvc(now)
	reg, row := registerAndGetToken(t, svc, tokens)

	// 快进进入轮换窗口（硬到期前 5 天）。
	*cur = row.ExpiresAt.Add(-5 * 24 * time.Hour)
	agent, presented, err := svc.AuthenticateByToken(context.Background(), reg.AgentToken)
	if err != nil {
		t.Fatalf("auth: %v", err)
	}
	_, rotation, err := svc.Heartbeat(context.Background(), agent.AgentID, presented, HeartbeatInput{Status: "online"})
	if err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if rotation == nil || rotation.RotatedToken == "" {
		t.Fatal("expected rotation within window")
	}
	if rotation.RotatedToken == reg.AgentToken {
		t.Fatal("rotated token must differ from original")
	}

	// 旧凭证：superseded+宽限+replaced_by 链。
	rows, _ := tokens.ListByAgent(context.Background(), "agent-1")
	if len(rows) != 2 {
		t.Fatalf("expected 2 token rows, got %d", len(rows))
	}
	var oldRow, newRow *domain.AgentToken
	for i := range rows {
		if rows[i].TokenRefID == row.TokenRefID {
			oldRow = &rows[i]
		} else {
			newRow = &rows[i]
		}
	}
	if oldRow == nil || newRow == nil {
		t.Fatal("rotation chain rows missing")
	}
	if oldRow.Status != domain.TokenStatusSuperseded || oldRow.GraceExpiresAt == nil {
		t.Fatalf("old token should be superseded with grace, got %s", oldRow.Status)
	}
	if oldRow.ReplacedBy != newRow.TokenRefID {
		t.Fatal("replaced_by chain broken")
	}

	// 宽限内旧凭证仍可用；新凭证也可用。
	if _, _, err := svc.AuthenticateByToken(context.Background(), reg.AgentToken); err != nil {
		t.Fatalf("old token should authenticate within grace: %v", err)
	}
	if _, _, err := svc.AuthenticateByToken(context.Background(), rotation.RotatedToken); err != nil {
		t.Fatalf("new token should authenticate: %v", err)
	}

	// 宽限用尽后旧凭证拒绝。
	*cur = oldRow.GraceExpiresAt.Add(time.Second)
	if _, _, err := svc.AuthenticateByToken(context.Background(), reg.AgentToken); err == nil {
		t.Fatal("old token must be rejected after grace")
	}
	if _, _, err := svc.AuthenticateByToken(context.Background(), rotation.RotatedToken); err != nil {
		t.Fatalf("new token must survive old token grace end: %v", err)
	}
}

func TestHeartbeatOutsideWindowDoesNotRotate(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	svc, _, _, _, _ := setupRotationSvc(now)
	reg, err := svc.Register(context.Background(), RegisterAgentInput{AgentID: "agent-1", MediumID: "med-1"})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	agent, presented, err := svc.AuthenticateByToken(context.Background(), reg.AgentToken)
	if err != nil {
		t.Fatalf("auth: %v", err)
	}
	// 刚签发（30d 有效期，远离 7d 窗口）——不应轮换。
	_, rotation, err := svc.Heartbeat(context.Background(), agent.AgentID, presented, HeartbeatInput{Status: "online"})
	if err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if rotation != nil {
		t.Fatal("no rotation expected outside window")
	}
}

func TestRemintThrottlePreventsChurn(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	svc, _, _, tokens, cur := setupRotationSvc(now)
	reg, row := registerAndGetToken(t, svc, tokens)

	// 进入窗口触发首次轮换。
	*cur = row.ExpiresAt.Add(-5 * 24 * time.Hour)
	agent, presented, _ := svc.AuthenticateByToken(context.Background(), reg.AgentToken)
	_, rotation1, err := svc.Heartbeat(context.Background(), agent.AgentID, presented, HeartbeatInput{Status: "online"})
	if err != nil || rotation1 == nil {
		t.Fatalf("first rotation expected: %v", err)
	}

	// agent 未切换（持久化失败场景）——15s 后用旧凭证再心跳：节流下不得再铸币。
	*cur = cur.Add(15 * time.Second)
	agent2, presented2, err := svc.AuthenticateByToken(context.Background(), reg.AgentToken)
	if err != nil {
		t.Fatalf("old token still valid in grace: %v", err)
	}
	_, rotation2, err := svc.Heartbeat(context.Background(), agent2.AgentID, presented2, HeartbeatInput{Status: "online"})
	if err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if rotation2 != nil {
		t.Fatal("throttle must prevent immediate re-mint")
	}

	// 节流窗口（1h）过后——重铸恢复投递；此前未投递的后继被吊销（rotation_cleanup）。
	*cur = cur.Add(AgentTokenRemintThrottle + time.Minute)
	agent3, presented3, err := svc.AuthenticateByToken(context.Background(), reg.AgentToken)
	if err != nil {
		t.Fatalf("auth: %v", err)
	}
	_, rotation3, err := svc.Heartbeat(context.Background(), agent3.AgentID, presented3, HeartbeatInput{Status: "online"})
	if err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if rotation3 == nil {
		t.Fatal("re-mint expected after throttle window")
	}
	if rotation3.RotatedToken == rotation1.RotatedToken {
		t.Fatal("re-minted token must differ")
	}
	rows, _ := tokens.ListByAgent(context.Background(), "agent-1")
	cleanupFound := false
	for i := range rows {
		if rows[i].RevokeReason == "rotation_cleanup" {
			cleanupFound = true
		}
	}
	if !cleanupFound {
		t.Fatal("undelivered predecessor must be revoked with rotation_cleanup")
	}
}
