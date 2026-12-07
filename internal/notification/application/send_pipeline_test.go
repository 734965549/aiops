package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/notification/domain"
)

// --- fakes ---

type fakeChannelRepo struct {
	byID map[string]*domain.Channel
}

func newFakeChannelRepo() *fakeChannelRepo {
	return &fakeChannelRepo{byID: map[string]*domain.Channel{}}
}
func (f *fakeChannelRepo) Create(_ context.Context, ch *domain.Channel) error {
	f.byID[ch.ChannelID] = ch
	return nil
}
func (f *fakeChannelRepo) Update(_ context.Context, ch *domain.Channel) error {
	f.byID[ch.ChannelID] = ch
	return nil
}
func (f *fakeChannelRepo) GetByID(_ context.Context, id string) (*domain.Channel, error) {
	return f.byID[id], nil
}
func (f *fakeChannelRepo) List(context.Context, domain.ChannelFilter) ([]*domain.Channel, int64, error) {
	out := []*domain.Channel{}
	for _, ch := range f.byID {
		out = append(out, ch)
	}
	return out, int64(len(out)), nil
}

type fakeTemplateRepo struct {
	byID map[string]*domain.Template
}

func newFakeTemplateRepo() *fakeTemplateRepo {
	return &fakeTemplateRepo{byID: map[string]*domain.Template{}}
}
func (f *fakeTemplateRepo) Create(_ context.Context, t *domain.Template) error {
	f.byID[t.TemplateID] = t
	return nil
}
func (f *fakeTemplateRepo) Update(_ context.Context, t *domain.Template) error {
	f.byID[t.TemplateID] = t
	return nil
}
func (f *fakeTemplateRepo) GetByID(_ context.Context, id string) (*domain.Template, error) {
	return f.byID[id], nil
}
func (f *fakeTemplateRepo) List(context.Context, domain.TemplateFilter) ([]*domain.Template, int64, error) {
	return nil, 0, nil
}

type fakeMessageRepo struct {
	byID    map[string]*domain.Message
	updates int
}

func newFakeMessageRepo() *fakeMessageRepo {
	return &fakeMessageRepo{byID: map[string]*domain.Message{}}
}
func (f *fakeMessageRepo) Create(_ context.Context, m *domain.Message) error {
	f.byID[m.MessageID] = m
	return nil
}
func (f *fakeMessageRepo) Update(_ context.Context, m *domain.Message) error {
	f.updates++
	return nil
}
func (f *fakeMessageRepo) GetByID(_ context.Context, id string) (*domain.Message, error) {
	return f.byID[id], nil
}
func (f *fakeMessageRepo) List(context.Context, domain.MessageFilter) ([]*domain.Message, int64, error) {
	return nil, 0, nil
}
func (f *fakeMessageRepo) ListFailedForRetry(_ context.Context, limit int) ([]*domain.Message, error) {
	out := []*domain.Message{}
	for _, m := range f.byID {
		if m.Status == domain.MessageStatusFailed && m.Attempts < m.MaxAttempts {
			out = append(out, m)
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
func (f *fakeMessageRepo) MarkPendingIfFailed(_ context.Context, messageID string, now time.Time) (bool, error) {
	m := f.byID[messageID]
	if m == nil || m.Status != domain.MessageStatusFailed {
		return false, nil
	}
	m.Status = domain.MessageStatusPending
	m.UpdatedAt = now
	return true, nil
}

type spyAudit struct{ actions []string }

func (s *spyAudit) Record(_ context.Context, action, _, _, _ string) {
	s.actions = append(s.actions, action)
}

// --- helpers ---

func buildService(t *testing.T, endpoint string) (*Service, *fakeChannelRepo, *fakeTemplateRepo, *fakeMessageRepo) {
	t.Helper()
	channels := newFakeChannelRepo()
	templates := newFakeTemplateRepo()
	messages := newFakeMessageRepo()
	svc := NewService(channels, templates, messages, NewSenderRegistry(nil), &spyAudit{})
	ch := &domain.Channel{
		ChannelID: "ch-1", Name: "test", ChannelType: domain.ChannelTypeWebhook,
		Endpoint: endpoint, Enabled: true, TimeoutSeconds: 5,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	channels.byID[ch.ChannelID] = ch
	return svc, channels, templates, messages
}

func TestSendPipelineSuccess(t *testing.T) {
	var received map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&received)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	svc, _, _, messages := buildService(t, server.URL)
	msg, err := svc.Send(context.Background(), SendCommand{
		ChannelID: "ch-1", Title: "t", Content: "hello", SourceType: "manual",
	})
	if err != nil {
		t.Fatalf("send failed: %v", err)
	}
	if msg.Status != domain.MessageStatusSuccess {
		t.Fatalf("expected success, got %s err=%s", msg.Status, msg.LastError)
	}
	if received["content"] != "hello" {
		t.Fatalf("endpoint did not receive content: %v", received)
	}
	if msg.Attempts != 1 {
		t.Fatalf("attempts should be 1, got %d", msg.Attempts)
	}
	_ = messages
}

func TestSendPipelineFailureRecordsState(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	svc, _, _, _ := buildService(t, server.URL)
	msg, err := svc.Send(context.Background(), SendCommand{
		ChannelID: "ch-1", Content: "x", SourceType: "manual",
	})
	if err == nil {
		t.Fatal("expected delivery error")
	}
	if msg.Status != domain.MessageStatusFailed {
		t.Fatalf("expected failed, got %s", msg.Status)
	}
	if msg.LastError == "" {
		t.Fatal("last_error must be recorded")
	}
	// endpoint 不得泄漏进错误（httptest URL 含端口，检查不回显完整 URL）。
	if strings.Contains(msg.LastError, server.URL) {
		t.Fatalf("endpoint leaked into error: %s", msg.LastError)
	}
}

func TestSendTemplateRendering(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	_, _, templates, _ := buildService(t, server.URL)
	templates.byID["tpl-1"] = &domain.Template{
		TemplateID: "tpl-1", Name: "t", ChannelType: domain.ChannelTypeWebhook,
		TitleTemplate: "[{severity}] {title}", BodyTemplate: "service {service} down",
		Enabled: true, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	var captured string
	server2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		captured, _ = body["content"].(string)
		w.WriteHeader(http.StatusOK)
	}))
	defer server2.Close()
	svc2, _, templates2, _ := buildService(t, server2.URL)
	templates2.byID["tpl-1"] = templates.byID["tpl-1"]

	msg, err := svc2.Send(context.Background(), SendCommand{
		ChannelID: "ch-1", TemplateID: "tpl-1",
		Vars:       map[string]string{"severity": "critical", "title": "db", "service": "payment"},
		SourceType: "inspection_recommendation", SourceID: "rec-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if captured != "service payment down" {
		t.Fatalf("render mismatch: %q", captured)
	}
	if msg.TemplateID != "tpl-1" {
		t.Fatal("template binding lost")
	}
}

func TestSendRejectsDisabledChannel(t *testing.T) {
	svc, channels, _, _ := buildService(t, "http://127.0.0.1:1")
	channels.byID["ch-1"].Enabled = false
	_, err := svc.Send(context.Background(), SendCommand{
		ChannelID: "ch-1", Content: "x", SourceType: "manual",
	})
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("disabled channel must reject, got %v", err)
	}
}

func TestUnsupportedChannelTypeExplicitFailure(t *testing.T) {
	svc, channels, _, _ := buildService(t, "http://127.0.0.1:1")
	// email 仍为预留 unsupported 类型（dingtalk/feishu 已于 2026-12-07 落地真实 sender）。
	channels.byID["ch-1"].ChannelType = domain.ChannelTypeEmail
	_, err := svc.Send(context.Background(), SendCommand{
		ChannelID: "ch-1", Content: "x", SourceType: "manual",
	})
	var unsupported *ErrUnsupportedChannelType
	if err == nil || !errors.As(err, &unsupported) {
		t.Fatalf("unsupported type must fail explicitly, got %v", err)
	}
}

func TestTemplateChannelTypeMismatch(t *testing.T) {
	svc, _, templates, _ := buildService(t, "http://127.0.0.1:1")
	templates.byID["tpl-x"] = &domain.Template{
		TemplateID: "tpl-x", Name: "x", ChannelType: domain.ChannelTypeWecomBot,
		TitleTemplate: "t", BodyTemplate: "b", Enabled: true,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	_, err := svc.Send(context.Background(), SendCommand{
		ChannelID: "ch-1", TemplateID: "tpl-x", SourceType: "manual",
	})
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("type mismatch must reject, got %v", err)
	}
}

func TestResendFailedMessage(t *testing.T) {
	failServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	svc, channels, _, messages := buildService(t, failServer.URL)
	msg, _ := svc.Send(context.Background(), SendCommand{
		ChannelID: "ch-1", Content: "x", SourceType: "manual",
	})
	failServer.Close()
	if msg.Status != domain.MessageStatusFailed {
		t.Fatal("precondition: message must be failed")
	}

	// 换成成功端点后重发成功。
	okServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer okServer.Close()
	channels.byID["ch-1"].Endpoint = okServer.URL

	resent, err := svc.Resend(context.Background(), msg.MessageID)
	if err != nil {
		t.Fatalf("resend failed: %v", err)
	}
	if resent.Status != domain.MessageStatusSuccess {
		t.Fatalf("expected success after resend, got %s", resent.Status)
	}
	if resent.Attempts != 2 {
		t.Fatalf("attempts should accumulate to 2, got %d", resent.Attempts)
	}
	_ = messages
}

func TestResendSuccessMessageRejected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	svc, _, _, _ := buildService(t, server.URL)
	msg, err := svc.Send(context.Background(), SendCommand{
		ChannelID: "ch-1", Content: "x", SourceType: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Resend(context.Background(), msg.MessageID); err == nil {
		t.Fatal("resend of successful message must be rejected")
	}
}

func TestWecomBotPayloadShape(t *testing.T) {
	var received map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&received)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))
	defer server.Close()

	svc, channels, _, _ := buildService(t, server.URL)
	channels.byID["ch-1"].ChannelType = domain.ChannelTypeWecomBot
	msg, err := svc.Send(context.Background(), SendCommand{
		ChannelID: "ch-1", Title: "告警", Content: "db down", SourceType: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}
	if msg.Status != domain.MessageStatusSuccess {
		t.Fatalf("expected success, got %s: %s", msg.Status, msg.LastError)
	}
	if received["msgtype"] != "markdown" {
		t.Fatalf("wecom payload must be markdown, got %v", received["msgtype"])
	}
	md, _ := received["markdown"].(map[string]any)
	content, _ := md["content"].(string)
	if !strings.Contains(content, "告警") || !strings.Contains(content, "db down") {
		t.Fatalf("wecom content malformed: %q", content)
	}
}

func TestMaskedEndpoint(t *testing.T) {
	ch := domain.Channel{Endpoint: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=secret-key-123"}
	masked := ch.MaskedEndpoint()
	if strings.Contains(masked, "secret-key") {
		t.Fatalf("bot key leaked in masked endpoint: %s", masked)
	}
	if !strings.Contains(masked, "qyapi.weixin.qq.com") {
		t.Fatalf("host should remain visible: %s", masked)
	}
}
