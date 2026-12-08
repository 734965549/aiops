package domain

import (
	"strings"
	"time"
)

// Category 知识分类（批次 W8a）：受管列表，文档按 name 引用。
type Category struct {
	CategoryID  string    `json:"category_id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Enabled     bool      `json:"enabled"`
	SortOrder   int       `json:"sort_order"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (c *Category) Validate() error {
	if c == nil {
		return ErrInvalidArgument
	}
	name := strings.TrimSpace(c.Name)
	if name == "" || len(name) > 128 {
		return ErrInvalidArgument
	}
	c.Name = name
	if len(c.Description) > 512 {
		return ErrInvalidArgument
	}
	return nil
}
