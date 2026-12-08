// Package application 待办聚合层（批次 W5）。
// 跨模块只读聚合——不反向耦合：各模块以 Source 端口供数，聚合层只做归一化与合并。
// 明细级权限仍由各模块自身接口把关（用户跳转后鉴权），聚合层只暴露用户相关计数与摘要。
package application

import (
	"context"
	"time"
)

// Category 待办类别。
type Category string

const (
	CategoryApproval  Category = "approval"  // 待我审批
	CategoryExecution Category = "execution" // 待确认执行
	CategoryAlert     Category = "alert"     // 待处理告警（活跃未认领/未处理）
	CategoryTicket    Category = "ticket"    // 待处理工单（指派给我）
	CategoryMine      Category = "mine"      // 我发起的审批
)

// Item 归一化待办条目。
type Item struct {
	Category   Category  `json:"category"`
	ObjectID   string    `json:"object_id"`
	Title      string    `json:"title"`
	Status     string    `json:"status"`
	RiskLevel  string    `json:"risk_level"`  // approval/execution 用 risk；alert 用 severity
	SourceName string    `json:"source_name"` // 来源描述（申请人/告警源/工单创建人）
	Path       string    `json:"path"`        // 前端跳转路径
	CreatedAt  time.Time `json:"created_at"`
}

// Source 模块待办供数端口（每模块一个适配器实现）。
type Source interface {
	Count(ctx context.Context, userID string) (int64, error)
	List(ctx context.Context, userID string, limit int) ([]Item, error)
}

// Summary 待办汇总（导航角标 + 页头统计）。
type Summary struct {
	PendingApprovals  int64 `json:"pending_approvals"`
	PendingExecutions int64 `json:"pending_executions"`
	ActiveAlerts      int64 `json:"active_alerts"`
	MyTickets         int64 `json:"my_tickets"`
	MyApprovals       int64 `json:"my_approvals"`
	Total             int64 `json:"total"`
}

type Service struct {
	sources map[Category]Source
}

func NewService() *Service {
	return &Service{sources: map[Category]Source{}}
}

// RegisterSource 装配层注入各模块供数源。
func (s *Service) RegisterSource(category Category, source Source) {
	if source != nil {
		s.sources[category] = source
	}
}

// Summary 汇总计数：单源失败降级为 0（best-effort，计数不阻塞工作台）。
func (s *Service) Summary(ctx context.Context, userID string) Summary {
	out := Summary{}
	count := func(c Category) int64 {
		src, ok := s.sources[c]
		if !ok {
			return 0
		}
		n, err := src.Count(ctx, userID)
		if err != nil {
			return 0
		}
		return n
	}
	out.PendingApprovals = count(CategoryApproval)
	out.PendingExecutions = count(CategoryExecution)
	out.ActiveAlerts = count(CategoryAlert)
	out.MyTickets = count(CategoryTicket)
	out.MyApprovals = count(CategoryMine)
	// total 只计可操作的待办（mine 是 informational 不计入角标）。
	out.Total = out.PendingApprovals + out.PendingExecutions + out.ActiveAlerts + out.MyTickets
	return out
}

// List 按类别取待办条目（limit 上限 50 防聚合层放大查询）。
func (s *Service) List(ctx context.Context, userID string, category string, limit int) ([]Item, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	src, ok := s.sources[Category(category)]
	if !ok {
		return []Item{}, nil
	}
	return src.List(ctx, userID, limit)
}
