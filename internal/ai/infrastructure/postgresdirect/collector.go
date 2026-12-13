package postgresdirect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	aievidence "github.com/734965549/aiops/internal/ai/evidence"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)



// ConnCoordinates 一次直连的目标坐标；Password 只在内存短暂存在。
type ConnCoordinates struct {
	Host     string
	Port     int
	DBName   string
	Username string
	Password string
}

// CollectOutcome 三模板采集结果；模板级失败进 templateErrors（模板版本→分类码），
// pg_stat_statements 缺席单独标记（扩展未启用是配置事实不是采集失败）。
type CollectOutcome struct {
	HeldLocks        []aievidence.HeldLockRow
	XactXIDs         []aievidence.XactXIDRow
	StatementsByUser []aievidence.StatementsByUserRow
	Executed         []string
	StatementsAbsent bool
	Truncated        bool
	// templateErrors 键是模板版本，值是分类码（query_failed/timeout/readonly_degraded）——
	// 底层错误文案不出采集器。
	TemplateErrors map[string]string
}

// Collector 只读直连采集器。超时常量硬编码：连接 5s/会话 statement_timeout 8s/
// lock_timeout 2s/总预算 15s——配置只允许收紧不允许放宽（双控语义）。
type Collector struct {
	now func() time.Time
}

func NewCollector() *Collector {
	return &Collector{now: time.Now}
}

const (
	directConnectTimeout        = 5 * time.Second
	directStatementTimeoutMs    = 8000
	directLockTimeoutMs         = 2000
	directOverallBudget         = 15 * time.Second
	directSessionTimeoutSQLTmpl = "SET statement_timeout = 8000"  // = directStatementTimeoutMs，常量拼接不可行故字面量对齐
	directLockTimeoutSQLTmpl    = "SET lock_timeout = 2000"       // = directLockTimeoutMs
)

// Collect 执行三模板采集。总预算硬顶 15s；模板间共享同一只读事务——
// 现场一致性优先（锁/xid/统计应来自同一时刻视图），且三次独立连接会放大对端开销。
// 返回 error 仅用于连接级失败；模板级失败在 Outcome 内分类表达。
func (c *Collector) Collect(ctx context.Context, coords ConnCoordinates) (*CollectOutcome, error) {
	if c == nil {
		return nil, errors.New("postgres direct collector is not configured")
	}
	dsn, err := postgresURL(coords)
	if err != nil {
		return nil, err
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("invalid connection coordinates")
	}
	cfg.ConnectTimeout = directConnectTimeout

	collectCtx, cancel := context.WithTimeout(ctx, directOverallBudget)
	defer cancel()
	conn, err := pgx.ConnectConfig(collectCtx, cfg)
	if err != nil {
		return nil, fmt.Errorf("direct connection failed")
	}
	defer func() { _ = conn.Close(context.Background()) }()

	tx, err := conn.BeginTx(collectCtx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("read-only transaction unavailable")
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// 数据库层 backstop：statement_timeout/lock_timeout 会话级强制。
	// SET 在只读事务内合法（会话状态非数据修改）；失败不阻断——内核只读已在。
	for _, stmt := range []string{directSessionTimeoutSQLTmpl, directLockTimeoutSQLTmpl} {
		if _, err := tx.Exec(collectCtx, stmt); err != nil {
			break
		}
	}

	outcome := &CollectOutcome{TemplateErrors: map[string]string{}}
	outcome.HeldLocks, outcome.Truncated, err = c.collectHeldLocks(collectCtx, tx)
	if err != nil {
		outcome.TemplateErrors["held_locks.v1"] = classifyTemplateError(err)
	} else {
		outcome.Executed = append(outcome.Executed, "held_locks.v1")
	}
	outcome.XactXIDs, _, err = c.collectXactXIDs(collectCtx, tx)
	if err != nil {
		outcome.TemplateErrors["xact_xid.v1"] = classifyTemplateError(err)
	} else {
		outcome.Executed = append(outcome.Executed, "xact_xid.v1")
	}
	var statementsTruncated bool
	outcome.StatementsByUser, statementsTruncated, outcome.StatementsAbsent, err = c.collectStatementsByUser(collectCtx, tx)
	if err != nil {
		outcome.TemplateErrors["pg_stat_statements_by_user.v1"] = classifyTemplateError(err)
	} else if !outcome.StatementsAbsent {
		outcome.Executed = append(outcome.Executed, "pg_stat_statements_by_user.v1")
	}
	outcome.Truncated = outcome.Truncated || statementsTruncated
	return outcome, nil
}

func (c *Collector) collectHeldLocks(ctx context.Context, tx pgx.Tx) ([]aievidence.HeldLockRow, bool, error) {
	rows, err := tx.Query(ctx, templateVersions["held_locks.v1"], templateRowCap+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []aievidence.HeldLockRow{}
	truncated := false
	for rows.Next() {
		if len(out) >= templateRowCap {
			truncated = true
			break
		}
		var (
			pid, xactAge                       int64
			usename, datname, locktype, mode   string
			objectName                         string
			idleInTx, xidHeld                  bool
		)
		if err := rows.Scan(&pid, &usename, &datname, &locktype, &mode, &objectName, &xactAge, &idleInTx, &xidHeld); err != nil {
			return nil, false, err
		}
		safeName, whitelisted := aievidence.SanitizeDirectObjectName(objectName)
		row := aievidence.HeldLockRow{
			PID: pid, UserHash: hashDirectIdentity(usename, "u"), DatabaseHash: hashDirectIdentity(datname, "d"),
			LockType: locktype, LockMode: mode, XactAgeSeconds: xactAge,
			IdleInTransaction: idleInTx, BackendXIDHeld: xidHeld,
		}
		if whitelisted {
			row.ObjectName = safeName
		} else {
			row.ObjectNameMasked = true
			row.ObjectName = hashDirectIdentity(objectName, "obj")
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	return out, truncated, nil
}

func (c *Collector) collectXactXIDs(ctx context.Context, tx pgx.Tx) ([]aievidence.XactXIDRow, bool, error) {
	rows, err := tx.Query(ctx, templateVersions["xact_xid.v1"], templateRowCap+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []aievidence.XactXIDRow{}
	truncated := false
	for rows.Next() {
		if len(out) >= templateRowCap {
			truncated = true
			break
		}
		var (
			pid, xactAge     int64
			usename          string
			xidHeld, idleInTx bool
		)
		if err := rows.Scan(&pid, &usename, &xidHeld, &xactAge, &idleInTx); err != nil {
			return nil, false, err
		}
		out = append(out, aievidence.XactXIDRow{
			PID: pid, UserHash: hashDirectIdentity(usename, "u"),
			BackendXIDHeld: xidHeld, XactAgeSeconds: xactAge, IdleInTransaction: idleInTx,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	return out, truncated, nil
}

func (c *Collector) collectStatementsByUser(ctx context.Context, tx pgx.Tx) ([]aievidence.StatementsByUserRow, bool, bool, error) {
	rows, err := tx.Query(ctx, templateVersions["pg_stat_statements_by_user.v1"], templateRowCap+1)
	if err != nil {
		// 扩展未启用/视图缺席是配置事实：如实降级而非采集错误。
		if isUndefinedTableOrColumn(err) {
			return nil, false, true, nil
		}
		return nil, false, false, err
	}
	defer rows.Close()
	out := []aievidence.StatementsByUserRow{}
	truncated := false
	for rows.Next() {
		if len(out) >= templateRowCap {
			truncated = true
			break
		}
		var (
			usename              string
			calls, rowsTotal     int64
			blksRead             int64
			totalSec, meanSec    float64
		)
		if err := rows.Scan(&usename, &calls, &totalSec, &meanSec, &rowsTotal, &blksRead); err != nil {
			return nil, false, false, err
		}
		out = append(out, aievidence.StatementsByUserRow{
			UserHash: hashDirectIdentity(usename, "u"),
			Calls: calls, TotalSeconds: totalSec, MeanSeconds: meanSec,
			Rows: rowsTotal, SharedBlksRead: blksRead,
		})
	}
	if err := rows.Err(); err != nil {
		if isUndefinedTableOrColumn(err) {
			return nil, false, true, nil
		}
		return nil, false, false, err
	}
	return out, truncated, false, nil
}

// hashDirectIdentity 与 postgres_history_mapper 同一哈希口径：
// sha256 截断 16 hex + 前缀——证据链只留哈希，账号/库名只在采集内存存在。
func hashDirectIdentity(value, prefix string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(value))
	return prefix + ":" + hex.EncodeToString(sum[:])[:16]
}

// isUndefinedTableOrColumn 识别 pg_stat_statements 缺席形态：
// undefined_table(42P01)/undefined_column(42703)/feature_not_supported(0A000)。
func isUndefinedTableOrColumn(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "42P01", "42703", "0A000":
			return true
		}
	}
	return false
}

// classifyTemplateError 模板失败分类码——底层错误文案不出采集器。
func classifyTemplateError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch {
		case pgErr.Code == "57014": // query_canceled（statement_timeout 命中）
			return "timeout"
		case pgErr.Code == "25006": // read_only_sql_transaction——只读强制被触发的异常信号
			return "readonly_violation"
		case strings.HasPrefix(pgErr.Code, "28"):
			return "auth_failed"
		case strings.HasPrefix(pgErr.Code, "42"), strings.HasPrefix(pgErr.Code, "0A"):
			return "privilege_or_feature"
		}
	}
	return "query_failed"
}

// PortAdapter 把采集器适配为 ai application 的 PostgresDirectTemplatesPort——
// 端口类型映射集中在 infra 内，应用层不依赖本包具体类型。
type PortAdapter struct {
	collector *Collector
}

func NewPortAdapter(collector *Collector) *PortAdapter {
	return &PortAdapter{collector: collector}
}

var _ aiapp.PostgresDirectTemplatesPort = (*PortAdapter)(nil)

func (a *PortAdapter) Collect(ctx context.Context, input aiapp.PostgresDirectConnInput) (*aiapp.PostgresDirectTemplateOutcome, error) {
	if a == nil || a.collector == nil {
		return nil, errors.New("postgres direct collector is not configured")
	}
	outcome, err := a.collector.Collect(ctx, ConnCoordinates{
		Host: input.Host, Port: input.Port, DBName: input.DBName,
		Username: input.Username, Password: input.Password,
	})
	if err != nil || outcome == nil {
		return nil, err
	}
	return &aiapp.PostgresDirectTemplateOutcome{
		HeldLocks: outcome.HeldLocks, XactXIDs: outcome.XactXIDs,
		StatementsByUser: outcome.StatementsByUser, Executed: outcome.Executed,
		StatementsAbsent: outcome.StatementsAbsent, Truncated: outcome.Truncated,
		TemplateErrors: outcome.TemplateErrors,
	}, nil
}

// postgresURL 用 net/url 编码构造连接串——特殊字符经编码后无注入面。
func postgresURL(coords ConnCoordinates) (string, error) {
	host := strings.TrimSpace(coords.Host)
	dbname := strings.TrimSpace(coords.DBName)
	if host == "" || dbname == "" || strings.TrimSpace(coords.Username) == "" {
		return "", errors.New("host, database and username are required")
	}
	if len(host) > 253 || len(dbname) > 128 || len(coords.Username) > 128 {
		return "", errors.New("connection coordinates too long")
	}
	port := coords.Port
	if port <= 0 {
		port = 5432
	}
	if port > 65535 {
		return "", errors.New("invalid port")
	}
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(coords.Username, coords.Password),
		Host:   host + ":" + strconv.Itoa(port),
		Path:   "/" + dbname,
	}
	q := url.Values{}
	q.Set("sslmode", "prefer")
	u.RawQuery = q.Encode()
	return u.String(), nil
}
