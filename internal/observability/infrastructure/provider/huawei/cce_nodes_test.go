package huawei

import (
	"context"
	"testing"

	ccemodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/cce/v3/model"

	"github.com/734965549/aiops/internal/observability/domain"
)

type fakeNodeLister struct {
	nodes []ccemodel.Node
	err   bool
	calls int
}

func (f *fakeNodeLister) ListNodes(req *ccemodel.ListNodesRequest) (*ccemodel.ListNodesResponse, error) {
	f.calls++
	if f.err {
		return nil, errFakeMemberAPI
	}
	return &ccemodel.ListNodesResponse{Items: &f.nodes}, nil
}

func cceClusterWithUID(uid string) ccemodel.Cluster {
	return ccemodel.Cluster{Metadata: &ccemodel.ClusterMetadata{Uid: &uid}}
}

func TestAttachCCENodeLabelsCollectsServerIDs(t *testing.T) {
	lister := &fakeNodeLister{nodes: []ccemodel.Node{
		{Status: &ccemodel.NodeStatus{ServerId: strPtr("ecs-node-1")}},
		{Status: &ccemodel.NodeStatus{ServerId: strPtr("ecs-node-2")}},
		{Status: &ccemodel.NodeStatus{}}, // 无 ServerId 跳过
		{Status: nil},
	}}
	resource := &domain.CloudResource{}
	budget := 10
	attachCCENodeLabels(context.Background(), lister, cceClusterWithUID("cluster-1"), resource, &budget)
	if resource.Labels["node_instance_ids"] != "ecs-node-1,ecs-node-2" {
		t.Fatalf("unexpected node ids: %q", resource.Labels["node_instance_ids"])
	}
	if resource.Labels["node_fetch_incomplete"] != "" {
		t.Fatal("successful fetch must not mark incomplete")
	}
}

func TestAttachCCENodeLabelsNoUIDSkips(t *testing.T) {
	lister := &fakeNodeLister{}
	resource := &domain.CloudResource{}
	budget := 10
	attachCCENodeLabels(context.Background(), lister, ccemodel.Cluster{}, resource, &budget)
	if len(resource.Labels) != 0 {
		t.Fatalf("missing uid must skip silently (cannot reference cluster), got %+v", resource.Labels)
	}
	if lister.calls != 0 {
		t.Fatal("no uid must not call API")
	}
}

func TestAttachCCENodeLabelsAPIErrorMarkedIncomplete(t *testing.T) {
	lister := &fakeNodeLister{err: true}
	resource := &domain.CloudResource{}
	budget := 10
	attachCCENodeLabels(context.Background(), lister, cceClusterWithUID("cluster-1"), resource, &budget)
	if resource.Labels["node_fetch_incomplete"] != "true" {
		t.Fatal("API failure must mark incomplete")
	}
}

func TestAttachCCENodeLabelsBudgetExhausted(t *testing.T) {
	lister := &fakeNodeLister{nodes: []ccemodel.Node{
		{Status: &ccemodel.NodeStatus{ServerId: strPtr("ecs-node-1")}},
	}}
	resource := &domain.CloudResource{}
	budget := 0
	attachCCENodeLabels(context.Background(), lister, cceClusterWithUID("cluster-1"), resource, &budget)
	if resource.Labels["node_fetch_incomplete"] != "true" {
		t.Fatal("exhausted budget must mark incomplete")
	}
	if lister.calls != 0 {
		t.Fatal("exhausted budget must not call API")
	}
}
