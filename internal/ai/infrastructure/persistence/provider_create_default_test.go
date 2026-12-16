package persistence

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/734965549/aiops/internal/ai/domain"
)

type providerZeroRowsResult struct{}

func (providerZeroRowsResult) LastInsertId() (int64, error) { return 0, nil }
func (providerZeroRowsResult) RowsAffected() (int64, error) { return 0, nil }

type providerInsertPool struct {
	vars []any
}

func (p *providerInsertPool) PrepareContext(context.Context, string) (*sql.Stmt, error) {
	return nil, errors.New("prepare not supported")
}
func (p *providerInsertPool) ExecContext(_ context.Context, _ string, args ...interface{}) (sql.Result, error) {
	p.vars = args
	return providerZeroRowsResult{}, nil
}
func (p *providerInsertPool) QueryContext(_ context.Context, _ string, args ...interface{}) (*sql.Rows, error) {
	p.vars = args
	return nil, errors.New("query not supported")
}
func (p *providerInsertPool) QueryRowContext(context.Context, string, ...interface{}) *sql.Row {
	return nil
}

func openProviderInsertPostgres(t *testing.T) (*gorm.DB, *providerInsertPool) {
	t.Helper()
	pool := &providerInsertPool{}
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}),
		&gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatalf("open recording postgres: %v", err)
	}
	return db, pool
}

func firstProviderBool(vars []any) (bool, bool) {
	for _, v := range vars {
		if b, ok := v.(bool); ok {
			return b, true
		}
	}
	return false, false
}

func TestProviderUpsertCreate_PersistsDisabledAsDisabled(t *testing.T) {
	db, pool := openProviderInsertPostgres(t)
	_ = NewProviderRepository(db).Upsert(context.Background(), domain.Provider{
		ProviderID: "provider-disabled", Name: "disabled", Type: "b", BaseURL: "https://provider.example.com",
		Enabled: false,
	})
	enabled, ok := firstProviderBool(pool.vars)
	if !ok || enabled {
		t.Fatalf("disabled provider must bind enabled=false as first bool, vars=%v", pool.vars)
	}
}
