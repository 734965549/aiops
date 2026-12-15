package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/734965549/aiops/internal/execution/domain"
)

// 批次 L5b 回归钉扎：仓储 Update 必须把零值字段（enabled=false / 空串 / nil 时间）写入 SET 子句。
// 背景：GORM struct Updates 跳过零值字段（callbacks/update.go `!isZero` 门）——
// 本模块五个仓储与 alert/runbook 两个仓储曾因此静默丢失禁用/清空语义，
// updated_at 自动刷新使 RowsAffected=1 造成成功假象，fake 仓储单测与未跑通的
// live E2E 均无法暴露。本测试用录制型 ConnPool 桩驱动真实 GORM 执行路径，
// 无需数据库即可断言 SET 子句构成，在一切环境可跑。

type recordingResult struct{}

func (recordingResult) LastInsertId() (int64, error) { return 0, nil }
func (recordingResult) RowsAffected() (int64, error) { return 1, nil }

type recordingConnPool struct {
	lastSQL  string
	lastVars []any
}

func (p *recordingConnPool) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	return nil, errors.New("prepare not supported")
}
func (p *recordingConnPool) ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error) {
	p.lastSQL, p.lastVars = query, args
	return recordingResult{}, nil
}
func (p *recordingConnPool) QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error) {
	return nil, errors.New("query not supported")
}
func (p *recordingConnPool) QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row {
	return nil
}

func openRecordingPostgres(t *testing.T) (*gorm.DB, *recordingConnPool) {
	t.Helper()
	pool := &recordingConnPool{}
	db, err := gorm.Open(postgres.New(postgres.Config{
		Conn:                 pool,
		PreferSimpleProtocol: true,
	}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatalf("open recording postgres: %v", err)
	}
	return db, pool
}

func TestCommandSpecRepoUpdate_PersistsZeroValues(t *testing.T) {
	db, pool := openRecordingPostgres(t)
	repo := NewCommandSpecRepository(db)
	spec := &domain.CommandSpec{
		CommandSpecID: "cmd_x", Name: "n", ActionType: "diagnose",
		RiskLevel: domain.RiskLow, CommandTemplate: "uptime",
		TimeoutSeconds: 10, Enabled: false, // 禁用：零值必须入 SET
	}
	if err := repo.Update(context.Background(), spec); err != nil {
		t.Fatalf("update: %v", err)
	}
	for _, col := range []string{`"enabled"`, `"description"`, `"updated_at"`} {
		if !strings.Contains(pool.lastSQL, col) {
			t.Fatalf("expected %s in SET clause, got: %s", col, pool.lastSQL)
		}
	}
}

func TestStepRepoUpdate_PersistsZeroValues(t *testing.T) {
	db, pool := openRecordingPostgres(t)
	repo := NewStepRepository(db)
	step := &domain.Step{
		ID: "s1", TaskID: "t1", Status: domain.StepPending, // 重试复位语义
		ErrorMessage: "", StartedAt: nil, FinishedAt: nil,
	}
	if err := repo.Update(context.Background(), step); err != nil {
		t.Fatalf("update: %v", err)
	}
	for _, col := range []string{`"status"`, `"error_message"`, `"started_at"`, `"finished_at"`} {
		if !strings.Contains(pool.lastSQL, col) {
			t.Fatalf("expected %s in SET clause, got: %s", col, pool.lastSQL)
		}
	}
	// nil 时间必须以 NULL 语义入参（而非缺席）——重试复位依赖该行为。
	// 注意：入参为 *time.Time 类型化 nil，接口判空不可靠，按格式化形态断言。
	foundNil := false
	for _, v := range pool.lastVars {
		if fmt.Sprint(v) == "<nil>" {
			foundNil = true
		}
	}
	if !foundNil {
		t.Fatalf("expected nil time vars in update params, got: %v", pool.lastVars)
	}
}

func TestMediumRepoUpdate_PersistsDisabledFalse(t *testing.T) {
	db, pool := openRecordingPostgres(t)
	repo := NewMediumRepository(db)
	m := &domain.ExecutionMedium{
		MediumID: "med-1", Name: "n", MediumType: domain.MediumJumpbox,
		Enabled: false, // 禁用介体：本批次修复前静默失败的语义
	}
	if err := repo.Update(context.Background(), m); err != nil {
		t.Fatalf("update: %v", err)
	}
	if !strings.Contains(pool.lastSQL, `"enabled"`) {
		t.Fatalf("expected enabled in SET clause, got: %s", pool.lastSQL)
	}
}

func TestZeroValueStructUpdate_SkipsZeroColumns_ProveRootCause(t *testing.T) {
	// 反证钉扎：struct 更新确实跳过零值（证明修复不是无的放矢——
	// 若未来 GORM 行为变化本测试失败，需重新评估各仓储写法）。
	db, pool := openRecordingPostgres(t)
	m := &commandSpecModel{CommandSpecID: "cmd_x", Enabled: false, Description: ""}
	res := db.Model(&commandSpecModel{}).Where("command_spec_id = ?", "cmd_x").Updates(m)
	if res.Error != nil {
		t.Fatalf("struct update: %v", res.Error)
	}
	if strings.Contains(pool.lastSQL, `"enabled"`) {
		t.Fatalf("gorm struct update behavior changed: zero-value enabled now included, got: %s", pool.lastSQL)
	}
}

func TestAgentRepoUpdate_PersistsZeroSlotsAndEnabled(t *testing.T) {
	db, pool := openRecordingPostgres(t)
	repo := NewAgentRepository(db)
	now := time.Now()
	agent := &domain.ExecutionAgent{
		AgentID: "ag-1", MediumID: "med-1", Status: domain.AgentOnline,
		RunningTasks: 0, FreeSlots: 0, Disabled: false, // 归零/重新启用均为零值语义
		LastHeartbeat: &now,
	}
	if err := repo.Update(context.Background(), agent); err != nil {
		t.Fatalf("update: %v", err)
	}
	for _, col := range []string{`"running_tasks"`, `"free_slots"`, `"disabled"`} {
		if !strings.Contains(pool.lastSQL, col) {
			t.Fatalf("expected %s in SET clause, got: %s", col, pool.lastSQL)
		}
	}
}
