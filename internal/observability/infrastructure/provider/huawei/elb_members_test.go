package huawei

import (
	"context"
	"testing"

	elbmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/elb/v3/model"

	"github.com/734965549/aiops/internal/observability/domain"
)

type fakeMemberLister struct {
	byPool   map[string][]elbmodel.Member
	errPools map[string]bool
	calls    int
}

func (f *fakeMemberLister) ListMembers(req *elbmodel.ListMembersRequest) (*elbmodel.ListMembersResponse, error) {
	f.calls++
	if f.errPools[req.PoolId] {
		return nil, errFakeMemberAPI
	}
	members := f.byPool[req.PoolId]
	return &elbmodel.ListMembersResponse{Members: &members}, nil
}

var errFakeMemberAPI = &fakeError{msg: "member api denied"}

type fakeError struct{ msg string }

func (e *fakeError) Error() string { return e.msg }

func TestAttachELBMemberLabelsCollectsVerifiedInstanceIDs(t *testing.T) {
	lister := &fakeMemberLister{byPool: map[string][]elbmodel.Member{
		"pool-1": {
			{Id: "m1", InstanceId: strPtr("ecs-aaa")},
			{Id: "m2", InstanceId: strPtr("ecs-bbb")},
			{Id: "m3"}, // 无 InstanceId——非真实设备成员，必须跳过
		},
		"pool-2": {
			{Id: "m4", InstanceId: strPtr("ecs-aaa")}, // 重复 ID 去重
		},
	}}
	lb := elbmodel.LoadBalancer{
		Id:    "lb-1",
		Pools: []elbmodel.PoolRef{{Id: "pool-1"}, {Id: "pool-2"}},
	}
	resource := &domain.CloudResource{}
	budget := 10
	attachELBMemberLabels(context.Background(), lister, lb, resource, &budget)
	if resource.Labels["member_instance_ids"] != "ecs-aaa,ecs-bbb" {
		t.Fatalf("unexpected member ids: %q", resource.Labels["member_instance_ids"])
	}
	if resource.Labels["member_fetch_incomplete"] != "" {
		t.Fatal("complete fetch must not mark incomplete")
	}
	if lister.calls != 2 {
		t.Fatalf("expected 2 pool calls, got %d", lister.calls)
	}
}

func TestAttachELBMemberLabelsBudgetExhaustion(t *testing.T) {
	lister := &fakeMemberLister{byPool: map[string][]elbmodel.Member{
		"pool-1": {{Id: "m1", InstanceId: strPtr("ecs-aaa")}},
		"pool-2": {{Id: "m2", InstanceId: strPtr("ecs-bbb")}},
	}}
	lb := elbmodel.LoadBalancer{
		Id:    "lb-1",
		Pools: []elbmodel.PoolRef{{Id: "pool-1"}, {Id: "pool-2"}},
	}
	resource := &domain.CloudResource{}
	budget := 1 // 只够一个 pool
	attachELBMemberLabels(context.Background(), lister, lb, resource, &budget)
	if resource.Labels["member_instance_ids"] != "ecs-aaa" {
		t.Fatalf("budget must stop after first pool: %q", resource.Labels["member_instance_ids"])
	}
	if resource.Labels["member_fetch_incomplete"] != "true" {
		t.Fatal("budget exhaustion must mark incomplete")
	}
	if budget != 0 {
		t.Fatalf("budget must be consumed, got %d", budget)
	}
}

func TestAttachELBMemberLabelsSkipsEmptyPools(t *testing.T) {
	lister := &fakeMemberLister{byPool: map[string][]elbmodel.Member{}}
	lb := elbmodel.LoadBalancer{Id: "lb-1"}
	resource := &domain.CloudResource{}
	budget := 10
	attachELBMemberLabels(context.Background(), lister, lb, resource, &budget)
	if len(resource.Labels) != 0 {
		t.Fatalf("no pools must produce no labels, got %+v", resource.Labels)
	}
	if lister.calls != 0 {
		t.Fatal("no pools must not invoke API")
	}
}

func TestAttachELBMemberLabelsPoolErrorMarkedIncomplete(t *testing.T) {
	lister := &fakeMemberLister{
		byPool:   map[string][]elbmodel.Member{"pool-ok": {{Id: "m1", InstanceId: strPtr("ecs-aaa")}}},
		errPools: map[string]bool{"pool-bad": true},
	}
	lb := elbmodel.LoadBalancer{
		Id:    "lb-1",
		Pools: []elbmodel.PoolRef{{Id: "pool-bad"}, {Id: "pool-ok"}},
	}
	resource := &domain.CloudResource{}
	budget := 10
	attachELBMemberLabels(context.Background(), lister, lb, resource, &budget)
	if resource.Labels["member_instance_ids"] != "ecs-aaa" {
		t.Fatalf("healthy pool must still collect: %q", resource.Labels["member_instance_ids"])
	}
	if resource.Labels["member_fetch_incomplete"] != "true" {
		t.Fatal("pool failure must mark incomplete")
	}
}
