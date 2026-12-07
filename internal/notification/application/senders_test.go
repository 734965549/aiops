package application

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/notification/domain"
)

func testChannel(t domain.ChannelType, endpoint string) *domain.Channel {
	return &domain.Channel{
		ChannelID:   "ch-1",
		Name:        "test",
		ChannelType: t,
		Endpoint:    endpoint,
		Enabled:     true,
	}
}

func TestDingtalkSenderSuccess(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer srv.Close()

	sender := &dingtalkSender{client: srv.Client()}
	if err := sender.Send(context.Background(), testChannel(domain.ChannelTypeDingtalk, srv.URL), "告警", "内容"); err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	md, ok := gotBody["markdown"].(map[string]any)
	if !ok {
		t.Fatalf("missing markdown payload: %+v", gotBody)
	}
	text, _ := md["text"].(string)
	// 钉钉 markdown 语法：标题以 #### 前缀加粗呈现，标题与内容间换行。
	if !strings.HasPrefix(text, "#### 告警\n") || !strings.Contains(text, "内容") {
		t.Fatalf("unexpected markdown text: %q", text)
	}
	if gotBody["msgtype"] != "markdown" {
		t.Fatalf("unexpected msgtype: %v", gotBody["msgtype"])
	}
}

func TestDingtalkSenderErrcodeFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"errcode":310000,"errmsg":"keywords not in content"}`))
	}))
	defer srv.Close()

	sender := &dingtalkSender{client: srv.Client()}
	err := sender.Send(context.Background(), testChannel(domain.ChannelTypeDingtalk, srv.URL), "t", "c")
	if err == nil {
		t.Fatal("errcode!=0 must fail the send")
	}
	if !strings.Contains(err.Error(), "310000") {
		t.Fatalf("error should carry errcode for diagnosability: %v", err)
	}
	// 错误文案不得回显 endpoint（access_token 防泄）。
	if strings.Contains(err.Error(), srv.URL) {
		t.Fatal("error must not echo endpoint")
	}
}

func TestFeishuSenderSuccessBothResponseShapes(t *testing.T) {
	// 新版 {"code":0}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":0,"msg":"success"}`))
	}))
	defer srv.Close()
	sender := &feishuSender{client: srv.Client()}
	if err := sender.Send(context.Background(), testChannel(domain.ChannelTypeFeishu, srv.URL), "t", "c"); err != nil {
		t.Fatalf("new-shape success expected, got %v", err)
	}

	// 旧版 {"StatusCode":0}
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"StatusCode":0,"StatusMessage":"success"}`))
	}))
	defer srv2.Close()
	sender2 := &feishuSender{client: srv2.Client()}
	if err := sender2.Send(context.Background(), testChannel(domain.ChannelTypeFeishu, srv2.URL), "t", "c"); err != nil {
		t.Fatalf("legacy-shape success expected, got %v", err)
	}
}

func TestFeishuSenderErrorCodeFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":19021,"msg":"sign match fail"}`))
	}))
	defer srv.Close()
	sender := &feishuSender{client: srv.Client()}
	err := sender.Send(context.Background(), testChannel(domain.ChannelTypeFeishu, srv.URL), "t", "c")
	if err == nil {
		t.Fatal("non-zero code must fail the send")
	}
	if strings.Contains(err.Error(), srv.URL) {
		t.Fatal("error must not echo endpoint")
	}
}

func TestFeishuPayloadShape(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Write([]byte(`{"code":0}`))
	}))
	defer srv.Close()
	sender := &feishuSender{client: srv.Client()}
	_ = sender.Send(context.Background(), testChannel(domain.ChannelTypeFeishu, srv.URL), "标题", "正文")
	if gotBody["msg_type"] != "text" {
		t.Fatalf("unexpected msg_type: %v", gotBody["msg_type"])
	}
	content, ok := gotBody["content"].(map[string]any)
	if !ok {
		t.Fatalf("missing content: %+v", gotBody)
	}
	text, _ := content["text"].(string)
	if !strings.HasPrefix(text, "标题\n") {
		t.Fatalf("title should prefix text with newline: %q", text)
	}
}

func TestRegistryResolvesNewTypes(t *testing.T) {
	reg := NewSenderRegistry(nil)
	for _, typ := range []domain.ChannelType{
		domain.ChannelTypeWebhook, domain.ChannelTypeWecomBot,
		domain.ChannelTypeDingtalk, domain.ChannelTypeFeishu,
		domain.ChannelTypeSlack,
	} {
		if _, err := reg.Resolve(typ); err != nil {
			t.Fatalf("type %s should resolve: %v", typ, err)
		}
	}
	// email/slack 仍显式 unsupported。
	for _, typ := range []domain.ChannelType{domain.ChannelTypeEmail} {
		if _, err := reg.Resolve(typ); err == nil {
			t.Fatalf("type %s should stay unsupported", typ)
		}
	}
}

func TestSlackSenderSuccess(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Write([]byte("ok"))
	}))
	defer srv.Close()

	sender := &slackSender{client: srv.Client()}
	if err := sender.Send(context.Background(), testChannel(domain.ChannelTypeSlack, srv.URL), "告警", "内容"); err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	text, _ := gotBody["text"].(string)
	if !strings.HasPrefix(text, "*告警*\n") || !strings.Contains(text, "内容") {
		t.Fatalf("unexpected slack text: %q", text)
	}
}

func TestSlackSenderNonOkBodyFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("channel_not_found"))
	}))
	defer srv.Close()

	sender := &slackSender{client: srv.Client()}
	err := sender.Send(context.Background(), testChannel(domain.ChannelTypeSlack, srv.URL), "t", "c")
	if err == nil {
		t.Fatal("non-ok body with 200 must fail the send (slack config-class failure)")
	}
	if strings.Contains(err.Error(), srv.URL) {
		t.Fatal("error must not echo endpoint")
	}
	if strings.Contains(err.Error(), "channel_not_found") {
		t.Fatal("error must not echo upstream body (may carry config details)")
	}
}

func TestSlackSenderNon200Fails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	sender := &slackSender{client: srv.Client()}
	if err := sender.Send(context.Background(), testChannel(domain.ChannelTypeSlack, srv.URL), "t", "c"); err == nil {
		t.Fatal("non-200 status must fail the send")
	}
}
