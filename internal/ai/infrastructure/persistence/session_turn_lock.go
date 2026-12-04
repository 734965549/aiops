package persistence

import (
	"context"
	"database/sql"
	"sync"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	"gorm.io/gorm"
)

// SessionTurnLock 基于 PG advisory lock 的会话级串行锁。
// 锁绑定单条数据库连接（pg_try_advisory_lock 为连接/会话级语义），
// 进程崩溃或连接中断时 PostgreSQL 自动释放，无遗留死锁。
// key 取 hashtext(session_id)：跨会话碰撞仅造成额外互斥，不影响正确性。
type SessionTurnLock struct {
	db *sql.DB
}

// NewSessionTurnLock 从 GORM 连接提取底层 sql.DB 构造锁。
func NewSessionTurnLock(db *gorm.DB) (*SessionTurnLock, error) {
	if db == nil {
		return nil, apperr.New(apperr.CodeInvalidArgument, "db is required")
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "unwrap sql db failed")
	}
	return &SessionTurnLock{db: sqlDB}, nil
}

// TryAcquire 非阻塞尝试获取会话锁；成功时返回绑定同一连接的 release。
// release 内部使用独立短超时 background context：即使请求 context 已取消，
// 解锁语句也会执行，避免连接归还连接池时遗留会话级锁。
func (l *SessionTurnLock) TryAcquire(ctx context.Context, sessionID string) (func(), bool, error) {
	if l == nil || l.db == nil {
		return nil, false, apperr.New(apperr.CodeUnavailable, "session turn lock is not configured")
	}
	// 钉住单条连接：advisory lock 是连接级状态，release 必须在同一连接上执行。
	conn, err := l.db.Conn(ctx)
	if err != nil {
		return nil, false, apperr.Wrap(err, apperr.CodeInternal, "acquire db connection failed")
	}
	var acquired bool
	if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(hashtext($1))", sessionID).Scan(&acquired); err != nil {
		_ = conn.Close()
		return nil, false, apperr.Wrap(err, apperr.CodeInternal, "try advisory lock failed")
	}
	if !acquired {
		_ = conn.Close()
		return nil, false, nil
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			rctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			// 解锁失败时连接关闭/淘汰仍会释放连接级锁，best-effort 即可。
			_, _ = conn.ExecContext(rctx, "SELECT pg_advisory_unlock(hashtext($1))", sessionID)
			_ = conn.Close()
		})
	}
	return release, true, nil
}

var _ aiapp.SessionTurnLock = (*SessionTurnLock)(nil)
