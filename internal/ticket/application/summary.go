package application

import (
	"context"
	"fmt"
	"strings"

	apperr "github.com/734965549/aiops/pkg/errors"
)

// SummaryModelPort 工单 AI 摘要模型端口（批次 W2d）——与巡检分析同一先例：
// 结构化单发，输出校验在调用方，适配器不解释内容。
type SummaryModelPort interface {
	Available() bool
	CompleteAnalysis(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// summarySystemPrompt 约束输出为纯文本摘要：不换行符列表以外格式，
// 不臆造工单中不存在的事实。
const summarySystemPrompt = `你是运维工单协同助手的摘要器。根据用户提供的工单标题、描述、状态、关联对象与评论时间线，输出一份简洁中文摘要，要求：
1. 三段以内纯文本：问题概述、处理进展、当前状态与建议下一步。
2. 只基于输入事实，不臆造根因、时间、人员或结论；信息不足处直接说明"暂无足够信息"。
3. 不使用 markdown 标题或代码块；可以用短横线列表。
4. 总长度不超过 300 字。`

// GenerateSummary 生成工单 AI 摘要（一键触发，不落库——摘要是易失视图，
// 内容随评论增长变化；审计记录生成动作不含模型输出全文）。
func (s *Service) GenerateSummary(ctx context.Context, actor Actor, ticketID string, model SummaryModelPort) (string, error) {
	if model == nil || !model.Available() {
		return "", apperr.New(apperr.CodeUnavailable, "no enabled chat model for ticket summary")
	}
	ticket, err := s.repo.GetByID(ctx, strings.TrimSpace(ticketID))
	if err != nil {
		return "", mapError(err)
	}
	// 批次 G1：对象级数据范围判定——AI 输入携带工单全文，可见性闸门必须先于取证。
	if err := s.checkScope(ctx, ticketID, actor.UserID); err != nil {
		return "", err
	}
	comments, err := s.repo.ListComments(ctx, ticket.TicketID)
	if err != nil {
		return "", mapError(err)
	}
	links, err := s.repo.ListLinks(ctx, ticket.TicketID)
	if err != nil {
		return "", mapError(err)
	}
	participants, err := s.repo.ListParticipants(ctx, ticket.TicketID)
	if err != nil {
		return "", mapError(err)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "工单标题：%s\n分类：%s\n优先级：%s\n状态：%s\n创建人：%s\n负责人：%s\n描述：%s\n",
		ticket.Title, ticket.Category, ticket.Priority, ticket.Status,
		ticket.CreatorName, valueOrDash(ticket.AssigneeName), valueOrDash(ticket.Description))
	if len(participants) > 0 {
		names := make([]string, 0, len(participants))
		for _, p := range participants {
			names = append(names, p.DisplayName+"("+string(p.Role)+")")
		}
		fmt.Fprintf(&b, "参与人：%s\n", strings.Join(names, "、"))
	}
	if len(links) > 0 {
		items := make([]string, 0, len(links))
		for _, l := range links {
			items = append(items, string(l.ObjectType)+"/"+l.ObjectID)
		}
		fmt.Fprintf(&b, "关联对象：%s\n", strings.Join(items, "、"))
	}
	if len(comments) > 0 {
		b.WriteString("评论时间线（按时间升序）：\n")
		for _, c := range comments {
			fmt.Fprintf(&b, "- [%s] %s：%s\n", c.CreatedAt.Format("2006-01-02 15:04"), c.AuthorName, c.Content)
		}
	} else {
		b.WriteString("评论：暂无\n")
	}

	out, err := model.CompleteAnalysis(ctx, summarySystemPrompt, b.String())
	if err != nil {
		return "", mapError(err)
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return "", apperr.New(apperr.CodeUnavailable, "ticket summary model returned empty content")
	}
	// 审计只记动作与输入规模，不记模型输出全文（输出非事实源且可能很长）。
	s.recordAudit(ctx, "ai_summary", ticket.TicketID, actor, map[string]any{
		"comment_count": len(comments), "link_count": len(links),
	})
	return out, nil
}

func valueOrDash(v string) string {
	if strings.TrimSpace(v) == "" {
		return "-"
	}
	return v
}
