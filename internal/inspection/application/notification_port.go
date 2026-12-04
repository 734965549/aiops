package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/inspection/domain"
)

// NotificationSendCommand 巡检上下文的通知命令——Inspection 定义端口、Notification 实现，
// 依赖方向保持 notification 不感知巡检业务（ops/notification-contract.md §4）。
type NotificationSendCommand struct {
	ChannelID  string
	TemplateID string
	Vars       map[string]string
	Title      string
	Content    string
	SourceType string
	SourceID   string
}

// NotificationSender 通知发送端口（装配层注入；nil 表示未装配，通知跳过）。
type NotificationSender interface {
	SendNotification(ctx context.Context, cmd NotificationSendCommand) error
}

// SourceTypeInspectionRecommendation 建议生成事件类型（契约事件目录登记）。
const SourceTypeInspectionRecommendation = "inspection_recommendation"

// notifyRecommendationsGenerated 巡检 run 成功落库后的通知钩子：
// 策略级开关默认关闭；每次 run 发送一封摘要（非逐建议轰炸）；
// 发送失败不阻断 run 完成——巡检主链路优先，失败语义体现在通知发送记录本身。
func (s *RunService) notifyRecommendationsGenerated(ctx context.Context, policy *domain.InspectionPolicy, run *domain.InspectionRun, recs []domain.Recommendation) {
	if s.notifier == nil || policy == nil || !policy.NotifyEnabled {
		return
	}
	if strings.TrimSpace(policy.NotifyChannelID) == "" || len(recs) == 0 {
		return
	}
	const maxTitles = 5
	var lines []string
	for i, rec := range recs {
		if i >= maxTitles {
			lines = append(lines, fmt.Sprintf("…及其余 %d 条", len(recs)-maxTitles))
			break
		}
		lines = append(lines, fmt.Sprintf("- [%s] %s", rec.RiskLevel, rec.Title))
	}
	content := fmt.Sprintf("巡检运行 %s 生成 %d 条建议：\n%s", run.RunID, len(recs), strings.Join(lines, "\n"))
	_ = s.notifier.SendNotification(ctx, NotificationSendCommand{
		ChannelID:  policy.NotifyChannelID,
		TemplateID: policy.NotifyTemplateID,
		Vars: map[string]string{
			"run_id": run.RunID, "policy_name": policy.Name,
			"rec_count": fmt.Sprintf("%d", len(recs)),
		},
		Title:      fmt.Sprintf("巡检建议生成：%s（%d 条）", policy.Name, len(recs)),
		Content:    content,
		SourceType: SourceTypeInspectionRecommendation,
		SourceID:   run.RunID,
	})
}
