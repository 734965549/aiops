package application

import "context"

// SessionTurnLock 会话级串行锁端口：同一会话同一时刻只允许一条消息处于处理中。
// PG 实现使用 pg_try_advisory_lock（连接级），进程崩溃或连接断开时由数据库自动释放。
type SessionTurnLock interface {
	// TryAcquire 非阻塞尝试获取会话锁。acquired=false 表示会话已有在途消息。
	// 返回的 release 必须在处理结束后调用（幂等安全，内部使用独立超时 context 执行解锁）。
	TryAcquire(ctx context.Context, sessionID string) (release func(), acquired bool, err error)
}
