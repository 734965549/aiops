package huawei

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/signer"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/request"

	apperr "github.com/734965549/aiops/pkg/errors"
)

// CCE Kubernetes 只读客户端（证据完备性 P1-2，design §5.3）。
//
// 通过 CCE 的 Kubernetes API 网关以 IAM AK/SK 签名只读访问 pods 与 replicasets，用于建立
// Pod IP 时间版本清单。边界如实登记：
//   - 只发 GET；不读 secrets/configmaps，不读 Pod 的环境变量/容器 spec；
//   - 网关 endpoint 形态与 AK/SK 签名是否被该网关接受取决于集群版本与 IAM 配置（前置 E8），
//     因此 endpoint 做成可配置模板，缺省值未经真实集群验证；
//   - 授权是 CCE 集群级只读 RBAC（K8s RBAC），无权限时返回 ErrCCEKubeForbidden。

// ErrCCEKubeForbidden 表示 Kubernetes API 网关拒绝了该 IAM 身份（401/403）：缺集群级只读 RBAC 或签名不被接受。
var ErrCCEKubeForbidden = errors.New("cce kubernetes api forbidden")

const (
	// DefaultCCEKubeEndpointTemplate 是缺省网关地址模板，占位符 {cluster_id}/{region}；未经真实集群验证（E8）。
	DefaultCCEKubeEndpointTemplate = "https://{cluster_id}.cce.{region}.myhuaweicloud.com"
	cceKubePageLimit               = 500
	cceKubeMaxPages                = 40
	cceKubeMaxBodyBytes            = 32 << 20
	// 429 频控来自 CCE API 网关短窗口限流（gap probe 与 pod inventory worker 并发时出现过）：
	// 只读 GET 退避重试有限次数，避免把瞬时限流误判成 RBAC/网络故障。
	cceKubeMaxAttempts        = 4
	cceKubeRateLimitBaseDelay = 500 * time.Millisecond
	cceKubeRateLimitMaxDelay  = 5 * time.Second
)

var (
	cceKubeIDPattern     = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	cceKubeRegionPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
)

// CCEKubeTarget 指定要读取的集群；EndpointTemplate 为空时使用缺省模板。
type CCEKubeTarget struct {
	ClusterID        string
	Region           string
	EndpointTemplate string
}

// K8sPod 是清单所需的最小 Pod 视图，工作负载已按 ownerReferences 解析。
type K8sPod struct {
	Namespace    string
	Name         string
	UID          string
	PodIP        string
	NodeName     string
	Phase        string
	HostNetwork  bool
	StartedAt    time.Time
	WorkloadKind string
	WorkloadName string
	// Images/ImageDigests 仅取自容器 spec.image 与 status.containerStatuses[].imageID，
	// 用于固定标签（如 latest）下实际运行镜像摘要比对；不读取 env/Secret/ConfigMap。
	Images       []string
	ImageDigests []string
	// Ready/RestartCount/Conditions/Containers 来自 status，用于持久化与诊断容器崩溃根因。
	Ready        bool
	RestartCount int32
	Conditions   []K8sCondition
	Containers   []K8sContainerStatus
}

// CCEKubeClient 读取集群 Pod 快照与工作负载级事件/rollout 只读视图。
type CCEKubeClient interface {
	ListPods(ctx context.Context, cred AKSKCredential, target CCEKubeTarget) ([]K8sPod, error)
	// CheckPodsReadonly 仅读取一页 pods（limit=1）验证集群级只读可达性，供缺口探测避免全量拉取 Pod。
	CheckPodsReadonly(ctx context.Context, cred AKSKCredential, target CCEKubeTarget) error
	ListNamespaceEvents(ctx context.Context, cred AKSKCredential, target CCEKubeTarget, namespace string) ([]K8sEvent, error)
	ListNamespaceReplicaSets(ctx context.Context, cred AKSKCredential, target CCEKubeTarget, namespace string) ([]K8sReplicaSet, error)
	ListNamespacePods(ctx context.Context, cred AKSKCredential, target CCEKubeTarget, namespace string) ([]K8sPod, error)
	// ListPodLogs 读取单个 Pod 容器日志（只读、脱敏、按上限保留尾部）。
	ListPodLogs(ctx context.Context, cred AKSKCredential, target CCEKubeTarget, in PodLogRequest) (*PodLogResult, error)
}

type cceKubeClient struct {
	httpClient *http.Client
	// allowAnyEndpoint 仅供单测使用 httptest 地址；生产构造恒为 false，强制 https 且限定华为云域名。
	allowAnyEndpoint bool
	// rateLimitBaseDelay 覆盖 429 退避基数，仅单测注入短延迟；零值用默认 500ms。
	rateLimitBaseDelay time.Duration
}

func NewCCEKubeClient() CCEKubeClient {
	return &cceKubeClient{httpClient: &http.Client{Timeout: 30 * time.Second}}
}

func (c *cceKubeClient) ListPods(ctx context.Context, cred AKSKCredential, target CCEKubeTarget) ([]K8sPod, error) {
	base, err := c.resolveBase(target)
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
		if err := c.get(ctx, cred, base, "/api/v1/pods", cont, &list); err != nil {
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

// CheckPodsReadonly 单请求轻量校验 GET /api/v1/pods 只读可达性（limit=1），
// 不拉取 replicasets 与全量 Pod 分页，避免探测触发 CCE API 429 频控。
func (c *cceKubeClient) CheckPodsReadonly(ctx context.Context, cred AKSKCredential, target CCEKubeTarget) error {
	base, err := c.resolveBase(target)
	if err != nil {
		return err
	}
	var list kubePodList
	return c.getWithLimit(ctx, cred, base, "/api/v1/pods", "", 1, &list)
}

func (c *cceKubeClient) listReplicaSetOwners(ctx context.Context, cred AKSKCredential, base string) (map[string]string, error) {
	owners := map[string]string{}
	cont := ""
	for page := 0; page < cceKubeMaxPages; page++ {
		var list kubeReplicaSetList
		if err := c.get(ctx, cred, base, "/apis/apps/v1/replicasets", cont, &list); err != nil {
			return nil, err
		}
		for _, item := range list.Items {
			if deployment := controllerOf(item.Metadata.OwnerReferences, "Deployment"); deployment != "" {
				owners[item.Metadata.Namespace+"/"+item.Metadata.Name] = deployment
			}
		}
		cont = strings.TrimSpace(list.Metadata.Continue)
		if cont == "" {
			return owners, nil
		}
	}
	return nil, apperr.New(apperr.CodeUnavailable, "cce kubernetes replicaset list exceeded page budget")
}

// resolveBase 校验并展开网关地址：集群/区域只允许字母数字短横线，生产要求 https 且主机在华为云域名内，
// 防止账号配置的模板被用来访问任意内部地址。
func (c *cceKubeClient) resolveBase(target CCEKubeTarget) (string, error) {
	clusterID, region := strings.TrimSpace(target.ClusterID), strings.TrimSpace(target.Region)
	if !cceKubeIDPattern.MatchString(clusterID) || !cceKubeRegionPattern.MatchString(region) {
		return "", apperr.New(apperr.CodeInvalidArgument, "invalid cce cluster id or region")
	}
	template := strings.TrimSpace(target.EndpointTemplate)
	if template == "" {
		template = DefaultCCEKubeEndpointTemplate
	}
	base := strings.ReplaceAll(strings.ReplaceAll(template, "{cluster_id}", clusterID), "{region}", region)
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" {
		return "", apperr.New(apperr.CodeInvalidArgument, "invalid cce kubernetes endpoint")
	}
	if !c.allowAnyEndpoint {
		host := strings.ToLower(parsed.Hostname())
		if parsed.Scheme != "https" || !(strings.HasSuffix(host, ".myhuaweicloud.com") || strings.HasSuffix(host, ".huaweicloud.com")) {
			return "", apperr.New(apperr.CodeInvalidArgument, "cce kubernetes endpoint must be an https huaweicloud host")
		}
	}
	return strings.TrimRight(base, "/"), nil
}

func (c *cceKubeClient) get(ctx context.Context, cred AKSKCredential, base, path, cont string, out any) error {
	return c.getWithLimit(ctx, cred, base, path, cont, cceKubePageLimit, out)
}

func (c *cceKubeClient) getWithLimit(ctx context.Context, cred AKSKCredential, base, path, cont string, limit int, out any) error {
	builder := request.NewHttpRequestBuilder().WithEndpoint(base).WithPath(path).WithMethod("GET").
		AddQueryParam("limit", reflect.ValueOf(strconv.Itoa(limit)))
	if cont != "" {
		// SDK 的查询参数值必须是 reflect.Value，否则签名与请求都会静默丢弃该参数。
		builder = builder.AddQueryParam("continue", reflect.ValueOf(cont))
	}
	req := builder.Build()
	headers, err := signer.Sign(req, cred.AccessKey, cred.SecretKey)
	if err != nil {
		return apperr.Wrap(err, apperr.CodeInternal, "sign cce kubernetes request failed")
	}
	httpReq, err := req.ConvertRequest()
	if err != nil {
		return apperr.Wrap(err, apperr.CodeInternal, "build cce kubernetes request failed")
	}
	httpReq = httpReq.WithContext(ctx)
	for attempt := 1; attempt <= cceKubeMaxAttempts; attempt++ {
		attemptReq := httpReq.Clone(ctx)
		for key, value := range headers {
			attemptReq.Header.Set(key, value)
		}
		attemptReq.Header.Set("Accept", "application/json")
		resp, err := c.httpClient.Do(attemptReq)
		if err != nil {
			return apperr.Wrap(err, apperr.CodeUnavailable, "cce kubernetes api unreachable")
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt < cceKubeMaxAttempts {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if err := waitCCEKubeRetry(ctx, c.rateLimitDelay(attempt)); err != nil {
				return err
			}
			continue
		}
		err = decodeCCEKubeResponse(resp, out)
		_ = resp.Body.Close()
		return err
	}
	return apperr.New(apperr.CodeUnavailable, "cce kubernetes api rate limited after retries")
}

// rateLimitDelay 返回第 attempt 次 429 后的指数退避时长（500ms、1s、2s…，上限 5s）。
func (c *cceKubeClient) rateLimitDelay(attempt int) time.Duration {
	base := c.rateLimitBaseDelay
	if base <= 0 {
		base = cceKubeRateLimitBaseDelay
	}
	delay := base << (attempt - 1)
	if delay > cceKubeRateLimitMaxDelay {
		delay = cceKubeRateLimitMaxDelay
	}
	return delay
}

func waitCCEKubeRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func decodeCCEKubeResponse(resp *http.Response, out any) error {
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: status %d", ErrCCEKubeForbidden, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return apperr.New(apperr.CodeUnavailable, fmt.Sprintf("cce kubernetes api returned status %d", resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, cceKubeMaxBodyBytes))
	if err != nil {
		return apperr.Wrap(err, apperr.CodeUnavailable, "read cce kubernetes response failed")
	}
	if err := json.Unmarshal(body, out); err != nil {
		return apperr.Wrap(err, apperr.CodeUnavailable, "decode cce kubernetes response failed")
	}
	return nil
}

// ---- 最小 K8s 响应结构（只含清单需要的字段）----

type kubeOwnerReference struct {
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Controller bool   `json:"controller"`
}

type kubeObjectMeta struct {
	Name              string               `json:"name"`
	Namespace         string               `json:"namespace"`
	UID               string               `json:"uid"`
	CreationTimestamp string               `json:"creationTimestamp"`
	OwnerReferences   []kubeOwnerReference `json:"ownerReferences"`
}

type kubeListMeta struct {
	Continue string `json:"continue"`
}

type kubeReplicaSetList struct {
	Metadata kubeListMeta `json:"metadata"`
	Items    []struct {
		Metadata kubeObjectMeta `json:"metadata"`
	} `json:"items"`
}

type kubePodItem struct {
	Metadata kubeObjectMeta `json:"metadata"`
	Spec     struct {
		NodeName    string `json:"nodeName"`
		HostNetwork bool   `json:"hostNetwork"`
		Containers  []struct {
			Image string `json:"image"`
		} `json:"containers"`
	} `json:"spec"`
	Status struct {
		Phase             string                    `json:"phase"`
		PodIP             string                    `json:"podIP"`
		StartTime         string                    `json:"startTime"`
		Conditions        []kubeConditionJSON       `json:"conditions"`
		ContainerStatuses []kubeContainerStatusJSON `json:"containerStatuses"`
	} `json:"status"`
}

type kubePodList struct {
	Metadata kubeListMeta  `json:"metadata"`
	Items    []kubePodItem `json:"items"`
}

func (p kubePodItem) toK8sPod(replicaSetOwners map[string]string) K8sPod {
	pod := K8sPod{
		Namespace: p.Metadata.Namespace, Name: p.Metadata.Name, UID: p.Metadata.UID,
		PodIP: p.Status.PodIP, NodeName: p.Spec.NodeName, Phase: p.Status.Phase, HostNetwork: p.Spec.HostNetwork,
		StartedAt: parseKubeTime(firstNonEmpty(p.Status.StartTime, p.Metadata.CreationTimestamp)),
	}
	pod.WorkloadKind, pod.WorkloadName = workloadOfPod(p, replicaSetOwners)
	for _, container := range p.Spec.Containers {
		if image := strings.TrimSpace(container.Image); image != "" {
			pod.Images = append(pod.Images, image)
		}
	}
	for _, status := range p.Status.ContainerStatuses {
		if id := strings.TrimSpace(status.ImageID); id != "" {
			pod.ImageDigests = append(pod.ImageDigests, id)
		}
		pod.Containers = append(pod.Containers, toK8sContainerStatus(status))
	}
	pod.Conditions = toK8sConditions(p.Status.Conditions)
	pod.Ready = podReadyFromStatus(pod.Phase, pod.Conditions, pod.Containers)
	pod.RestartCount = containerRestartSum(pod.Containers)
	return pod
}

// workloadOfPod 经 ownerReferences 解析工作负载：ReplicaSet 再上溯到 Deployment；
// 其它控制器（StatefulSet/DaemonSet/Job…）直接取控制器；无控制器的裸 Pod 以 Pod 自身为工作负载。
func workloadOfPod(p kubePodItem, replicaSetOwners map[string]string) (kind, name string) {
	for _, owner := range p.Metadata.OwnerReferences {
		if !owner.Controller {
			continue
		}
		if owner.Kind == "ReplicaSet" {
			if deployment, ok := replicaSetOwners[p.Metadata.Namespace+"/"+owner.Name]; ok {
				return "Deployment", deployment
			}
		}
		return owner.Kind, owner.Name
	}
	return "Pod", p.Metadata.Name
}

func controllerOf(owners []kubeOwnerReference, kind string) string {
	for _, owner := range owners {
		if owner.Controller && owner.Kind == kind {
			return owner.Name
		}
	}
	return ""
}

func parseKubeTime(value string) time.Time {
	if value = strings.TrimSpace(value); value == "" {
		return time.Time{}
	}
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed.UTC()
	}
	return time.Time{}
}
