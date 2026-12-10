package dbexec

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strconv"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// ConnConfig 凭据解析后的连接参数——密码只在内存中存在，
// 永不进入日志/审计/错误文案（连接错误文案不得回显 DSN）。
type ConnConfig struct {
	Host     string
	Port     int
	Database string
	Username string
	Password string
	SSLMode  string
}

// Input 一次只读执行的全部输入。
type Input struct {
	Dialect        Dialect
	Conn           ConnConfig
	Query          *Query
	TimeoutSeconds int // 同时作用于 ctx 层与数据库层 backstop
}

// Outcome 执行结果的元数据——行内容经 emit 流式输出不在此聚合。
type Outcome struct {
	Rows      int
	Truncated bool
	Elapsed   time.Duration
}

// Emitter 逐行消费结构化 JSON 行——worker 借此把结果实时泵入执行日志。
type Emitter func(line string) error

// Executor 单连接单事务的只读执行器。
//
// 强制链（自外而内）：
//  1. ctx 超时——平台层兜底；
//  2. 会话级 statement_timeout/max_execution_time——数据库层 backstop；
//  3. sql.TxOptions.ReadOnly——内核级只读（真正的安全边界）；
//  4. 事务恒 Rollback——从不提交，即使查询意外成功也无写入口径。
type Executor struct{}

func NewExecutor() *Executor { return &Executor{} }

func (e *Executor) Execute(ctx context.Context, input Input, emit Emitter) (*Outcome, error) {
	started := time.Now()
	db, err := openDB(input)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	timeout := time.Duration(input.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire connection: %w", sanitizeConnError(err))
	}
	defer conn.Close()

	if err := applySessionTimeout(ctx, conn, input.Dialect, timeout); err != nil {
		return nil, err
	}

	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin read-only transaction: %w", sanitizeConnError(err))
	}
	// 恒回滚——只读事务本无可提交内容，Rollback 在 Commit 未发生时是幂等语义。
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, input.Query.Text, input.Query.Values...)
	if err != nil {
		return nil, classifyQueryError(err)
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("read columns: %w", err)
	}
	typeNames := columnTypeNames(rows)
	encoder := NewRowEncoder(PlanColumns(cols, typeNames))

	header, err := encoder.EncodeColumns()
	if err != nil {
		return nil, err
	}
	if err := emit(header); err != nil {
		return nil, err
	}

	holders := make([]any, len(cols))
	scanTargets := make([]any, len(cols))
	for i := range holders {
		scanTargets[i] = &holders[i]
	}
	for rows.Next() {
		if err := rows.Scan(scanTargets...); err != nil {
			return nil, fmt.Errorf("scan row: %w", err)
		}
		line, cont, err := encoder.EncodeRow(holders)
		if err != nil {
			return nil, err
		}
		if line != "" {
			if err := emit(line); err != nil {
				return nil, err
			}
		}
		if !cont {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, classifyQueryError(err)
	}
	if err := emit(encoder.Summary()); err != nil {
		return nil, err
	}
	return &Outcome{Rows: encoder.rows, Truncated: encoder.Truncated(), Elapsed: time.Since(started)}, nil
}

// openDB 按方言构造连接池句柄——配置走程序化路径，不做字符串拼接。
func openDB(input Input) (*sql.DB, error) {
	switch input.Dialect {
	case DialectPostgreSQL:
		dsn, err := postgresURL(input.Conn)
		if err != nil {
			return nil, err
		}
		cfg, err := pgx.ParseConfig(dsn)
		if err != nil {
			return nil, fmt.Errorf("parse postgres config: %w", err)
		}
		cfg.ConnectTimeout = 10 * time.Second
		return stdlib.OpenDB(*cfg), nil
	case DialectMySQL:
		cfg := mysqlConfig(input.Conn)
		db, err := sql.Open("mysql", cfg.FormatDSN())
		if err != nil {
			return nil, fmt.Errorf("open mysql: %w", err)
		}
		return db, nil
	default:
		return nil, fmt.Errorf("unsupported dialect %q", input.Dialect)
	}
}

// postgresURL 用 net/url 编码构造——用户名/密码/库名中的特殊字符
// 经 URL 编码后无注入面（对比 keyword DSN 的引号逃逸正确性依赖）。
func postgresURL(conn ConnConfig) (string, error) {
	if conn.Host == "" || conn.Database == "" {
		return "", fmt.Errorf("host and database are required")
	}
	port := conn.Port
	if port == 0 {
		port = 5432
	}
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(conn.Username, conn.Password),
		Host:   conn.Host + ":" + strconv.Itoa(port),
		Path:   "/" + conn.Database,
	}
	q := url.Values{}
	sslmode := conn.SSLMode
	if sslmode == "" {
		sslmode = "prefer"
	}
	switch sslmode {
	case "disable", "prefer", "require", "verify-ca", "verify-full":
		q.Set("sslmode", sslmode)
	default:
		return "", fmt.Errorf("unsupported sslmode %q", sslmode)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// mysqlConfig 官方 Config 结构体——FormatDSN 内部做正确转义。
func mysqlConfig(conn ConnConfig) *mysqldriver.Config {
	port := conn.Port
	if port == 0 {
		port = 3306
	}
	cfg := mysqldriver.NewConfig()
	cfg.User = conn.Username
	cfg.Passwd = conn.Password
	cfg.Net = "tcp"
	cfg.Addr = conn.Host + ":" + strconv.Itoa(port)
	cfg.DBName = conn.Database
	cfg.Timeout = 10 * time.Second
	// multiStatements 恒 false（驱动默认）——即便编译层漏过多语句，
	// 驱动层也不执行串接语句，纵深防御。
	cfg.MultiStatements = false
	switch conn.SSLMode {
	case "", "preferred":
		cfg.TLSConfig = "preferred"
	case "true", "skip-verify":
		cfg.TLSConfig = conn.SSLMode
	case "disable":
		cfg.TLSConfig = "false"
	default:
		cfg.TLSConfig = "preferred"
	}
	return cfg
}

// applySessionTimeout 在专用连接上设置会话级超时——数据库层 backstop，
// 即使平台 ctx 层失效（goroutine 泄漏等），数据库也会中断悬挂查询。
func applySessionTimeout(ctx context.Context, conn *sql.Conn, dialect Dialect, timeout time.Duration) error {
	ms := int(timeout.Milliseconds())
	var stmt string
	switch dialect {
	case DialectPostgreSQL:
		stmt = fmt.Sprintf("SET statement_timeout = %d", ms)
	case DialectMySQL:
		// max_execution_time 仅约束只读 SELECT——v1 本就只允许读语句，语义吻合。
		stmt = fmt.Sprintf("SET SESSION max_execution_time = %d", ms)
	}
	if _, err := conn.ExecContext(ctx, stmt); err != nil {
		return fmt.Errorf("apply session timeout: %w", sanitizeConnError(err))
	}
	return nil
}

func columnTypeNames(rows *sql.Rows) []string {
	types, err := rows.ColumnTypes()
	if err != nil {
		return nil
	}
	names := make([]string, len(types))
	for i, t := range types {
		names[i] = t.DatabaseTypeName()
	}
	return names
}
