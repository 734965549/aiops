package persistence

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/734965549/aiops/internal/asset/domain"
)

type enabledInsertPool struct {
	vars []any
}

func (p *enabledInsertPool) PrepareContext(context.Context, string) (*sql.Stmt, error) {
	return nil, errors.New("prepare not supported")
}
func (p *enabledInsertPool) ExecContext(_ context.Context, _ string, args ...interface{}) (sql.Result, error) {
	p.vars = args
	return nil, errors.New("exec not supported")
}
func (p *enabledInsertPool) QueryContext(_ context.Context, _ string, args ...interface{}) (*sql.Rows, error) {
	p.vars = args
	return nil, errors.New("query not supported")
}
func (p *enabledInsertPool) QueryRowContext(context.Context, string, ...interface{}) *sql.Row {
	return nil
}

func openEnabledInsertPostgres(t *testing.T) (*gorm.DB, *enabledInsertPool) {
	t.Helper()
	pool := &enabledInsertPool{}
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}),
		&gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatalf("open recording postgres: %v", err)
	}
	return db, pool
}

func firstEnabledBool(vars []any) (bool, bool) {
	for _, v := range vars {
		if b, ok := v.(bool); ok {
			return b, true
		}
	}
	return false, false
}

func TestMatchRuleCreate_PersistsDisabledAsDisabled(t *testing.T) {
	db, pool := openEnabledInsertPostgres(t)
	_ = NewMatchRuleRepository(db).Create(context.Background(), &domain.MatchRule{
		ID: "rule-disabled", Name: "disabled", Enabled: false,
		TargetType: domain.TargetApplication, SourceType: domain.MatchSourceAll,
		LabelKey: "app", LabelValuePattern: "*", ApplicationID: "app-1",
	})
	enabled, ok := firstEnabledBool(pool.vars)
	if !ok || enabled {
		t.Fatalf("disabled match rule must bind enabled=false as first bool, vars=%v", pool.vars)
	}
}

func TestDBDirectCredentialUpsertCreate_PersistsDisabledAsDisabled(t *testing.T) {
	db, pool := openEnabledInsertPostgres(t)
	_ = NewDBDirectCredentialRepository(db).Upsert(context.Background(), domain.DBDirectCredential{
		IntegrationAccountID: "acc-1", InstanceID: "ins-1", Host: "10.0.0.1", Port: 5432,
		DBName: "appdb", Username: "ro_user", Enabled: false,
	}, []byte("ciphertext"), time.Now())
	enabled, ok := firstEnabledBool(pool.vars)
	if !ok || enabled {
		t.Fatalf("disabled db direct credential must bind enabled=false as first bool, vars=%v", pool.vars)
	}
	generatedID := ""
	for _, v := range pool.vars {
		if s, ok := v.(string); ok && strings.HasPrefix(s, "dbcred-") {
			generatedID = s
			break
		}
	}
	if generatedID == "" || len(generatedID) > 64 {
		t.Fatalf("generated credential id must fit varchar(64), got %q (len=%d)", generatedID, len(generatedID))
	}
}
