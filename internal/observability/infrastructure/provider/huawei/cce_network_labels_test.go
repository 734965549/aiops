package huawei

import (
	"testing"

	ccemodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/cce/v3/model"
)

func TestMapCCEClusterNetworkLabelsOverlayAndVPCRouter(t *testing.T) {
	modeEnum := ccemodel.GetContainerNetworkModeEnum()
	cidrs := []ccemodel.ContainerCidr{{Cidr: "172.16.0.0/16"}, {Cidr: " 172.17.0.0/16 "}, {Cidr: "172.16.0.0/16"}, {Cidr: ""}}
	res := mapCCECluster("cn-north-4", ccemodel.Cluster{
		Metadata: &ccemodel.ClusterMetadata{Name: "prod"},
		Spec: &ccemodel.ClusterSpec{
			HostNetwork:      &ccemodel.HostNetwork{Vpc: "vpc-1", Subnet: "sub-1"},
			ContainerNetwork: &ccemodel.ContainerNetwork{Mode: modeEnum.VPC_ROUTER, Cidrs: &cidrs},
		},
	})
	if res.Labels["container_network_mode"] != "vpc-router" {
		t.Fatalf("mode label: %+v", res.Labels)
	}
	if res.Labels["container_cidrs"] != "172.16.0.0/16,172.17.0.0/16" {
		t.Fatalf("cidrs must be trimmed and de-duplicated: %q", res.Labels["container_cidrs"])
	}
	if res.Labels["vpc_id"] != "vpc-1" {
		t.Fatalf("existing host network labels must be kept: %+v", res.Labels)
	}
}

func TestMapCCEClusterNetworkLabelsLegacyCidrAndTurbo(t *testing.T) {
	legacy := "10.247.0.0/16"
	eniCIDR := "10.51.12.0/24"
	eniID := "subnet-legacy"
	categoryEnum := ccemodel.GetClusterSpecCategoryEnum()
	modeEnum := ccemodel.GetContainerNetworkModeEnum()
	res := mapCCECluster("cn-north-4", ccemodel.Cluster{
		Metadata: &ccemodel.ClusterMetadata{Name: "turbo"},
		Spec: &ccemodel.ClusterSpec{
			Category:         &categoryEnum.TURBO,
			ContainerNetwork: &ccemodel.ContainerNetwork{Mode: modeEnum.ENI, Cidr: &legacy},
			EniNetwork: &ccemodel.EniNetwork{
				EniSubnetId: &eniID, EniSubnetCIDR: &eniCIDR,
				Subnets: []ccemodel.NetworkSubnet{{SubnetID: "subnet-a"}, {SubnetID: "subnet-b"}},
			},
		},
	})
	want := map[string]string{
		"cce_category": "Turbo", "container_network_mode": "eni", "container_cidrs": legacy,
		"eni_subnet_ids": "subnet-a,subnet-b,subnet-legacy", "eni_subnet_cidrs": eniCIDR,
	}
	for key, value := range want {
		if res.Labels[key] != value {
			t.Errorf("label %s = %q, want %q (all: %+v)", key, res.Labels[key], value, res.Labels)
		}
	}
}

func TestMapCCEClusterWithoutNetworkWritesNoNetworkLabels(t *testing.T) {
	res := mapCCECluster("cn-north-4", ccemodel.Cluster{
		Metadata: &ccemodel.ClusterMetadata{Name: "old"},
		Spec:     &ccemodel.ClusterSpec{HostNetwork: &ccemodel.HostNetwork{Vpc: "vpc-1"}},
	})
	for _, key := range []string{"cce_category", "container_network_mode", "container_cidrs", "eni_subnet_ids", "eni_subnet_cidrs"} {
		if _, ok := res.Labels[key]; ok {
			t.Fatalf("label %s must be absent when the cluster does not report it: %+v", key, res.Labels)
		}
	}
}
