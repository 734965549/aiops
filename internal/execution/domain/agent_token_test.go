package domain

import (
	"testing"
	"time"
)

func TestAgentTokenUsableSemantics(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	future := now.Add(24 * time.Hour)
	past := now.Add(-time.Hour)

	cases := []struct {
		name  string
		token *AgentToken
		want  bool
	}{
		{"nil token", nil, false},
		{"active unexpired", &AgentToken{Status: TokenStatusActive, ExpiresAt: future}, true},
		{"active expired", &AgentToken{Status: TokenStatusActive, ExpiresAt: past}, false},
		{"revoked even if unexpired", &AgentToken{Status: TokenStatusRevoked, ExpiresAt: future}, false},
		{"unknown status", &AgentToken{Status: "bogus", ExpiresAt: future}, false},
		{"superseded within grace", &AgentToken{Status: TokenStatusSuperseded, ExpiresAt: future, GraceExpiresAt: &future}, true},
		{"superseded grace exhausted", &AgentToken{Status: TokenStatusSuperseded, ExpiresAt: future, GraceExpiresAt: &past}, false},
		{"active ignores grace absence", &AgentToken{Status: TokenStatusActive, ExpiresAt: future}, true},
		{"hard expiry beats grace", &AgentToken{Status: TokenStatusSuperseded, ExpiresAt: past, GraceExpiresAt: &future}, false},
		{"expiry boundary exact", &AgentToken{Status: TokenStatusActive, ExpiresAt: now}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.token.Usable(now); got != tc.want {
				t.Fatalf("Usable()=%v want %v", got, tc.want)
			}
		})
	}
}
