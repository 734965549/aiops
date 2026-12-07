package application

import (
	"context"
	"crypto/tls"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"net/url"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/notification/domain"
)

// emailSender SMTP 邮件发送。
//
// endpoint 协议（凭据级敏感，绝不外泄到错误文案）：
//
//	smtp://[user:pass@]host[:port]?from=发件人&to=收件人1,收件人2   —— 明文拨号，服务器支持时升级 STARTTLS
//	smtps://[user:pass@]host[:port]?from=发件人&to=收件人1,收件人2  —— 隐式 TLS（默认 465）
//
// user 存在时用 PLAIN 认证；from/to 必填，to 逗号分隔多人。
// title 作为邮件主题（RFC 2047 encoded-word 编码），content 为 text/plain 正文。
type emailSender struct {
	// dial 抽象出来便于测试注入内存连接；nil 时使用真实网络拨号。
	dial func(ctx context.Context, network, addr string, useTLS bool, serverName string) (net.Conn, error)
}

func (s *emailSender) Send(ctx context.Context, channel *domain.Channel, title, content string) error {
	cfg, err := parseEmailEndpoint(channel.Endpoint)
	if err != nil {
		return err // 解析错误文案不含 endpoint 原文
	}
	timeout := time.Duration(channel.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	dial := s.dial
	if dial == nil {
		dial = dialSMTPConn
	}
	conn, err := dial(dialCtx, "tcp", cfg.addr, cfg.implicitTLS, cfg.host)
	if err != nil {
		return fmt.Errorf("smtp dial failed")
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	client, err := smtp.NewClient(conn, cfg.host)
	if err != nil {
		return fmt.Errorf("smtp handshake failed")
	}
	defer client.Close()

	if !cfg.implicitTLS {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(&tls.Config{ServerName: cfg.host, MinVersion: tls.VersionTLS12}); err != nil {
				return fmt.Errorf("smtp starttls failed")
			}
		}
	}
	if cfg.user != "" {
		if ok, _ := client.Extension("AUTH"); ok {
			auth := smtp.PlainAuth("", cfg.user, cfg.pass, cfg.host)
			if err := client.Auth(auth); err != nil {
				return fmt.Errorf("smtp auth failed")
			}
		}
	}
	if err := client.Mail(cfg.from); err != nil {
		return fmt.Errorf("smtp mail-from rejected")
	}
	for _, rcpt := range cfg.tos {
		if err := client.Rcpt(rcpt); err != nil {
			return fmt.Errorf("smtp rcpt rejected")
		}
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data rejected")
	}
	if _, err := w.Write([]byte(buildEmailMessage(cfg.from, cfg.tos, title, content))); err != nil {
		return fmt.Errorf("smtp write failed")
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp message rejected")
	}
	_ = client.Quit()
	return nil
}

type emailEndpointConfig struct {
	addr        string
	host        string
	implicitTLS bool
	user        string
	pass        string
	from        string
	tos         []string
}

// parseEmailEndpoint 解析 endpoint；错误文案刻意不带原文（含密码）。
func parseEmailEndpoint(endpoint string) (*emailEndpointConfig, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("email endpoint is not a valid URL")
	}
	var implicitTLS bool
	switch u.Scheme {
	case "smtp":
		implicitTLS = false
	case "smtps":
		implicitTLS = true
	default:
		return nil, fmt.Errorf("email endpoint scheme must be smtp or smtps")
	}
	host := u.Hostname()
	if host == "" {
		return nil, fmt.Errorf("email endpoint host is required")
	}
	port := u.Port()
	if port == "" {
		if implicitTLS {
			port = "465"
		} else {
			port = "25"
		}
	}
	q := u.Query()
	from := strings.TrimSpace(q.Get("from"))
	if from == "" {
		return nil, fmt.Errorf("email endpoint requires from query parameter")
	}
	var tos []string
	for _, rcpt := range strings.Split(q.Get("to"), ",") {
		rcpt = strings.TrimSpace(rcpt)
		if rcpt != "" {
			tos = append(tos, rcpt)
		}
	}
	if len(tos) == 0 {
		return nil, fmt.Errorf("email endpoint requires to query parameter")
	}
	var user, pass string
	if u.User != nil {
		user = u.User.Username()
		pass, _ = u.User.Password()
	}
	return &emailEndpointConfig{
		addr:        net.JoinHostPort(host, port),
		host:        host,
		implicitTLS: implicitTLS,
		user:        user,
		pass:        pass,
		from:        from,
		tos:         tos,
	}, nil
}

func dialSMTPConn(ctx context.Context, network, addr string, useTLS bool, serverName string) (net.Conn, error) {
	dialer := &net.Dialer{}
	if useTLS {
		return tls.DialWithDialer(dialer, network, addr, &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12})
	}
	return dialer.DialContext(ctx, network, addr)
}

// buildEmailMessage 组装 RFC 5322 消息；非 ASCII 主题走 RFC 2047 encoded-word。
func buildEmailMessage(from string, tos []string, subject, body string) string {
	var sb strings.Builder
	sb.WriteString("From: " + from + "\r\n")
	sb.WriteString("To: " + strings.Join(tos, ", ") + "\r\n")
	sb.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", subject) + "\r\n")
	sb.WriteString("MIME-Version: 1.0\r\n")
	sb.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	sb.WriteString("Content-Transfer-Encoding: 8bit\r\n")
	sb.WriteString("\r\n")
	// 正文换行归一为 CRLF，且按 RFC 5321 对行首句点做透明化处理。
	normalized := strings.ReplaceAll(body, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\n", "\r\n")
	lines := strings.Split(normalized, "\r\n")
	for i, line := range lines {
		if strings.HasPrefix(line, ".") {
			lines[i] = "." + line
		}
	}
	sb.WriteString(strings.Join(lines, "\r\n"))
	sb.WriteString("\r\n")
	return sb.String()
}
