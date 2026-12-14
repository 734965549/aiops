package zabbix

import (
	"context"
	"errors"
	"testing"

	alertapp "github.com/734965549/aiops/internal/alert/application"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeEventGetter struct {
	events     []Event
	err        error
	gotFrom    int64
	gotTill    int64
	gotLimit   int
	callCount  int
	lastBaseURL string
	lastToken   string
}

func (f *fakeEventGetter) GetTriggerEvents(_ context.Context, timeFrom, timeTill int64, limit int) ([]Event, error) {
	f.gotFrom, f.gotTill, f.gotLimit = timeFrom, timeTill, limit
	f.callCount++
	if f.err != nil {
		return nil, f.err
	}
	return f.events, nil
}

type fakeCredentialRepo struct {
	ref *integdomain.CredentialRef
	err error
}

func (f *fakeCredentialRepo) GetByAccountID(_ context.Context, _ string) (*integdomain.CredentialRef, error) {
	return f.ref, f.err
}

func (f *fakeCredentialRepo) Create(_ context.Context, _ *integdomain.CredentialRef) error {
	return errors.New("not implemented")
}

func (f *fakeCredentialRepo) Update(_ context.Context, _ *integdomain.CredentialRef) error {
	return errors.New("not implemented")
}

func (f *fakeCredentialRepo) DeleteByAccountID(_ context.Context, _ string) error {
	return errors.New("not implemented")
}

type fakeVault struct {
	material integdomain.CredentialMaterial
	err      error
}

func (f *fakeVault) Encrypt(material integdomain.CredentialMaterial) ([]byte, string, error) {
	return nil, "", errors.New("not implemented")
}

func (f *fakeVault) Decrypt(_ []byte) (integdomain.CredentialMaterial, error) {
	return f.material, f.err
}

func (f *fakeVault) Fingerprint(_ integdomain.CredentialMaterial) string { return "fake" }

func newResolverWith(material integdomain.CredentialMaterial) *EndpointResolver {
	return NewEndpointResolver(
		&fakeCredentialRepo{ref: &integdomain.CredentialRef{Ciphertext: []byte("x")}},
		&fakeVault{material: material},
	)
}

func TestEndpointResolver_Resolve(t *testing.T) {
	r := newResolverWith(map[string]string{"base_url": "http://zbx.local", "api_token": "tok-1"})
	baseURL, token, err := r.Resolve(context.Background(), "acc-1")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if baseURL != "http://zbx.local" || token != "tok-1" {
		t.Fatalf("unexpected endpoint: %q %q", baseURL, token)
	}
}

func TestEndpointResolver_MissingMaterialFails(t *testing.T) {
	for _, material := range []integdomain.CredentialMaterial{
		{"api_token": "tok"},
		{"base_url": "http://x"},
		{},
	} {
		r := newResolverWith(material)
		_, _, err := r.Resolve(context.Background(), "acc-1")
		if err == nil || apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
			t.Fatalf("incomplete material must fail-closed: %v (material=%v)", err, material)
		}
	}
}

func TestPullAdapter_WindowFromCursor(t *testing.T) {
	getter := &fakeEventGetter{events: []Event{}}
	adapter := NewPullAdapter(newResolverWith(map[string]string{"base_url": "http://x", "api_token": "t"}),
		func(_, _ string) eventGetter { return getter })

	out, err := adapter.PullAlarms(context.Background(), alertapp.AlertPullRequest{
		AccountID: "acc-1", Cursors: map[string]int64{"zabbix/": 5000}, RoundCutoff: 6000,
	})
	if err != nil {
		t.Fatalf("pull: %v", err)
	}
	if getter.gotFrom != 5000 || getter.gotTill != 6000 {
		t.Fatalf("window mismatch: from=%d till=%d", getter.gotFrom, getter.gotTill)
	}
	if len(out.Scopes) != 1 || !out.Scopes[0].Complete || out.Scopes[0].WindowEnd != 6000 {
		t.Fatalf("scope mismatch: %+v", out.Scopes)
	}
}

func TestPullAdapter_InitialLookback(t *testing.T) {
	getter := &fakeEventGetter{}
	adapter := NewPullAdapter(newResolverWith(map[string]string{"base_url": "http://x", "api_token": "t"}),
		func(_, _ string) eventGetter { return getter })

	_, err := adapter.PullAlarms(context.Background(), alertapp.AlertPullRequest{
		AccountID: "acc-1", Cursors: map[string]int64{}, RoundCutoff: 10000,
	})
	if err != nil {
		t.Fatalf("pull: %v", err)
	}
	if getter.gotFrom != 10000-initialLookbackSeconds {
		t.Fatalf("initial window must look back %d s, got from=%d", initialLookbackSeconds, getter.gotFrom)
	}
}

func TestPullAdapter_EventConversion(t *testing.T) {
	getter := &fakeEventGetter{events: []Event{
		{EventID: "101", ObjectID: "trig-9", Clock: "5900", Value: "1", Name: "CPU high", Severity: "4",
			Hosts: []struct {
				HostID string `json:"hostid"`
				Name   string `json:"name"`
			}{{HostID: "h-1", Name: "web-01"}}},
		{EventID: "102", ObjectID: "trig-9", Clock: "5950", Value: "0", Name: "CPU high", Severity: "4"},
		{EventID: "", Clock: "5960", Value: "1", Name: "malformed"}, // 无 eventid 剔除
	}}
	adapter := NewPullAdapter(newResolverWith(map[string]string{"base_url": "http://x", "api_token": "t"}),
		func(_, _ string) eventGetter { return getter })

	out, err := adapter.PullAlarms(context.Background(), alertapp.AlertPullRequest{
		AccountID: "acc-1", Cursors: map[string]int64{"zabbix/": 5000}, RoundCutoff: 6000,
	})
	if err != nil {
		t.Fatalf("pull: %v", err)
	}
	records := out.Scopes[0].Records
	if len(records) != 2 {
		t.Fatalf("expected 2 valid records, got %d", len(records))
	}
	problem := records[0]
	if problem.Status != "alarm" || problem.Level != "4" || problem.RecordID != "101" {
		t.Fatalf("problem conversion mismatch: %+v", problem)
	}
	if problem.ResourceName != "web-01" || problem.ResourceType != "host" {
		t.Fatalf("host dimensions mismatch: %+v", problem)
	}
	if problem.Dimensions["zabbix_trigger_id"] != "trig-9" {
		t.Fatalf("trigger id missing: %+v", problem.Dimensions)
	}
	if problem.FirstSeenAt == nil {
		t.Fatal("problem must carry first-seen time")
	}
	recovered := records[1]
	if recovered.Status != "ok" || recovered.RecoveredAt == nil {
		t.Fatalf("recovery conversion mismatch: %+v", recovered)
	}
}

func TestPullAdapter_TruncationAdvancesCursorToLastEvent(t *testing.T) {
	events := make([]Event, roundEventLimit)
	for i := range events {
		events[i] = Event{EventID: "e", ObjectID: "t", Clock: "7000", Value: "1", Name: "x", Severity: "1"}
	}
	getter := &fakeEventGetter{events: events}
	adapter := NewPullAdapter(newResolverWith(map[string]string{"base_url": "http://x", "api_token": "t"}),
		func(_, _ string) eventGetter { return getter })

	out, err := adapter.PullAlarms(context.Background(), alertapp.AlertPullRequest{
		AccountID: "acc-1", Cursors: map[string]int64{"zabbix/": 5000}, RoundCutoff: 9000,
	})
	if err != nil {
		t.Fatalf("pull: %v", err)
	}
	if out.Scopes[0].WindowEnd != 7000 {
		t.Fatalf("truncated round must advance cursor only to last event clock, got %d", out.Scopes[0].WindowEnd)
	}
}

func TestPullAdapter_APIErrorYieldsIncompleteScope(t *testing.T) {
	getter := &fakeEventGetter{err: errors.New("connection refused")}
	adapter := NewPullAdapter(newResolverWith(map[string]string{"base_url": "http://x", "api_token": "t"}),
		func(_, _ string) eventGetter { return getter })

	out, err := adapter.PullAlarms(context.Background(), alertapp.AlertPullRequest{
		AccountID: "acc-1", Cursors: map[string]int64{}, RoundCutoff: 6000,
	})
	if err != nil {
		t.Fatalf("api failure must not error the round: %v", err)
	}
	if len(out.Scopes) != 1 || out.Scopes[0].Complete || out.Scopes[0].FailureCode == "" {
		t.Fatalf("scope must be incomplete with failure code: %+v", out.Scopes)
	}
}

// ---- 组合分派 ----

type fakeAccountProviderReader struct {
	provider integdomain.ProviderType
	err      error
}

func (f *fakeAccountProviderReader) GetByID(_ context.Context, _ string) (*integdomain.IntegrationAccount, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &integdomain.IntegrationAccount{Provider: f.provider}, nil
}

type fakePullPort struct {
	called bool
}

func (f *fakePullPort) PullAlarms(_ context.Context, _ alertapp.AlertPullRequest) (*alertapp.AlertPullResult, error) {
	f.called = true
	return &alertapp.AlertPullResult{}, nil
}

func TestCompositeAdapter_DispatchesByProvider(t *testing.T) {
	zabbixPort := &fakePullPort{}
	fallback := &fakePullPort{}

	composite := NewCompositeAdapter(&fakeAccountProviderReader{provider: integdomain.ProviderZabbix}, zabbixPort, fallback)
	_, err := composite.PullAlarms(context.Background(), alertapp.AlertPullRequest{AccountID: "acc-z"})
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if !zabbixPort.called || fallback.called {
		t.Fatal("zabbix account must dispatch to zabbix adapter")
	}

	zabbixPort.called = false
	fallback.called = false
	composite = NewCompositeAdapter(&fakeAccountProviderReader{provider: integdomain.ProviderHuaweiCloud}, zabbixPort, fallback)
	_, err = composite.PullAlarms(context.Background(), alertapp.AlertPullRequest{AccountID: "acc-c"})
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if zabbixPort.called || !fallback.called {
		t.Fatal("non-zabbix account must fall back to CES adapter")
	}
}
