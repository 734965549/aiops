package postgresdirect

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// collector_test.go 不触碰真实数据库：验证错误分类码、身份哈希口径、
// 连接串编码安全性与模板固定性（安全关键不变量）。

func TestHashDirectIdentityFormat(t *testing.T) {
	hash := hashDirectIdentity("app_user", "u")
	if !strings.HasPrefix(hash, "u:") {
		t.Fatalf("hash = %q, want u: prefix", hash)
	}
	if len(hash) != len("u:")+16 {
		t.Fatalf("hash = %q, want 16 hex chars after prefix", hash)
	}
	if strings.Contains(hash, "app_user") {
		t.Fatalf("hash must not contain original identity")
	}
	if hashDirectIdentity("", "u") != "" {
		t.Fatalf("empty identity must yield empty hash")
	}
	if hashDirectIdentity("   ", "u") != "" {
		t.Fatalf("blank identity must yield empty hash")
	}
	// 同值稳定（跨证据可关联），异值相异。
	if hashDirectIdentity("app_user", "u") != hash {
		t.Fatalf("hash must be deterministic")
	}
	if hashDirectIdentity("app_user", "d") == hash {
		t.Fatalf("different prefix must yield different hash")
	}
}

func TestClassifyTemplateError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "deadline exceeded", err: context.DeadlineExceeded, want: "timeout"},
		{name: "statement timeout", err: &pgconn.PgError{Code: "57014"}, want: "timeout"},
		{name: "readonly violation", err: &pgconn.PgError{Code: "25006"}, want: "readonly_violation"},
		{name: "auth failed", err: &pgconn.PgError{Code: "28000"}, want: "auth_failed"},
		{name: "invalid password", err: &pgconn.PgError{Code: "28P01"}, want: "auth_failed"},
		{name: "privilege", err: &pgconn.PgError{Code: "42501"}, want: "privilege_or_feature"},
		{name: "feature not supported", err: &pgconn.PgError{Code: "0A000"}, want: "privilege_or_feature"},
		{name: "generic", err: errors.New("some raw detail"), want: "query_failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyTemplateError(tt.err); got != tt.want {
				t.Fatalf("classify = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestClassifyTemplateErrorNeverLeaksRawMessage(t *testing.T) {
	raw := &pgconn.PgError{Code: "XX000", Message: "password for user admin is wrong: hunter2"}
	got := classifyTemplateError(raw)
	if strings.Contains(got, "hunter2") || strings.Contains(got, "password") {
		t.Fatalf("classification must not leak raw error text, got %q", got)
	}
}

func TestIsUndefinedTableOrColumn(t *testing.T) {
	for _, code := range []string{"42P01", "42703", "0A000"} {
		if !isUndefinedTableOrColumn(&pgconn.PgError{Code: code}) {
			t.Fatalf("code %s must be recognized as undefined/missing feature", code)
		}
	}
	if isUndefinedTableOrColumn(&pgconn.PgError{Code: "57014"}) {
		t.Fatalf("timeout must not be misclassified as missing feature")
	}
	if isUndefinedTableOrColumn(errors.New("plain")) {
		t.Fatalf("non-pg error must not be recognized")
	}
}

func TestPostgresURLEscapesSpecialCharacters(t *testing.T) {
	urlStr, err := postgresURL(ConnCoordinates{
		Host: "10.0.0.1", Port: 5432, DBName: "app db", Username: "ro user", Password: "p@ss/word?x=1&y",
	})
	if err != nil {
		t.Fatalf("postgresURL error: %v", err)
	}
	if strings.Contains(urlStr, "p@ss/word?x=1&y") {
		t.Fatalf("password must be percent-encoded, got %q", urlStr)
	}
	if strings.Contains(urlStr, "app db") {
		t.Fatalf("dbname must be percent-encoded, got %q", urlStr)
	}
}

func TestPostgresURLRejectsEmptyCoordinates(t *testing.T) {
	for _, coords := range []ConnCoordinates{
		{Host: "", Port: 5432, DBName: "d", Username: "u"},
		{Host: "h", Port: 5432, DBName: "", Username: "u"},
		{Host: "h", Port: 5432, DBName: "d", Username: ""},
		{Host: "h", Port: 70000, DBName: "d", Username: "u"},
	} {
		if _, err := postgresURL(coords); err == nil {
			t.Fatalf("incomplete coordinates must be rejected: %+v", coords)
		}
	}
	// port 0 是有意的默认 5432 语义（PostgreSQL 标准端口）。
	urlStr, err := postgresURL(ConnCoordinates{Host: "h", Port: 0, DBName: "d", Username: "u"})
	if err != nil || !strings.Contains(urlStr, ":5432") {
		t.Fatalf("zero port must default to 5432, got %q err %v", urlStr, err)
	}
}

func TestTemplatesAreFixedAndVersioned(t *testing.T) {
	// 模板映射闭集：三个版本化模板，SQL 不接受任何外部输入拼接。
	if len(templateVersions) != 3 {
		t.Fatalf("template set = %d, want exactly 3", len(templateVersions))
	}
	for _, version := range []string{"held_locks.v1", "xact_xid.v1", "pg_stat_statements_by_user.v1"} {
		sql, ok := templateVersions[version]
		if !ok {
			t.Fatalf("template %s missing", version)
		}
		// 固定模板必须只读：禁止任何写操作关键词作为独立词出现在模板 SQL 中
		//（词边界匹配——l.granted 这类列名不构成写操作）。
		upper := strings.ToUpper(sql)
		for _, forbidden := range []string{"INSERT", "UPDATE", "DELETE", "DROP", "ALTER", "TRUNCATE", "CREATE", "GRANT", "REVOKE", "COPY", "CALL", "EXECUTE"} {
			pattern := "\\b" + forbidden + "\\b"
			if regexp.MustCompile(pattern).MatchString(upper) {
				t.Fatalf("template %s contains forbidden write keyword %s", version, forbidden)
			}
		}
		if !strings.Contains(upper, "LIMIT $1") {
			t.Fatalf("template %s must carry row cap parameter", version)
		}
	}
}

func TestStatementsTemplateDoesNotSelectSQLText(t *testing.T) {
	// SQL 文本/queryid 不进证据：模板 SELECT 列表不得包含 query 文本列。
	sql := strings.ToLower(templateVersions["pg_stat_statements_by_user.v1"])
	if strings.Contains(sql, "s.query") && !strings.Contains(sql, "s.queryid") {
		t.Fatalf("statements template must not select SQL text")
	}
	if strings.Contains(sql, "queryid") {
		t.Fatalf("statements template must not select queryid")
	}
}

func TestCollectRejectsNilReceiver(t *testing.T) {
	var collector *Collector
	if _, err := collector.Collect(context.Background(), ConnCoordinates{}); err == nil {
		t.Fatalf("nil collector must fail")
	}
}

func TestCollectConnectionFailureIsClassified(t *testing.T) {
	// 连接不可能成功的目标（保留网段不可路由）；验证错误不泄露底层细节。
	collector := NewCollector()
	ctx := context.Background()
	_, err := collector.Collect(ctx, ConnCoordinates{
		Host: "192.0.2.1", Port: 5432, DBName: "d", Username: "u", Password: "p",
	})
	if err == nil {
		t.Fatalf("unreachable host must fail")
	}
	if strings.Contains(err.Error(), "192.0.2.1") {
		t.Fatalf("connection error must not echo target coordinates, got %q", err.Error())
	}
}
