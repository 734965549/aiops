package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// SetKnowledge 注入知识沉淀能力；nil 表示关闭（回答与未接入知识时一致）。
func (s *ChatService) SetKnowledge(knowledge KnowledgeStore) {
	if s == nil {
		return
	}
	s.knowledge = knowledge
}

// injectKnowledge 取生效知识并写入上下文：附加段进 system prompt，条目进 references。
// 任何失败只记录状态，不阻断回答。
func (s *ChatService) injectKnowledge(ctx context.Context, session *domain.Session, data *chatContextData) {
	if s.knowledge == nil {
		data.KnowledgeStatus = KnowledgeStatusSkipped
		return
	}
	applicationID := session.Context.ApplicationID
	resourceType := session.Context.ResourceType
	if data.Alert != nil {
		if applicationID == "" {
			applicationID = data.Alert.ApplicationID
		}
		if resourceType == "" {
			resourceType = data.Alert.ResourceType
		}
	}
	injection := s.knowledge.Injection(ctx, applicationID, resourceType)
	data.KnowledgeStatus = injection.Status
	if len(injection.Items) == 0 {
		return
	}
	data.KnowledgeItems = injection.Items
	data.KnowledgeAppendix = injection.Appendix
	for _, item := range injection.Items {
		data.References = append(data.References, domain.Reference{
			Type: "knowledge_item", ID: item.ItemID, Label: item.Title,
		})
	}
	logger.From(ctx).Info("ai chat knowledge injected",
		logger.String("session_id", session.SessionID),
		logger.Int("knowledge_used", len(injection.Items)))
}

// knowledgeItemIDs 提取本轮注入的条目 ID（用于命中统计）。
func knowledgeItemIDs(items []domain.KnowledgeItem) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.ItemID)
	}
	return out
}

// knowledgeIDsFromReferences 从已落库的 references 还原注入过的知识条目。
func knowledgeIDsFromReferences(refs []domain.Reference) []string {
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		if ref.Type == "knowledge_item" {
			out = append(out, ref.ID)
		}
	}
	return out
}

// recordKnowledgeInjection 累加命中次数；失败只记日志。
func (s *ChatService) recordKnowledgeInjection(ctx context.Context, items []domain.KnowledgeItem) {
	if s == nil || s.knowledge == nil || len(items) == 0 {
		return
	}
	s.knowledge.RecordInjection(ctx, knowledgeItemIDs(items))
}

// syncKnowledgeFeedback 把反馈回写到注入过的知识条目（有效 → useful，无效 → 低效评估）。
func (s *ChatService) syncKnowledgeFeedback(ctx context.Context, message *domain.Message, feedback domain.Feedback) {
	if s == nil || s.knowledge == nil || message == nil {
		return
	}
	ids := knowledgeIDsFromReferences(message.References)
	if len(ids) == 0 {
		return
	}
	switch feedback {
	case domain.FeedbackValid:
		s.knowledge.RecordUsageByFeedback(ctx, ids, true)
	case domain.FeedbackInvalid:
		s.knowledge.RecordUsageByFeedback(ctx, ids, false)
	}
}

// KnowledgeDoc 知识库文档注入视图（批次 N4d）。
// 批次 W8b 起 Excerpt 携带正文最优分片（RAG-lite，≤600 字符/片）——
// 保留 Summary 作为分片为空时的退化呈现；注入体积由分片上限与 top-N 双重有界。
type KnowledgeDoc struct {
	DocumentID string
	Title      string
	Summary    string
	Excerpt    string
	Tags       []string
}

// KnowledgeDocSearcher 知识库检索端口（internal/knowledge 适配实现）。
type KnowledgeDocSearcher interface {
	SearchPublishedForInjection(ctx context.Context, keyword string, limit int) ([]KnowledgeDoc, error)
}

// SetKnowledgeDocs 注入知识库文档检索能力；nil 表示关闭。
func (s *ChatService) SetKnowledgeDocs(searcher KnowledgeDocSearcher) {
	if s == nil {
		return
	}
	s.knowledgeDocs = searcher
}

// injectKnowledgeDocs 按告警标题/用户问题关键字检索 published 文档，
// 摘要注入 system prompt 附加段，条目进 references。任何失败只记状态不阻断回答。
func (s *ChatService) injectKnowledgeDocs(ctx context.Context, session *domain.Session, question string, data *chatContextData) {
	if s.knowledgeDocs == nil {
		return
	}
	keyword := ""
	if data.Alert != nil {
		keyword = strings.TrimSpace(data.Alert.Name)
	}
	if keyword == "" {
		keyword = strings.TrimSpace(question)
		if len(keyword) > 64 {
			keyword = keyword[:64]
		}
	}
	if keyword == "" {
		return
	}
	docs, err := s.knowledgeDocs.SearchPublishedForInjection(ctx, keyword, 3)
	if err != nil || len(docs) == 0 {
		return
	}
	var b strings.Builder
	b.WriteString("运维知识库参考（人工策划文档，含正文最优分片）：")
	for _, doc := range docs {
		b.WriteString("\n- 《" + doc.Title + "》")
		if summary := strings.TrimSpace(doc.Summary); summary != "" {
			b.WriteString("：" + summary)
		}
		// 批次 W8b RAG-lite：正文最优分片注入——模型可见实际处置内容而非仅摘要。
		if excerpt := strings.TrimSpace(doc.Excerpt); excerpt != "" {
			b.WriteString("\n  正文摘录：" + excerpt)
		}
		data.References = append(data.References, domain.Reference{
			Type: "knowledge_document", ID: doc.DocumentID, Label: doc.Title,
		})
	}
	data.KnowledgeDocAppendix = b.String()
	data.KnowledgeDocsUsed = len(docs)
	logger.From(ctx).Info("ai chat knowledge docs injected",
		logger.String("session_id", session.SessionID),
		logger.Int("knowledge_docs_used", len(docs)))
}
