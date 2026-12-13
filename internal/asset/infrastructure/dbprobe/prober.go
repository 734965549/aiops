// Package dbprobe 数据库直连凭据的连通测试（证据完备性 P2-2）。
// 安全姿态与 dbexec 一致：按需连接即用即关、内核级只读事务、会话超时 backstop；
// 错误只回分类码，底层错误文案不出本包（防泄露网络/认证拓扑细节）。
package dbprobe

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Prober 实现 asset application 的 DBDirectProber 端口。
type Prober struct {
	connectTimeout time.Duration
	probeTimeout   time.Duration
}

func NewProber() *Prober {
	return &Prober{connectTimeout: 5 * time.Second, probeTimeout: 10 * time.Second}
}

var _ assetapp.DBDirectProber = (*Prober)(nil)

// Probe 连通测试：连接 → 只读事务探测 → 角色权限画像。
// 分类语义：
//   - ok：连接成功且只读事务可用，角色无超标权限；
//   - ok_with_warnings：连接成功但角色持有 superuser/createdb 等超标属性
//     （只读约束依赖会话级强制，登记高权角色违背设计意图，如实提示）；
//   - auth_failed：认证/授权类失败（SQLSTATE 28xxx）；
//   - connect_failed：网络/超时/拒绝类失败；
//   - readonly_degraded：连接成功但内核级只读事务无法建立或查询能力受限。
func (p *Prober) Probe(ctx context.Context, host string, port int, dbname, username, password string) assetapp.DBDirectProbeResult {
	if p == nil {
		return assetapp.DBDirectProbeResult{Status: assetapp.DBDirectProbeConnectFailed, Detail: "prober is not configured"}
	}
	dsn, err := postgresURL(host, port, dbname, username, password)
	if err != nil {
		return assetapp.DBDirectProbeResult{Status: assetapp.DBDirectProbeConnectFailed, Detail: "invalid connection coordinates"}
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return assetapp.DBDirectProbeResult{Status: assetapp.DBDirectProbeConnectFailed, Detail: "invalid connection coordinates"}
	}
	cfg.ConnectTimeout = p.connectTimeout

	probeCtx, cancel := context.WithTimeout(ctx, p.probeTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(probeCtx, cfg)
	if err != nil {
		return assetapp.DBDirectProbeResult{Status: classifyConnectError(err), Detail: "connection could not be established"}
	}
	defer func() { _ = conn.Close(context.Background()) }()

	tx, err := conn.BeginTx(probeCtx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return assetapp.DBDirectProbeResult{Status: assetapp.DBDirectProbeReadOnlyDegraded, Detail: "read-only transaction could not be established"}
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var one int
	if err := tx.QueryRow(probeCtx, "SELECT 1").Scan(&one); err != nil {
		return assetapp.DBDirectProbeResult{Status: classifyQueryError(err), Detail: "probe query failed"}
	}
	result := assetapp.DBDirectProbeResult{Status: assetapp.DBDirectProbeOK, Detail: "read-only probe succeeded"}

	var rolsuper, rolcreatedb, rolcreaterole bool
	roleErr := tx.QueryRow(probeCtx,
		"SELECT rolsuper, rolcreatedb, rolcreaterole FROM pg_roles WHERE rolname = current_user").
		Scan(&rolsuper, &rolcreatedb, &rolcreaterole)
	if roleErr == nil && (rolsuper || rolcreatedb || rolcreaterole) {
		attrs := []string{}
		if rolsuper {
			attrs = append(attrs, "superuser")
		}
		if rolcreatedb {
			attrs = append(attrs, "createdb")
		}
		if rolcreaterole {
			attrs = append(attrs, "createrole")
		}
		result = assetapp.DBDirectProbeResult{
			Status: assetapp.DBDirectProbeOKWithWarnings,
			Detail: "role holds elevated attributes (" + strings.Join(attrs, ",") + "); read-only posture relies on session enforcement",
		}
	}
	return result
}

// postgresURL 用 net/url 编码构造连接串——用户名/密码/库名特殊字符经编码后无注入面。
func postgresURL(host string, port int, dbname, username, password string) (string, error) {
	host = strings.TrimSpace(host)
	dbname = strings.TrimSpace(dbname)
	if host == "" || dbname == "" {
		return "", fmt.Errorf("host and database are required")
	}
	if len(host) > 253 || len(dbname) > 128 {
		return "", fmt.Errorf("host or database too long")
	}
	if port <= 0 || port > 65535 {
		return "", fmt.Errorf("invalid port")
	}
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(username, password),
		Host:   host + ":" + strconv.Itoa(port),
		Path:   "/" + dbname,
	}
	q := url.Values{}
	q.Set("sslmode", "prefer")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// classifyConnectError 连接失败分类：认证类（SQLSTATE 28xxx）独立成码，其余一律 connect_failed。
func classifyConnectError(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, "28") {
		return assetapp.DBDirectProbeAuthFailed
	}
	return assetapp.DBDirectProbeConnectFailed
}

// classifyQueryError 探测查询失败分类。
func classifyQueryError(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		if strings.HasPrefix(pgErr.Code, "28") {
			return assetapp.DBDirectProbeAuthFailed
		}
		if strings.HasPrefix(pgErr.Code, "42") || strings.HasPrefix(pgErr.Code, "0A") {
			return assetapp.DBDirectProbeReadOnlyDegraded
		}
	}
	return assetapp.DBDirectProbeConnectFailed
}
