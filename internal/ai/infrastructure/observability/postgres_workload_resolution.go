package observability

import (
	"context"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/pkg/logger"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

const (
	// workloadResolveTimeout 约束身份解析（含按需清单刷新）的总耗时，超时只让该证据降级。
	workloadResolveTimeout = 30 * time.Second
	// workloadResolveMaxPIDs 是为多少个诊断优先级最高的会话解析连接来源。
	workloadResolveMaxPIDs = 10
)

// SetWorkloadResolver 注入连接来源→工作负载解析端口（可选）。未注入时身份链证据缺席，
// 覆盖度按 workload_resolution_unavailable 如实标缺，不影响会话/日志主链路。
func (c *PostgresCollector) SetWorkloadResolver(resolver aiapp.WorkloadResolver) {
	c.workloads = resolver
}

// collectWorkloadResolution 用采集内存阶段的完整客户端 IP 解析 Top 会话的连接来源。
// raw 与 mapped 下标一一对应（mapped 是 raw 脱敏映射后的行）：IP 取自 raw，只用于本次内存匹配；
// 证据只携带 mapped 里已脱敏的 /24 网段与解析结论。
func (c *PostgresCollector) collectWorkloadResolution(ctx context.Context, userID string, q aiapp.PostgresEvidenceQuery, raw []rdsmodel.Session, mapped []aiapp.PostgresSession, provider string) *aiapp.WorkloadResolutionEvidenceResult {
	if c.workloads == nil || len(raw) == 0 || len(raw) != len(mapped) {
		return nil
	}
	clients := buildWorkloadClients(raw, mapped)
	if len(clients) == 0 {
		return &aiapp.WorkloadResolutionEvidenceResult{
			Status: aiapp.EvidenceStatusSkipped, Reason: "no client addresses in history sessions",
			SchemaVersion: aiapp.WorkloadResolutionEvidenceSchemaV1, CollectionSource: "cmdb_cluster_network+pod_ip_inventory",
		}
	}
	resolveCtx, cancel := context.WithTimeout(ctx, workloadResolveTimeout)
	defer cancel()
	result, err := c.workloads.ResolveWorkloads(resolveCtx, userID, aiapp.WorkloadResolveQuery{AccountID: q.AccountID, Region: q.Region, Clients: clients})
	if err != nil || result == nil {
		logger.From(ctx).Warn("workload resolution failed", logger.String("account_id", q.AccountID), logger.Error(err))
		return &aiapp.WorkloadResolutionEvidenceResult{
			Status: aiapp.EvidenceStatusError, Reason: "workload resolution failed",
			SchemaVersion: aiapp.WorkloadResolutionEvidenceSchemaV1, CollectionSource: "cmdb_cluster_network+pod_ip_inventory",
		}
	}
	result.Provider = provider
	return result
}

// buildWorkloadClients 为生命周期优先级最高的会话各生成一个待解析来源：
// IP 取该 pid 第一个非空客户端地址；时间锚点优先取事务开启时刻（连接来源在事务开始时已确定），否则取最早采样。
func buildWorkloadClients(raw []rdsmodel.Session, mapped []aiapp.PostgresSession) []aiapp.WorkloadResolveClient {
	ips := map[int32]string{}
	for i, row := range raw {
		pid := mapped[i].SessionID
		if _, exists := ips[pid]; exists {
			continue
		}
		if ip := strings.TrimSpace(stringValue(row.ClientIpAddress)); ip != "" {
			ips[pid] = ip
		}
	}
	lifecycles, _ := evidence.BuildPostgresSessionLifecycles(mapped, nil)
	clients := make([]aiapp.WorkloadResolveClient, 0, workloadResolveMaxPIDs)
	for _, lifecycle := range lifecycles {
		if len(clients) >= workloadResolveMaxPIDs {
			break
		}
		ip, ok := ips[lifecycle.SessionID]
		if !ok {
			continue
		}
		anchor := lifecycleAnchorUnix(lifecycle)
		clients = append(clients, aiapp.WorkloadResolveClient{
			PID: lifecycle.SessionID, IP: ip, ClientNetwork: lifecycle.FirstSample.ClientAddress, AtUnix: anchor,
			AppName: strings.TrimSpace(lifecycle.FirstSample.AppName),
		})
	}
	return clients
}

// lifecycleAnchorUnix 返回连接来源匹配的时间锚点：最早的事务开启时间，无法解析时退化为首次采样时间。
func lifecycleAnchorUnix(lifecycle evidence.PostgresSessionLifecycle) int64 {
	var anchor int64
	for _, raw := range lifecycle.TransactionStartTimes {
		if ts, ok := evidence.ParsePostgresSampleTimeUnix(raw); ok && (anchor == 0 || ts < anchor) {
			anchor = ts
		}
	}
	if anchor == 0 {
		if ts, ok := evidence.ParsePostgresSampleTimeUnix(lifecycle.FirstSeen); ok {
			anchor = ts
		}
	}
	return anchor
}

// applicationLogMaxWorkloadScopes 限制一次诊断检索的工作负载锚定范围数（查询预算与定位焦点）。
const applicationLogMaxWorkloadScopes = 2

// deriveApplicationLogWorkloadScopes 从连接来源解析证据派生工作负载锚定检索范围（证据完备性 P1-4）：
// 只取无歧义的工作负载级解析（resolutions 已按信息量排序），按 namespace/kind/name 去重并限量；
// 节点级/资源级/未解析不产生范围——锚定检索绝不按猜测放大。Pod 名随范围记录供回放核对。
func deriveApplicationLogWorkloadScopes(resolution *aiapp.WorkloadResolutionEvidenceResult) []aiapp.ApplicationLogWorkloadScope {
	if resolution == nil || resolution.Status != aiapp.EvidenceStatusOK {
		return nil
	}
	seen := map[string]bool{}
	scopes := make([]aiapp.ApplicationLogWorkloadScope, 0, applicationLogMaxWorkloadScopes)
	for _, item := range resolution.Resolutions {
		if len(scopes) >= applicationLogMaxWorkloadScopes {
			break
		}
		if item.Ambiguous || item.Granularity != evidence.WorkloadGranularityWorkload {
			continue
		}
		scope := aiapp.ApplicationLogWorkloadScope{
			Namespace: item.Namespace, WorkloadKind: item.WorkloadKind, WorkloadName: item.WorkloadName, PodName: item.PodName,
		}
		if len(scope.ResourceAttributes()) == 0 {
			continue
		}
		key := scope.Label()
		if seen[key] {
			continue
		}
		seen[key] = true
		scopes = append(scopes, scope)
	}
	return scopes
}
