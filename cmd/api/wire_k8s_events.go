package main

import (
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	aiasset "github.com/734965549/aiops/internal/ai/infrastructure/asset"
	aiobs "github.com/734965549/aiops/internal/ai/infrastructure/observability"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	huaweiobs "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
)

// K8s 工作负载事件/rollout 证据装配（change_events K8s 侧切片，规模纪律独立文件）。
// 诊断时经 CCE K8s API 只读采集已解析工作负载的事件与 ReplicaSet 时间线；
// endpoint 模板与 pod 清单共用同一网关配置（同一 CCE Kubernetes API 寻址）；
// 集群坐标经 CMDB 资源行反查，绝不跨账号使用凭据。
func newK8sWorkloadEventsCollector(
	accounts aiobs.AccountResolver,
	credentials aiobs.AKSKResolver,
	resources assetdomain.ResourceRepository,
	access aiapp.AccountAccessAuthorizer,
	endpointTemplate string,
) *aiobs.K8sWorkloadEventsCollector {
	return aiobs.NewK8sWorkloadEventsCollector(
		accounts,
		credentials,
		huaweiobs.NewCCEKubeClient(),
		aiasset.NewClusterCoordinateAdapter(resources),
		access,
		30*time.Second,
		endpointTemplate,
	)
}
