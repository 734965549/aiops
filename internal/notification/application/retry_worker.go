package application

import (
	"context"
	"sync"
	"time"

	"github.com/734965549/aiops/internal/notification/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// RetryWorker 失败通知自动重试 worker（波次 2 闭环强化）。
//
// 语义（契约 ops/notification-contract.md §4）：
//   - 扫描 failed 且 attempts<max_attempts 的记录，按指数退避（base*2^(attempts-1)，
//     封顶 30 分钟）到期后重投；投递仍走原同步管线与状态机，attempts 累计不复位。
//   - 重投前置校验失败（通道禁用/删除、类型无 sender）不消耗 attempts：
//     消息保持 failed 原态留待后续扫描——配置修复后仍可被重试。
//   - 与手动重发并发互斥经条件重置（WHERE status='failed'）：只有一路能翻转状态，
//     避免同一记录被并发双投（at-most-once 尽力语义；跨实例部署仍应单实例启用）。
//   - 每次重试写 Info/Warn 日志不写审计——attempts/last_error 已在记录上累计，
//     按次审计会造成与告警量成正比的噪音（区别于手动重发的显式审计）。
//
// 单实例部署默认启用；多实例/水平扩展只应保留一个后台 worker 实例（与 alert_sync/inspection scheduler 口径一致）。
type RetryWorker struct {
	service     *Service
	messages    domain.MessageRepository
	baseBackoff time.Duration
	batchSize   int

	wg sync.WaitGroup
}

// NewRetryWorker 构造 worker；service 提供投递管线，messages 提供扫描与条件重置。
func NewRetryWorker(service *Service, messages domain.MessageRepository, baseBackoff time.Duration, batchSize int) *RetryWorker {
	if batchSize <= 0 {
		batchSize = 20
	}
	if baseBackoff <= 0 {
		baseBackoff = time.Minute
	}
	return &RetryWorker{service: service, messages: messages, baseBackoff: baseBackoff, batchSize: batchSize}
}

// Start 启动周期扫描 goroutine；ctx 取消后停止扫描，在途重投由 Wait 等待。
func (w *RetryWorker) Start(ctx context.Context, interval time.Duration) {
	if w == nil || w.service == nil || w.messages == nil {
		return
	}
	if interval <= 0 {
		interval = time.Minute
	}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.scan(ctx)
			}
		}
	}()
}

// Wait 等待扫描 goroutine 结束，供进程关闭时调用。
func (w *RetryWorker) Wait() {
	if w == nil {
		return
	}
	w.wg.Wait()
}

// WaitContext 带超时等待结束；返回 true 表示已全部收尾。
func (w *RetryWorker) WaitContext(ctx context.Context) bool {
	if w == nil {
		return true
	}
	done := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// scan 单轮扫描：取候选 → 内存退避判定 → 逐条校验+条件重置+同步重投。
// 单轮处理量经 batchSize 上限约束，故障风暴时多余记录留待后续轮次。
func (w *RetryWorker) scan(ctx context.Context) {
	candidates, err := w.messages.ListFailedForRetry(ctx, w.batchSize)
	if err != nil {
		logger.From(ctx).Warn("notification retry scan failed", logger.Error(err))
		return
	}
	now := time.Now()
	for _, message := range candidates {
		if ctx.Err() != nil {
			return
		}
		if message == nil || !message.Retryable(now, w.baseBackoff) {
			continue
		}
		w.retryOne(ctx, message)
	}
}

// retryOne 重投单条记录：前置校验 → 条件重置获胜后同步投递。
func (w *RetryWorker) retryOne(ctx context.Context, message *domain.Message) {
	channel, sender, err := w.service.resolveChannelSender(ctx, message.ChannelID)
	if err != nil {
		// 通道禁用/删除/无 sender：不消耗 attempts，保持 failed 留待配置修复。
		logger.From(ctx).Warn("notification auto retry skipped: channel not deliverable",
			logger.String("message_id", message.MessageID), logger.String("reason", err.Error()))
		return
	}
	won, err := w.messages.MarkPendingIfFailed(ctx, message.MessageID, time.Now())
	if err != nil {
		logger.From(ctx).Warn("notification auto retry reset failed",
			logger.String("message_id", message.MessageID), logger.Error(err))
		return
	}
	if !won {
		// 手动重发或另一路重试已接管；胜方负责投递。
		return
	}
	// 状态已翻转 pending；重新加载保证状态机字段一致后走原投递路径。
	message.Status = domain.MessageStatusPending
	w.service.deliver(ctx, message, channel, sender)
	if message.Status == domain.MessageStatusSuccess {
		logger.From(ctx).Info("notification auto retry succeeded",
			logger.String("message_id", message.MessageID))
	} else {
		logger.From(ctx).Warn("notification auto retry failed again",
			logger.String("message_id", message.MessageID))
	}
}
