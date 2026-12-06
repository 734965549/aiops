package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
)

// 分享只读视图必须携带用户消息附图（W3c 定向验证）：
// 会话详情与分享共用 toMessageView，images 经 images_json 持久化回放。
func TestViewSharedSessionIncludesMessageImages(t *testing.T) {
	svc, repo, _, _, _, _ := newChatTestService(t)
	shares := newFakeShareRepo()
	svc.SetShares(shares)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts"})
	repo.messages["s-1"] = append(repo.messages["s-1"],
		domain.Message{
			MessageID: "m-u", SessionID: "s-1", Role: domain.RoleUser, Content: "看图分析",
			Images: []string{"data:image/png;base64,iVBORw0KGgoAAAANSUhEUg=="},
		},
	)

	created, err := svc.CreateShare(context.Background(), CreateChatShareInput{UserID: "u-1", SessionID: "s-1"})
	if err != nil {
		t.Fatalf("create share: %v", err)
	}
	detail, err := svc.ViewSharedSession(context.Background(), "u-2", created.Token)
	if err != nil {
		t.Fatalf("view shared session: %v", err)
	}
	if len(detail.Messages) != 1 {
		t.Fatalf("messages = %d, want 1", len(detail.Messages))
	}
	images := detail.Messages[0].Images
	if len(images) != 1 || images[0] != "data:image/png;base64,iVBORw0KGgoAAAANSUhEUg==" {
		t.Fatalf("shared view must carry user images, got %+v", images)
	}
}
