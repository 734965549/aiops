package application

import (
	"context"
	"errors"
	"testing"
)

// service_dimension_test.go 批次 L4c-1（adr-global-context-switcher 决策 1.2）：
// 维度快照拷贝语义钉值——锚定应用、unknown 哨兵归一、系统错误不静默腐蚀。

type fakeDimResolver struct {
	dims  ApplicationDimensions
	found bool
	err   error
	gotID string
}

func (f *fakeDimResolver) ResolveDimensions(_ context.Context, applicationID string) (ApplicationDimensions, bool, error) {
	f.gotID = applicationID
	return f.dims, f.found, f.err
}

func validInput() ChangeInput {
	return ChangeInput{
		Title: "发布 payment-service v1.2", ChangeType: "normal", RiskLevel: "medium",
		ApplicationID: "app-1", ApplicationName: "payment-service",
	}
}

func TestCreateCopiesDimensionsFromApplication(t *testing.T) {
	repo := newMemRepo()
	svc := NewService(repo)
	res := &fakeDimResolver{dims: ApplicationDimensions{BusinessLine: "支付", Environment: "prod", Cluster: "cn-east-3a"}, found: true}
	svc.SetApplicationDimensionResolver(res)

	c, err := svc.Create(context.Background(), Actor{UserID: "u1"}, validInput())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if res.gotID != "app-1" {
		t.Fatalf("resolver got application id %q, want app-1", res.gotID)
	}
	if c.BusinessLine != "支付" || c.Environment != "prod" || c.Cluster != "cn-east-3a" {
		t.Fatalf("dimensions not copied: %+v", c)
	}
	// 快照必须持久化到仓储而非仅返回值
	stored := repo.changes[c.ChangeID]
	if stored.BusinessLine != "支付" || stored.Environment != "prod" {
		t.Fatalf("stored dimensions missing: %+v", stored)
	}
}

func TestCreateUnknownWhenApplicationNotResolvable(t *testing.T) {
	repo := newMemRepo()
	svc := NewService(repo)
	svc.SetApplicationDimensionResolver(&fakeDimResolver{found: false})

	c, err := svc.Create(context.Background(), Actor{UserID: "u1"}, validInput())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if c.BusinessLine != DimensionUnknown || c.Environment != DimensionUnknown || c.Cluster != DimensionUnknown {
		t.Fatalf("unresolvable application must snapshot unknown, got %+v", c)
	}
}

func TestCreateUnknownWhenResolverNotWired(t *testing.T) {
	repo := newMemRepo()
	svc := NewService(repo) // 未注入端口：降级安全

	c, err := svc.Create(context.Background(), Actor{UserID: "u1"}, validInput())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if c.Environment != DimensionUnknown {
		t.Fatalf("nil resolver must snapshot unknown, got %q", c.Environment)
	}
}

func TestCreateNormalizesEmptyApplicationDimensionToUnknown(t *testing.T) {
	repo := newMemRepo()
	svc := NewService(repo)
	// 应用可解析但自身未登记 business_line/cluster——空值归一为 unknown，
	// 否则空串在任何筛选下不可见，等于静默消失。
	svc.SetApplicationDimensionResolver(&fakeDimResolver{
		dims: ApplicationDimensions{BusinessLine: "", Environment: "prod", Cluster: ""}, found: true,
	})

	c, err := svc.Create(context.Background(), Actor{UserID: "u1"}, validInput())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if c.BusinessLine != DimensionUnknown || c.Cluster != DimensionUnknown {
		t.Fatalf("empty application dims must normalize to unknown, got %+v", c)
	}
	if c.Environment != "prod" {
		t.Fatalf("non-empty dim must copy verbatim, got %q", c.Environment)
	}
}

func TestCreateFailsOnResolverSystemError(t *testing.T) {
	repo := newMemRepo()
	svc := NewService(repo)
	svc.SetApplicationDimensionResolver(&fakeDimResolver{err: errors.New("db down")})

	// 系统级错误必须让写入失败——静默写 unknown 会腐蚀筛选语义。
	if _, err := svc.Create(context.Background(), Actor{UserID: "u1"}, validInput()); err == nil {
		t.Fatal("system resolver error must fail the write")
	}
	if len(repo.changes) != 0 {
		t.Fatal("no change row may be written on resolver failure")
	}
}

func TestUpdateReSnapshotsDimensions(t *testing.T) {
	repo := newMemRepo()
	svc := NewService(repo)
	svc.SetApplicationDimensionResolver(&fakeDimResolver{
		dims: ApplicationDimensions{BusinessLine: "支付", Environment: "prod"}, found: true,
	})
	c, err := svc.Create(context.Background(), Actor{UserID: "u1"}, validInput())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// 换绑另一应用后编辑：快照必须重取而非沿用创建时值。
	svc.SetApplicationDimensionResolver(&fakeDimResolver{
		dims: ApplicationDimensions{BusinessLine: "电商", Environment: "staging", Cluster: "cn-north-1a"}, found: true,
	})
	in := validInput()
	in.ApplicationID = "app-2"
	in.ApplicationName = "order-service"
	updated, err := svc.Update(context.Background(), Actor{UserID: "u1"}, c.ChangeID, in)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.BusinessLine != "电商" || updated.Environment != "staging" || updated.Cluster != "cn-north-1a" {
		t.Fatalf("update must re-snapshot dimensions, got %+v", updated)
	}
	if _, ok := repo.changes[c.ChangeID]; !ok {
		t.Fatal("change missing")
	}
	if repo.changes[c.ChangeID].Environment != "staging" {
		t.Fatal("stored row must carry re-snapshotted dimensions")
	}
}
