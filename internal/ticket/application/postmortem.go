package application

import (
	"context"
	"fmt"
	"strings"

	apperr "github.com/734965549/aiops/pkg/errors"
)

// postmortemSystemPrompt 约束输出为四段式 markdown 复盘：事件经过/根因/
// 处置/改进措施。只基于输入事实——复盘将被人审阅入库，臆造事实会污染知识库。
const postmortemSystemPrompt = `你是运维复盘助手。根据用户提供的工单标题、描述、状态轨迹、参与人、关联对象与评论时间线，输出一份中文处理复盘，要求：
1. 使用 markdown 格式，固定四个二级标题：## 事件经过、## 根因分析、## 处置过程、## 改进措施。
2. 只基于输入事实，不臆造根因、时间、人员或结论；信息不足处直接写明"暂无足够信息"。
3. 改进措施必须可执行（动词开头、可验收），不超过 5 条；无足够依据时写明"暂无足够信息提出改进措施"。
4. 总长度不超过 800 字。`

// postmortemInputLimits 输入规模截断：单条评论截 300 字符、最多取最近 30 条
// 评论（复盘聚焦处置后段）；超出在输入尾部如实标注，不静默丢弃。
const (
	postmortemMaxComments     = 30
	postmortemMaxCommentRunes = 300
)

// GeneratePostmortem 生成工单 AI 处理复盘（批次 X3）。输出不落库——与
// ai-summary 同一易失视图语义：复盘内容随评论增长变化，是否沉淀知识库
// 由人决定（前端「存为知识库草稿」走 knowledge 既有创建链路，人工策划原则）。
// 审计只记动作与输入规模，不记模型输出全文。
func (s *Service) GeneratePostmortem(ctx context.Context, actor Actor, ticketID string, model SummaryModelPort) (string, error) {
	if model == nil || !model.Available() {
		return "", apperr.New(apperr.CodeUnavailable, "no enabled chat model for ticket postmortem")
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
	fmt.Fprintf(&b, "工单标题：%s\n分类：%s\n优先级：%s\n当前状态：%s\n创建人：%s\n负责人：%s\n描述：%s\n",
		ticket.Title, ticket.Category, ticket.Priority, ticket.Status,
		ticket.CreatorName, valueOrDash(ticket.AssigneeName), valueOrDash(ticket.Description))
	if ticket.ResolvedAt != nil {
		fmt.Fprintf(&b, "解决时间：%s\n", ticket.ResolvedAt.Format("2006-01-02 15:04"))
	}
	if ticket.ClosedAt != nil {
		fmt.Fprintf(&b, "关闭时间：%s\n", ticket.ClosedAt.Format("2006-01-02 15:04"))
	}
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
	truncated := false
	if len(comments) > postmortemMaxComments {
		comments = comments[len(comments)-postmortemMaxComments:]
		truncated = true
	}
	if len(comments) > 0 {
		b.WriteString("评论时间线（按时间升序）：\n")
		for _, c := range comments {
			content := c.Content
			if rs := []rune(content); len(rs) > postmortemMaxCommentRunes {
				content = string(rs[:postmortemMaxCommentRunes]) + "…"
				truncated = true
			}
			fmt.Fprintf(&b, "- [%s] %s：%s\n", c.CreatedAt.Format("2006-01-02 15:04"), c.AuthorName, content)
		}
	} else {
		b.WriteString("评论：暂无\n")
	}
	if truncated {
		b.WriteString("（输入已按规模截断：仅含最近 30 条评论、单条评论限 300 字符）\n")
	}

	out, err := model.CompleteAnalysis(ctx, postmortemSystemPrompt, b.String())
	if err != nil {
		return "", mapError(err)
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return "", apperr.New(apperr.CodeUnavailable, "ticket postmortem model returned empty content")
	}
	s.recordAudit(ctx, "ai_postmortem", ticket.TicketID, actor, map[string]any{
		"comment_count": len(comments), "link_count": len(links), "input_truncated": truncated,
	})
	return out, nil
}
