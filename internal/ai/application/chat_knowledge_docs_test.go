package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
)

// fakeKnowledgeDocSearcher 知识库检索端口替身（批次 N4d 测试）。
type fakeKnowledgeDocSearcher struct {
	docs       []KnowledgeDoc
	gotKeyword string
	calls      int
}

func (f *fakeKnowledgeDocSearcher) SearchPublishedForInjection(_ context.Context, keyword string, _ int) ([]KnowledgeDoc, error) {
	f.calls++
	f.gotKeyword = keyword
	return f.docs, nil
}

func TestSendMessageInjectsKnowledgeDocs(t *testing.T) {
	svc, repo, _, chat, audit, _ := newChatTestService(t)
	searcher := &fakeKnowledgeDocSearcher{docs: []KnowledgeDoc{
		{DocumentID: "doc-1", Title: "连接池耗尽处置", Summary: "先回收空闲连接", Tags: []string{"rds"}},
	}}
	svc.SetKnowledgeDocs(searcher)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "数据库连接池打满怎么办",
		Context: &domain.SessionContext{Page: "alerts", AlertID: "a1", ApplicationID: "app-1"},
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if searcher.calls == 0 {
		t.Fatal("doc searcher not invoked")
	}
	// 文档摘要进 system prompt 且在固定安全约束之后。
	if !strings.Contains(chat.system, "连接池耗尽处置") || !strings.Contains(chat.system, "先回收空闲连接") {
		t.Fatalf("knowledge doc appendix missing: %s", chat.system)
	}
	if strings.Index(chat.system, "只依据") > strings.Index(chat.system, "连接池耗尽处置") {
		t.Fatal("doc appendix must not precede the fixed safety prompt")
	}
	// references 打 knowledge_document 类型。
	found := false
	for _, ref := range result.References {
		if ref.Type == "knowledge_document" && ref.ID == "doc-1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("knowledge_document reference missing: %+v", result.References)
	}
	// 审计扩展计数。
	var chatAudit *AuditRecord
	for i := range audit.rows {
		if audit.rows[i].Action == AuditChatMessage {
			chatAudit = &audit.rows[i]
		}
	}
	if chatAudit == nil || chatAudit.Payload["knowledge_docs_used"] != 1 {
		t.Fatalf("unexpected knowledge_docs_used audit: %+v", chatAudit)
	}
}

func TestSendMessageNoKnowledgeDocsWhenSearcherEmpty(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	svc.SetKnowledgeDocs(&fakeKnowledgeDocSearcher{})
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})

	_, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "hi",
		Context: &domain.SessionContext{Page: "alerts", AlertID: "a1"},
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if strings.Contains(chat.system, "运维知识库参考") {
		t.Fatal("empty searcher must not inject doc appendix")
	}
}
