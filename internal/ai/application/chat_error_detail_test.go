package application

import (
	"errors"
	"strings"
	"testing"
)

func TestSanitizeModelErrorDetail_RedactsCredentials(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		wantGone []string
		wantKeep []string
	}{
		{
			name:     "bearer token redacted",
			input:    `Post "https://api.example.com/v1/chat": provider responded 401 with Bearer sk-livekey123456789`,
			wantGone: []string{"sk-livekey123456789"},
		},
		{
			name:     "sk key redacted",
			input:    `unauthorized: key sk-abcdef1234567890 rejected`,
			wantGone: []string{"abcdef1234567890"},
			wantKeep: []string{"unauthorized"},
		},
		{
			name:     "api_key param redacted",
			input:    `request failed: api_key=supersecretvalue123 status 403`,
			wantGone: []string{"supersecretvalue123"},
			wantKeep: []string{"status 403"},
		},
		{
			name:     "url query stripped",
			input:    `Post "https://api.example.com/v1/chat/completions?api-version=2024&key=abc123": dial tcp: connection refused`,
			wantGone: []string{"api-version=2024"},
			wantKeep: []string{"connection refused", "api.example.com"},
		},
		{
			name:     "network error kept readable",
			input:    `model provider request failed: dial tcp 10.0.0.1:443: connectex: A connection attempt failed`,
			wantKeep: []string{"dial tcp", "connection attempt failed"},
		},
		{
			name:     "status error kept",
			input:    `model provider returned status 401`,
			wantKeep: []string{"status 401"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitizeModelErrorDetail(errors.New(tc.input))
			for _, gone := range tc.wantGone {
				if strings.Contains(got, gone) {
					t.Fatalf("expected %q to be redacted, got %q", gone, got)
				}
			}
			for _, keep := range tc.wantKeep {
				if !strings.Contains(got, keep) {
					t.Fatalf("expected %q to be kept, got %q", keep, got)
				}
			}
		})
	}
}

func TestSanitizeModelErrorDetail_LengthCap(t *testing.T) {
	long := strings.Repeat("a", 500)
	got := sanitizeModelErrorDetail(errors.New(long))
	if len([]rune(got)) > chatErrorDetailMaxRunes+1 {
		t.Fatalf("expected length cap, got %d runes", len([]rune(got)))
	}
}

func TestSanitizeModelErrorDetail_NilAndEmpty(t *testing.T) {
	if got := sanitizeModelErrorDetail(nil); got != "" {
		t.Fatalf("expected empty for nil, got %q", got)
	}
	if got := sanitizeModelErrorDetail(errors.New("")); got != "" {
		t.Fatalf("expected empty for blank, got %q", got)
	}
}

func TestDegradedChatAnswerWithDetail_ModelFailed(t *testing.T) {
	answer := degradedChatAnswerWithDetail(chatDegradedModelFailed, nil, "model provider returned status 401")
	found := false
	for _, u := range answer.Uncertainties {
		if strings.Contains(u, "模型调用失败：model provider returned status 401") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected detail in uncertainties, got %v", answer.Uncertainties)
	}
	if !answer.Degraded || answer.DegradedReason != chatDegradedModelFailed {
		t.Fatalf("degraded metadata lost: %+v", answer)
	}
}

func TestDegradedChatAnswer_NoDetailFallback(t *testing.T) {
	answer := degradedChatAnswer(chatDegradedModelFailed, nil)
	for _, u := range answer.Uncertainties {
		if strings.Contains(u, "模型调用失败：") {
			t.Fatalf("no detail expected, got %v", answer.Uncertainties)
		}
	}
}
