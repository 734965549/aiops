package domain

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Template 通知模板。title/body 支持 {placeholder} 语法，发送时按变量表渲染；
// 未解析占位符渲染后保留原样并在契约登记（v1 不做强校验失败——与执行命令模板语义不同，
// 通知文本无安全风险，硬失败会阻断告警类关键通知）。
type Template struct {
	TemplateID    string
	Name          string
	ChannelType   ChannelType
	TitleTemplate string
	BodyTemplate  string
	Enabled       bool
	Description   string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

func (t Template) Validate() error {
	if strings.TrimSpace(t.Name) == "" {
		return errors.New("template name is required")
	}
	if _, err := ParseChannelType(string(t.ChannelType)); err != nil {
		return err
	}
	if strings.TrimSpace(t.TitleTemplate) == "" {
		return errors.New("title_template is required")
	}
	if strings.TrimSpace(t.BodyTemplate) == "" {
		return errors.New("body_template is required")
	}
	return nil
}

// Render 用变量表替换 {key} 占位符；未提供的 key 保留原样。
func RenderTemplate(text string, vars map[string]string) string {
	out := text
	for k, v := range vars {
		out = strings.ReplaceAll(out, "{"+k+"}", v)
	}
	return out
}

// TemplateFilter 模板列表过滤。
type TemplateFilter struct {
	ChannelType string
	Enabled     *bool
	Keyword     string
	Page        int
	PageSize    int
}

// TemplateRepository 模板持久化端口。
type TemplateRepository interface {
	Create(ctx context.Context, tpl *Template) error
	Update(ctx context.Context, tpl *Template) error
	GetByID(ctx context.Context, templateID string) (*Template, error)
	List(ctx context.Context, filter TemplateFilter) ([]*Template, int64, error)
}
