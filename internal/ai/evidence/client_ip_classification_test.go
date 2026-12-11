package evidence

import "testing"

func testClusters() []CCEClusterNetwork {
	return []CCEClusterNetwork{
		{ResourceID: "res-cce-a", Name: "prod-a", Mode: CCENetworkModeVPCRouter, ContainerCIDRs: []string{"10.51.12.0/24", "10.51.13.0/24"}, NodeInstanceIDs: []string{"ecs-node-1", "ecs-node-2"}},
		{ResourceID: "res-cce-b", Name: "prod-b", Mode: CCENetworkModeOverlay, ContainerCIDRs: []string{"172.16.0.0/16"}, NodeInstanceIDs: []string{"ecs-node-9"}},
		{ResourceID: "res-cce-t", Name: "turbo", Category: "Turbo", Mode: CCENetworkModeENI, ENISubnetCIDRs: []string{"10.60.0.0/20"}},
	}
}

func TestClassifyClientIPPodByCIDR(t *testing.T) {
	got := ClassifyClientIP("10.51.13.77", testClusters(), nil)
	if got.Class != ClientIPClassPod || got.Basis != ClientIPBasisContainerCIDR || got.ClusterResourceID != "res-cce-a" || got.ClusterMode != CCENetworkModeVPCRouter || got.Ambiguous {
		t.Fatalf("container cidr hit: %+v", got)
	}
	turbo := ClassifyClientIP("10.60.1.9", testClusters(), nil)
	if turbo.Class != ClientIPClassPod || turbo.Basis != ClientIPBasisENISubnetCIDR || turbo.ClusterResourceID != "res-cce-t" {
		t.Fatalf("eni subnet cidr hit: %+v", turbo)
	}
}

func TestClassifyClientIPOverlappingClustersAreAmbiguous(t *testing.T) {
	clusters := append(testClusters(), CCEClusterNetwork{ResourceID: "res-cce-c", Mode: CCENetworkModeOverlay, ContainerCIDRs: []string{"172.16.0.0/16"}})
	got := ClassifyClientIP("172.16.3.4", clusters, nil)
	if got.Class != ClientIPClassPod || !got.Ambiguous || got.ClusterResourceID != "" {
		t.Fatalf("overlapping cidrs must not pick a cluster: %+v", got)
	}
}

func TestClassifyClientIPNodeAndOverlaySNATLimitation(t *testing.T) {
	vpcRouterNode := ClassifyClientIP("10.1.0.5", testClusters(), &ClientIPOwner{ResourceID: "res-ecs-1", CloudResourceID: "ecs-node-1", CloudResourceType: "ecs"})
	if vpcRouterNode.Class != ClientIPClassNode || vpcRouterNode.Basis != ClientIPBasisCCENodeResource || vpcRouterNode.ClusterResourceID != "res-cce-a" || len(vpcRouterNode.Limitations) != 0 {
		t.Fatalf("vpc-router node: %+v", vpcRouterNode)
	}
	overlayNode := ClassifyClientIP("10.1.0.9", testClusters(), &ClientIPOwner{ResourceID: "res-ecs-9", CloudResourceID: "ecs-node-9", CloudResourceType: "ecs"})
	if overlayNode.Class != ClientIPClassNode || overlayNode.ClusterResourceID != "res-cce-b" || len(overlayNode.Limitations) != 1 || overlayNode.Limitations[0] != LimitationOverlaySNATNodeOnly {
		t.Fatalf("overlay node must carry the node-level limitation: %+v", overlayNode)
	}
}

func TestClassifyClientIPPlainECSAndUnknown(t *testing.T) {
	ecs := ClassifyClientIP("10.1.0.77", testClusters(), &ClientIPOwner{ResourceID: "res-ecs-x", CloudResourceID: "ecs-other", CloudResourceType: "ecs"})
	if ecs.Class != ClientIPClassECS || ecs.OwnerResourceID != "res-ecs-x" || ecs.ClusterResourceID != "" {
		t.Fatalf("plain ecs: %+v", ecs)
	}
	unknown := ClassifyClientIP("203.0.113.9", testClusters(), nil)
	if unknown.Class != ClientIPClassUnknown || unknown.Basis != ClientIPBasisNone || len(unknown.Limitations) != 1 || unknown.Limitations[0] != LimitationNoResourceForIP {
		t.Fatalf("unknown: %+v", unknown)
	}
	for _, garbage := range []string{"", "not-an-ip", "10.1.2"} {
		if got := ClassifyClientIP(garbage, testClusters(), nil); got.Class != ClientIPClassUnknown {
			t.Errorf("garbage %q must be unknown: %+v", garbage, got)
		}
	}
	v6mapped := ClassifyClientIP("::ffff:10.51.12.3", testClusters(), nil)
	if v6mapped.Class != ClientIPClassPod {
		t.Fatalf("ipv4-mapped ipv6 must be unmapped before matching: %+v", v6mapped)
	}
}

func TestClassifyClientIPPodCIDRWinsOverResource(t *testing.T) {
	got := ClassifyClientIP("10.51.12.8", testClusters(), &ClientIPOwner{ResourceID: "res-x", CloudResourceID: "ecs-node-1"})
	if got.Class != ClientIPClassPod {
		t.Fatalf("a container-cidr hit is more specific than a node resource: %+v", got)
	}
}

func TestClusterNetworkFromLabels(t *testing.T) {
	cluster := ClusterNetworkFromLabels("res-1", "prod", map[string]string{
		"cce_category": "CCE", "container_network_mode": "overlay_l2", "container_cidrs": "172.16.0.0/16, 172.17.0.0/16",
		"eni_subnet_cidrs": "10.0.0.0/24", "node_instance_ids": "a,b,,c", "node_fetch_incomplete": "true",
	})
	if cluster.Mode != "overlay_l2" || len(cluster.ContainerCIDRs) != 2 || cluster.ContainerCIDRs[1] != "172.17.0.0/16" || len(cluster.NodeInstanceIDs) != 3 || !cluster.NodeFetchIncomplete || !cluster.HasNetworkMetadata() {
		t.Fatalf("parsed cluster: %+v", cluster)
	}
	bare := ClusterNetworkFromLabels("res-2", "old", map[string]string{"vpc_id": "vpc-1"})
	if bare.HasNetworkMetadata() || bare.NodeFetchIncomplete {
		t.Fatalf("pre-P1-1 clusters have no network metadata: %+v", bare)
	}
}
