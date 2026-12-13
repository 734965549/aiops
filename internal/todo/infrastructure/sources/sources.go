// Package sources 各模块待办供数适配器（批次 W5）。
// 聚合层不反向耦合——适配器在装配层注入，直接包装各模块 application 服务的公开查询。
package sources

import (
	"context"
	"time"

	alertapp "github.com/734965549/aiops/internal/alert/application"
	approvalapp "github.com/734965549/aiops/internal/approval/application"
	approvaldomain "github.com/734965549/aiops/internal/approval/domain"
	execapp "github.com/734965549/aiops/internal/execution/application"
	ticketapp "github.com/734965549/aiops/internal/ticket/application"
	ticketdomain "github.com/734965549/aiops/internal/ticket/domain"
	"github.com/734965549/aiops/internal/todo/application"
)

// ApprovalSource 待我审批。
type ApprovalSource struct {
	svc *approvalapp.Service
}

func NewApprovalSource(svc *approvalapp.Service) *ApprovalSource {
	return &ApprovalSource{svc: svc}
}

func (s *ApprovalSource) filter(userID string) approvalapp.Filter {
	return approvalapp.Filter{ApproverID: userID, Status: string(approvaldomain.StatusPending), Limit: 20}
}

func (s *ApprovalSource) Count(ctx context.Context, userID string) (int64, error) {
	_, total, err := s.svc.List(ctx, s.filter(userID))
	return total, err
}

func (s *ApprovalSource) List(ctx context.Context, userID string, limit int) ([]application.Item, error) {
	f := s.filter(userID)
	f.Limit = limit
	items, _, err := s.svc.List(ctx, f)
	if err != nil {
		return nil, err
	}
	out := make([]application.Item, 0, len(items))
	for i := range items {
		out = append(out, application.Item{
			Category: application.CategoryApproval, ObjectID: items[i].ApprovalID,
			Title: items[i].Title, Status: string(items[i].Status), RiskLevel: string(items[i].RiskLevel),
			SourceName: items[i].ApplicantName, Path: "/approvals",
			CreatedAt: items[i].CreatedAt,
		})
	}
	return out, nil
}

// MineApprovalSource 我发起的审批。
type MineApprovalSource struct {
	svc *approvalapp.Service
}

func NewMineApprovalSource(svc *approvalapp.Service) *MineApprovalSource {
	return &MineApprovalSource{svc: svc}
}

func (s *MineApprovalSource) filter(userID string) approvalapp.Filter {
	return approvalapp.Filter{ApplicantID: userID, Status: string(approvaldomain.StatusPending), Limit: 20}
}

func (s *MineApprovalSource) Count(ctx context.Context, userID string) (int64, error) {
	_, total, err := s.svc.List(ctx, s.filter(userID))
	return total, err
}

func (s *MineApprovalSource) List(ctx context.Context, userID string, limit int) ([]application.Item, error) {
	f := s.filter(userID)
	f.Limit = limit
	items, _, err := s.svc.List(ctx, f)
	if err != nil {
		return nil, err
	}
	out := make([]application.Item, 0, len(items))
	for i := range items {
		out = append(out, application.Item{
			Category: application.CategoryMine, ObjectID: items[i].ApprovalID,
			Title: items[i].Title, Status: string(items[i].Status), RiskLevel: string(items[i].RiskLevel),
			SourceName: "我", Path: "/approvals",
			CreatedAt: items[i].CreatedAt,
		})
	}
	return out, nil
}

// ExecutionSource 待确认执行（pending_confirm）。
type ExecutionSource struct {
	svc *execapp.TaskService
}

func NewExecutionSource(svc *execapp.TaskService) *ExecutionSource {
	return &ExecutionSource{svc: svc}
}

func (s *ExecutionSource) query() execapp.TaskListQuery {
	return execapp.TaskListQuery{Status: "pending_confirm", PageSize: 20, Page: 1}
}

func (s *ExecutionSource) Count(ctx context.Context, _ string) (int64, error) {
	_, total, err := s.svc.List(ctx, s.query())
	return total, err
}

func (s *ExecutionSource) List(ctx context.Context, _ string, limit int) ([]application.Item, error) {
	q := s.query()
	q.PageSize = limit
	items, _, err := s.svc.List(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]application.Item, 0, len(items))
	for i := range items {
		out = append(out, application.Item{
			Category: application.CategoryExecution, ObjectID: items[i].ID,
			Title: items[i].Name, Status: items[i].Status, RiskLevel: items[i].RiskLevel,
			SourceName: items[i].TargetName, Path: "/executions",
			CreatedAt: time.Unix(items[i].CreatedAt, 0).UTC(),
		})
	}
	return out, nil
}

// AlertSource 待处理告警（活跃未关闭的 new/acknowledged）。
type AlertSource struct {
	svc *alertapp.AlertService
}

func NewAlertSource(svc *alertapp.AlertService) *AlertSource {
	return &AlertSource{svc: svc}
}

func (s *AlertSource) query() alertapp.AlertListQuery {
	return alertapp.AlertListQuery{Status: "new,acknowledged", ActiveOnly: true, PageSize: 20, Page: 1}
}

func (s *AlertSource) Count(ctx context.Context, _ string) (int64, error) {
	_, total, err := s.svc.List(ctx, s.query())
	return total, err
}

func (s *AlertSource) List(ctx context.Context, _ string, limit int) ([]application.Item, error) {
	q := s.query()
	q.PageSize = limit
	items, _, err := s.svc.List(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]application.Item, 0, len(items))
	for i := range items {
		out = append(out, application.Item{
			Category: application.CategoryAlert, ObjectID: items[i].ID,
			Title: items[i].Name, Status: items[i].Status, RiskLevel: items[i].Severity,
			SourceName: items[i].ResourceName, Path: "/alerts",
			CreatedAt: time.Unix(items[i].CreatedAt, 0).UTC(),
		})
	}
	return out, nil
}

// TicketSource 待处理工单（指派给我的 open/in_progress——两次查询合并）。
type TicketSource struct {
	svc *ticketapp.Service
}

func NewTicketSource(svc *ticketapp.Service) *TicketSource {
	return &TicketSource{svc: svc}
}

func (s *TicketSource) Count(ctx context.Context, userID string) (int64, error) {
	var total int64
	for _, status := range []string{"open", "in_progress"} {
		_, n, err := s.svc.List(ctx, ticketdomain.Filter{AssigneeID: userID, Status: status, PageSize: 1}, userID)
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

func (s *TicketSource) List(ctx context.Context, userID string, limit int) ([]application.Item, error) {
	out := []application.Item{}
	for _, status := range []string{"open", "in_progress"} {
		items, _, err := s.svc.List(ctx, ticketdomain.Filter{AssigneeID: userID, Status: status, PageSize: limit}, userID)
		if err != nil {
			return nil, err
		}
		for i := range items {
			out = append(out, application.Item{
				Category: application.CategoryTicket, ObjectID: items[i].TicketID,
				Title: items[i].Title, Status: string(items[i].Status), RiskLevel: string(items[i].Priority),
				SourceName: items[i].CreatorName, Path: "/tickets",
				CreatedAt: items[i].CreatedAt,
			})
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
