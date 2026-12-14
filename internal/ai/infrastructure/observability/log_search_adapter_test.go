package observability

import (
	"context"
	"errors"
	"strings"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeLogsSearcher struct {
	result *obsapp.LogSearchResult
	err    error
	gotQ   obsdomain.LogQuery
}

func (f *fakeLogsSearcher) SearchLogs(_ context.Context, _ obsapp.Actor, q obsdomain.LogQuery) (*obsapp.LogSearchResult, error) {
	f.gotQ = q
	return f.result, f.err
}

func logSearchAdapterFixture() (*fakeLogsSearcher, *LogSearchAdapter) {
	searcher := &fakeLogsSearcher{result: &obsapp.LogSearchResult{
		EvidenceID: "ev-1",
		Entries: []obsdomain.LogEntry{
			{Timestamp: 100, Level: "ERROR", Service: "payment", Message: "db connection timeout", TraceID: "tr-1"},
		},
	}}
	adapter := NewLogSearchAdapter(
		searcher,
		&fakeAccountResolver{snapshot: &obsdomain.AccountSnapshot{AccountID: "acc-1", OwnerTeam: "sre"}},
		&fakeAccountAccess{},
		0,
	)
	return searcher, adapter
}

func TestLogSearchOKWithWindowAndTruncation(t *testing.T) {
	searcher, adapter := logSearchAdapterFixture()
	longMessage := strings.Repeat("x", 250)
	searcher.result.Entries[0].Message = longMessage

	out, err := adapter.Search(context.Background(), "u-1", aiapp.LogSearchQuery{
		AccountID: "acc-1", Service: "payment", Minutes: 30, Limit: 10, MinSeverity: "ERROR",
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != aiapp.EvidenceStatusOK || len(out.Entries) != 1 {
		t.Fatalf("out = %+v", out)
	}
	entry := out.Entries[0]
	if !entry.Truncated || len([]rune(entry.Message)) != 201 {
		t.Fatalf("message must truncate to 200+ellipsis: %d runes", len([]rune(entry.Message)))
	}
	if out.EvidenceID != "ev-1" {
		t.Fatalf("evidence passthrough: %+v", out)
	}
	// 窗口 = now-30min..now，分钟换算正确。
	windowSeconds := searcher.gotQ.To - searcher.gotQ.From
	if windowSeconds != 30*60 {
		t.Fatalf("window = %d seconds, want 1800", windowSeconds)
	}
	if searcher.gotQ.Service != "payment" || searcher.gotQ.MinSeverity != "ERROR" {
		t.Fatalf("query passthrough: %+v", searcher.gotQ)
	}
}

func TestLogSearchScopeDeniedAndAgency(t *testing.T) {
	searcher := &fakeLogsSearcher{result: &obsapp.LogSearchResult{}}
	adapter := NewLogSearchAdapter(
		searcher,
		&fakeAccountResolver{snapshot: &obsdomain.AccountSnapshot{AccountID: "acc-1"}},
		&fakeAccountAccess{err: apperr.New(apperr.CodePermissionDenied, "denied")},
		0,
	)
	out, err := adapter.Search(context.Background(), "u-1", aiapp.LogSearchQuery{AccountID: "acc-1"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != aiapp.EvidenceStatusPermissionDenied {
		t.Fatalf("scope denied: %+v", out)
	}
	// agency 账号不支持。
	adapter = NewLogSearchAdapter(
		searcher,
		&fakeAccountResolver{snapshot: &obsdomain.AccountSnapshot{AccountID: "acc-1", AuthType: "agency"}},
		&fakeAccountAccess{},
		0,
	)
	out, _ = adapter.Search(context.Background(), "u-1", aiapp.LogSearchQuery{AccountID: "acc-1"})
	if out.Status != aiapp.EvidenceStatusUnsupported {
		t.Fatalf("agency unsupported: %+v", out)
	}
}

func TestLogSearchNoAccountAndError(t *testing.T) {
	_, adapter := logSearchAdapterFixture()
	out, _ := adapter.Search(context.Background(), "u-1", aiapp.LogSearchQuery{})
	if out.Status != aiapp.EvidenceStatusSkipped || out.Reason != "no_account" {
		t.Fatalf("no account: %+v", out)
	}
	// provider 错误降级。
	searcher := &fakeLogsSearcher{err: errors.New("lts down")}
	adapter2 := NewLogSearchAdapter(searcher,
		&fakeAccountResolver{snapshot: &obsdomain.AccountSnapshot{AccountID: "acc-1"}}, &fakeAccountAccess{}, 0)
	out, err := adapter2.Search(context.Background(), "u-1", aiapp.LogSearchQuery{AccountID: "acc-1"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != aiapp.EvidenceStatusError {
		t.Fatalf("provider error mapping: %+v", out)
	}
}

func TestLogSearchUnavailable(t *testing.T) {
	adapter := NewLogSearchAdapter(nil, nil, nil, 0)
	if _, err := adapter.Search(context.Background(), "u-1", aiapp.LogSearchQuery{AccountID: "x"}); err == nil {
		t.Fatal("nil searcher must be unavailable error")
	}
}
