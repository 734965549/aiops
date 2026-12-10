package dbexec

import (
	"errors"
	"fmt"
	"strings"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

// 错误分类语义——worker 据此决定失败文案与审计动作；
// 明文 DSN/密码永不进入错误链（连接错误的原始文案可能含地址但绝无密码，
// pgx/mysql 驱动均无此行为，但保守起见只取稳定语义无包装回显）。

// ErrorKind 执行失败的分类。
type ErrorKind string

const (
	KindReadOnlyViolation ErrorKind = "read_only_violation" // 只读强制真实触发——高审计价值
	KindTimeout           ErrorKind = "timeout"
	KindConnect           ErrorKind = "connect"
	KindQuery             ErrorKind = "query"
)

// ClassifiedError 携带分类语义的执行错误。
type ClassifiedError struct {
	Kind ErrorKind
	Err  error
}

func (e *ClassifiedError) Error() string { return e.Err.Error() }
func (e *ClassifiedError) Unwrap() error { return e.Err }

func classify(kind ErrorKind, err error) error {
	return &ClassifiedError{Kind: kind, Err: err}
}

// classifyQueryError 识别两类关键信号：
//   - 只读事务违规（postgres 25006 / mysql 1792）——说明强制层真实拦截了
//     写意图，必须在审计/失败文案中显著呈现而非埋没为普通查询错误；
//   - 超时（statement_timeout 57014 / max_execution_time 3024）。
func classifyQueryError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "25006":
			return classify(KindReadOnlyViolation, fmt.Errorf("read-only enforcement rejected write attempt: %s", pgErr.Message))
		case "57014":
			return classify(KindTimeout, fmt.Errorf("statement timeout exceeded"))
		}
		return classify(KindQuery, fmt.Errorf("query failed: %s", pgErr.Message))
	}
	var myErr *mysqldriver.MySQLError
	if errors.As(err, &myErr) {
		switch myErr.Number {
		case 1792, 1290:
			// 1792: read-only 事务中尝试写；1290: read-only 模式下拒绝
			return classify(KindReadOnlyViolation, fmt.Errorf("read-only enforcement rejected write attempt: %s", myErr.Message))
		case 3024:
			return classify(KindTimeout, fmt.Errorf("max execution time exceeded"))
		}
		return classify(KindQuery, fmt.Errorf("query failed: %s", myErr.Message))
	}
	if strings.Contains(err.Error(), "timeout") || errors.Is(err, errDriverTimeout) {
		return classify(KindTimeout, err)
	}
	return classify(KindQuery, err)
}

var errDriverTimeout = errors.New("driver timeout")

// sanitizeConnError 连接期错误只保留语义骨架——主机不可达/认证失败/库不存在
// 足以诊断，不得回显任何握手指纹细节到执行日志（失败文案进 stdout 流）。
func sanitizeConnError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "password authentication failed"),
		strings.Contains(msg, "Access denied"):
		return errors.New("authentication failed — check credential")
	case strings.Contains(msg, "does not exist"):
		return errors.New("database does not exist")
	case strings.Contains(msg, "connection refused"):
		return errors.New("connection refused")
	case strings.Contains(msg, "no such host"):
		return errors.New("host not resolvable")
	case strings.Contains(msg, "timeout"):
		return errors.New("connect timeout")
	default:
		return errors.New("connect failed")
	}
}
