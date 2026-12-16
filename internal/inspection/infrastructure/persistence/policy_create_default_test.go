package persistence

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/734965549/aiops/internal/inspection/domain"
)

type policyInsertPool struct {
	vars []any
}

func (p *policyInsertPool) PrepareContext(context.Context, string) (*sql.Stmt, error) {
	return nil, errors.New("prepare not supported")
}
func (p *policyInsertPool) ExecContext(_ context.Context, _ string, args ...interface{}) (sql.Result, error) {
	p.vars = args
	return nil, errors.New("exec not supported")
}
func (p *policyInsertPool) QueryContext(_ context.Context, _ string, args ...interface{}) (*sql.Rows, error) {
	p.vars = args
	return nil, errors.New("query not supported")
}
func (p *policyInsertPool) QueryRowContext(context.Context, string, ...interface{}) *sql.Row {
	return nil
}

func openPolicyInsertPostgres(t *testing.T) (*gorm.DB, *policyInsertPool) {
	t.Helper()
	pool := &policyInsertPool{}
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}),
		&gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatalf("open recording postgres: %v", err)
	}
	return db, pool
}

func firstPolicyBool(vars []any) (bool, bool) {
	for _, v := range vars {
		if b, ok := v.(bool); ok {
			return b, true
		}
	}
	return false, false
}

func TestPolicyCreate_PersistsDisabledAsDisabled(t *testing.T) {
	db, pool := openPolicyInsertPostgres(t)
	_ = NewPolicyRepository(db).Create(context.Background(), &domain.InspectionPolicy{
		PolicyID: "pol-disabled", Name: "disabled", Enabled: false,
		Scope: domain.PolicyScope{AccountID: "acc-1"}, Checks: []string{domain.CheckMetricsCPU},
	})
	enabled, ok := firstPolicyBool(pool.vars)
	if !ok || enabled {
		t.Fatalf("disabled inspection policy must bind enabled=false as first bool, vars=%v", pool.vars)
	}
}
