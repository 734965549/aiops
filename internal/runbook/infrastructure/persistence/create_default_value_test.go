package persistence

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/734965549/aiops/internal/runbook/domain"
)

// 批次 L5d 发现并修复的潜伏缺陷钉扎：GORM Create 会把带 `default:true` 标签的 bool 字段的
// Go 零值 false 静默替换为 true——enabled=false 的模板创建后立即生效。
// 根因与反证钉扎见 internal/execution/infrastructure/persistence/create_default_value_test.go。

type insertRecordingPool struct {
	vars []any
}

func (p *insertRecordingPool) PrepareContext(context.Context, string) (*sql.Stmt, error) {
	return nil, errors.New("prepare not supported")
}
func (p *insertRecordingPool) ExecContext(_ context.Context, _ string, args ...interface{}) (sql.Result, error) {
	p.vars = args
	return nil, errors.New("exec not supported")
}
func (p *insertRecordingPool) QueryContext(_ context.Context, _ string, args ...interface{}) (*sql.Rows, error) {
	p.vars = args
	return nil, errors.New("query not supported")
}
func (p *insertRecordingPool) QueryRowContext(context.Context, string, ...interface{}) *sql.Row {
	return nil
}

func TestTemplateCreate_PersistsDisabledAsDisabled(t *testing.T) {
	pool := &insertRecordingPool{}
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}),
		&gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	_ = NewTemplateRepository(db).Create(context.Background(), &domain.Template{
		ID: "tpl-new", Name: "n", OperationType: "runbook", RiskLevel: "low", Enabled: false,
	})
	bools := []bool{}
	for _, v := range pool.vars {
		if b, ok := v.(bool); ok {
			bools = append(bools, b)
		}
	}
	if len(bools) != 1 || bools[0] {
		t.Fatalf("a template created disabled must bind enabled=false, got bools=%v vars=%v", bools, pool.vars)
	}
}
