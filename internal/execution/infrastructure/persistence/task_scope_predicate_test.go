package persistence

import (
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// task_scope_predicate_test.go 批次 G3：数据范围谓词 SQL 生成钉值（DryRun 免真实库）。
// 谓词语义：非告警来源全员可见 OR 本人创建 OR 告警在 owner_team 派生链内。

func dryRunDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: "postgres://test:test@127.0.0.1:5432/test", PreferSimpleProtocol: true}), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatalf("open dryrun db: %v", err)
	}
	return db
}

func scopePredicateSQL(t *testing.T, creator string, teams []string) string {
	t.Helper()
	db := dryRunDB(t)
	q := db.Model(&taskModel{})
	q = applyTaskScopePredicate(q, creator, teams)
	var rows []taskModel
	stmt := q.Find(&rows).Statement
	return stmt.SQL.String()
}

func TestScopePredicateNonAlertSourcesVisibleToAll(t *testing.T) {
	sql := scopePredicateSQL(t, "u1", []string{"ops-team"})
	if !strings.Contains(sql, "source_type <> 'alert'") {
		t.Fatalf("non-alert sources must be visible to all (batch G3): %s", sql)
	}
	if !strings.Contains(sql, "created_by = ") {
		t.Fatalf("creator leg missing: %s", sql)
	}
	if !strings.Contains(sql, "source_type = 'alert'") || !strings.Contains(sql, "alert_alert") {
		t.Fatalf("alert ownership chain leg missing: %s", sql)
	}
}

func TestScopePredicateEmptyTeamsKeepsNonAlertAndCreatorLegs(t *testing.T) {
	sql := scopePredicateSQL(t, "u1", nil)
	if !strings.Contains(sql, "source_type <> 'alert'") {
		t.Fatalf("non-alert leg must survive empty teams: %s", sql)
	}
	if !strings.Contains(sql, "created_by = ") {
		t.Fatalf("creator leg must survive empty teams: %s", sql)
	}
	if strings.Contains(sql, "alert_alert") {
		t.Fatalf("alert chain must not appear without teams: %s", sql)
	}
}
