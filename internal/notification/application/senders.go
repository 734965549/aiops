// Package application Notification 用例编排：通道/模板 CRUD、同步发送管线、手动重发。
// 其他上下文经 NotificationSender 端口以命令方式调用，不反向耦合。
package application

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/notification/domain"
)

// Sender 通道类型发送实现。错误文案不得包含 endpoint/凭据。
type Sender interface {
	Send(ctx context.Context, channel *domain.Channel, title, content string) error
}

// ErrUnsupportedChannelType 预留类型显式失败（契约登记，非静默成功）。
type ErrUnsupportedChannelType struct {
	ChannelType domain.ChannelType
}

func (e *ErrUnsupportedChannelType) Error() string {
	return fmt.Sprintf("channel type %s has no sender implementation in v1", e.ChannelType)
}

// SenderRegistry 类型到 sender 的路由。
type SenderRegistry struct {
	webhook  Sender
	wecomBot Sender
	dingtalk Sender
	feishu   Sender
	slack    Sender
	email    Sender
}

// NewSenderRegistry 装配已落地的发送器。
func NewSenderRegistry(httpClient *http.Client) *SenderRegistry {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &SenderRegistry{
		webhook:  &webhookSender{client: httpClient},
		wecomBot: &wecomBotSender{client: httpClient},
		dingtalk: &dingtalkSender{client: httpClient},
		feishu:   &feishuSender{client: httpClient},
		slack:    &slackSender{client: httpClient},
		email:    &emailSender{},
	}
}

// Resolve 按类型取 sender；未实现类型显式失败。
func (r *SenderRegistry) Resolve(t domain.ChannelType) (Sender, error) {
	switch t {
	case domain.ChannelTypeWebhook:
		return r.webhook, nil
	case domain.ChannelTypeWecomBot:
		return r.wecomBot, nil
	case domain.ChannelTypeDingtalk:
		return r.dingtalk, nil
	case domain.ChannelTypeFeishu:
		return r.feishu, nil
	case domain.ChannelTypeSlack:
		return r.slack, nil
	case domain.ChannelTypeEmail:
		return r.email, nil
	}
	return nil, &ErrUnsupportedChannelType{ChannelType: t}
}

// webhookPayload 通用 webhook 出站格式（自定义 JSON POST，契约登记）。
type webhookPayload struct {
	Title     string `json:"title"`
	Content   string `json:"content"`
	Timestamp int64  `json:"timestamp"`
}

type webhookSender struct {
	client *http.Client
}

func (s *webhookSender) Send(ctx context.Context, channel *domain.Channel, title, content string) error {
	payload := webhookPayload{Title: title, Content: content, Timestamp: time.Now().Unix()}
	return postJSON(ctx, s.client, channel, payload, func(status int, body []byte) error {
		if status >= 200 && status < 300 {
			return nil
		}
		return fmt.Errorf("webhook returned status %d", status)
	})
}

// wecomBotSender 企业微信群机器人 markdown 消息（key 内嵌于 endpoint URL，绝不外泄）。
type wecomBotSender struct {
	client *http.Client
}

func (s *wecomBotSender) Send(ctx context.Context, channel *domain.Channel, title, content string) error {
	text := content
	if title != "" {
		text = "**" + title + "**\n" + content
	}
	payload := map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{"content": text},
	}
	return postJSON(ctx, s.client, channel, payload, func(status int, body []byte) error {
		if status != http.StatusOK {
			return fmt.Errorf("wecom bot returned status %d", status)
		}
		// 企微机器人 200 也可能 errcode!=0；解析但绝不回显 body（可能回显 key）。
		var resp struct {
			ErrCode int `json:"errcode"`
		}
		if err := json.Unmarshal(body, &resp); err == nil && resp.ErrCode != 0 {
			return fmt.Errorf("wecom bot errcode %d", resp.ErrCode)
		}
		return nil
	})
}

// dingtalkSender 钉钉自定义机器人 markdown 消息（access_token 内嵌于 endpoint URL，绝不外泄）。
// 加签验证暂不支持：secret_ref 语义为外部凭据系统引用而非密钥本体（契约登记），
// 需要加签的机器人待 secret 解析落地后接入；关键词验证不受影响（内容由模板保证）。
type dingtalkSender struct {
	client *http.Client
}

func (s *dingtalkSender) Send(ctx context.Context, channel *domain.Channel, title, content string) error {
	text := content
	if title != "" {
		text = "#### " + title + "\n" + content
	}
	payload := map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"title": titleOrDefault(title, "通知"),
			"text":  text,
		},
	}
	if strings.TrimSpace(channel.SecretRef) != "" {
		signedURL, err := dingtalkSignedURL(channel.Endpoint, channel.SecretRef, time.Now())
		if err != nil {
			return err
		}
		signed := *channel
		signed.Endpoint = signedURL
		channel = &signed
	}
	return postJSON(ctx, s.client, channel, payload, func(status int, body []byte) error {
		if status != http.StatusOK {
			return fmt.Errorf("dingtalk bot returned status %d", status)
		}
		// 钉钉机器人 200 也可能 errcode!=0；errmsg 不回显（避免上游文案夹带信息）。
		var resp struct {
			ErrCode int `json:"errcode"`
		}
		if err := json.Unmarshal(body, &resp); err == nil && resp.ErrCode != 0 {
			return fmt.Errorf("dingtalk bot errcode %d", resp.ErrCode)
		}
		return nil
	})
}

// feishuSender 飞书自定义机器人文本消息（token 内嵌于 endpoint URL，绝不外泄）。
// 加签验证同钉钉暂不支持；v1 采用 text 类型（post/interactive 富文本留待模板富化需求）。
type feishuSender struct {
	client *http.Client
}

func (s *feishuSender) Send(ctx context.Context, channel *domain.Channel, title, content string) error {
	text := content
	if title != "" {
		text = title + "\n" + content
	}
	payload := map[string]any{
		"msg_type": "text",
		"content":  map[string]string{"text": text},
	}
	if strings.TrimSpace(channel.SecretRef) != "" {
		ts, sign := feishuSignPayload(channel.SecretRef, time.Now())
		payload["timestamp"] = ts
		payload["sign"] = sign
	}
	return postJSON(ctx, s.client, channel, payload, func(status int, body []byte) error {
		if status != http.StatusOK {
			return fmt.Errorf("feishu bot returned status %d", status)
		}
		// 飞书新版 API 返回 {"code":0}，旧版返回 {"StatusCode":0}；两种口径都接受。
		var resp struct {
			Code       *int `json:"code"`
			StatusCode *int `json:"StatusCode"`
		}
		if err := json.Unmarshal(body, &resp); err == nil {
			if resp.Code != nil && *resp.Code != 0 {
				return fmt.Errorf("feishu bot code %d", *resp.Code)
			}
			if resp.Code == nil && resp.StatusCode != nil && *resp.StatusCode != 0 {
				return fmt.Errorf("feishu bot status code %d", *resp.StatusCode)
			}
		}
		return nil
	})
}

// slackSender Slack Incoming Webhook 文本消息（token 内嵌于 endpoint URL，绝不外泄）。
// 成功语义：HTTP 200 且 body 为 "ok"（Slack webhook 的固定口径）；其余 body 为上游错误文案，
// 不回显（可能夹带配置信息），仅以状态/非 ok 事实报错。
type slackSender struct {
	client *http.Client
}

func (s *slackSender) Send(ctx context.Context, channel *domain.Channel, title, content string) error {
	text := content
	if title != "" {
		text = "*" + title + "*\n" + content
	}
	payload := map[string]string{"text": text}
	return postJSON(ctx, s.client, channel, payload, func(status int, body []byte) error {
		if status != http.StatusOK {
			return fmt.Errorf("slack webhook returned status %d", status)
		}
		// Slack 200 但 body 非 ok 是配置类失败（channel_not_found 等）。
		if strings.TrimSpace(string(body)) != "ok" {
			return fmt.Errorf("slack webhook rejected the message")
		}
		return nil
	})
}

func titleOrDefault(title, fallback string) string {
	if strings.TrimSpace(title) == "" {
		return fallback
	}
	return title
}

// postJSON 共享 POST 管线；endpoint 不出现在错误文案中。
func postJSON(ctx context.Context, client *http.Client, channel *domain.Channel, payload any, validate func(status int, body []byte) error) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal payload failed: %w", err)
	}
	timeout := time.Duration(channel.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, channel.Endpoint, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("build request failed: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		if reqCtx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("channel request timed out")
		}
		return fmt.Errorf("channel request failed: %s", sanitizeNetErr(err))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read response failed: %w", err)
	}
	return validate(resp.StatusCode, body)
}

// sanitizeNetErr 网络错误脱敏——url.Error 会回显完整 URL（含 bot key），剥离之。
func sanitizeNetErr(err error) string {
	msg := err.Error()
	if idx := strings.Index(msg, "http"); idx >= 0 {
		msg = msg[:idx] + "<endpoint redacted>"
	}
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return strings.TrimSpace(msg)
}
