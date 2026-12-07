// Package domain Notification 限界上下文的领域模型：通道、模板、发送记录。
// 不直接耦合巡检/告警业务，上层经 application 端口以命令方式调用。
package domain

import (
	"context"
	"errors"
	"strings"
	"time"
)

// ChannelType 通道类型。webhook/wecom_bot/dingtalk/feishu 有真实 sender（2026-12-07 起）；
// email/slack 枚举预留，发送时显式报 unsupported（契约登记）。
type ChannelType string

const (
	ChannelTypeWebhook  ChannelType = "webhook"
	ChannelTypeWecomBot ChannelType = "wecom_bot"
	ChannelTypeDingtalk ChannelType = "dingtalk"
	ChannelTypeFeishu   ChannelType = "feishu"
	ChannelTypeEmail    ChannelType = "email"
	ChannelTypeSlack    ChannelType = "slack"
)

// SupportedSenders 真实落地的发送实现集合（2026-12-07 起含 dingtalk/feishu）。
func (t ChannelType) HasSender() bool {
	switch t {
	case ChannelTypeWebhook, ChannelTypeWecomBot, ChannelTypeDingtalk, ChannelTypeFeishu:
		return true
	}
	return false
}

func ParseChannelType(raw string) (ChannelType, error) {
	switch ChannelType(strings.TrimSpace(raw)) {
	case ChannelTypeWebhook, ChannelTypeWecomBot, ChannelTypeDingtalk,
		ChannelTypeFeishu, ChannelTypeEmail, ChannelTypeSlack:
		return ChannelType(strings.TrimSpace(raw)), nil
	}
	return "", errors.New("unknown channel type")
}

// Channel 通知通道。endpoint 对机器人通道本身即凭据——不写入日志/审计明文，
// 列表与详情输出按脱敏处理。
type Channel struct {
	ChannelID      string
	Name           string
	ChannelType    ChannelType
	Endpoint       string
	SecretRef      string
	Enabled        bool
	TimeoutSeconds int
	Description    string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Validate 写入不变量。
func (c Channel) Validate() error {
	if strings.TrimSpace(c.Name) == "" {
		return errors.New("channel name is required")
	}
	if _, err := ParseChannelType(string(c.ChannelType)); err != nil {
		return err
	}
	if strings.TrimSpace(c.Endpoint) == "" {
		return errors.New("channel endpoint is required")
	}
	if c.TimeoutSeconds < 0 || c.TimeoutSeconds > 120 {
		return errors.New("timeout_seconds must be between 0 and 120")
	}
	return nil
}

// MaskedEndpoint 对外展示的脱敏端点（保留 scheme+host 前缀与尾部 4 字符）。
func (c Channel) MaskedEndpoint() string {
	ep := c.Endpoint
	if len(ep) <= 12 {
		return "****"
	}
	// webhook URL 的 path/query 部分通常携带 bot key，仅暴露 host 段。
	if idx := strings.Index(ep, "://"); idx >= 0 {
		rest := ep[idx+3:]
		if slash := strings.Index(rest, "/"); slash >= 0 {
			return ep[:idx+3+slash] + "/****"
		}
	}
	return ep[:len(ep)-4] + "****"
}

// ChannelFilter 通道列表过滤。
type ChannelFilter struct {
	ChannelType string
	Enabled     *bool
	Keyword     string
	Page        int
	PageSize    int
}

// ChannelRepository 通道持久化端口。
type ChannelRepository interface {
	Create(ctx context.Context, channel *Channel) error
	Update(ctx context.Context, channel *Channel) error
	GetByID(ctx context.Context, channelID string) (*Channel, error)
	List(ctx context.Context, filter ChannelFilter) ([]*Channel, int64, error)
}
