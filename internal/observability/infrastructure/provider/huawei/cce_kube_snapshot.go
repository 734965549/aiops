package huawei

import (
	"context"
	"net/http"
	"strings"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
)

// CCE 集群级只读快照（步骤 12.2）：一次读取 pods + ReplicaSet + Deployment/StatefulSet/DaemonSet，
// 供发版事件检测与 Pod IP 清单共享同一轮 CCE 请求。
// 安全边界与既有 CCE Kubernetes 只读客户端一致：只发 GET；只保留名称/镜像/镜像摘要/副本状态/时间/
// revision 与 restartedAt 注解；不读取 Secret/ConfigMap/环境变量。

// K8sWorkload 是 Deployment/StatefulSet/DaemonSet 的最小只读视图。
type K8sWorkload struct {
	Kind         string
	Namespace    string
	Name         string
	Images       []string
	Desired      int32
	Ready        int32
	Updated      int32
	Unavailable  int32
	FailedReason string
	RestartedAt  string
	CreatedAt    time.Time
	// Conditions/Revision 用于区分"滚动升级超时"与"副本未就绪"并关联新版本。
	Conditions      []K8sCondition
	CurrentRevision string
	UpdateRevision  string
}

// CCEClusterSnapshot 是一个集群的一次完整只读观测。
type CCEClusterSnapshot struct {
	Pods         []K8sPod
	ReplicaSets  []K8sReplicaSet
	Deployments  []K8sWorkload
	StatefulSets []K8sWorkload
	DaemonSets   []K8sWorkload
}

// CCEKubeSnapshotClient 集群级快照只读接口（与 CCEKubeClient 同一具体实现）。
type CCEKubeSnapshotClient interface {
	ListClusterSnapshot(ctx context.Context, cred AKSKCredential, target CCEKubeTarget) (*CCEClusterSnapshot, error)
}

func NewCCEKubeSnapshotClient() CCEKubeSnapshotClient {
	return &cceKubeClient{httpClient: &http.Client{Timeout: 30 * time.Second}}
}

// ListClusterSnapshot 读取集群级快照。任一子读取失败则整体失败（上层保留上一轮状态/事件，不误判）。
func (c *cceKubeClient) ListClusterSnapshot(ctx context.Context, cred AKSKCredential, target CCEKubeTarget) (*CCEClusterSnapshot, error) {
	base, err := c.resolveBase(target)
	if err != nil {
		return nil, err
	}
	replicaSets, owners, err := c.listClusterReplicaSets(ctx, cred, base)
	if err != nil {
		return nil, err
	}
	pods, err := c.listClusterPods(ctx, cred, base, owners)
	if err != nil {
		return nil, err
	}
	deployments, err := c.listClusterWorkloads(ctx, cred, base, "/apis/apps/v1/deployments", "Deployment")
	if err != nil {
		return nil, err
	}
	statefulSets, err := c.listClusterWorkloads(ctx, cred, base, "/apis/apps/v1/statefulsets", "StatefulSet")
	if err != nil {
		return nil, err
	}
	daemonSets, err := c.listClusterWorkloads(ctx, cred, base, "/apis/apps/v1/daemonsets", "DaemonSet")
	if err != nil {
		return nil, err
	}
	return &CCEClusterSnapshot{
		Pods: pods, ReplicaSets: replicaSets,
		Deployments: deployments, StatefulSets: statefulSets, DaemonSets: daemonSets,
	}, nil
}

func (c *cceKubeClient) listClusterReplicaSets(ctx context.Context, cred AKSKCredential, base string) ([]K8sReplicaSet, map[string]string, error) {
	owners := map[string]string{}
	var sets []K8sReplicaSet
	cont := ""
	for page := 0; page < cceKubeMaxPages; page++ {
		var list kubeReplicaSetDetailList
		if err := c.get(ctx, cred, base, "/apis/apps/v1/replicasets", cont, &list); err != nil {
			return nil, nil, err
		}
		for _, item := range list.Items {
			set := item.toK8sReplicaSet()
			sets = append(sets, set)
			if set.Deployment != "" {
				owners[set.Namespace+"/"+set.Name] = set.Deployment
			}
		}
		cont = strings.TrimSpace(list.Metadata.Continue)
		if cont == "" {
			return sets, owners, nil
		}
	}
	return nil, nil, apperr.New(apperr.CodeUnavailable, "cce kubernetes replicaset list exceeded page budget")
}

func (c *cceKubeClient) listClusterPods(ctx context.Context, cred AKSKCredential, base string, owners map[string]string) ([]K8sPod, error) {
	var pods []K8sPod
	cont := ""
	for page := 0; page < cceKubeMaxPages; page++ {
		var list kubePodList
		if err := c.get(ctx, cred, base, "/api/v1/pods", cont, &list); err != nil {
			return nil, err
		}
		for _, item := range list.Items {
			pods = append(pods, item.toK8sPod(owners))
		}
		cont = strings.TrimSpace(list.Metadata.Continue)
		if cont == "" {
			return pods, nil
		}
	}
	return nil, apperr.New(apperr.CodeUnavailable, "cce kubernetes pod list exceeded page budget")
}

func (c *cceKubeClient) listClusterWorkloads(ctx context.Context, cred AKSKCredential, base, path, kind string) ([]K8sWorkload, error) {
	var out []K8sWorkload
	cont := ""
	for page := 0; page < cceKubeMaxPages; page++ {
		var list kubeWorkloadList
		if err := c.get(ctx, cred, base, path, cont, &list); err != nil {
			return nil, err
		}
		for _, item := range list.Items {
			out = append(out, item.toK8sWorkload(kind))
		}
		cont = strings.TrimSpace(list.Metadata.Continue)
		if cont == "" {
			return out, nil
		}
	}
	return nil, apperr.New(apperr.CodeUnavailable, "cce kubernetes workload list exceeded page budget")
}

type kubeWorkloadItem struct {
	Metadata struct {
		kubeObjectMeta
		Annotations map[string]string `json:"annotations"`
	} `json:"metadata"`
	Spec struct {
		Replicas int32 `json:"replicas"`
		Template struct {
			Metadata struct {
				Annotations map[string]string `json:"annotations"`
			} `json:"metadata"`
			Spec struct {
				Containers []struct {
					Image string `json:"image"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
	Status struct {
		Replicas               int32               `json:"replicas"`
		ReadyReplicas          int32               `json:"readyReplicas"`
		UpdatedReplicas        int32               `json:"updatedReplicas"`
		UnavailableReplicas    int32               `json:"unavailableReplicas"`
		DesiredNumberScheduled int32               `json:"desiredNumberScheduled"`
		NumberReady            int32               `json:"numberReady"`
		UpdatedNumberScheduled int32               `json:"updatedNumberScheduled"`
		NumberUnavailable      int32               `json:"numberUnavailable"`
		CurrentRevision        string              `json:"currentRevision"`
		UpdateRevision         string              `json:"updateRevision"`
		Conditions             []kubeConditionJSON `json:"conditions"`
	} `json:"status"`
}

type kubeWorkloadList struct {
	Metadata kubeListMeta       `json:"metadata"`
	Items    []kubeWorkloadItem `json:"items"`
}

func (item kubeWorkloadItem) toK8sWorkload(kind string) K8sWorkload {
	wl := K8sWorkload{
		Kind:      kind,
		Namespace: item.Metadata.Namespace,
		Name:      item.Metadata.Name,
		CreatedAt: parseKubeTime(item.Metadata.CreationTimestamp),
	}
	if kind == "DaemonSet" {
		wl.Desired = item.Status.DesiredNumberScheduled
		wl.Ready = item.Status.NumberReady
		wl.Updated = item.Status.UpdatedNumberScheduled
		wl.Unavailable = item.Status.NumberUnavailable
	} else {
		wl.Desired = item.Spec.Replicas
		if wl.Desired == 0 {
			wl.Desired = item.Status.Replicas
		}
		wl.Ready = item.Status.ReadyReplicas
		wl.Updated = item.Status.UpdatedReplicas
		wl.Unavailable = item.Status.UnavailableReplicas
	}
	wl.CurrentRevision = strings.TrimSpace(item.Status.CurrentRevision)
	wl.UpdateRevision = strings.TrimSpace(item.Status.UpdateRevision)
	wl.Conditions = toK8sConditions(item.Status.Conditions)
	seen := map[string]bool{}
	for _, container := range item.Spec.Template.Spec.Containers {
		image := strings.TrimSpace(container.Image)
		if image == "" || seen[image] {
			continue
		}
		seen[image] = true
		wl.Images = append(wl.Images, image)
	}
	wl.RestartedAt = strings.TrimSpace(item.Spec.Template.Metadata.Annotations["kubectl.kubernetes.io/restartedAt"])
	if wl.RestartedAt == "" {
		wl.RestartedAt = strings.TrimSpace(item.Metadata.Annotations["kubectl.kubernetes.io/restartedAt"])
	}
	for _, cond := range wl.Conditions {
		if cond.Reason == "" {
			continue
		}
		if (cond.Type == "Progressing" && cond.Status == "False") || (cond.Type == "ReplicaFailure" && cond.Status == "True") {
			wl.FailedReason = cond.Reason
			break
		}
	}
	return wl
}
