package persistence

import (
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/734965549/aiops/internal/change/application"
)

// repository_filter_test.go 批次 J5b：活动重叠窗口 SQL 生成钉值（DryRun 免真实库）。
// 关键不变量：OR 组外层括号显式——否则 scheduled/finished 条件会逃出 status 等并列过滤。

func dryRunDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: "postgres://test:test@127.0.0.1:5432/test", PreferSimpleProtocol: true}), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatalf("open dryrun db: %v", err)
	}
	return db
}

func filterSQL(t *testing.T, filter application.Filter) string {
	t.Helper()
	db := dryRunDB(t)
	repo := &Repository{}
	q := repo.applyFilter(db.Model(&changeModel{}), filter)
	var rows []changeModel
	return q.Find(&rows).Statement.SQL.String()
}

func TestActiveWindowOverlapGroupedWithParens(t *testing.T) {
	from := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	sql := filterSQL(t, application.Filter{Status: "done", ActiveFrom: from, ActiveTo: to})
	// 三列重叠条件
	for _, col := range []string{"created_at", "scheduled_at", "finished_at"} {
		if !strings.Contains(sql, col+" BETWEEN") {
			t.Fatalf("column %s overlap leg missing: %s", col, sql)
		}
	}
	// OR 组外层括号：((created...) OR (scheduled...) OR (finished...)) 整体是一组，
	// 不允许 status 条件只约束第一个 OR 分支。
	if !strings.Contains(sql, "((created_at BETWEEN") {
		t.Fatalf("overlap OR group must be wrapped in outer parens: %s", sql)
	}
	if !strings.Contains(sql, "status =") {
		t.Fatalf("status filter missing: %s", sql)
	}
}

func TestActiveWindowOpenEnded(t *testing.T) {
	from := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	sql := filterSQL(t, application.Filter{ActiveFrom: from})
	if !strings.Contains(sql, "created_at >=") || strings.Contains(sql, "BETWEEN") {
		t.Fatalf("open-ended from must use >= without BETWEEN: %s", sql)
	}
	// 零值窗口不启用过滤。
	sql = filterSQL(t, application.Filter{Status: "done"})
	if strings.Contains(sql, "created_at") && strings.Contains(sql, "BETWEEN") {
		t.Fatalf("zero window must not add overlap filter: %s", sql)
	}
}

func TestResourceIDTokenFilter(t *testing.T) {
	sql := filterSQL(t, application.Filter{ResourceID: "res-1"})
	if !strings.Contains(sql, "string_to_array(REPLACE(resource_ids, ' ', ''), ',')") {
		t.Fatalf("resource_id token filter missing: %s", sql)
	}
	if !strings.Contains(sql, "resource_ids") {
		t.Fatalf("resource_ids column missing: %s", sql)
	}
}
