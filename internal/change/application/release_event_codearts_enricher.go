package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/change/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// ReleaseEventCodeArtsEnricher 用 CodeArts 流水线记录补全 CCE 发版事件的
// operator_name / commit_id / change_url（步骤 12.3）。
//
// 合并纪律：
//   - 流水线产物镜像标签与 CCE images_after 一致时合并；
//   - 拿不到镜像标签时，要求流水线名与服务名/工作负载名完全一致且部署时间（流水线结束/开始时间）
//     与 CCE 换版开始时间相差 ≤10 分钟；命中多个不合并；
//   - 只填空白字段，不改 CCE 给出的时间/版本/状态；流水线有记录而 CCE 无变化不生成发版事件；
//   - 不保存提交说明、代码仓地址和构建参数（CodeArtsPipelineRun 结构本身不含这些字段）。
const codeArtsMatchWindow = 10 * time.Minute

// ReleaseEventCodeArtsEnricher 执行一轮 CodeArts 补全。
type ReleaseEventCodeArtsEnricher struct {
	repo   ReleaseEventRepository
	source CodeArtsPipelineSource
	now    func() time.Time
}

func NewReleaseEventCodeArtsEnricher(repo ReleaseEventRepository, source CodeArtsPipelineSource) *ReleaseEventCodeArtsEnricher {
	return &ReleaseEventCodeArtsEnricher{repo: repo, source: source, now: time.Now}
}

// RunOnce 返回补全条数、跳过条数；源/仓储失败返回 error（下轮重试）。
func (e *ReleaseEventCodeArtsEnricher) RunOnce(ctx context.Context) (int, int, error) {
	if e == nil || e.repo == nil || e.source == nil {
		return 0, 0, nil
	}
	now := e.now().UTC()
	from := now.Add(-24 * time.Hour)
	events, _, err := e.repo.List(ctx, ReleaseEventFilter{
		Origin: string(domain.ReleaseOriginCCE), StartedFrom: &from, StartedTo: &now, Limit: 200,
	})
	if err != nil {
		logger.From(ctx).Warn("codearts enrichment list release events failed", logger.Error(err))
		return 0, 0, err
	}
	if len(events) == 0 {
		return 0, 0, nil
	}
	serviceNames := make([]string, 0, len(events)*2)
	seenName := map[string]bool{}
	for i := range events {
		event := &events[i]
		if strings.TrimSpace(event.OperatorName) != "" && strings.TrimSpace(event.CommitID) != "" && strings.TrimSpace(event.ChangeURL) != "" {
			continue
		}
		for _, name := range []string{event.ServiceName, event.WorkloadName} {
			name = strings.TrimSpace(name)
			if name != "" && !seenName[name] {
				seenName[name] = true
				serviceNames = append(serviceNames, name)
			}
		}
	}
	if len(serviceNames) == 0 {
		return 0, 0, nil
	}
	runs, err := e.source.ListPipelineRuns(ctx, from.Add(-time.Hour), now.Add(time.Hour), serviceNames)
	if err != nil {
		logger.From(ctx).Warn("codearts enrichment list pipeline runs failed", logger.Error(err))
		return 0, 0, err
	}
	enriched, skipped := 0, 0
	for i := range events {
		event := &events[i]
		if strings.TrimSpace(event.OperatorName) != "" && strings.TrimSpace(event.CommitID) != "" && strings.TrimSpace(event.ChangeURL) != "" {
			continue
		}
		candidates := matchCodeArtsRuns(event, runs)
		if len(candidates) != 1 {
			if len(candidates) > 1 {
				skipped++
			}
			continue
		}
		run := candidates[0]
		updated, updateErr := e.repo.UpdateEnrichment(ctx, event.EventID, run.OperatorName, run.CommitID, run.ChangeURL, now)
		if updateErr != nil {
			logger.From(ctx).Warn("codearts enrichment update failed",
				logger.String("event_id", event.EventID), logger.Error(updateErr))
			skipped++
			continue
		}
		if updated {
			enriched++
		} else {
			skipped++
		}
	}
	if enriched > 0 || skipped > 0 {
		logger.From(ctx).Info("codearts release enrichment cycle done",
			logger.Int("events", len(events)), logger.Int("enriched", enriched), logger.Int("skipped", skipped))
	}
	return enriched, skipped, nil
}

// matchCodeArtsRuns 按“镜像标签优先、服务名+10 分钟时间窗回退”匹配流水线运行；去重后返回候选。
func matchCodeArtsRuns(event *domain.ReleaseEvent, runs []CodeArtsPipelineRun) []CodeArtsPipelineRun {
	if event == nil {
		return nil
	}
	imageMatched := map[string]CodeArtsPipelineRun{}
	eventTags := releaseImageTags(event.ImagesAfter)
	for _, run := range runs {
		if len(run.ImageTags) == 0 || len(eventTags) == 0 {
			continue
		}
		matched := false
		for _, tag := range run.ImageTags {
			tag = normalizeImageTag(tag)
			if tag == "" {
				continue
			}
			if _, ok := eventTags[tag]; ok {
				matched = true
				break
			}
		}
		if matched {
			key := strings.TrimSpace(run.RunID)
			if key == "" {
				key = run.PipelineID + "|" + strings.TrimSpace(run.OperatorName)
			}
			imageMatched[key] = run
		}
	}
	if len(imageMatched) > 0 {
		return mapToRuns(imageMatched)
	}
	names := map[string]bool{}
	if name := strings.TrimSpace(event.ServiceName); name != "" {
		names[name] = true
	}
	if name := strings.TrimSpace(event.WorkloadName); name != "" {
		names[name] = true
	}
	nameMatched := map[string]CodeArtsPipelineRun{}
	for _, run := range runs {
		if !names[strings.TrimSpace(run.PipelineName)] {
			continue
		}
		runTime := run.EndTime
		if runTime == nil {
			runTime = run.StartTime
		}
		if runTime == nil {
			continue
		}
		diff := runTime.Sub(event.StartedAt)
		if diff < 0 {
			diff = -diff
		}
		if diff > codeArtsMatchWindow {
			continue
		}
		key := strings.TrimSpace(run.RunID)
		if key == "" {
			key = run.PipelineID + "|" + runTime.Format(time.RFC3339)
		}
		nameMatched[key] = run
	}
	return mapToRuns(nameMatched)
}

func mapToRuns(in map[string]CodeArtsPipelineRun) []CodeArtsPipelineRun {
	out := make([]CodeArtsPipelineRun, 0, len(in))
	for _, run := range in {
		out = append(out, run)
	}
	return out
}

func releaseImageTags(images []string) map[string]bool {
	out := map[string]bool{}
	for _, image := range images {
		tag := normalizeImageTag(image)
		if tag != "" {
			out[tag] = true
		}
	}
	return out
}

func normalizeImageTag(image string) string {
	image = strings.TrimSpace(image)
	if image == "" {
		return ""
	}
	if idx := strings.LastIndex(image, "/"); idx >= 0 {
		image = image[idx+1:]
	}
	if idx := strings.LastIndex(image, ":"); idx >= 0 && idx+1 < len(image) {
		return strings.TrimSpace(image[idx+1:])
	}
	return image
}
