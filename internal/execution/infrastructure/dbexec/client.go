package dbexec

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/execution/application"
)

// client.go 批次 12：application.DBExecClient 端口的实现——
// 编译（注入防护命门）→ 执行器（只读事务强制）→ 错误分类翻译。

// Client 组合编译器与执行器实现应用层端口。
type Client struct {
	executor *Executor
}

var _ application.DBExecClient = (*Client)(nil)

func NewClient() *Client {
	return &Client{executor: NewExecutor()}
}

// ExecuteReadOnly 编译模板后执行——编译失败是永久性错误（模板漂移/缺参），
// 错误分类为 compile 供 worker fail-fast。
func (c *Client) ExecuteReadOnly(ctx context.Context, in application.DBExecInput, emit func(line string) error) (*application.DBExecOutcome, error) {
	if in.Credential == nil {
		return nil, &application.DBExecError{Kind: application.DBExecErrCompile, Message: "credential is required"}
	}
	dialect := Dialect(in.Credential.Dialect)
	query, err := Compile(in.SQLTemplate, in.Arguments, dialect)
	if err != nil {
		return nil, &application.DBExecError{Kind: application.DBExecErrCompile, Message: fmt.Sprintf("sql compile failed: %v", err)}
	}
	timeout := in.TimeoutSeconds
	if timeout <= 0 {
		timeout = 60
	}
	outcome, err := c.executor.Execute(ctx, Input{
		Dialect: dialect,
		Conn: ConnConfig{
			Host:     in.Credential.Host,
			Port:     in.Credential.Port,
			Database: in.Credential.Database,
			Username: in.Credential.Username,
			Password: in.Credential.Password,
			SSLMode:  in.Credential.SSLMode,
		},
		Query:          query,
		TimeoutSeconds: timeout,
	}, emit)
	if err != nil {
		return nil, translateError(err)
	}
	return &application.DBExecOutcome{Rows: outcome.Rows, Truncated: outcome.Truncated}, nil
}

// translateError 把执行器内部分类错误翻译为应用层端口错误——
// 应用层不依赖 infra 的具体错误类型（端口方向纪律）。
func translateError(err error) error {
	var classified *ClassifiedError
	if errors.As(err, &classified) {
		kind := application.DBExecErrQuery
		switch classified.Kind {
		case KindReadOnlyViolation:
			kind = application.DBExecErrReadOnlyViolation
		case KindTimeout:
			kind = application.DBExecErrTimeout
		case KindConnect:
			kind = application.DBExecErrConnect
		}
		return &application.DBExecError{Kind: kind, Message: classified.Error()}
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "acquire connection"), strings.Contains(msg, "begin read-only"),
		strings.Contains(msg, "session timeout"), strings.Contains(msg, "parse postgres config"),
		strings.Contains(msg, "open mysql"), strings.Contains(msg, "sslmode"):
		return &application.DBExecError{Kind: application.DBExecErrConnect, Message: msg}
	default:
		return &application.DBExecError{Kind: application.DBExecErrQuery, Message: msg}
	}
}
