package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/incident/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// PublishPostmortem 发布复盘（独立权限 postmortem）：结构化字段必填、
// 状态必须为 resolved；发布后进入终态并写时间线。
func (s *Service) PublishPostmortem(ctx context.Context, actor Actor, incidentID, conclusion, actionItems string) (*domain.Incident, error) {
	conclusion = strings.TrimSpace(conclusion)
	if conclusion == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "postmortem conclusion is required")
	}
	incident, err := s.repo.GetByID(ctx, strings.TrimSpace(incidentID))
	if err != nil {
		return nil, mapError(err)
	}
	if incident.Status != domain.StatusResolved {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "only resolved incident can publish postmortem")
	}
	now := s.now().UTC()
	incident.PostmortemConclusion = conclusion
	incident.PostmortemActionItems = strings.TrimSpace(actionItems)
	incident.PostmortemAt = &now
	incident.Status = domain.StatusPostmortem
	if err := s.repo.Update(ctx, incident); err != nil {
		return nil, mapError(err)
	}
	s.addEvent(ctx, incident.IncidentID, domain.EventPostmortem, actor, "复盘发布")
	s.recordAudit(ctx, "publish_postmortem", incident.IncidentID, actor, nil)
	return incident, nil
}

// CreateKnowledgeDraft 复盘知识沉淀（W3c）：以事件事实组装 markdown
// 草稿进知识库；幂等键为事件 ID——重复沉淀报 412（草稿去重由调用方
// 检查 entities 关联；v1 如实登记重复创建由知识库标题去重兜底）。
func (s *Service) CreateKnowledgeDraft(ctx context.Context, actor Actor, incidentID string) (string, error) {
	if s.knowledge == nil {
		return "", apperr.New(apperr.CodeUnavailable, "knowledge draft creator is not configured")
	}
	incident, err := s.repo.GetByID(ctx, strings.TrimSpace(incidentID))
	if err != nil {
		return "", mapError(err)
	}
	if incident.Status != domain.StatusPostmortem {
		return "", apperr.New(apperr.CodeFailedPrecondition, "knowledge precipitation requires postmortem published")
	}
	var b strings.Builder
	b.WriteString("## 事件概述\n\n" + incident.Title + "\n\n" + orEmpty(incident.Summary) + "\n\n")
	b.WriteString("- 级别：" + string(incident.Severity) + "\n")
	b.WriteString("- 影响范围：" + orEmpty(incident.ImpactScope) + "\n\n")
	b.WriteString("## 根因\n\n" + orEmpty(incident.RootCause) + "\n\n")
	b.WriteString("## 处置过程\n\n" + orEmpty(incident.ResolutionSummary) + "\n\n")
	b.WriteString("## 复盘结论\n\n" + orEmpty(incident.PostmortemConclusion) + "\n\n")
	if incident.PostmortemActionItems != "" {
		b.WriteString("## 改进措施\n\n" + incident.PostmortemActionItems + "\n")
	}
	docID, err := s.knowledge.CreateDraft(ctx, actor, "[事件复盘] "+incident.Title, b.String(), []KnowledgeEntity{
		{Type: "incident", ID: incident.IncidentID},
	})
	if err != nil {
		return "", mapError(err)
	}
	// 终态冻结豁免：知识沉淀是复盘后的设计内工作流，直接经仓储建立关联（不经过冻结的公开 AddLink）。
	if err := s.repo.AddLink(ctx, &domain.Link{
		IncidentID: incident.IncidentID, ObjectType: domain.LinkKnowledge, ObjectID: docID,
		CreatedBy: actor.UserID, CreatedAt: s.now().UTC(),
	}); err != nil {
		return "", mapError(err)
	}
	s.addEvent(ctx, incident.IncidentID, domain.EventKnowledgeDraft, actor, "知识草稿 "+docID)
	s.recordAudit(ctx, "create_knowledge_draft", incident.IncidentID, actor, map[string]any{"document_id": docID})
	return docID, nil
}

func orEmpty(v string) string {
	if strings.TrimSpace(v) == "" {
		return "（未记录）"
	}
	return v
}

// Timeline 聚合时间线：事件自身事件 + 关联告警时间线合并（按时间升序）。
// 关联对象读取 best-effort——单告警读取失败不阻塞整体视图（降级条目省略，
// 与平台降级语义一致）；未注入 reader 时只含事件自身。
func (s *Service) Timeline(ctx context.Context, incidentID string) ([]TimelineItem, error) {
	events, err := s.repo.ListEvents(ctx, strings.TrimSpace(incidentID))
	if err != nil {
		return nil, mapError(err)
	}
	out := make([]TimelineItem, 0, len(events)+8)
	for _, e := range events {
		out = append(out, TimelineItem{
			Source: "incident", SourceID: e.IncidentID, EventType: string(e.EventType),
			ActorName: e.ActorName, Message: e.Message, CreatedAt: e.CreatedAt,
		})
	}
	if s.alerts != nil {
		links, err := s.repo.ListLinks(ctx, strings.TrimSpace(incidentID))
		if err == nil {
			for _, l := range links {
				if l.ObjectType != domain.LinkAlert {
					continue
				}
				entries, err := s.alerts.ListAlertEvents(ctx, l.ObjectID)
				if err != nil {
					continue // best-effort 降级
				}
				for _, entry := range entries {
					out = append(out, TimelineItem{
						Source: "alert", SourceID: entry.AlertID, EventType: entry.EventType,
						Message: entry.Message, CreatedAt: entry.CreatedAt,
					})
				}
			}
		}
	}
	// 时间升序稳定排序（同刻事件自身优先——复盘叙事先因后果）。
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].CreatedAt.Before(out[j-1].CreatedAt); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}
