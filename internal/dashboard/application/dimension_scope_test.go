package application

import (
	"context"
	"testing"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	execdomain "github.com/734965549/aiops/internal/execution/domain"
	rbdomain "github.com/734965549/aiops/internal/runbook/domain"
)

// dimension_scope_test.go 批次 L4c-5（adr-global-context-switcher）：
// 维度装饰器注入语义钉值——alerts 注入 business_line/environment 不注入 cluster；
// executions 只注入 environment；装饰器覆写防漏注入；全空维度不装饰。

type dimCaptureStats struct {
	alertFilter alertdomain.AlertFilter
	taskFilter  execdomain.TaskFilter
	changeDims  DimensionFilter
	appDims     DimensionFilter
}

func (c *dimCaptureStats) CountAlerts(_ context.Context, f alertdomain.AlertFilter) (int64, error) {
	c.alertFilter = f
	return 0, nil
}
func (c *dimCaptureStats) ListAlerts(_ context.Context, f alertdomain.AlertFilter) ([]alertdomain.Alert, error) {
	c.alertFilter = f
	return nil, nil
}
func (c *dimCaptureStats) CountTasks(_ context.Context, f execdomain.TaskFilter) (int64, error) {
	c.taskFilter = f
	return 0, nil
}
func (c *dimCaptureStats) ListTasks(_ context.Context, f execdomain.TaskFilter) ([]execdomain.Task, error) {
	c.taskFilter = f
	return nil, nil
}
func (c *dimCaptureStats) CountApplications(_ context.Context, dims DimensionFilter) (int64, error) {
	c.appDims = dims
	return 0, nil
}
func (c *dimCaptureStats) CountResources(context.Context, DimensionFilter) (int64, error) {
	return 0, nil
}
func (c *dimCaptureStats) CountRunbookTemplates(context.Context, rbdomain.TemplateFilter) (int64, error) {
	return 0, nil
}
func (c *dimCaptureStats) CountChangesByStatus(context.Context, []string) (int64, error)  { return 0, nil }
func (c *dimCaptureStats) CountIncidentsByStatus(context.Context, []string) (int64, error) { return 0, nil }
func (c *dimCaptureStats) ListRecentChanges(_ context.Context, _ int, dims DimensionFilter) ([]ChangeHint, error) {
	c.changeDims = dims
	return nil, nil
}
func (c *dimCaptureStats) ListRecentIncidents(context.Context, int) ([]IncidentHint, error) {
	return nil, nil
}

func activeDims() DimensionFilter {
	return DimensionFilter{BusinessLine: "支付", Environment: "prod", Cluster: "cn-east-3a"}
}

func TestDimensionStatsInjectsAlertDimensions(t *testing.T) {
	base := &dimCaptureStats{}
	stats := dimensionStats(base, activeDims())

	if _, err := stats.CountAlerts(context.Background(), alertdomain.AlertFilter{ActiveOnly: true}); err != nil {
		t.Fatal(err)
	}
	if base.alertFilter.BusinessLine != "支付" || base.alertFilter.Environment != "prod" {
		t.Fatalf("alert dims not injected: %+v", base.alertFilter)
	}
	// cluster 无锚点—— alert 过滤器不该出现该维度（结构无字段，此处断言语义不扩散到无关字段）
	if base.alertFilter.OwnerTeams != nil {
		t.Fatal("dimension injection must not touch scope fields")
	}
}

func TestDimensionStatsInjectsOnlyEnvironmentToTasks(t *testing.T) {
	base := &dimCaptureStats{}
	stats := dimensionStats(base, activeDims())

	if _, err := stats.CountTasks(context.Background(), execdomain.TaskFilter{}); err != nil {
		t.Fatal(err)
	}
	if base.taskFilter.Environment != "prod" {
		t.Fatalf("task environment not injected: %+v", base.taskFilter)
	}
}

func TestDimensionStatsOverridesSignatureDims(t *testing.T) {
	base := &dimCaptureStats{}
	stats := dimensionStats(base, activeDims())

	// 调用方即使传空/错值，装饰器也必须覆写为自身维度——防漏注入的结构保证。
	if _, err := stats.ListRecentChanges(context.Background(), 5, DimensionFilter{}); err != nil {
		t.Fatal(err)
	}
	if base.changeDims != activeDims() {
		t.Fatalf("decorator must override dims: %+v", base.changeDims)
	}
	if _, err := stats.CountApplications(context.Background(), DimensionFilter{}); err != nil {
		t.Fatal(err)
	}
	if base.appDims != activeDims() {
		t.Fatalf("decorator must override app dims: %+v", base.appDims)
	}
}

func TestDimensionStatsInactivePassthrough(t *testing.T) {
	base := &dimCaptureStats{}
	stats := dimensionStats(base, DimensionFilter{})
	if _, ok := stats.(dimensionStatsReader); ok {
		t.Fatal("inactive dims must not wrap")
	}
	// 空白 trim 后等同空
	stats = dimensionStats(base, DimensionFilter{BusinessLine: "  ", Environment: "", Cluster: ""})
	if _, ok := stats.(dimensionStatsReader); ok {
		t.Fatal("whitespace-only dims must not wrap")
	}
}

func TestDimensionCacheKeyDistinguishes(t *testing.T) {
	if (DimensionFilter{}).cacheKey() == activeDims().cacheKey() {
		t.Fatal("cache key must distinguish active filter")
	}
	a := (DimensionFilter{Environment: "prod"}).cacheKey()
	b := (DimensionFilter{Environment: "staging"}).cacheKey()
	if a == b {
		t.Fatal("cache key must distinguish values")
	}
	// 含分隔符的值不产生键碰撞（%q 转义）
	c := (DimensionFilter{BusinessLine: `a",env:"x`}).cacheKey()
	d := (DimensionFilter{BusinessLine: "a", Environment: "x"}).cacheKey()
	if c == d {
		t.Fatal("cache key must escape separator collisions")
	}
}
