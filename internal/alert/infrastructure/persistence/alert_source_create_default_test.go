package persistence

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/734965549/aiops/internal/alert/domain"
)

type alertSourceInsertPool struct {
	vars []any
}

func (p *alertSourceInsertPool) PrepareContext(context.Context, string) (*sql.Stmt, error) {
	return nil, errors.New("prepare not supported")
}
func (p *alertSourceInsertPool) ExecContext(_ context.Context, _ string, args ...interface{}) (sql.Result, error) {
	p.vars = args
	return nil, errors.New("exec not supported")
}
func (p *alertSourceInsertPool) QueryContext(_ context.Context, _ string, args ...interface{}) (*sql.Rows, error) {
	p.vars = args
	return nil, errors.New("query not supported")
}
func (p *alertSourceInsertPool) QueryRowContext(context.Context, string, ...interface{}) *sql.Row {
	return nil
}

func openAlertSourceInsertPostgres(t *testing.T) (*gorm.DB, *alertSourceInsertPool) {
	t.Helper()
	pool := &alertSourceInsertPool{}
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}),
		&gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatalf("open recording postgres: %v", err)
	}
	return db, pool
}

func firstBoundBool(vars []any) (bool, bool) {
	for _, v := range vars {
		if b, ok := v.(bool); ok {
			return b, true
		}
	}
	return false, false
}

func TestAlertSourceCreate_PersistsDisabledAsDisabled(t *testing.T) {
	db, pool := openAlertSourceInsertPostgres(t)
	_ = NewAlertSourceRepository(db).Create(context.Background(), &domain.AlertSource{
		ID: "src-disabled", Name: "disabled", Type: domain.SourcePrometheusAlertmanager, Enabled: false,
	})
	enabled, ok := firstBoundBool(pool.vars)
	if !ok || enabled {
		t.Fatalf("disabled alert source must bind enabled=false as first bool, vars=%v", pool.vars)
	}
}
