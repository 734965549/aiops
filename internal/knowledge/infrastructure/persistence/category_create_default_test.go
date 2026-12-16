package persistence

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/734965549/aiops/internal/knowledge/domain"
)

type categoryInsertPool struct {
	vars []any
}

func (p *categoryInsertPool) PrepareContext(context.Context, string) (*sql.Stmt, error) {
	return nil, errors.New("prepare not supported")
}
func (p *categoryInsertPool) ExecContext(_ context.Context, _ string, args ...interface{}) (sql.Result, error) {
	p.vars = args
	return nil, errors.New("exec not supported")
}
func (p *categoryInsertPool) QueryContext(_ context.Context, _ string, args ...interface{}) (*sql.Rows, error) {
	p.vars = args
	return nil, errors.New("query not supported")
}
func (p *categoryInsertPool) QueryRowContext(context.Context, string, ...interface{}) *sql.Row {
	return nil
}

func openCategoryInsertPostgres(t *testing.T) (*gorm.DB, *categoryInsertPool) {
	t.Helper()
	pool := &categoryInsertPool{}
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}),
		&gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatalf("open recording postgres: %v", err)
	}
	return db, pool
}

func firstCategoryBool(vars []any) (bool, bool) {
	for _, v := range vars {
		if b, ok := v.(bool); ok {
			return b, true
		}
	}
	return false, false
}

func TestCategoryCreate_PersistsDisabledAsDisabled(t *testing.T) {
	db, pool := openCategoryInsertPostgres(t)
	_ = NewCategoryRepository(db).Create(context.Background(), &domain.Category{
		CategoryID: "cat-disabled", Name: "disabled", Enabled: false,
	})
	enabled, ok := firstCategoryBool(pool.vars)
	if !ok || enabled {
		t.Fatalf("disabled knowledge category must bind enabled=false as first bool, vars=%v", pool.vars)
	}
}
