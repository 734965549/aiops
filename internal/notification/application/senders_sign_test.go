package application

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/notification/domain"
)

func TestDingtalkSignedURLMatchesAlgorithm(t *testing.T) {
	// 独立重算签名验证算法正确性（钉钉官方算法：ts+"\n"+secret，key=secret）。
	secret := "SECtestsecret"
	now := time.UnixMilli(1700000000000)
	signed, err := dingtalkSignedURL("https://oapi.dingtalk.com/robot/send?access_token=tok", secret, now)
	if err != nil {
		t.Fatalf("sign failed: %v", err)
	}
	ts := "1700000000000"
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "\n" + secret))
	wantSign := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	// 签名经 url 编码拼入查询串；用 url.Parse 还原比对。
	parsed := parseQuery(t, signed)
	if parsed.Get("timestamp") != ts {
		t.Fatalf("timestamp mismatch: %q", parsed.Get("timestamp"))
	}
	if parsed.Get("sign") != wantSign {
		t.Fatalf("sign mismatch: got %q want %q", parsed.Get("sign"), wantSign)
	}
	if parsed.Get("access_token") != "tok" {
		t.Fatal("original query params must be preserved")
	}
}

func parseQuery(t *testing.T, rawurl string) url.Values {
	t.Helper()
	u, err := url.Parse(rawurl)
	if err != nil {
		t.Fatalf("signed url should parse: %v", err)
	}
	return u.Query()
}

func TestDingtalkSenderSignsWhenSecretPresent(t *testing.T) {
	var gotQuery url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		w.Write([]byte(`{"errcode":0}`))
	}))
	defer srv.Close()

	ch := testChannel(domain.ChannelTypeDingtalk, srv.URL)
	ch.SecretRef = "SECabc"
	sender := &dingtalkSender{client: srv.Client()}
	if err := sender.Send(context.Background(), ch, "t", "c"); err != nil {
		t.Fatalf("send failed: %v", err)
	}
	if gotQuery.Get("timestamp") == "" || gotQuery.Get("sign") == "" {
		t.Fatalf("signed request must carry timestamp+sign, got %v", gotQuery)
	}
}

func TestDingtalkSenderUnsignedWithoutSecret(t *testing.T) {
	var gotQuery url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		w.Write([]byte(`{"errcode":0}`))
	}))
	defer srv.Close()

	sender := &dingtalkSender{client: srv.Client()}
	if err := sender.Send(context.Background(), testChannel(domain.ChannelTypeDingtalk, srv.URL), "t", "c"); err != nil {
		t.Fatalf("send failed: %v", err)
	}
	if len(gotQuery) != 0 {
		t.Fatalf("unsigned request must not carry sign params, got %v", gotQuery)
	}
}

func TestFeishuSenderSignsPayloadWhenSecretPresent(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Write([]byte(`{"code":0}`))
	}))
	defer srv.Close()

	ch := testChannel(domain.ChannelTypeFeishu, srv.URL)
	ch.SecretRef = "fssecret"
	sender := &feishuSender{client: srv.Client()}
	if err := sender.Send(context.Background(), ch, "t", "c"); err != nil {
		t.Fatalf("send failed: %v", err)
	}
	if gotBody["timestamp"] == nil || gotBody["sign"] == nil {
		t.Fatalf("signed payload must carry timestamp+sign: %v", gotBody)
	}
	// 独立复算验证算法（飞书：key=ts+"\n"+secret，消息为空串）。
	ts, _ := gotBody["timestamp"].(string)
	mac := hmac.New(sha256.New, []byte(ts+"\n"+"fssecret"))
	mac.Write([]byte{})
	if gotBody["sign"] != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
		t.Fatalf("feishu sign mismatch: %v", gotBody["sign"])
	}
}

func TestFeishuSignPayloadFormat(t *testing.T) {
	now := time.Unix(1700000000, 0)
	ts, sign := feishuSignPayload("s", now)
	if ts != "1700000000" {
		t.Fatalf("timestamp should be unix seconds string, got %q", ts)
	}
	if sign == "" {
		t.Fatal("sign must not be empty")
	}
}
