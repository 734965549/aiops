package domain

import (
	"context"
	"strings"
	"time"
)

// 服务名-工作负载机器观测绑定（证据完备性 P1-3，adr 决策 7）。
//
// 绑定来自 k8sattributes 处理器补充的 k8s.* 资源属性，是平台侧观测到的“service.name 运行在哪个工作负载上”，
// 不同于应用自报的 service.name/application_name，也不同于人工维护的 observability_service_names 别名。

const ServiceWorkloadBindingSourceSigNozK8sAttributes = "signoz_k8sattributes"

// ServiceWorkloadBinding 是一个账号内 service.name 与工作负载的绑定观测。
type ServiceWorkloadBinding struct {
	BindingID            string
	IntegrationAccountID string
	ServiceName          string
	ClusterName          string
	Namespace            string
	WorkloadKind         string
	WorkloadName         string
	Source               string
	ObservationCount     int64
	FirstSeenAt          time.Time
	LastSeenAt           time.Time
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// ObservedServiceWorkload 是一次扫描里的一组观测（WorkloadName 为空表示遥测没有 k8s 工作负载属性）。
type ObservedServiceWorkload struct {
	AccountID    string
	ServiceName  string
	ClusterName  string
	Namespace    string
	WorkloadKind string
	WorkloadName string
	Count        int
}

// Bindable 判断该观测是否足以建立绑定：必须有 service.name、命名空间与工作负载名。
// 缺任何一项都说明 k8sattributes 没有给出可归属信息，不能凭残缺属性建立绑定。
func (o ObservedServiceWorkload) Bindable() bool {
	return strings.TrimSpace(o.ServiceName) != "" && strings.TrimSpace(o.Namespace) != "" &&
		strings.TrimSpace(o.WorkloadKind) != "" && strings.TrimSpace(o.WorkloadName) != ""
}

// ServiceWorkloadBindingRepository 是绑定观测的持久化接口。
type ServiceWorkloadBindingRepository interface {
	// RecordObservations 按身份唯一键 upsert：新建写 first/last_seen，已存在累加计数并刷新 last_seen_at。
	RecordObservations(ctx context.Context, observations []ObservedServiceWorkload, observedAt time.Time) (int, error)
	// ListByWorkload 返回 since 之后仍被观测到的、绑定到该工作负载的服务名绑定（按 last_seen_at 倒序）。
	ListByWorkload(ctx context.Context, namespace, workloadKind, workloadName string, since time.Time) ([]ServiceWorkloadBinding, error)
	// ListByServiceName 反查 since 之后仍活跃的、该 service.name 的全部工作负载绑定（trace 依赖扫描 k8sattributes 锚定用）。
	ListByServiceName(ctx context.Context, serviceName string, since time.Time) ([]ServiceWorkloadBinding, error)
	// PurgeBefore 删除 last_seen_at 早于 cutoff 的绑定，返回删除行数。
	PurgeBefore(ctx context.Context, cutoff time.Time) (int64, error)
}

// AggregateBindableObservations 丢弃无法建立绑定的观测，并把同一身份（账号/服务/集群/命名空间/类型/名称）
// 的多条观测合并累加计数——同一批 upsert 里不能出现两条相同唯一键的行。
func AggregateBindableObservations(observations []ObservedServiceWorkload) []ObservedServiceWorkload {
	index := map[string]int{}
	out := make([]ObservedServiceWorkload, 0, len(observations))
	for _, observation := range observations {
		if !observation.Bindable() {
			continue
		}
		observation.AccountID = strings.TrimSpace(observation.AccountID)
		observation.ServiceName = strings.TrimSpace(observation.ServiceName)
		observation.ClusterName = strings.TrimSpace(observation.ClusterName)
		observation.Namespace = strings.TrimSpace(observation.Namespace)
		observation.WorkloadKind = strings.TrimSpace(observation.WorkloadKind)
		observation.WorkloadName = strings.TrimSpace(observation.WorkloadName)
		key := strings.Join([]string{observation.AccountID, observation.ServiceName, observation.ClusterName, observation.Namespace, observation.WorkloadKind, observation.WorkloadName}, "\x00")
		if i, exists := index[key]; exists {
			out[i].Count += observation.Count
			continue
		}
		index[key] = len(out)
		out = append(out, observation)
	}
	return out
}
