package persistence

import (
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// scope_predicate_test.go 批次 G1：工单数据范围谓词 SQL 生成钉值（DryRun 免真实库）。
// 谓词语义：无 alert 链接全员可见 OR 本人相关（creator/assignee/participant）OR 告警派生链命中。

func dryRunDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: "postgres://test:test@127.0.0.1:5432/test", PreferSimpleProtocol: true}), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatalf("open dryrun db: %v", err)
	}
	return db
}

func ticketScopeSQL(t *testing.T, userID string, teams []string) string {
	t.Helper()
	db := dryRunDB(t)
	q := db.Model(&ticketModel{})
	q = applyTicketScopePredicate(q, userID, teams)
	var rows []ticketModel
	return q.Find(&rows).Statement.SQL.String()
}

func TestTicketScopePredicateNoAlertLinkVisibleToAll(t *testing.T) {
	sql := ticketScopeSQL(t, "u1", []string{"ops-team"})
	if !strings.Contains(sql, "NOT EXISTS") || !strings.Contains(sql, "ticket_link") {
		t.Fatalf("no-alert-link leg missing: %s", sql)
	}
	if !strings.Contains(sql, "creator_id = ") || !strings.Contains(sql, "assignee_id = ") || !strings.Contains(sql, "ticket_participant") {
		t.Fatalf("self-related leg missing: %s", sql)
	}
	if !strings.Contains(sql, "alert_alert") {
		t.Fatalf("alert chain leg missing: %s", sql)
	}
}

func TestTicketScopePredicateEmptyTeamsDropsChainLeg(t *testing.T) {
	sql := ticketScopeSQL(t, "u1", nil)
	if !strings.Contains(sql, "NOT EXISTS") {
		t.Fatalf("no-alert-link leg must survive empty teams: %s", sql)
	}
	if !strings.Contains(sql, "creator_id = ") {
		t.Fatalf("self-related leg must survive empty teams: %s", sql)
	}
	if strings.Contains(sql, "alert_alert") {
		t.Fatalf("alert chain must not appear without teams: %s", sql)
	}
}
