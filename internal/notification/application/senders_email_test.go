package application

import (
	"bufio"
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/notification/domain"
)

// fakeSMTPDialog 记录一次 SMTP 会话的关键事实供断言。
type fakeSMTPDialog struct {
	mailFrom string
	rcptTos  []string
	data     string
	authed   bool
}

// runFakeSMTPServer 起单机 TCP 假 SMTP 服务器，说最小协议集（EHLO/MAIL/RCPT/DATA/QUIT），
// serveAuth 控制是否宣告 AUTH 扩展。返回地址与会话记录指针（发送结束后可读）。
func runFakeSMTPServer(t *testing.T, serveAuth bool) (string, *fakeSMTPDialog) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	dialog := &fakeSMTPDialog{}
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		writeLine := func(s string) {
			conn.Write([]byte(s + "\r\n"))
		}
		writeLine("220 fake ESMTP ready")
		inData := false
		var dataLines []string
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if inData {
				if line == "." {
					inData = false
					dialog.data = strings.Join(dataLines, "\r\n")
					writeLine("250 2.0.0 message accepted")
					continue
				}
				dataLines = append(dataLines, line)
				continue
			}
			upper := strings.ToUpper(line)
			switch {
			case strings.HasPrefix(upper, "EHLO") || strings.HasPrefix(upper, "HELO"):
				if serveAuth {
					writeLine("250-fake greets you")
					writeLine("250 AUTH PLAIN")
				} else {
					writeLine("250 fake greets you")
				}
			case strings.HasPrefix(upper, "AUTH"):
				dialog.authed = true
				// PLAIN 初始响应在同行或后续行；简化：直接接受。
				writeLine("235 2.7.0 authenticated")
			case strings.HasPrefix(upper, "MAIL FROM:"):
				dialog.mailFrom = line[len("MAIL FROM:"):]
				writeLine("250 2.1.0 sender ok")
			case strings.HasPrefix(upper, "RCPT TO:"):
				dialog.rcptTos = append(dialog.rcptTos, line[len("RCPT TO:"):])
				writeLine("250 2.1.5 recipient ok")
			case upper == "DATA":
				inData = true
				dataLines = nil
				writeLine("354 end with <CR><LF>.<CR><LF>")
			case upper == "QUIT":
				writeLine("221 2.0.0 bye")
				return
			case upper == "RSET":
				writeLine("250 2.0.0 ok")
			default:
				writeLine("502 5.5.1 not implemented")
			}
		}
	}()
	return ln.Addr().String(), dialog
}

func emailChannel(endpoint string) *domain.Channel {
	return &domain.Channel{
		ChannelID:      "ch-mail",
		Name:           "mail",
		ChannelType:    domain.ChannelTypeEmail,
		Endpoint:       endpoint,
		Enabled:        true,
		TimeoutSeconds: 5,
	}
}

func TestEmailSenderEndToEndPlain(t *testing.T) {
	addr, dialog := runFakeSMTPServer(t, false)
	host, port, _ := net.SplitHostPort(addr)
	endpoint := "smtp://" + host + ":" + port + "?from=aiops%40example.com&to=ops1%40example.com,ops2%40example.com"

	sender := &emailSender{}
	err := sender.Send(context.Background(), emailChannel(endpoint), "告警标题", "正文第一行\n第二行")
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for dialog.data == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if dialog.mailFrom != "<aiops@example.com>" {
		t.Fatalf("unexpected mail-from: %q", dialog.mailFrom)
	}
	if len(dialog.rcptTos) != 2 {
		t.Fatalf("expected 2 recipients, got %v", dialog.rcptTos)
	}
	if !strings.Contains(dialog.data, "Subject: =?utf-8?") {
		t.Fatalf("non-ascii subject should be encoded-word: %q", dialog.data)
	}
	if !strings.Contains(dialog.data, "正文第一行\r\n第二行") {
		t.Fatalf("body newlines should be CRLF-normalized: %q", dialog.data)
	}
	if dialog.authed {
		t.Fatal("no credentials in endpoint; AUTH must not be attempted")
	}
}

func TestEmailSenderAuthenticatesWhenUserPresent(t *testing.T) {
	addr, dialog := runFakeSMTPServer(t, true)
	host, port, _ := net.SplitHostPort(addr)
	endpoint := "smtp://bot:secret123@" + host + ":" + port + "?from=aiops%40example.com&to=ops%40example.com"

	sender := &emailSender{}
	if err := sender.Send(context.Background(), emailChannel(endpoint), "t", "c"); err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for dialog.data == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !dialog.authed {
		t.Fatal("credentials in endpoint should trigger AUTH")
	}
}

func TestEmailEndpointValidation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		endpoint string
		wantErr  string
	}{
		{"bad scheme", "http://x/?from=a&to=b", "scheme"},
		{"missing host", "smtp:///?from=a&to=b", "host"},
		{"missing from", "smtp://h:25/?to=b", "from"},
		{"missing to", "smtp://h:25/?from=a", "to"},
	} {
		_, err := parseEmailEndpoint(tc.endpoint)
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Fatalf("%s: expected error mentioning %q, got %v", tc.name, tc.wantErr, err)
		}
	}
	// 解析错误文案绝不回显 endpoint（含密码）。
	_, err := parseEmailEndpoint("http://user:pw@host/")
	if err != nil && strings.Contains(err.Error(), "pw") {
		t.Fatal("parse error must not echo credentials")
	}
	// 合法输入默认端口。
	cfg, err := parseEmailEndpoint("smtps://u:p@mail.example.com?from=a%40x.com&to=b%40x.com")
	if err != nil {
		t.Fatalf("valid smtps endpoint should parse: %v", err)
	}
	if cfg.addr != "mail.example.com:465" || !cfg.implicitTLS {
		t.Fatalf("unexpected smtps defaults: %+v", cfg)
	}
	cfg, err = parseEmailEndpoint("smtp://mail.example.com?from=a%40x.com&to=b%40x.com")
	if err != nil {
		t.Fatalf("valid smtp endpoint should parse: %v", err)
	}
	if cfg.addr != "mail.example.com:25" || cfg.implicitTLS {
		t.Fatalf("unexpected smtp defaults: %+v", cfg)
	}
}

func TestEmailSendFailureDoesNotEchoEndpoint(t *testing.T) {
	// 拨一个保留地址必然失败；错误不得带 endpoint 任何片段。
	sender := &emailSender{}
	endpoint := "smtp://user:topsecret@192.0.2.1:25?from=a%40x.com&to=b%40x.com"
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	ch := emailChannel(endpoint)
	ch.TimeoutSeconds = 1
	err := sender.Send(ctx, ch, "t", "c")
	if err == nil {
		t.Fatal("unreachable server must fail the send")
	}
	for _, fragment := range []string{"topsecret", "192.0.2.1"} {
		if strings.Contains(err.Error(), fragment) {
			t.Fatalf("error must not echo endpoint fragment %q: %v", fragment, err)
		}
	}
}

func TestDotStuffing(t *testing.T) {
	msg := buildEmailMessage("a@x.com", []string{"b@x.com"}, "s", "line1\n.line2")
	if !strings.Contains(msg, "\r\n..line2\r\n") {
		t.Fatalf("leading dot must be stuffed: %q", msg)
	}
}
