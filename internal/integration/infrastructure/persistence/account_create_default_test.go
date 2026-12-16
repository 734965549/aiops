package persistence

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/734965549/aiops/internal/integration/domain"
)

type accountInsertPool struct {
	vars []any
}

func (p *accountInsertPool) PrepareContext(context.Context, string) (*sql.Stmt, error) {
	return nil, errors.New("prepare not supported")
}
func (p *accountInsertPool) ExecContext(_ context.Context, _ string, args ...interface{}) (sql.Result, error) {
	p.vars = args
	return nil, errors.New("exec not supported")
}
func (p *accountInsertPool) QueryContext(_ context.Context, _ string, args ...interface{}) (*sql.Rows, error) {
	p.vars = args
	return nil, errors.New("query not supported")
}
func (p *accountInsertPool) QueryRowContext(context.Context, string, ...interface{}) *sql.Row {
	return nil
}

func openAccountInsertPostgres(t *testing.T) (*gorm.DB, *accountInsertPool) {
	t.Helper()
	pool := &accountInsertPool{}
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}),
		&gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatalf("open recording postgres: %v", err)
	}
	return db, pool
}

func firstAccountBool(vars []any) (bool, bool) {
	for _, v := range vars {
		if b, ok := v.(bool); ok {
			return b, true
		}
	}
	return false, false
}

func TestAccountCreate_PersistsDisabledAsDisabled(t *testing.T) {
	db, pool := openAccountInsertPostgres(t)
	_ = NewAccountRepository(db).Create(context.Background(), &domain.IntegrationAccount{
		AccountID: "acc-disabled", Name: "disabled", Provider: domain.ProviderPrometheus, AuthType: domain.AuthNone,
		Enabled: false,
	})
	enabled, ok := firstAccountBool(pool.vars)
	if !ok || enabled {
		t.Fatalf("disabled integration account must bind enabled=false as first bool, vars=%v", pool.vars)
	}
}
