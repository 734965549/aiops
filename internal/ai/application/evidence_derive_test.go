package application

import "testing"

func TestDeriveResourceCloudSelector(t *testing.T) {
	selector := deriveResourceCloudSelector(resourceContextForTest())
	if selector.Namespace != "SYS.RDS" || selector.DimensionName != "rds_cluster_id" || selector.DimensionValue != "cluster-1" {
		t.Fatalf("selector = %+v", selector)
	}

	ecs := &AssetContext{CloudResourceType: "ecs", CloudResourceID: "i-1"}
	selector = deriveResourceCloudSelector(ecs)
	if selector.Namespace != "SYS.ECS" || selector.DimensionName != "instance_id" || selector.DimensionValue != "i-1" {
		t.Fatalf("ecs selector = %+v", selector)
	}

	eip := &AssetContext{
		CloudResourceType: "eip", CloudResourceID: "eip-1",
		Labels: map[string]string{"namespace": "SYS.VPC", "dim_name": "publicip_id"},
	}
	selector = deriveResourceCloudSelector(eip)
	if selector.Namespace != "SYS.VPC" || selector.DimensionName != "publicip_id" || selector.DimensionValue != "eip-1" {
		t.Fatalf("eip selector = %+v", selector)
	}

	// 云同步写入的 instance_id 标签优先于 cloud_resource_id。
	labeled := &AssetContext{
		CloudResourceType: "ecs", CloudResourceID: "provider-ref",
		Labels: map[string]string{"instance_id": "i-9"},
	}
	selector = deriveResourceCloudSelector(labeled)
	if selector.DimensionValue != "i-9" {
		t.Fatalf("labeled selector = %+v", selector)
	}

	// RDS for PostgreSQL 单机版实际维度为 rds_instance_id：以实际维度为准。
	pg := &AssetContext{
		CloudResourceType: "rds", CloudResourceID: "pg-instance-1",
		Labels: map[string]string{"namespace": "SYS.RDS", "dim_name": "rds_instance_id"},
	}
	selector = deriveResourceCloudSelector(pg)
	if selector.DimensionName != "rds_instance_id" || selector.DimensionValue != "pg-instance-1" {
		t.Fatalf("pg selector = %+v", selector)
	}

	// SYS.VPC 实际维度含多个候选维度时，云类型映射（eip -> publicip_id）优先。
	vpc := &AssetContext{
		CloudResourceType: "eip", CloudResourceID: "eip-1",
		Labels: map[string]string{"namespace": "SYS.VPC", "dim_name": "vpc_id,publicip_id"},
	}
	selector = deriveResourceCloudSelector(vpc)
	if selector.DimensionName != "publicip_id" {
		t.Fatalf("vpc selector = %+v", selector)
	}
}
