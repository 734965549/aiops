package huawei

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"

	apperr "github.com/734965549/aiops/pkg/errors"
)

// CCE Kubernetes 工作负载级只读读取（证据完备性 K8s 事件/rollout 切片）。
//
// 与清单读取同一约束：只发 GET；命名空间按 RFC 1123 标签严格校验后才允许进入路径；
// 事件只保留 reason/type/计数/时间与截断首行 message，不读任何 secret/configmap 内容。
// 事件在集群内保留期短（通常小时级），读不到不等于没发生——该限制由上层证据如实登记。

// kubeNamespacePattern 是 RFC 1123 标签的严格形态：进入 URL 路径前必须匹配，
// 杜绝经命名空间参数的路径注入。
var kubeNamespacePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// k8sEventMessageMaxLen 事件 message 首行截断长度（probe 失败详情等可能携带冗长响应体）。
const k8sEventMessageMaxLen = 160

// K8sEvent 是一条命名空间事件的诊断最小视图。
type K8sEvent struct {
	Namespace     string
	InvolvedKind  string
	InvolvedName  string
	Type          string // Normal / Warning
	Reason        string
	Message       string // 截断首行
	Count         int32
	FirstSeenUnix int64
	LastSeenUnix  int64
}

// K8sReplicaSet 是 rollout 推导所需的 ReplicaSet 最小视图。
type K8sReplicaSet struct {
	Namespace     string
	Name          string
	Revision      string // deployment.kubernetes.io/revision 注解
	Deployment    string // 属主 Deployment（无属主时为空）
	CreatedAtUnix int64
	Desired       int32
	Ready         int32
	Images        []string
	RestartedAt   string // spec.template.metadata.annotations["kubectl.kubernetes.io/restartedAt"]
}

// ListNamespaceEvents 分页读取命名空间 core/v1 events。
func (c *cceKubeClient) ListNamespaceEvents(ctx context.Context, cred AKSKCredential, target CCEKubeTarget, namespace string) ([]K8sEvent, error) {
	base, err := c.resolveBase(target)
	if err != nil {
		return nil, err
	}
	nsPath, err := kubeNamespacePath(namespace)
	if err != nil {
		return nil, err
	}
	var events []K8sEvent
	cont := ""
	for page := 0; page < cceKubeMaxPages; page++ {
		var list kubeEventList
		if err := c.get(ctx, cred, base, "/api/v1/namespaces/"+nsPath+"/events", cont, &list); err != nil {
			return nil, err
		}
		for _, item := range list.Items {
			events = append(events, item.toK8sEvent())
		}
		cont = strings.TrimSpace(list.Metadata.Continue)
		if cont == "" {
			return events, nil
		}
	}
	return nil, apperr.New(apperr.CodeUnavailable, "cce kubernetes event list exceeded page budget")
}

// ListNamespaceReplicaSets 分页读取命名空间 ReplicaSet 详情（rollout 推导用）。
func (c *cceKubeClient) ListNamespaceReplicaSets(ctx context.Context, cred AKSKCredential, target CCEKubeTarget, namespace string) ([]K8sReplicaSet, error) {
	base, err := c.resolveBase(target)
	if err != nil {
		return nil, err
	}
	nsPath, err := kubeNamespacePath(namespace)
	if err != nil {
		return nil, err
	}
	var sets []K8sReplicaSet
	cont := ""
	for page := 0; page < cceKubeMaxPages; page++ {
		var list kubeReplicaSetDetailList
		if err := c.get(ctx, cred, base, "/apis/apps/v1/namespaces/"+nsPath+"/replicasets", cont, &list); err != nil {
			return nil, err
		}
		for _, item := range list.Items {
			sets = append(sets, item.toK8sReplicaSet())
		}
		cont = strings.TrimSpace(list.Metadata.Continue)
		if cont == "" {
			return sets, nil
		}
	}
	return nil, apperr.New(apperr.CodeUnavailable, "cce kubernetes replicaset detail list exceeded page budget")
}

// ListNamespacePods 是 ListPods 的命名空间范围变体：事件归属判定只需要本命名空间的
// Pod→工作负载解析，避免全集群清单的传输与预算消耗。
func (c *cceKubeClient) ListNamespacePods(ctx context.Context, cred AKSKCredential, target CCEKubeTarget, namespace string) ([]K8sPod, error) {
	base, err := c.resolveBase(target)
	if err != nil {
		return nil, err
	}
	nsPath, err := kubeNamespacePath(namespace)
	if err != nil {
		return nil, err
	}
	replicaSets, err := c.listReplicaSetOwners(ctx, cred, base)
	if err != nil {
		return nil, err
	}
	var pods []K8sPod
	cont := ""
	for page := 0; page < cceKubeMaxPages; page++ {
		var list kubePodList
		if err := c.get(ctx, cred, base, "/api/v1/namespaces/"+nsPath+"/pods", cont, &list); err != nil {
			return nil, err
		}
		for _, item := range list.Items {
			pods = append(pods, item.toK8sPod(replicaSets))
		}
		cont = strings.TrimSpace(list.Metadata.Continue)
		if cont == "" {
			return pods, nil
		}
	}
	return nil, apperr.New(apperr.CodeUnavailable, "cce kubernetes pod list exceeded page budget")
}

// kubeNamespacePath 校验命名空间并返回可安全拼入路径的形态。
func kubeNamespacePath(namespace string) (string, error) {
	ns := strings.TrimSpace(namespace)
	if !kubeNamespacePattern.MatchString(ns) {
		return "", apperr.New(apperr.CodeInvalidArgument, "invalid kubernetes namespace")
	}
	return url.PathEscape(ns), nil
}

// kubeEventFirstLine 取事件 message 首行并截断：probe 失败详情等可能携带冗长响应体，
// 诊断只需要失败类别级信号。
func kubeEventFirstLine(message string) string {
	line := strings.TrimSpace(strings.SplitN(message, "\n", 2)[0])
	if len(line) > k8sEventMessageMaxLen {
		line = line[:k8sEventMessageMaxLen]
	}
	return line
}

// kubeTimeUnix 把 K8s 时间字符串转 Unix 秒；空/畸形返回 0 而不是零值时间的负数。
func kubeTimeUnix(value string) int64 {
	parsed := parseKubeTime(value)
	if parsed.IsZero() {
		return 0
	}
	return parsed.Unix()
}

// ---- 最小响应结构 ----

type kubeEventItem struct {
	Metadata       kubeObjectMeta `json:"metadata"`
	InvolvedObject struct {
		Kind      string `json:"kind"`
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"involvedObject"`
	Type           string `json:"type"`
	Reason         string `json:"reason"`
	Message        string `json:"message"`
	Count          int32  `json:"count"`
	FirstTimestamp string `json:"firstTimestamp"`
	LastTimestamp  string `json:"lastTimestamp"`
	EventTime      string `json:"eventTime"`
	Series         *struct {
		Count            int32  `json:"count"`
		LastObservedTime string `json:"lastObservedTime"`
	} `json:"series"`
}

type kubeEventList struct {
	Metadata kubeListMeta    `json:"metadata"`
	Items    []kubeEventItem `json:"items"`
}

// toK8sEvent 兼容两类时间形态：series（events.k8s.io 迁移期新形态，重复事件聚合在
// lastObservedTime/count）与 legacy firstTimestamp/lastTimestamp；两者皆缺时退 creationTimestamp。
func (item kubeEventItem) toK8sEvent() K8sEvent {
	event := K8sEvent{
		Namespace:    firstNonEmpty(item.InvolvedObject.Namespace, item.Metadata.Namespace),
		InvolvedKind: item.InvolvedObject.Kind,
		InvolvedName: item.InvolvedObject.Name,
		Type:         item.Type,
		Reason:       item.Reason,
		Message:      kubeEventFirstLine(item.Message),
		Count:        item.Count,
	}
	first, last := item.FirstTimestamp, item.LastTimestamp
	if item.Series != nil {
		if item.Series.Count > 0 {
			event.Count = item.Series.Count
		}
		last = firstNonEmpty(item.Series.LastObservedTime, last)
		if first == "" {
			first = firstNonEmpty(item.EventTime, item.Metadata.CreationTimestamp)
		}
	}
	if first == "" {
		first = firstNonEmpty(item.EventTime, item.Metadata.CreationTimestamp)
	}
	event.FirstSeenUnix = kubeTimeUnix(first)
	event.LastSeenUnix = kubeTimeUnix(firstNonEmpty(last, first))
	if event.Count <= 0 {
		event.Count = 1
	}
	return event
}

type kubeReplicaSetDetailItem struct {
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
		ReadyReplicas int32 `json:"readyReplicas"`
	} `json:"status"`
}

type kubeReplicaSetDetailList struct {
	Metadata kubeListMeta               `json:"metadata"`
	Items    []kubeReplicaSetDetailItem `json:"items"`
}

func (item kubeReplicaSetDetailItem) toK8sReplicaSet() K8sReplicaSet {
	set := K8sReplicaSet{
		Namespace:     item.Metadata.Namespace,
		Name:          item.Metadata.Name,
		Revision:      strings.TrimSpace(item.Metadata.Annotations["deployment.kubernetes.io/revision"]),
		Deployment:    controllerOf(item.Metadata.OwnerReferences, "Deployment"),
		CreatedAtUnix: kubeTimeUnix(item.Metadata.CreationTimestamp),
		Desired:       item.Spec.Replicas,
		Ready:         item.Status.ReadyReplicas,
		RestartedAt:   strings.TrimSpace(item.Spec.Template.Metadata.Annotations["kubectl.kubernetes.io/restartedAt"]),
	}
	seen := map[string]bool{}
	for _, container := range item.Spec.Template.Spec.Containers {
		image := strings.TrimSpace(container.Image)
		if image == "" || seen[image] {
			continue
		}
		seen[image] = true
		set.Images = append(set.Images, image)
	}
	return set
}

// CCEKubeEndpointTemplate 解析网关模板覆盖链：账号 extra_config.cce_kube_endpoint_template
// 优先于全局缺省；二者皆空时由客户端使用内置缺省模板。pod 清单与工作负载事件采集共用。
func CCEKubeEndpointTemplate(extraConfig json.RawMessage, globalDefault string) string {
	var extra struct {
		Template string `json:"cce_kube_endpoint_template"`
	}
	if len(extraConfig) > 0 {
		_ = json.Unmarshal(extraConfig, &extra)
	}
	if template := strings.TrimSpace(extra.Template); template != "" {
		return template
	}
	return strings.TrimSpace(globalDefault)
}
