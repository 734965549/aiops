package asset

import (
	"context"
	"errors"
	"testing"

	aiapplication "github.com/734965549/aiops/internal/ai/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
)

type fakeCloudResourceLister struct {
	rows   []assetdomain.Resource
	err    error
	filter assetdomain.CloudResourceFilter
}

func (f *fakeCloudResourceLister) ListCloudResourcesPaged(_ context.Context, filter assetdomain.CloudResourceFilter) ([]assetdomain.Resource, error) {
	f.filter = filter
	return f.rows, f.err
}

func TestClusterNetworkAdapterListsActiveCCEClusters(t *testing.T) {
	lister := &fakeCloudResourceLister{rows: []assetdomain.Resource{
		{ID: "res-a", Name: "prod-a", SyncStatus: assetdomain.SyncStatusActive, Labels: map[string]string{"container_network_mode": "vpc-router", "container_cidrs": "10.51.12.0/24", "node_instance_ids": "ecs-1,ecs-2"}},
		{ID: "res-stale", Name: "gone", SyncStatus: assetdomain.SyncStatusStale, Labels: map[string]string{"container_cidrs": "10.9.0.0/16"}},
		{ID: "res-old", Name: "pre-p1-1", Labels: map[string]string{"vpc_id": "vpc-1"}},
	}}
	got, err := NewClusterNetworkAdapter(lister).ListClusterNetworks(context.Background(), aiapplication.ClusterNetworkQuery{AccountID: "acc-1", Region: "cn-north-4"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if lister.filter.IntegrationAccountID != "acc-1" || lister.filter.CloudResourceType != "cce" || lister.filter.Region != "cn-north-4" || lister.filter.Limit != clusterNetworkListerLimit {
		t.Fatalf("filter must be scoped to the account/region and CCE: %+v", lister.filter)
	}
	if len(got) != 2 || got[0].ResourceID != "res-a" || len(got[0].NodeInstanceIDs) != 2 || got[1].HasNetworkMetadata() {
		t.Fatalf("stale clusters dropped, legacy clusters kept without metadata: %+v", got)
	}
}

func TestClusterNetworkAdapterGuards(t *testing.T) {
	if got, err := NewClusterNetworkAdapter(nil).ListClusterNetworks(context.Background(), aiapplication.ClusterNetworkQuery{AccountID: "a"}); got != nil || err != nil {
		t.Fatalf("nil repository must be a silent no-op: %v %v", got, err)
	}
	if got, _ := NewClusterNetworkAdapter(&fakeCloudResourceLister{}).ListClusterNetworks(context.Background(), aiapplication.ClusterNetworkQuery{}); got != nil {
		t.Fatalf("account is mandatory: %v", got)
	}
	boom := errors.New("db down")
	if _, err := NewClusterNetworkAdapter(&fakeCloudResourceLister{err: boom}).ListClusterNetworks(context.Background(), aiapplication.ClusterNetworkQuery{AccountID: "a"}); !errors.Is(err, boom) {
		t.Fatalf("repository errors must propagate: %v", err)
	}
}
