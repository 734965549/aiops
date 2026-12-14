package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

// dimension_options_test.go 批次 L4c-1（adr-global-context-switcher 决策 1.1）：
// 字典 distinct 派生钉值——去重、排序、空值剔除、未知哨兵不由字典下发。

type dimAppsRepo struct{ apps []domain.Application }

func (r *dimAppsRepo) Create(context.Context, *domain.Application) error { return nil }
func (r *dimAppsRepo) List(context.Context) ([]domain.Application, error) {
	return append([]domain.Application(nil), r.apps...), nil
}
func (r *dimAppsRepo) ListPaged(context.Context, domain.ApplicationFilter) ([]domain.Application, int64, error) {
	return nil, 0, nil
}
func (r *dimAppsRepo) GetByID(context.Context, string) (*domain.Application, error) {
	return nil, domain.ErrNotFound
}
func (r *dimAppsRepo) Update(context.Context, *domain.Application) error  { return nil }
func (r *dimAppsRepo) Delete(context.Context, string) error               { return nil }
func (r *dimAppsRepo) FindByNameEnv(context.Context, string, string) (*domain.Application, error) {
	return nil, domain.ErrNotFound
}
func (r *dimAppsRepo) SearchByKeyword(context.Context, string, int) ([]domain.Application, error) {
	return nil, nil
}
func (r *dimAppsRepo) ExistsByID(context.Context, string) (bool, error) { return false, nil }
func (r *dimAppsRepo) Count(context.Context) (int64, error)             { return 0, nil }

func TestDimensionOptionsDistinctSortedNonEmpty(t *testing.T) {
	svc := NewAssetService(&dimAppsRepo{apps: []domain.Application{
		{ID: "a1", Name: "pay", Environment: "prod", BusinessLine: "支付", Cluster: "cn-east-3a", CreatedAt: time.Now()},
		{ID: "a2", Name: "order", Environment: "prod", BusinessLine: "电商", Cluster: "cn-east-3a", CreatedAt: time.Now()},
		{ID: "a3", Name: "search", Environment: "staging", BusinessLine: "电商", Cluster: "", CreatedAt: time.Now()},
		{ID: "a4", Name: "legacy", Environment: "", BusinessLine: "", Cluster: "", CreatedAt: time.Now()},
	}}, nil, nil, nil, nil, nil, nil)

	out, err := svc.DimensionOptions(context.Background())
	if err != nil {
		t.Fatalf("dimension options: %v", err)
	}
	if len(out.BusinessLines) != 2 || out.BusinessLines[0] == out.BusinessLines[1] {
		t.Fatalf("business lines must dedupe: %+v", out.BusinessLines)
	}
	if len(out.Environments) != 2 {
		t.Fatalf("environments must dedupe prod/staging, got %+v", out.Environments)
	}
	if len(out.Clusters) != 1 || out.Clusters[0] != "cn-east-3a" {
		t.Fatalf("empty cluster must be excluded: %+v", out.Clusters)
	}
	for _, arr := range [][]string{out.BusinessLines, out.Environments, out.Clusters} {
		for _, v := range arr {
			if v == "" || v == "unknown" {
				t.Fatalf("empty/unknown must not be published by dictionary: %+v", arr)
			}
		}
	}
	// 排序确定性：分页/快照稳定
	if out.Environments[0] != "prod" || out.Environments[1] != "staging" {
		t.Fatalf("environments must sort ascending: %+v", out.Environments)
	}
}

func TestDimensionOptionsEmptyRegistry(t *testing.T) {
	svc := NewAssetService(&dimAppsRepo{}, nil, nil, nil, nil, nil, nil)
	out, err := svc.DimensionOptions(context.Background())
	if err != nil {
		t.Fatalf("dimension options: %v", err)
	}
	if out.BusinessLines == nil || out.Environments == nil || out.Clusters == nil {
		t.Fatal("arrays must be non-nil for json empty-array rendering")
	}
	if len(out.BusinessLines)+len(out.Environments)+len(out.Clusters) != 0 {
		t.Fatalf("empty registry must yield empty options: %+v", out)
	}
}
