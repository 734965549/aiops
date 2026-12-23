package database

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestSplitSQLStatements_BasicMultiStatement(t *testing.T) {
	sql := `-- header comment
CREATE TABLE foo (id INT);
CREATE INDEX idx_foo ON foo(id);
`
	got := splitSQLStatements(sql)
	if len(got) != 2 {
		t.Fatalf("got %d statements, want 2: %v", len(got), got)
	}
	if !strings.HasPrefix(got[0], "CREATE TABLE foo") {
		t.Fatalf("stmt[0] = %q", got[0])
	}
	if !strings.HasPrefix(got[1], "CREATE INDEX idx_foo") {
		t.Fatalf("stmt[1] = %q", got[1])
	}
}

func TestSplitSQLStatements_SemicolonInsideSingleQuotedString(t *testing.T) {
	sql := `INSERT INTO t (c) VALUES ('a;b');
SELECT 1;
`
	got := splitSQLStatements(sql)
	if len(got) != 2 {
		t.Fatalf("got %d statements, want 2: %v", len(got), got)
	}
	if !strings.Contains(got[0], `'a;b'`) {
		t.Fatalf("stmt[0] should keep quoted semicolon: %q", got[0])
	}
}

func TestSplitSQLStatements_EscapedSingleQuote(t *testing.T) {
	sql := `INSERT INTO t (c) VALUES ('it''s;ok');
SELECT 1;
`
	got := splitSQLStatements(sql)
	if len(got) != 2 {
		t.Fatalf("got %d statements, want 2: %v", len(got), got)
	}
	if !strings.Contains(got[0], `it''s;ok`) {
		t.Fatalf("stmt[0] = %q", got[0])
	}
}

func TestSplitSQLStatements_DollarQuotedDoBlocks(t *testing.T) {
	tests := []struct {
		name       string
		sql        string
		wantMarker string
	}{
		{
			name: "anonymous",
			sql: `DO $$
BEGIN
	PERFORM 'inner;statement';
END $$;
SELECT 1;
`,
			wantMarker: "PERFORM 'inner;statement';",
		},
		{
			name: "tagged",
			sql: `DO $migration$
BEGIN
	PERFORM 'inner;statement';
END $migration$;
SELECT 1;
`,
			wantMarker: "PERFORM 'inner;statement';",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := splitSQLStatements(tt.sql)
			if len(got) != 2 {
				t.Fatalf("got %d statements, want 2: %v", len(got), got)
			}
			if !strings.Contains(got[0], tt.wantMarker) {
				t.Fatalf("stmt[0] should keep dollar-quoted body intact: %q", got[0])
			}
			if strings.TrimSpace(got[1]) != "SELECT 1" {
				t.Fatalf("stmt[1] = %q, want SELECT 1", got[1])
			}
		})
	}
}

func TestSplitSQLStatements_EmptyAndCommentOnly(t *testing.T) {
	if got := splitSQLStatements(""); len(got) != 0 {
		t.Fatalf("empty input: got %v", got)
	}
	if got := splitSQLStatements("-- only comment\n-- another\n"); len(got) != 0 {
		t.Fatalf("comment-only: got %v", got)
	}
}

func TestSplitSQLStatements_AllRepoMigrations(t *testing.T) {
	dir := filepath.Join("..", "..", "migrations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Skipf("migrations dir not found: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".up.sql") {
			continue
		}
		content, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		stmts := splitSQLStatements(string(content))
		if len(stmts) == 0 {
			t.Fatalf("%s: no executable statements after split", e.Name())
		}
		for i, stmt := range stmts {
			if strings.TrimSpace(stmt) == "" {
				t.Fatalf("%s: empty statement at index %d", e.Name(), i)
			}
		}
	}
}

func TestMigrationSeedPermissionUUIDsAreUnique(t *testing.T) {
	dir := filepath.Join("..", "..", "migrations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Skipf("migrations dir not found: %v", err)
	}
	permissionUUID := regexp.MustCompile(`00000000-0000-0000-000[13]-[0-9]{12}`)
	seen := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".up.sql") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		for _, id := range permissionUUID.FindAllString(string(content), -1) {
			if prev, ok := seen[id]; ok {
				t.Fatalf("permission seed UUID %s is reused in %s and %s", id, prev, e.Name())
			}
			seen[id] = e.Name()
		}
	}
}

func TestMigration0077NotificationPermissionsTolerateLegacyPermissionID(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping PG migration integration test in short mode")
	}
	migrationsDir := filepath.Join(findRepoRoot(t), "migrations")
	cfg := testDatabaseConfig()
	mdb := requirePostgres(t, cfg)

	dbName := fmt.Sprintf("aiops_migtest_notify_%d", time.Now().UnixNano())
	_ = mdb.Exec(fmt.Sprintf(`DROP DATABASE IF EXISTS "%s" WITH (FORCE)`, dbName)).Error
	if err := mdb.Exec(fmt.Sprintf(`CREATE DATABASE "%s"`, dbName)).Error; err != nil {
		t.Fatalf("create ephemeral db %s: %v", dbName, err)
	}
	t.Cleanup(func() {
		_ = mdb.Exec(fmt.Sprintf(`DROP DATABASE IF EXISTS "%s" WITH (FORCE)`, dbName)).Error
		_ = ClosePostgres(mdb)
	})

	ephCfg := cfg
	ephCfg.Name = dbName
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	edb, err := NewPostgres(ctx, ephCfg, "Asia/Shanghai")
	if err != nil {
		t.Fatalf("open ephemeral db: %v", err)
	}
	defer func() { _ = ClosePostgres(edb) }()

	if err := RunMigrations(ctx, edb, MigrateOptions{Dir: migrationsDir, TargetVersion: "0076"}); err != nil {
		t.Fatalf("run migrations up to 0076: %v", err)
	}

	legacyPermissionID := "00000000-0000-0000-0001-000000000069"
	now := time.Now().UTC()
	if err := edb.Exec(`INSERT INTO iam_permission (permission_id, code, name, resource, action, description, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		legacyPermissionID, "app:alerts:analyze", "Analyze alerts", "alerts", "analyze", "legacy permission row occupying notification seed id", now, now).Error; err != nil {
		t.Fatalf("seed legacy permission id conflict: %v", err)
	}

	if err := RunMigrations(ctx, edb, MigrateOptions{Dir: migrationsDir, TargetVersion: "0077"}); err != nil {
		t.Fatalf("run migration 0077 with legacy permission id present: %v", err)
	}

	wantPermissions := map[string]string{
		"app:notifications:read":   "00000000-0000-0000-0001-000000000072",
		"app:notifications:manage": "00000000-0000-0000-0001-000000000073",
		"app:notifications:send":   "00000000-0000-0000-0001-000000000074",
	}
	codes := make([]string, 0, len(wantPermissions))
	for code, permissionID := range wantPermissions {
		codes = append(codes, code)
		if got := countWhere(t, edb, "iam_permission", "code = ? AND permission_id = ?", code, permissionID); got != 1 {
			t.Errorf("permission %s with id %s count = %d, want 1", code, permissionID, got)
		}
	}
	if got := countWhere(t, edb, "iam_permission", "code = ? AND permission_id = ?", "app:alerts:analyze", legacyPermissionID); got != 1 {
		t.Errorf("legacy permission row count = %d, want 1", got)
	}

	var adminBindings int64
	if err := edb.Table("iam_role_permission AS rp").
		Joins("JOIN iam_role r ON r.role_id = rp.role_id").
		Joins("JOIN iam_permission p ON p.permission_id = rp.permission_id").
		Where("r.code = ? AND p.code IN ?", "admin", codes).
		Count(&adminBindings).Error; err != nil {
		t.Fatalf("count admin notification permission bindings: %v", err)
	}
	if adminBindings != int64(len(wantPermissions)) {
		t.Errorf("admin notification permission bindings = %d, want %d", adminBindings, len(wantPermissions))
	}
}

func TestMigration0098EmbeddingCommentIsConditional(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0098_ai_memory_embedding.up.sql"))
	if err != nil {
		t.Fatalf("read 0098 migration: %v", err)
	}
	sql := string(content)
	const addColumn = "ALTER TABLE ai_memory_case ADD COLUMN IF NOT EXISTS embedding vector;"
	const comment = "COMMENT ON COLUMN ai_memory_case.embedding IS"
	if strings.Count(sql, comment) != 1 {
		t.Fatalf("0098 should contain exactly one embedding column comment, got %d", strings.Count(sql, comment))
	}
	if stmts := splitSQLStatements(sql); len(stmts) != 6 {
		t.Fatalf("0098 should split into 6 executable statements, got %d: %v", len(stmts), stmts)
	}
	branchStart := strings.Index(sql, "IF EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector') THEN")
	if branchStart < 0 {
		t.Fatal("0098 missing pgvector existence branch")
	}
	branchEndRel := strings.Index(sql[branchStart:], "END $$;")
	if branchEndRel < 0 {
		t.Fatal("0098 missing end of pgvector existence block")
	}
	branch := sql[branchStart : branchStart+branchEndRel]
	if !strings.Contains(branch, addColumn) {
		t.Fatal("0098 embedding column creation should stay inside the pgvector existence branch")
	}
	if !strings.Contains(branch, comment) {
		t.Fatal("0098 embedding column comment should stay inside the pgvector existence branch")
	}
}

func TestMigration0117DirectCredentialIDWidth(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0117_asset_db_direct_credential_id_width.up.sql"))
	if err != nil {
		t.Fatalf("read 0117 migration: %v", err)
	}
	sql := string(content)
	if strings.Count(sql, "ALTER COLUMN credential_id TYPE VARCHAR(64);") != 1 {
		t.Fatalf("0117 should widen credential_id to varchar(64) exactly once")
	}
	if stmts := splitSQLStatements(sql); len(stmts) != 1 {
		t.Fatalf("0117 should split into one executable statement, got %d: %v", len(stmts), stmts)
	}
}

func TestMigration0118AdminSupersetRepair(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0118_repair_admin_superset.up.sql"))
	if err != nil {
		t.Fatalf("read 0118 migration: %v", err)
	}
	sql := string(content)
	for _, table := range []string{"iam_role_permission", "iam_role_data_scope", "iam_role_ai_tool_permission"} {
		if !strings.Contains(sql, "INSERT INTO "+table) {
			t.Fatalf("0118 should repair %s grants", table)
		}
	}
	if got := strings.Count(sql, "ON CONFLICT"); got != 3 {
		t.Fatalf("0118 should be idempotent with three ON CONFLICT clauses, got %d", got)
	}
	if got := strings.Count(sql, "CROSS JOIN"); got != 3 {
		t.Fatalf("0118 should copy all three seeded grant catalogs, got %d CROSS JOIN clauses", got)
	}
	if strings.Contains(sql, "UPDATE iam_user") || strings.Contains(sql, "INSERT INTO iam_user") {
		t.Fatal("0118 must not unlock, reset, or create users")
	}
	if stmts := splitSQLStatements(sql); len(stmts) != 3 {
		t.Fatalf("0118 should split into three executable statements, got %d: %v", len(stmts), stmts)
	}
}

func TestMigration0119AssetRelationAIWeave(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0119_asset_relation_ai_weave.up.sql"))
	if err != nil {
		t.Fatalf("read 0119 migration: %v", err)
	}
	sql := string(content)
	// 编织增量三列（adr-huawei-native-first-sync §3.4 / W1）：confidence 可空（非编织边无置信度语义）、
	// reasoning_summary 200 字符上限、ai_run_id 不复用 automation_batch_id。
	if !strings.Contains(sql, "ADD COLUMN IF NOT EXISTS confidence DOUBLE PRECISION;") {
		t.Fatal("0119 should add nullable confidence double precision")
	}
	if strings.Contains(sql, "confidence DOUBLE PRECISION NOT NULL") {
		t.Fatal("0119 confidence must stay nullable to distinguish non-weave edges from zero confidence")
	}
	if !strings.Contains(sql, "ADD COLUMN IF NOT EXISTS reasoning_summary VARCHAR(200) NOT NULL DEFAULT '';") {
		t.Fatal("0119 should add reasoning_summary varchar(200)")
	}
	if !strings.Contains(sql, "ADD COLUMN IF NOT EXISTS ai_run_id VARCHAR(36) NOT NULL DEFAULT '';") {
		t.Fatal("0119 should add ai_run_id varchar(36)")
	}
	// 按批次回滚/审计/decay 扫描的过滤索引；空串占多数必须部分索引。
	if !strings.Contains(sql, "CREATE INDEX IF NOT EXISTS idx_asset_resource_relation_ai_run_id") ||
		!strings.Contains(sql, "WHERE ai_run_id <> ''") {
		t.Fatal("0119 should add a partial index on ai_run_id")
	}
	// 幂等：所有变更语句必须 IF NOT EXISTS，可重复执行。
	for _, stmt := range []string{"ADD COLUMN", "CREATE INDEX"} {
		for _, line := range strings.Split(sql, "\n") {
			if strings.Contains(line, stmt) && !strings.Contains(line, "IF NOT EXISTS") {
				t.Fatalf("0119 statement must be idempotent: %s", line)
			}
		}
	}
	// 不得改写既有列或存量数据——纯增量迁移。
	for _, forbidden := range []string{"UPDATE asset_resource_relation", "DROP COLUMN", "ALTER COLUMN", "automation_batch_id TYPE"} {
		if strings.Contains(sql, forbidden) {
			t.Fatalf("0119 must be purely additive, found %q", forbidden)
		}
	}
}

func TestMigration0120AssetTopologyWeaveRun(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0120_asset_topology_weave_run.up.sql"))
	if err != nil {
		t.Fatalf("read 0120 migration: %v", err)
	}
	text := string(content)
	if !strings.Contains(text, "CREATE TABLE IF NOT EXISTS asset_topology_weave_run") {
		t.Fatal("0120 should create asset_topology_weave_run idempotently")
	}
	// 审计关键列：模型身份/token 成本/分级产出统计是 ADR §3.5 批次全审计的硬要求。
	for _, col := range []string{"provider_id", "tokens_used", "edges_verified", "edges_inferred", "edges_hypothesis", "edges_conflict_yield", "batches_capped", "triggered_by"} {
		if !strings.Contains(text, col) {
			t.Fatalf("0120 missing audit column %s", col)
		}
	}
	if !strings.Contains(text, "CREATE UNIQUE INDEX IF NOT EXISTS uk_asset_topology_weave_run_id") {
		t.Fatal("0120 should enforce run_id uniqueness")
	}
}

func TestMigration0121WeaveRunRollback(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0121_weave_run_rollback.up.sql"))
	if err != nil {
		t.Fatalf("read 0121 migration: %v", err)
	}
	text := string(content)
	// 回滚审计列（对齐服务身份批次先例）：状态在批次行可见，不必翻审计明细。
	for _, col := range []string{"rolled_back_at", "rolled_back_by"} {
		if !strings.Contains(text, col) {
			t.Fatalf("0121 missing rollback column %s", col)
		}
	}
	if !strings.Contains(text, "IF NOT EXISTS") {
		t.Fatal("0121 should be idempotent")
	}
}

func TestMigration0122AlertAssetBackfill(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0122_alert_asset_backfill.up.sql"))
	if err != nil {
		t.Fatalf("read 0122 migration: %v", err)
	}
	text := string(content)
	if !strings.Contains(text, "asset_backfill_at") || !strings.Contains(text, "IF NOT EXISTS") {
		t.Fatalf("0122 migration malformed: %s", text)
	}
}

func TestMigration0123ResolutionNegativeEvidenceID(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0123_resolution_negative_evidence_id.up.sql"))
	if err != nil {
		t.Fatalf("read 0123 migration: %v", err)
	}
	text := string(content)
	if !strings.Contains(text, "last_evidence_id") || !strings.Contains(text, "VARCHAR(64)") {
		t.Fatalf("0123 migration malformed: %s", text)
	}
}

func TestMigration0124ResolutionNegativeAccountID(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0124_resolution_negative_account_id.up.sql"))
	if err != nil {
		t.Fatalf("read 0124 migration: %v", err)
	}
	text := string(content)
	if !strings.Contains(text, "integration_account_id") || !strings.Contains(text, "VARCHAR(64)") {
		t.Fatalf("0124 migration malformed: %s", text)
	}
}

func TestMigration0125WeaveRunBatchOffset(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0125_weave_run_batch_offset.up.sql"))
	if err != nil {
		t.Fatalf("read 0125 migration: %v", err)
	}
	text := string(content)
	if !strings.Contains(text, "batch_offset") || !strings.Contains(text, "IF NOT EXISTS") {
		t.Fatalf("0125 migration malformed: %s", text)
	}
}

func TestMigration0126WeaveSetting(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0126_asset_topology_weave_setting.up.sql"))
	if err != nil {
		t.Fatalf("read 0126 migration: %v", err)
	}
	text := string(content)
	for _, want := range []string{"asset_topology_weave_setting", "setting_id", "weave_enabled", "lifecycle_enabled", "IF NOT EXISTS"} {
		if !strings.Contains(text, want) {
			t.Fatalf("0126 migration missing %q: %s", want, text)
		}
	}
}

func TestLatestMigrationVersionMatchesFiles(t *testing.T) {
	dir := filepath.Join("..", "..", "migrations")
	files, err := scanMigrationFiles(dir)
	if err != nil {
		t.Fatalf("scan migrations: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("no migration files found")
	}
	if got, want := files[len(files)-1].Version, "0130"; got != want {
		t.Fatalf("latest migration version = %s, want %s", got, want)
	}
}

func TestRunMigrationsSkipsExistingVersionAndDoesNotDuplicateSchemaMigrations(t *testing.T) {
	t.Skip("integration helper is covered by migrate_upgrade tests")
}

func TestCapPendingByTarget(t *testing.T) {
	mf := func(v string) MigrationFile { return MigrationFile{Version: v, Name: "m" + v} }
	pending := []MigrationFile{mf("0030"), mf("0031"), mf("0032"), mf("0033"), mf("0034")}

	tests := []struct {
		name   string
		target string
		want   string
	}{
		{"empty target applies all", "", "0030,0031,0032,0033,0034"},
		{"target equals last", "0034", "0030,0031,0032,0033,0034"},
		{"target in middle", "0031", "0030,0031"},
		{"target before first", "0029", ""},
		{"target after last", "0099", "0030,0031,0032,0033,0034"},
		{"target exactly first", "0030", "0030"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := capPendingByTarget(pending, tt.target)
			versions := make([]string, len(got))
			for i, m := range got {
				versions[i] = m.Version
			}
			if join := strings.Join(versions, ","); join != tt.want {
				t.Fatalf("target=%q got %q want %q", tt.target, join, tt.want)
			}
		})
	}
}

// TestDetectChecksumDriftHasNoVersionWhitelist 确保 migrate.go 中不存在任何版本号
// 硬编码白名单（如 f.Version == "0032"），所有版本 checksum 漂移一视同仁报错。
// 扫描源码断言，防止未来重新引入绕过。
func TestDetectChecksumDriftHasNoVersionWhitelist(t *testing.T) {
	src, err := os.ReadFile("migrate.go")
	if err != nil {
		t.Fatalf("read migrate.go: %v", err)
	}
	// 匹配 .Version == "数字 形式的版本号白名单比较
	versionWhitelist := regexp.MustCompile(`\.Version\s*==\s*"\d`)
	if m := versionWhitelist.FindString(string(src)); m != "" {
		t.Fatalf("migrate.go contains version-specific whitelist in checksum drift detection: %q", m)
	}
}

// TestMigrationSQLHash_Stability 验证 checksum 计算的确定性与敏感性：
// 相同内容产出相同 hash；内容变化产出不同 hash；首尾空白被 TrimSpace 忽略。
func TestMigrationSQLHash_Stability(t *testing.T) {
	a := []byte("CREATE TABLE foo (id INT);")
	b := []byte("CREATE TABLE foo (id INT);")
	if migrationSQLHash(a) != migrationSQLHash(b) {
		t.Fatal("identical content should produce identical hash")
	}
	c := []byte("CREATE TABLE bar (id INT);")
	if migrationSQLHash(a) == migrationSQLHash(c) {
		t.Fatal("different content should produce different hash")
	}
	padded := []byte("\n  " + string(a) + "  \n")
	if migrationSQLHash(a) != migrationSQLHash(padded) {
		t.Fatal("leading/trailing whitespace should not affect hash (TrimSpace)")
	}
}

// TestDetectChecksumDrift_EmptyAppliedReturnsNil 验证无已应用版本时不执行漂移检测。
func TestDetectChecksumDrift_EmptyAppliedReturnsNil(t *testing.T) {
	files := []MigrationFile{{Version: "0032", Name: "test", Path: "nonexistent"}}
	applied := map[string]string{}
	if err := detectMigrationChecksumDrift(context.Background(), nil, files, applied); err != nil {
		t.Fatalf("empty applied should return nil, got: %v", err)
	}
}

// TestDetectChecksumDrift_MismatchReturnsError 验证已应用版本的 checksum 与当前文件 hash
// 不一致时，detectMigrationChecksumDrift 返回漂移错误。这是 checksum 漂移检测的核心断言。
func TestDetectChecksumDrift_MismatchReturnsError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "0099_test.up.sql")
	content := []byte("CREATE TABLE drift_test (id INT);")
	if err := os.WriteFile(path, content, 0644); err != nil {
		t.Fatalf("write temp migration: %v", err)
	}
	files := []MigrationFile{{Version: "0099", Name: "test", Path: path}}
	// 故意使用与文件 hash 不同的 checksum 模拟漂移。
	applied := map[string]string{"0099": " stale-hash-that-does-not-match "}
	err := detectMigrationChecksumDrift(context.Background(), nil, files, applied)
	if err == nil {
		t.Fatal("expected checksum drift error, got nil")
	}
	if !strings.Contains(err.Error(), "checksum drift detected") {
		t.Fatalf("expected 'checksum drift detected' in error, got: %v", err)
	}
}

// TestDetectChecksumDrift_MatchReturnsNil 验证已应用版本的 checksum 与当前文件 hash
// 一致时，detectMigrationChecksumDrift 返回 nil（无漂移）。
func TestDetectChecksumDrift_MatchReturnsNil(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "0098_match.up.sql")
	content := []byte("CREATE TABLE match_test (id INT);")
	if err := os.WriteFile(path, content, 0644); err != nil {
		t.Fatalf("write temp migration: %v", err)
	}
	files := []MigrationFile{{Version: "0098", Name: "match", Path: path}}
	// 使用与文件内容一致的 hash，不应报漂移。
	applied := map[string]string{"0098": migrationSQLHash(content)}
	if err := detectMigrationChecksumDrift(context.Background(), nil, files, applied); err != nil {
		t.Fatalf("matching checksum should return nil, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// computeChecksumDrifts 单元测试（不需要 PG）
// ---------------------------------------------------------------------------

// TestComputeChecksumDrifts_OldVersionApplied 验证"旧 0032 已应用"场景：
// 旧版本迁移已入库（checksum 不同），当前文件是新版内容 -> 应报告漂移。
func TestComputeChecksumDrifts_OldVersionApplied(t *testing.T) {
	dir := t.TempDir()
	content := []byte("CREATE TABLE new_schema (id INT);")
	path := filepath.Join(dir, "0032_rename.up.sql")
	if err := os.WriteFile(path, content, 0644); err != nil {
		t.Fatalf("write temp migration: %v", err)
	}
	files := []MigrationFile{{Version: "0032", Name: "rename", Path: path}}
	applied := map[string]string{"0032": "old-checksum-from-previous-release"}
	drifts := computeChecksumDrifts(files, applied)
	if len(drifts) != 1 {
		t.Fatalf("expected 1 drift, got %d", len(drifts))
	}
	if drifts[0].Version != "0032" {
		t.Errorf("expected version 0032, got %s", drifts[0].Version)
	}
	if drifts[0].Stored != "old-checksum-from-previous-release" {
		t.Errorf("expected stored 'old-checksum-from-previous-release', got %s", drifts[0].Stored)
	}
	if drifts[0].Current != migrationSQLHash(content) {
		t.Errorf("expected current to match file hash, got %s", drifts[0].Current)
	}
}

// TestComputeChecksumDrifts_ChecksumMismatch 验证"旧 checksum"场景：
// 已存储的 checksum 与当前文件 hash 不一致 -> 应报告漂移。
func TestComputeChecksumDrifts_ChecksumMismatch(t *testing.T) {
	dir := t.TempDir()
	content := []byte("CREATE TABLE mismatch_test (id INT);")
	path := filepath.Join(dir, "0050_mismatch.up.sql")
	if err := os.WriteFile(path, content, 0644); err != nil {
		t.Fatalf("write temp migration: %v", err)
	}
	files := []MigrationFile{{Version: "0050", Name: "mismatch", Path: path}}
	applied := map[string]string{"0050": "definitely-not-the-right-hash"}
	drifts := computeChecksumDrifts(files, applied)
	if len(drifts) != 1 {
		t.Fatalf("expected 1 drift, got %d", len(drifts))
	}
	if drifts[0].Version != "0050" {
		t.Errorf("expected version 0050, got %s", drifts[0].Version)
	}
	if drifts[0].Stored != "definitely-not-the-right-hash" {
		t.Errorf("expected stored 'definitely-not-the-right-hash', got %s", drifts[0].Stored)
	}
}

// TestComputeChecksumDrifts_EmptyChecksum 验证"空 checksum"场景：
// 已应用版本但 checksum 为空（旧版迁移 runner 未记录）-> 应报告漂移。
func TestComputeChecksumDrifts_EmptyChecksum(t *testing.T) {
	dir := t.TempDir()
	content := []byte("CREATE TABLE empty_checksum_test (id INT);")
	path := filepath.Join(dir, "0060_empty.up.sql")
	if err := os.WriteFile(path, content, 0644); err != nil {
		t.Fatalf("write temp migration: %v", err)
	}
	files := []MigrationFile{{Version: "0060", Name: "empty", Path: path}}
	applied := map[string]string{"0060": ""}
	drifts := computeChecksumDrifts(files, applied)
	if len(drifts) != 1 {
		t.Fatalf("expected 1 drift for empty checksum, got %d", len(drifts))
	}
	if drifts[0].Stored != "" {
		t.Errorf("expected empty stored, got %s", drifts[0].Stored)
	}
	if drifts[0].Current != migrationSQLHash(content) {
		t.Errorf("expected current to match file hash, got %s", drifts[0].Current)
	}
}

// TestComputeChecksumDrifts_FileDrift 验证"文件漂移"场景：
// 迁移已应用（checksum 正确），之后文件内容被修改 -> 应报告漂移。
func TestComputeChecksumDrifts_FileDrift(t *testing.T) {
	dir := t.TempDir()
	originalContent := []byte("CREATE TABLE drift_test (id INT);")
	path := filepath.Join(dir, "0070_drift.up.sql")
	if err := os.WriteFile(path, originalContent, 0644); err != nil {
		t.Fatalf("write temp migration: %v", err)
	}
	originalHash := migrationSQLHash(originalContent)
	// 模拟文件漂移：覆盖为不同内容。
	driftedContent := []byte("CREATE TABLE drift_test (id INT, name TEXT);")
	if err := os.WriteFile(path, driftedContent, 0644); err != nil {
		t.Fatalf("overwrite temp migration: %v", err)
	}
	files := []MigrationFile{{Version: "0070", Name: "drift", Path: path}}
	applied := map[string]string{"0070": originalHash}
	drifts := computeChecksumDrifts(files, applied)
	if len(drifts) != 1 {
		t.Fatalf("expected 1 drift after file content change, got %d", len(drifts))
	}
	if drifts[0].Stored != originalHash {
		t.Errorf("expected stored to be original hash, got %s", drifts[0].Stored)
	}
	if drifts[0].Current != migrationSQLHash(driftedContent) {
		t.Errorf("expected current to match drifted file hash, got %s", drifts[0].Current)
	}
}

// TestComputeChecksumDrifts_NoDrift 验证 checksum 一致时不报告漂移（对照测试）。
func TestComputeChecksumDrifts_NoDrift(t *testing.T) {
	dir := t.TempDir()
	content := []byte("CREATE TABLE no_drift_test (id INT);")
	path := filepath.Join(dir, "0091_no_drift.up.sql")
	if err := os.WriteFile(path, content, 0644); err != nil {
		t.Fatalf("write temp migration: %v", err)
	}
	files := []MigrationFile{{Version: "0091", Name: "no_drift", Path: path}}
	applied := map[string]string{"0091": migrationSQLHash(content)}
	drifts := computeChecksumDrifts(files, applied)
	if len(drifts) != 0 {
		t.Fatalf("expected 0 drifts for matching checksum, got %d: %+v", len(drifts), drifts)
	}
}
