package dbexec

import (
	"strings"
	"testing"
)

func TestCompilePostgreSQLPositionalPlaceholders(t *testing.T) {
	q, err := Compile(
		"SELECT * FROM alerts WHERE severity = {sev} AND created_at > {since}",
		map[string]any{"sev": "critical", "since": "2026-01-01"},
		DialectPostgreSQL,
	)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	want := "SELECT * FROM alerts WHERE severity = $1 AND created_at > $2"
	if q.Text != want {
		t.Fatalf("text:\n got %q\nwant %q", q.Text, want)
	}
	if len(q.Values) != 2 || q.Values[0] != "critical" || q.Values[1] != "2026-01-01" {
		t.Fatalf("values: %#v", q.Values)
	}
}

func TestCompileMySQLQuestionMarkPlaceholders(t *testing.T) {
	q, err := Compile(
		"SELECT id FROM assets WHERE hostname = {host}",
		map[string]any{"host": "web-01"},
		DialectMySQL,
	)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if q.Text != "SELECT id FROM assets WHERE hostname = ?" {
		t.Fatalf("text: %q", q.Text)
	}
}

// TestCompileInjectionImpossibleByConstruction 钉扎核心安全不变量：
// 无论 argument 值携带什么 payload，SQL 文本中永不出现其任何字节。
func TestCompileInjectionImpossibleByConstruction(t *testing.T) {
	payload := "x'; DROP TABLE exec_task; --"
	q, err := Compile(
		"SELECT * FROM exec_task WHERE task_id = {tid}",
		map[string]any{"tid": payload},
		DialectPostgreSQL,
	)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if strings.Contains(q.Text, "DROP") || strings.Contains(q.Text, payload) {
		t.Fatalf("payload leaked into sql text: %q", q.Text)
	}
	if q.Values[0] != payload {
		t.Fatalf("value must pass through verbatim for driver binding")
	}
}

func TestCompileLiteralBracesNotSubstituted(t *testing.T) {
	// 字符串字面量内的 {name} 不是参数位——不替换也不要求 argument 存在。
	q, err := Compile(
		"SELECT '{sev}' AS label, severity FROM alerts WHERE severity = {sev}",
		map[string]any{"sev": "high"},
		DialectPostgreSQL,
	)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if !strings.Contains(q.Text, "'{sev}'") {
		t.Fatalf("literal placeholder must stay verbatim: %q", q.Text)
	}
	if strings.Count(q.Text, "$1") != 1 {
		t.Fatalf("only real placeholder compiles: %q", q.Text)
	}
}

func TestCompileCommentBracesNotSubstituted(t *testing.T) {
	q, err := Compile(
		"-- diagnostic for {host}\nSELECT 1 /* {x} */",
		nil,
		DialectPostgreSQL,
	)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if len(q.Values) != 0 {
		t.Fatalf("comment braces must not bind: %#v", q.Values)
	}
}

func TestCompileRejectsWriteStatements(t *testing.T) {
	for _, sql := range []string{
		"INSERT INTO t VALUES (1)",
		"UPDATE t SET x = 1",
		"DELETE FROM t",
		"DROP TABLE t",
		"ALTER TABLE t ADD COLUMN c int",
		"CREATE TABLE t (id int)",
		"TRUNCATE t",
		"GRANT SELECT ON t TO u",
		"SET statement_timeout = 0",
		"BEGIN",
	} {
		if _, err := Compile(sql, nil, DialectPostgreSQL); err == nil {
			t.Fatalf("%q must be rejected at UX layer", sql)
		}
	}
}

func TestCompileAcceptsReadStatements(t *testing.T) {
	for _, sql := range []string{
		"SELECT 1",
		"WITH x AS (SELECT 1) SELECT * FROM x",
		"EXPLAIN SELECT 1",
		"TABLE alerts",
		"VALUES (1)",
		"SHOW max_connections",
		"  -- leading comment\n  SELECT 1",
		"/* block */ SELECT 1",
	} {
		if _, err := Compile(sql, nil, DialectPostgreSQL); err != nil {
			t.Fatalf("%q must compile: %v", sql, err)
		}
	}
}

func TestCompileRejectsMultipleStatements(t *testing.T) {
	if _, err := Compile("SELECT 1; SELECT 2", nil, DialectPostgreSQL); err == nil {
		t.Fatal("interior semicolon must be rejected")
	}
	// 末尾单个分号宽容
	if _, err := Compile("SELECT 1;", nil, DialectPostgreSQL); err != nil {
		t.Fatalf("trailing semicolon tolerated: %v", err)
	}
	// 字符串内分号不是语句分割
	if _, err := Compile("SELECT ';'", nil, DialectPostgreSQL); err != nil {
		t.Fatalf("semicolon in literal: %v", err)
	}
}

func TestCompileRejectsMissingArgument(t *testing.T) {
	if _, err := Compile("SELECT {x}", nil, DialectPostgreSQL); err == nil {
		t.Fatal("missing argument must fail")
	}
}

func TestCompileRejectsUnusedArgument(t *testing.T) {
	if _, err := Compile("SELECT 1", map[string]any{"x": 1}, DialectPostgreSQL); err == nil {
		t.Fatal("unused argument must fail — template drift protection")
	}
}

func TestCompileRejectsInvalidPlaceholderNames(t *testing.T) {
	for _, sql := range []string{
		"SELECT {1abc}",
		"SELECT {a-b}",
		"SELECT {}",
		"SELECT {a b}",
	} {
		if _, err := Compile(sql, map[string]any{"1abc": 1, "a-b": 1, "": 1, "a b": 1}, DialectPostgreSQL); err == nil {
			t.Fatalf("%q must reject invalid placeholder name", sql)
		}
	}
}

func TestCompileMySQLBackslashEscapedQuote(t *testing.T) {
	// mysql 默认模式 '\\'' 是转义引号——字符串延续到后面；
	// 扫描器必须识别，否则会把字符串外的占位误判（fail-closed 方向，仍钉扎正确解析）。
	// 注意 Go raw string 中 \' 即 SQL 文本的单反斜杠——mysql 语义下是合法转义引号。
	q, err := Compile(
		`SELECT 'a\'b' AS x, c FROM t WHERE c = {v}`,
		map[string]any{"v": 1},
		DialectMySQL,
	)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if !strings.Contains(q.Text, "?") {
		t.Fatalf("placeholder after escaped-quote literal must compile: %q", q.Text)
	}
}

func TestCompileUnsupportedDialect(t *testing.T) {
	if _, err := Compile("SELECT 1", nil, Dialect("oracle")); err == nil {
		t.Fatal("unsupported dialect must fail")
	}
}
