package persistence

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/database"
)

// 批次 L5d 发现并修复的潜伏缺陷钉扎：GORM Create 会把带 `default:true` 标签的 bool 字段的
// Go 零值 false 静默替换为 true（schema 解析把 default 解成 DefaultValueInterface，
// ConvertToCreateValues 对零值字段统一回填）。后果：L5b 声称"创建强制 enabled=false、
// 启用须显式动作"的受控脚本库，在真实 PG 上每条新规格落库即 enabled=true——默认禁用这一
// 安全控制整条失效；介体 enabled=false 创建同理。fake 仓储单测与未跑通的 live E2E 均无法暴露。
// 本测试用录制型 ConnPool 桩断言 INSERT 实际绑定的 enabled 值，无需数据库即可复现。

// queryRecordingPool 捕获带 RETURNING 的 INSERT（GORM 经 QueryContext 发出）。
type queryRecordingPool struct {
	recordingConnPool
	insertVars []any
}

func (p *queryRecordingPool) QueryContext(_ context.Context, _ string, args ...interface{}) (*sql.Rows, error) {
	p.insertVars = args
	return nil, errors.New("query not supported")
}

func openInsertRecordingPostgres(t *testing.T) (*gorm.DB, *queryRecordingPool) {
	t.Helper()
	pool := &queryRecordingPool{}
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}),
		&gorm.Config{DisableAutomaticPing: true, Logger: nil})
	if err != nil {
		t.Fatalf("open recording postgres: %v", err)
	}
	return db, pool
}

func boundBools(vars []any) []bool {
	out := []bool{}
	for _, v := range vars {
		if b, ok := v.(bool); ok {
			out = append(out, b)
		}
	}
	return out
}

func TestCommandSpecCreate_PersistsDisabledAsDisabled(t *testing.T) {
	db, pool := openInsertRecordingPostgres(t)
	_ = NewCommandSpecRepository(db).Create(context.Background(), &domain.CommandSpec{
		CommandSpecID: "cmd_new", Name: "n", ActionType: "diagnose", RiskLevel: domain.RiskLow,
		CommandTemplate: "uptime", TimeoutSeconds: 10, Enabled: false,
	})
	bools := boundBools(pool.insertVars)
	if len(bools) != 1 || bools[0] {
		t.Fatalf("a spec created disabled must bind enabled=false, got bools=%v vars=%v", bools, pool.insertVars)
	}
}

func TestMediumCreate_PersistsDisabledAsDisabled(t *testing.T) {
	db, pool := openInsertRecordingPostgres(t)
	_ = NewMediumRepository(db).Create(context.Background(), &domain.ExecutionMedium{
		MediumID: "med-new", Name: "n", MediumType: domain.MediumJumpbox, Enabled: false,
	})
	for _, b := range boundBools(pool.insertVars) {
		if b {
			t.Fatalf("a medium created disabled must not bind any true bool, vars=%v", pool.insertVars)
		}
	}
	if len(boundBools(pool.insertVars)) == 0 {
		t.Fatalf("enabled must be bound explicitly, vars=%v", pool.insertVars)
	}
}

// 反证钉扎：带 default:true 的 bool 字段 Create 确实被替换为 true——
// 若未来 GORM 行为变化本测试失败，需重新评估各仓储的 default 标签写法。
type defaultTrueProbe struct {
	database.BaseModel
	Name    string `gorm:"column:name"`
	Enabled bool   `gorm:"column:enabled;not null;default:true"`
}

func (defaultTrueProbe) TableName() string { return "probe_default_true" }

func TestGormCreateSubstitutesDefaultForZeroBool_ProveRootCause(t *testing.T) {
	db, pool := openInsertRecordingPostgres(t)
	_ = db.Create(&defaultTrueProbe{Name: "x", Enabled: false}).Error
	bools := boundBools(pool.insertVars)
	if len(bools) != 1 || !bools[0] {
		t.Fatalf("gorm behavior changed: zero bool with default:true no longer substituted (got %v) — re-audit default tags", bools)
	}
}
