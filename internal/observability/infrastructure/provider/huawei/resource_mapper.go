package huawei

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	ccemodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/cce/v3/model"
	dcsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/dcs/v2/model"
	ecsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/ecs/v2/model"
	eipmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/eip/v2/model"
	elbmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/elb/v3/model"
	evsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/evs/v2/model"
	kafkamodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/kafka/v2/model"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
	rocketmqmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rocketmq/v2/model"
	vpcmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/vpc/v2/model"

	"github.com/734965549/aiops/internal/observability/domain"
)

func mapECSServer(region string, srv ecsmodel.ServerDetail) domain.CloudResource {
	id := strings.TrimSpace(srv.Id)
	name := strings.TrimSpace(srv.Name)
	if name == "" {
		name = id
	}
	status := strings.TrimSpace(srv.Status)
	labels := map[string]string{
		"instance_id": id,
		"host_id":     strings.TrimSpace(srv.HostId),
	}
	if ip := ecsPrivateIP(srv.Addresses); ip != "" {
		labels["private_ip"] = ip
	}
	if srv.Flavor != nil {
		if flavor := strings.TrimSpace(srv.Flavor.Name); flavor != "" {
			labels["flavor"] = flavor
		} else if flavor := strings.TrimSpace(srv.Flavor.Id); flavor != "" {
			labels["flavor"] = flavor
		}
	}
	if vpcID := strings.TrimSpace(srv.Metadata["vpc_id"]); vpcID != "" {
		labels["vpc_id"] = vpcID
	}
	if az := strings.TrimSpace(srv.OSEXTAZavailabilityZone); az != "" {
		labels["az"] = az
	}
	return domain.CloudResource{
		ResourceID:  "ecs-" + id,
		Name:        name,
		Type:        "ecs",
		Region:      region,
		Status:      status,
		ProviderRef: id,
		Labels:      labels,
	}
}

// ecsPrivateIP 从 ECS Addresses 中提取首个固定 IPv4 地址，用于 hybrid enrichment。
func ecsPrivateIP(addresses map[string][]ecsmodel.ServerAddress) string {
	for _, addrs := range addresses {
		for _, a := range addrs {
			if a.Version == "4" && a.Addr != "" {
				return a.Addr
			}
		}
	}
	return ""
}

func mapRDSInstance(region string, inst rdsmodel.InstanceResponse) domain.CloudResource {
	id := strings.TrimSpace(inst.Id)
	name := strings.TrimSpace(inst.Name)
	if name == "" {
		name = id
	}
	labels := map[string]string{}
	if inst.Datastore != nil {
		labels["engine"] = strings.TrimSpace(inst.Datastore.Type.Value())
	}
	if len(inst.PrivateIps) > 0 {
		if ip := strings.TrimSpace(inst.PrivateIps[0]); ip != "" {
			labels["private_ip"] = ip
		}
	}
	if vpcID := strings.TrimSpace(inst.VpcId); vpcID != "" {
		labels["vpc_id"] = vpcID
	}
	if subnetID := strings.TrimSpace(inst.SubnetId); subnetID != "" {
		labels["subnet_id"] = subnetID
	}
	if flavor := strings.TrimSpace(inst.FlavorRef); flavor != "" {
		labels["flavor"] = flavor
	}
	// 步骤 14.1：主从关系。实例类型（Single/Ha/Replica）与 related_instance 里的主库引用
	// 落为确定性标签，供拓扑派生（CloudRelationRules，从库 → 主库 depends_on）与 AI 诊断使用。
	// 不读额外接口、不猜边：只有云侧明确返回 replica_of 才写 primary_instance_id。
	if role := strings.ToLower(strings.TrimSpace(inst.Type)); role != "" {
		labels["rds_instance_role"] = role
	}
	// 步骤 14.2 断点 7：保存内网域名（trace server.address 域名匹配用，域名大小写不敏感）。
	if inst.PrivateDnsNames != nil {
		names := make([]string, 0, len(*inst.PrivateDnsNames))
		for _, raw := range *inst.PrivateDnsNames {
			if name := strings.ToLower(strings.TrimSpace(raw)); name != "" {
				names = append(names, name)
			}
		}
		if joined := strings.Join(dedupeStrings(names), ","); joined != "" {
			labels["private_dns_names"] = joined
		}
	}
	for _, related := range inst.RelatedInstance {
		if strings.EqualFold(strings.TrimSpace(related.Type), "replica_of") {
			if primaryID := strings.TrimSpace(related.Id); primaryID != "" {
				labels["primary_instance_id"] = primaryID
				break
			}
		}
	}
	return domain.CloudResource{
		ResourceID:  "rds-" + id,
		Name:        name,
		Type:        "rds",
		Region:      region,
		Status:      strings.TrimSpace(inst.Status),
		ProviderRef: id,
		Labels:      labels,
	}
}

func mapELBLoadBalancer(region string, lb elbmodel.LoadBalancer) domain.CloudResource {
	id := strings.TrimSpace(lb.Id)
	name := strings.TrimSpace(lb.Name)
	if name == "" {
		name = id
	}
	status := strings.TrimSpace(lb.OperatingStatus)
	if status == "" {
		status = strings.TrimSpace(lb.ProvisioningStatus)
	}
	labels := map[string]string{}
	if vip := strings.TrimSpace(lb.VipAddress); vip != "" {
		labels["vip_address"] = vip
	}
	if vpcID := strings.TrimSpace(lb.VpcId); vpcID != "" {
		labels["vpc_id"] = vpcID
	}
	if subnetID := strings.TrimSpace(lb.VipSubnetCidrId); subnetID != "" {
		labels["vip_subnet_cidr_id"] = subnetID
	}
	// listener/pool ID 清单为拓扑关系派生的已验证字段（上限 20 防膨胀）；
	// member→ECS 边需额外 ListMembers API，见批次 3.6b。
	if ids := elbRefIDs(lb.Listeners); ids != "" {
		labels["listener_ids"] = ids
	}
	if ids := elbPoolRefIDs(lb.Pools); ids != "" {
		labels["pool_ids"] = ids
	}
	return domain.CloudResource{
		ResourceID:  "elb-" + id,
		Name:        name,
		Type:        "elb",
		Region:      region,
		Status:      status,
		ProviderRef: id,
		Labels:      labels,
	}
}

// elbRefIDs 逗号拼接监听器 ID（上限 20，防 label 膨胀）。
func elbRefIDs(refs []elbmodel.ListenerRef) string {
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		if id := strings.TrimSpace(ref.Id); id != "" {
			ids = append(ids, id)
		}
		if len(ids) >= 20 {
			break
		}
	}
	return strings.Join(ids, ",")
}

// elbPoolRefIDs 逗号拼接后端服务器组 ID（上限 20）。
func elbPoolRefIDs(refs []elbmodel.PoolRef) string {
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		if id := strings.TrimSpace(ref.Id); id != "" {
			ids = append(ids, id)
		}
		if len(ids) >= 20 {
			break
		}
	}
	return strings.Join(ids, ",")
}

func mapCCECluster(region string, cluster ccemodel.Cluster) domain.CloudResource {
	id := ""
	name := ""
	status := ""
	if cluster.Metadata != nil {
		name = strings.TrimSpace(cluster.Metadata.Name)
		if cluster.Metadata.Uid != nil {
			id = strings.TrimSpace(*cluster.Metadata.Uid)
		}
	}
	if id == "" && name != "" {
		id = name
	}
	if cluster.Status != nil && cluster.Status.Phase != nil {
		status = strings.TrimSpace(*cluster.Status.Phase)
	}
	if name == "" {
		name = id
	}
	labels := map[string]string{}
	if cluster.Spec != nil {
		if cluster.Spec.Type != nil {
			if v := strings.TrimSpace(cluster.Spec.Type.Value()); v != "" {
				labels["cluster_type"] = v
			}
		}
		if cluster.Spec.Version != nil {
			if v := strings.TrimSpace(*cluster.Spec.Version); v != "" {
				labels["version"] = v
			}
		}
		if v := strings.TrimSpace(cluster.Spec.Flavor); v != "" {
			labels["flavor"] = v
		}
		if cluster.Spec.Az != nil {
			if v := strings.TrimSpace(*cluster.Spec.Az); v != "" {
				labels["az"] = v
			}
		}
		if cluster.Spec.HostNetwork != nil {
			if v := strings.TrimSpace(cluster.Spec.HostNetwork.Vpc); v != "" {
				labels["vpc_id"] = v
			}
			if v := strings.TrimSpace(cluster.Spec.HostNetwork.Subnet); v != "" {
				labels["subnet_id"] = v
			}
		}
		attachCCENetworkLabels(cluster.Spec, labels)
	}
	return domain.CloudResource{
		ResourceID:  "cce-" + id,
		Name:        name,
		Type:        "cce",
		Region:      region,
		Status:      status,
		ProviderRef: id,
		Labels:      labels,
	}
}

// mapEVSVolume 将 EVS VolumeDetail 映射为 CloudResource，用于 hybrid enrichment。
// ProviderRef 取 volume name；CES SYS.EVS dim_name=disk_name 真实格式为
// 「服务器ID-盘符」/「服务器ID-volume-卷ID」，与卷显示名不一致——H1 修复：
// 匹配键不再依赖 ProviderRef，hybrid enrichment 按 attached_to+device/volume_id
// 注册真实格式别名键命中（见 adapter.go evsNativeAliasKeys）。
// 增强 label 含 volume_id/volume_type/size_gb/attached_to/az/created_at/charging_mode。
// charging_mode 从 Metadata.orderID 推断：有值=包周期(prepaid)，无值=按需(postpaid)。
func mapEVSVolume(region string, vol evsmodel.VolumeDetail) domain.CloudResource {
	id := strings.TrimSpace(vol.Id)
	name := strings.TrimSpace(vol.Name)
	if name == "" {
		name = id
	}
	labels := map[string]string{
		"volume_id":   id,
		"volume_type": strings.TrimSpace(vol.VolumeType),
		"size_gb":     strconvI32(vol.Size),
		"status":      strings.TrimSpace(vol.Status),
	}
	if az := strings.TrimSpace(vol.AvailabilityZone); az != "" {
		labels["az"] = az
	}
	if createdAt := strings.TrimSpace(vol.CreatedAt); createdAt != "" {
		labels["created_at"] = createdAt
	}
	if len(vol.Attachments) > 0 {
		if sid := strings.TrimSpace(vol.Attachments[0].ServerId); sid != "" {
			labels["attached_to"] = sid
		}
		// H1：盘符是 CES disk_name 格式 A（服务器ID-盘符）匹配键的一部分。
		if dev := strings.TrimSpace(vol.Attachments[0].Device); dev != "" {
			labels["device"] = dev
		}
	}
	labels["charging_mode"] = evsChargingMode(vol.Metadata)
	return domain.CloudResource{
		ResourceID:  "evs-" + id,
		Name:        name,
		Type:        "evs",
		Region:      region,
		Status:      strings.TrimSpace(vol.Status),
		ProviderRef: name,
		Labels:      labels,
	}
}

// evsChargingMode 从 EVS Metadata 推断计费模式：orderID 非空=包周期，否则按需。
func evsChargingMode(meta map[string]interface{}) string {
	if meta != nil {
		if v, ok := meta["orderID"]; ok {
			if s := strings.TrimSpace(fmt.Sprintf("%v", v)); s != "" && s != "<nil>" {
				return "prepaid"
			}
		}
	}
	return "postpaid"
}

// mapVPC 将 VPC 映射为 CloudResource，用于 hybrid enrichment。
// ProviderRef 取 vpc id（对齐 CES SYS.VPC 的 dim_name=vpc_id）；增强 label 含
// vpc_name/cidr/status/enterprise_project_id/created_at。az 不在 VPC 模型中（省略），
// subnet_count 由 listVPC 调用 ListSubnets 统计后回填。
func mapVPC(region string, v vpcmodel.Vpc, subnetCount int) domain.CloudResource {
	id := strings.TrimSpace(v.Id)
	name := strings.TrimSpace(v.Name)
	if name == "" {
		name = id
	}
	labels := map[string]string{
		"vpc_name": name,
		"cidr":     strings.TrimSpace(v.Cidr),
		"status":   v.Status.Value(),
	}
	if ep := strings.TrimSpace(v.EnterpriseProjectId); ep != "" {
		labels["enterprise_project_id"] = ep
	}
	if v.CreatedAt != nil {
		labels["created_at"] = (time.Time)(*v.CreatedAt).Format("2006-01-02T15:04:05")
	}
	return domain.CloudResource{
		ResourceID:  "vpc-" + id,
		Name:        name,
		Type:        "vpc",
		Region:      region,
		Status:      v.Status.Value(),
		ProviderRef: id,
		Labels:      labels,
	}
}

// mapEIP 将弹性公网 IP 映射为 CloudResource，用于 hybrid enrichment。
// ProviderRef 取 publicip id（对齐 CES SYS.VPC 的 dim_name=publicip_id），使 enrichment 命中。
// 增强 label 含 public_ip/private_ip/bandwidth_id/share_type/status/enterprise_project_id/created_at。
func mapEIP(region string, p eipmodel.PublicipShowResp) domain.CloudResource {
	id := ptrString(p.Id)
	name := ptrString(p.Alias)
	if name == "" {
		name = ptrString(p.PublicIpAddress)
	}
	if name == "" {
		name = id
	}
	status := "DOWN"
	if p.Status != nil {
		status = p.Status.Value()
	}
	labels := map[string]string{
		"public_ip": ptrString(p.PublicIpAddress),
		"status":    status,
	}
	setLabel(labels, "private_ip", ptrString(p.PrivateIpAddress))
	setLabel(labels, "bandwidth_id", ptrString(p.BandwidthId))
	setLabel(labels, "bandwidth_name", ptrString(p.BandwidthName))
	if p.BandwidthShareType != nil {
		setLabel(labels, "share_type", p.BandwidthShareType.Value())
	}
	if p.BandwidthSize != nil {
		setLabel(labels, "bandwidth_size", strconvI32(*p.BandwidthSize))
	}
	setLabel(labels, "ip_type", ptrString(p.Type))
	setLabel(labels, "enterprise_project_id", ptrString(p.EnterpriseProjectId))
	setLabel(labels, "created_at", ptrString(p.CreateTime))
	return domain.CloudResource{
		ResourceID:  "eip-" + id,
		Name:        name,
		Type:        "eip",
		Region:      region,
		Status:      status,
		ProviderRef: id,
		Labels:      labels,
	}
}

// mapBandwidth 将带宽映射为 CloudResource，用于 hybrid enrichment。
// ProviderRef 取 bandwidth id（对齐 CES SYS.VPC 的 dim_name=bandwidth_id），使 enrichment 命中。
// 增强 label 含 size/share_type/charge_mode/status/enterprise_project_id/created_at。
func mapBandwidth(region string, b eipmodel.BandwidthResp) domain.CloudResource {
	id := ptrString(b.Id)
	name := ptrString(b.Name)
	if name == "" {
		name = id
	}
	status := "NORMAL"
	if b.Status != nil {
		status = b.Status.Value()
	}
	labels := map[string]string{}
	if b.Size != nil {
		setLabel(labels, "size_mbps", strconvI32(*b.Size))
	}
	if b.ShareType != nil {
		setLabel(labels, "share_type", b.ShareType.Value())
	}
	if b.ChargeMode != nil {
		setLabel(labels, "charge_mode", b.ChargeMode.Value())
	}
	setLabel(labels, "bandwidth_type", ptrString(b.BandwidthType))
	setLabel(labels, "enterprise_project_id", ptrString(b.EnterpriseProjectId))
	setLabel(labels, "created_at", ptrString(b.CreatedAt))
	return domain.CloudResource{
		ResourceID:  "bandwidth-" + id,
		Name:        name,
		Type:        "bandwidth",
		Region:      region,
		Status:      status,
		ProviderRef: id,
		Labels:      labels,
	}
}

// mapSubnet 将子网映射为 CloudResource，用于 hybrid enrichment。
// ProviderRef 取 subnet id（对齐 CES SYS.VPC 的 dim_name=subnet_id），使 enrichment 命中。
// 增强 label 含 cidr/gateway_ip/vpc_id/az/available_ip_count/status。
func mapSubnet(region string, s vpcmodel.Subnet) domain.CloudResource {
	id := strings.TrimSpace(s.Id)
	name := strings.TrimSpace(s.Name)
	if name == "" {
		name = id
	}
	labels := map[string]string{
		"cidr":       strings.TrimSpace(s.Cidr),
		"gateway_ip": strings.TrimSpace(s.GatewayIp),
	}
	setLabel(labels, "vpc_id", strings.TrimSpace(s.VpcId))
	setLabel(labels, "az", strings.TrimSpace(s.AvailabilityZone))
	if s.AvailableIpAddressCount > 0 {
		setLabel(labels, "available_ip_count", strconv.Itoa(int(s.AvailableIpAddressCount)))
	}
	setLabel(labels, "ipv6_enable", strconv.FormatBool(s.Ipv6Enable))
	setLabel(labels, "cidr_v6", strings.TrimSpace(s.CidrV6))
	return domain.CloudResource{
		ResourceID:  "subnet-" + id,
		Name:        name,
		Type:        "subnet",
		Region:      region,
		Status:      s.Status.Value(),
		ProviderRef: id,
		Labels:      labels,
	}
}

// mapPeering 将 VPC 对等连接映射为 CloudResource，用于 hybrid enrichment。
// ProviderRef 取 peering id（对齐 CES SYS.VPC 的 dim_name=peering_id），使 enrichment 命中。
// 增强 label 含 request_vpc_id/accept_vpc_id/status。
func mapPeering(region string, p vpcmodel.VpcPeering) domain.CloudResource {
	id := strings.TrimSpace(p.Id)
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = id
	}
	labels := map[string]string{
		"status": p.Status.Value(),
	}
	if p.RequestVpcInfo != nil {
		setLabel(labels, "request_vpc_id", strings.TrimSpace(p.RequestVpcInfo.VpcId))
	}
	if p.AcceptVpcInfo != nil {
		setLabel(labels, "accept_vpc_id", strings.TrimSpace(p.AcceptVpcInfo.VpcId))
	}
	if p.CreatedAt != nil {
		setLabel(labels, "created_at", (time.Time)(*p.CreatedAt).Format("2006-01-02T15:04:05"))
	}
	return domain.CloudResource{
		ResourceID:  "peering-" + id,
		Name:        name,
		Type:        "peering",
		Region:      region,
		Status:      p.Status.Value(),
		ProviderRef: id,
		Labels:      labels,
	}
}

// mapDCSInstance 将 DCS 实例映射为 CloudResource，用于 hybrid enrichment。
// ProviderRef 取 instance_id（对齐 CES SYS.DCS 的 dim_name=dcs_instance_id）；增强 label 含
// instance_name/engine/engine_version/capacity_gb/spec_code/private_ip/az/vpc_id/charging_mode/created_at。
func mapDCSInstance(region string, inst dcsmodel.InstanceListInfo) domain.CloudResource {
	id := ptrString(inst.InstanceId)
	name := ptrString(inst.Name)
	if name == "" {
		name = id
	}
	labels := map[string]string{
		"instance_name": name,
	}
	setLabel(labels, "engine", ptrString(inst.Engine))
	setLabel(labels, "engine_version", ptrString(inst.EngineVersion))
	setLabel(labels, "capacity_gb", ptrI32String(inst.Capacity))
	setLabel(labels, "spec_code", ptrString(inst.SpecCode))
	setLabel(labels, "private_ip", ptrString(inst.Ip))
	setLabel(labels, "vpc_id", ptrString(inst.VpcId))
	setLabel(labels, "charging_mode", dcsChargingMode(inst.ChargingMode))
	setLabel(labels, "created_at", ptrString(inst.CreatedAt))
	if inst.AzCodes != nil && len(*inst.AzCodes) > 0 {
		setLabel(labels, "az", strings.Join(*inst.AzCodes, ","))
	}
	return domain.CloudResource{
		ResourceID:  "dcs-" + id,
		Name:        name,
		Type:        "dcs",
		Region:      region,
		Status:      ptrString(inst.Status),
		ProviderRef: id,
		Labels:      labels,
	}
}

// mapDMSKafkaInstance 将 DMS Kafka 实例映射为 CloudResource，cloud_resource_type=dms。
// ProviderRef 取 instance_id（对齐 CES SYS.DMS 的 dim_name=dms_instance_id）；增强 label 含
// instance_name/engine/engine_version/spec_code/capacity_gb/private_ip/vpc_id/charging_mode/created_at。
// Kafka List 响应无 az 字段（省略）。
func mapDMSKafkaInstance(region string, inst kafkamodel.ShowInstanceResp) domain.CloudResource {
	id := ptrString(inst.InstanceId)
	name := ptrString(inst.Name)
	if name == "" {
		name = id
	}
	labels := map[string]string{
		"instance_name": name,
	}
	setLabel(labels, "engine", ptrString(inst.Engine))
	setLabel(labels, "engine_version", ptrString(inst.EngineVersion))
	setLabel(labels, "spec_code", ptrString(inst.ResourceSpecCode))
	setLabel(labels, "capacity_gb", ptrI32String(inst.StorageSpace))
	setLabel(labels, "private_ip", ptrString(inst.ConnectAddress))
	setLabel(labels, "vpc_id", ptrString(inst.VpcId))
	setLabel(labels, "charging_mode", dmsChargingMode(inst.ChargingMode))
	setLabel(labels, "created_at", ptrString(inst.CreatedAt))
	return domain.CloudResource{
		ResourceID:  "dms-kafka-" + id,
		Name:        name,
		Type:        "dms",
		Region:      region,
		Status:      ptrString(inst.Status),
		ProviderRef: id,
		Labels:      labels,
	}
}

// mapDMSRocketMQInstance 将 DMS RocketMQ 实例映射为 CloudResource，cloud_resource_type=dms。
// ProviderRef 取 instance_id；增强 label 含 instance_name/engine/engine_version/spec_code/
// capacity_gb/az/vpc_id/charging_mode/created_at。RocketMQ List 响应无 connect_address（private_ip 省略）。
func mapDMSRocketMQInstance(region string, inst rocketmqmodel.InstanceDetail) domain.CloudResource {
	id := ptrString(inst.InstanceId)
	name := ptrString(inst.Name)
	if name == "" {
		name = id
	}
	labels := map[string]string{
		"instance_name": name,
	}
	setLabel(labels, "engine", ptrString(inst.Engine))
	setLabel(labels, "engine_version", ptrString(inst.EngineVersion))
	setLabel(labels, "spec_code", ptrString(inst.Specification))
	setLabel(labels, "capacity_gb", ptrI32String(inst.StorageSpace))
	setLabel(labels, "vpc_id", ptrString(inst.VpcId))
	setLabel(labels, "charging_mode", dmsChargingMode(inst.ChargingMode))
	setLabel(labels, "created_at", ptrString(inst.CreatedAt))
	if inst.AvailableZoneNames != nil && len(*inst.AvailableZoneNames) > 0 {
		setLabel(labels, "az", strings.Join(*inst.AvailableZoneNames, ","))
	}
	return domain.CloudResource{
		ResourceID:  "dms-rocketmq-" + id,
		Name:        name,
		Type:        "dms",
		Region:      region,
		Status:      ptrString(inst.Status),
		ProviderRef: id,
		Labels:      labels,
	}
}

// setLabel 仅在 value 非空时写入 label，避免空值覆盖。
func setLabel(labels map[string]string, key, value string) {
	if v := strings.TrimSpace(value); v != "" {
		labels[key] = v
	}
}

func ptrString(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func ptrI32String(p *int32) string {
	if p == nil {
		return ""
	}
	return strconv.Itoa(int(*p))
}

func strconvI32(v int32) string {
	return strconv.Itoa(int(v))
}

// dcsChargingMode DCS：0=按需(postpaid)，1=包年/包月(prepaid)。
func dcsChargingMode(p *int32) string {
	if p == nil {
		return ""
	}
	if *p == 1 {
		return "prepaid"
	}
	return "postpaid"
}

// dmsChargingMode Kafka/RocketMQ：0=包年/包月(prepaid)，1=按需(postpaid)。
// 注意：与 DCS 的 0/1 语义相反。
func dmsChargingMode(p *int32) string {
	if p == nil {
		return ""
	}
	if *p == 0 {
		return "prepaid"
	}
	return "postpaid"
}
