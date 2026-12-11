package asset

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	aiapplication "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
)

type fakeClusterNetworks struct {
	clusters []evidence.CCEClusterNetwork
	err      error
}

func (f *fakeClusterNetworks) ListClusterNetworks(context.Context, aiapplication.ClusterNetworkQuery) ([]evidence.CCEClusterNetwork, error) {
	return f.clusters, f.err
}

type fakeIPMatcher struct {
	byIP  map[string]*aiapplication.SessionResourceIPMatch
	calls int
}

func (f *fakeIPMatcher) MatchResourceByPrivateIP(_ context.Context, _ string, q aiapplication.SessionResourceIPMatchQuery) (*aiapplication.SessionResourceIPMatch, error) {
	f.calls++
	return f.byIP[q.PrivateIP], nil
}

type fakeVersionFinder struct {
	byIP      map[string][]assetdomain.PodIPVersion
	latest    time.Time
	hasLatest bool
	seenAt    []time.Time
}

func (f *fakeVersionFinder) FindByIPAt(_ context.Context, _ string, ip string, at time.Time, _ time.Duration) ([]assetdomain.PodIPVersion, error) {
	f.seenAt = append(f.seenAt, at)
	return f.byIP[ip], nil
}

func (f *fakeVersionFinder) LatestObservedAt(context.Context, string) (time.Time, bool, error) {
	return f.latest, f.hasLatest, nil
}

type fakeRefresher struct {
	summary assetapp.PodInventoryRunSummary
	calls   int
}

func (f *fakeRefresher) RefreshIfStale(context.Context, string, time.Duration) (bool, assetapp.PodInventoryRunSummary) {
	f.calls++
	return true, f.summary
}

type fakeNodeLookup struct {
	byID map[string][]assetdomain.Resource
}

func (f *fakeNodeLookup) ListByCloudResourceID(_ context.Context, id string) ([]assetdomain.Resource, error) {
	return f.byID[id], nil
}

func resolverClusters() []evidence.CCEClusterNetwork {
	return []evidence.CCEClusterNetwork{
		{ResourceID: "res-cce-a", Name: "prod-a", Mode: evidence.CCENetworkModeVPCRouter, ContainerCIDRs: []string{"10.51.12.0/24"}, NodeInstanceIDs: []string{"ecs-node-1"}},
		{ResourceID: "res-cce-b", Name: "prod-b", Mode: evidence.CCENetworkModeOverlay, ContainerCIDRs: []string{"172.16.0.0/16"}, NodeInstanceIDs: []string{"ecs-node-9"}},
	}
}

func resolveQuery(clients ...aiapplication.WorkloadResolveClient) aiapplication.WorkloadResolveQuery {
	return aiapplication.WorkloadResolveQuery{AccountID: "acc-1", Region: "cn-north-4", Clients: clients}
}

func findResolution(t *testing.T, result *aiapplication.WorkloadResolutionEvidenceResult, pid int32) aiapplication.WorkloadResolution {
	t.Helper()
	for _, item := range result.Resolutions {
		if item.PID == pid {
			return item
		}
	}
	t.Fatalf("no resolution for pid %d: %+v", pid, result.Resolutions)
	return aiapplication.WorkloadResolution{}
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func TestWorkloadResolverPodTimeVersionIsWorkloadLevelT3(t *testing.T) {
	at := time.Date(2026, 12, 9, 15, 46, 0, 0, time.UTC)
	finder := &fakeVersionFinder{hasLatest: true, latest: at.Add(time.Minute), byIP: map[string][]assetdomain.PodIPVersion{
		"10.51.12.7": {{ClusterResourceID: "res-cce-a", Namespace: "prod", PodName: "usage-7d9f-abcde", NodeName: "node-1", WorkloadKind: "Deployment", WorkloadName: "usage"}},
	}}
	resolver := NewWorkloadResolverAdapter(&fakeClusterNetworks{clusters: resolverClusters()}, &fakeIPMatcher{}, finder)
	result, err := resolver.ResolveWorkloads(context.Background(), "u1", resolveQuery(
		aiapplication.WorkloadResolveClient{PID: 1636385, IP: "10.51.12.7", ClientNetwork: "10.51.12.0/24", AtUnix: at.Unix()},
	))
	if err != nil || result.Status != evidence.EvidenceStatusOK {
		t.Fatalf("resolve: %+v err=%v", result, err)
	}
	got := findResolution(t, result, 1636385)
	if got.Method != evidence.WorkloadMethodPodIPTimeVersion || got.Granularity != evidence.WorkloadGranularityWorkload || got.TrustLevel != "T3" {
		t.Fatalf("pod match must be workload-level T3: %+v", got)
	}
	if got.WorkloadKind != "Deployment" || got.WorkloadName != "usage" || got.Namespace != "prod" || got.ClusterName != "prod-a" || got.PodName != "usage-7d9f-abcde" {
		t.Fatalf("workload identity: %+v", got)
	}
	if got.ClientNetwork != "10.51.12.0/24" || strings.Contains(got.ClientNetwork, "10.51.12.7") {
		t.Fatalf("only the masked network may be kept: %+v", got)
	}
	if len(finder.seenAt) != 1 || !finder.seenAt[0].Equal(at) {
		t.Fatalf("match must use the session anchor time: %v", finder.seenAt)
	}
	if !result.WorkloadResolvedAtWorkloadLevel() || result.InventoryObservedAt != at.Add(time.Minute).Unix() {
		t.Fatalf("result summary: %+v", result)
	}
}

func TestWorkloadResolverAmbiguousPodIPIsNotAttributed(t *testing.T) {
	finder := &fakeVersionFinder{hasLatest: true, latest: time.Now(), byIP: map[string][]assetdomain.PodIPVersion{
		"10.51.12.7": {{WorkloadName: "a"}, {WorkloadName: "b"}},
	}}
	resolver := NewWorkloadResolverAdapter(&fakeClusterNetworks{clusters: resolverClusters()}, &fakeIPMatcher{}, finder)
	result, _ := resolver.ResolveWorkloads(context.Background(), "u", resolveQuery(aiapplication.WorkloadResolveClient{PID: 7, IP: "10.51.12.7", AtUnix: time.Now().Unix()}))
	got := findResolution(t, result, 7)
	if !got.Ambiguous || got.Granularity != evidence.WorkloadGranularityNone || got.WorkloadName != "" || got.GapCode != evidence.GapPodIPAmbiguous {
		t.Fatalf("ambiguity must not be guessed: %+v", got)
	}
	if _, ok := result.BestResolution(); ok {
		t.Fatalf("an ambiguous resolution must never be selected as best")
	}
}

func TestWorkloadResolverPodCIDRHitWithoutInventoryIsAGapNotAGuess(t *testing.T) {
	resolver := NewWorkloadResolverAdapter(&fakeClusterNetworks{clusters: resolverClusters()}, &fakeIPMatcher{}, &fakeVersionFinder{})
	result, _ := resolver.ResolveWorkloads(context.Background(), "u", resolveQuery(aiapplication.WorkloadResolveClient{PID: 7, IP: "10.51.12.200", AtUnix: 1000}))
	got := findResolution(t, result, 7)
	if got.IPClass != evidence.ClientIPClassPod || got.Granularity != evidence.WorkloadGranularityNone || got.GapCode != evidence.GapPodInventoryGap || got.ClusterName != "prod-a" {
		t.Fatalf("a pod-cidr client without inventory is an inventory gap but still names the cluster: %+v", got)
	}
	if !containsString(result.Limitations, evidence.LimitationPodInventoryNotCollected) || !containsString(got.Limitations, evidence.LimitationPodInventoryNotCollected) {
		t.Fatalf("inventory never observed must be explicit: %+v / %+v", result.Limitations, got.Limitations)
	}
	observed := NewWorkloadResolverAdapter(&fakeClusterNetworks{clusters: resolverClusters()}, &fakeIPMatcher{}, &fakeVersionFinder{hasLatest: true, latest: time.Now()})
	result, _ = observed.ResolveWorkloads(context.Background(), "u", resolveQuery(aiapplication.WorkloadResolveClient{PID: 7, IP: "10.51.12.200", AtUnix: 1000}))
	if got := findResolution(t, result, 7); !containsString(got.Limitations, evidence.LimitationPodNotInInventory) {
		t.Fatalf("observed inventory without a hit means the pod is not in it: %+v", got)
	}
}

func TestWorkloadResolverNodeAndECSAreCoarserButStillT3(t *testing.T) {
	matcher := &fakeIPMatcher{byIP: map[string]*aiapplication.SessionResourceIPMatch{
		"10.1.0.5": {ResourceID: "res-ecs-1", CloudResourceID: "ecs-node-1", CloudResourceType: "ecs"},
		"10.1.0.9": {ResourceID: "res-ecs-9", CloudResourceID: "ecs-node-9", CloudResourceType: "ecs"},
		"10.1.0.7": {ResourceID: "res-ecs-7", CloudResourceID: "ecs-plain", CloudResourceType: "ecs"},
	}}
	resolver := NewWorkloadResolverAdapter(&fakeClusterNetworks{clusters: resolverClusters()}, matcher, &fakeVersionFinder{hasLatest: true, latest: time.Now()})
	result, _ := resolver.ResolveWorkloads(context.Background(), "u", resolveQuery(
		aiapplication.WorkloadResolveClient{PID: 1, IP: "10.1.0.5", AtUnix: 1000},
		aiapplication.WorkloadResolveClient{PID: 2, IP: "10.1.0.9", AtUnix: 1000},
		aiapplication.WorkloadResolveClient{PID: 3, IP: "10.1.0.7", AtUnix: 1000},
	))
	if node := findResolution(t, result, 1); node.Granularity != evidence.WorkloadGranularityNode || node.ClusterName != "prod-a" || node.GapCode != "" || node.WorkloadName != "" {
		t.Fatalf("vpc-router node is node-level: %+v", node)
	}
	if overlay := findResolution(t, result, 2); overlay.Granularity != evidence.WorkloadGranularityNode || overlay.GapCode != evidence.GapOverlaySNATNodeOnly {
		t.Fatalf("overlay node must flag the node-only limitation: %+v", overlay)
	}
	if ecs := findResolution(t, result, 3); ecs.Granularity != evidence.WorkloadGranularityResource || ecs.Method != evidence.WorkloadMethodECSPrivateIP || ecs.OwnerResourceID != "res-ecs-7" {
		t.Fatalf("plain ecs: %+v", ecs)
	}
	if result.WorkloadResolvedAtWorkloadLevel() {
		t.Fatalf("node/resource-level results must not count as workload-level identity")
	}
	if best, ok := result.BestResolution(); !ok || best.Granularity != evidence.WorkloadGranularityNode {
		t.Fatalf("best resolution prefers node over resource: %+v", best)
	}
	if result.Resolutions[len(result.Resolutions)-1].Granularity != evidence.WorkloadGranularityResource {
		t.Fatalf("most valuable resolutions must sort first: %+v", result.Resolutions)
	}
}

func TestWorkloadResolverUnknownIPAndHybridReadinessProbe(t *testing.T) {
	nodes := &fakeNodeLookup{byID: map[string][]assetdomain.Resource{
		"ecs-node-1": {{CloudResourceType: "ecs", PrivateIP: ""}},
		"ecs-node-9": {{CloudResourceType: "ecs", PrivateIP: ""}},
	}}
	resolver := NewWorkloadResolverAdapter(&fakeClusterNetworks{clusters: resolverClusters()}, &fakeIPMatcher{}, &fakeVersionFinder{hasLatest: true, latest: time.Now()})
	resolver.SetNodeLookup(nodes)
	result, _ := resolver.ResolveWorkloads(context.Background(), "u", resolveQuery(aiapplication.WorkloadResolveClient{PID: 5, IP: "203.0.113.9", AtUnix: 1000}))
	got := findResolution(t, result, 5)
	if got.GapCode != evidence.GapSyncModeCESNoPrivateIP || !containsString(got.Limitations, evidence.LimitationNodePrivateIPMissing) {
		t.Fatalf("nodes without synced private IPs must surface the hybrid gap: %+v", got)
	}
	nodes.byID["ecs-node-1"] = []assetdomain.Resource{{CloudResourceType: "ecs", PrivateIP: "10.1.0.5"}}
	result, _ = resolver.ResolveWorkloads(context.Background(), "u", resolveQuery(aiapplication.WorkloadResolveClient{PID: 5, IP: "203.0.113.9", AtUnix: 1000}))
	if got := findResolution(t, result, 5); got.GapCode != evidence.GapClientIPUnclassified {
		t.Fatalf("synced node ips mean the client is simply unclassified: %+v", got)
	}
}

func TestWorkloadResolverReportsClusterMetadataAndRefreshIssues(t *testing.T) {
	clusters := append(resolverClusters(), evidence.CCEClusterNetwork{ResourceID: "res-old", Name: "pre-p1-1"})
	refresher := &fakeRefresher{summary: assetapp.PodInventoryRunSummary{Forbidden: 1, Failed: 1}}
	resolver := NewWorkloadResolverAdapter(&fakeClusterNetworks{clusters: clusters}, &fakeIPMatcher{}, &fakeVersionFinder{hasLatest: true, latest: time.Now()})
	resolver.SetInventoryRefresher(refresher)
	result, _ := resolver.ResolveWorkloads(context.Background(), "u", resolveQuery(aiapplication.WorkloadResolveClient{PID: 1, IP: "10.51.12.50", AtUnix: 1000}))
	if refresher.calls != 1 {
		t.Fatalf("one on-demand refresh per resolution run: %d", refresher.calls)
	}
	for _, want := range []string{evidence.GapCCENetworkMetadataMissing, evidence.LimitationInventoryForbidden, evidence.LimitationInventoryRefreshFailed} {
		if !containsString(result.Limitations, want) {
			t.Errorf("limitation %q missing: %+v", want, result.Limitations)
		}
	}
	if got := findResolution(t, result, 1); got.GapCode != evidence.GapCCERBACDenied {
		t.Fatalf("forbidden inventory refresh must explain an unresolved pod-cidr client: %+v", got)
	}
}

func TestWorkloadResolverClusterNetworkErrorIsRedacted(t *testing.T) {
	resolver := NewWorkloadResolverAdapter(&fakeClusterNetworks{err: errors.New("pq: password authentication failed for user aiops")}, &fakeIPMatcher{}, &fakeVersionFinder{})
	result, _ := resolver.ResolveWorkloads(context.Background(), "u", resolveQuery(aiapplication.WorkloadResolveClient{PID: 1, IP: "10.0.0.1", AtUnix: 1}))
	joined := strings.Join(result.CollectionErrors, ";")
	if strings.Contains(joined, "password") || !strings.Contains(joined, "cluster_network:unavailable") {
		t.Fatalf("backend errors must not leak into the evidence payload: %q", joined)
	}
}

func TestWorkloadResolverGuards(t *testing.T) {
	var nilResolver *WorkloadResolverAdapter
	if result, err := nilResolver.ResolveWorkloads(context.Background(), "u", resolveQuery()); err != nil || result.Status != evidence.EvidenceStatusSkipped {
		t.Fatalf("nil resolver: %+v %v", result, err)
	}
	resolver := NewWorkloadResolverAdapter(nil, &fakeIPMatcher{}, nil)
	if result, _ := resolver.ResolveWorkloads(context.Background(), "u", aiapplication.WorkloadResolveQuery{}); result.Status != evidence.EvidenceStatusSkipped {
		t.Fatalf("missing account must skip: %+v", result)
	}
	if result, _ := resolver.ResolveWorkloads(context.Background(), "u", resolveQuery(aiapplication.WorkloadResolveClient{PID: 1, IP: " "})); result.Status != evidence.EvidenceStatusSkipped {
		t.Fatalf("no addresses must skip: %+v", result)
	}
}
