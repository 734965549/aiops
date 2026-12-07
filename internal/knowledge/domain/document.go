// Package domain 定义知识库领域模型（批次 N4）。
//
// 定位：人工撰写与策划的运维知识（markdown），供告警/会话上下文注入 AI 回答。
// 不是自动抓取的文档库，不做 pgvector/embedding（v1 用 ILIKE 关键字检索）。
package domain

import (
	"strings"
	"time"
)

// Status 文档状态机：draft -> published -> archived；published/archived 可回退 draft。
type Status string

const (
	StatusDraft     Status = "draft"
	StatusPublished Status = "published"
	StatusArchived  Status = "archived"
)

func (s Status) IsValid() bool {
	switch s {
	case StatusDraft, StatusPublished, StatusArchived:
		return true
	default:
		return false
	}
}

// CanTransitionTo 状态机迁移规则：
// draft->published（发布）；published->archived（归档）；
// published->draft（撤回修订）；archived->draft（恢复）。其余非法。
func (s Status) CanTransitionTo(target Status) bool {
	switch s {
	case StatusDraft:
		return target == StatusPublished
	case StatusPublished:
		return target == StatusArchived || target == StatusDraft
	case StatusArchived:
		return target == StatusDraft
	default:
		return false
	}
}

// EntityRef 关联实体引用（告警/服务/应用三元组）。
type EntityRef struct {
	Type string `json:"type"` // alert / service / application
	ID   string `json:"id"`
}

// ValidateEntityType 校验实体类型白名单。
func ValidateEntityType(t string) bool {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "alert", "service", "application":
		return true
	default:
		return false
	}
}

// Document 知识文档聚合。
type Document struct {
	DocumentID     string
	Title          string
	Summary        string
	ContentMD      string
	Tags           []string
	Entities       []EntityRef
	Status         Status
	CurrentVersion int
	CreatedBy      string
	UpdatedBy      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Validate 文档不变量校验。
func (d *Document) Validate() error {
	if d == nil {
		return ErrInvalidArgument
	}
	if strings.TrimSpace(d.Title) == "" {
		return ErrInvalidArgument
	}
	if len(d.Title) > 255 {
		return ErrInvalidArgument
	}
	for _, tag := range d.Tags {
		if strings.TrimSpace(tag) == "" || len(tag) > 64 {
			return ErrInvalidArgument
		}
	}
	for _, e := range d.Entities {
		if !ValidateEntityType(e.Type) || strings.TrimSpace(e.ID) == "" {
			return ErrInvalidArgument
		}
	}
	if !d.Status.IsValid() {
		return ErrInvalidArgument
	}
	return nil
}

// ValidateForPublish 发布前置校验：正文非空。
func (d *Document) ValidateForPublish() error {
	if err := d.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(d.ContentMD) == "" {
		return ErrFailedPrecondition
	}
	return nil
}

// Version 不可变版本快照。
type Version struct {
	VersionID     string
	DocumentID    string
	Version       int
	Title         string
	ContentMD     string
	Tags          []string
	ChangeSummary string
	CreatedBy     string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// DocumentFilter 检索过滤。
type DocumentFilter struct {
	Status   string // 空=全部；仅合法状态值生效
	Keyword  string // 标题/摘要/正文 ILIKE
	Tag      string
	Limit    int
	Offset   int
}
