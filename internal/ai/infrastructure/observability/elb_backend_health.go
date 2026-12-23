package observability

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	apperr "github.com/734965549/aiops/pkg/errors"
)

const (
	defaultELBBackendHealthTimeout = 20 * time.Second
	elbBackendHealthCollectionSrc  = "huawei_elb_v3_openapi"
)

// ELBBackendResourceEnricher 结合 CMDB 补齐后端 ECS 存在性/名称/用途，由 asset 适配实现。
type ELBBackendResourceEnricher interface {
	EnrichELBBackendHealth(ctx context.Context, accountID string, result *evidence.ELBBackendHealthResult)
}

// ELBBackendHealthCollector 实现 aiapp.ELBBackendHealthPort：
// 云侧 ELB OpenAPI 读取 listener/pool/member 健康状态，再经 CMDB 补齐资源信息。
type ELBBackendHealthCollector struct {
	accounts    AccountResolver
	credentials AKSKResolver
	client      huawei.ELBBackendHealthClient
	access      aiapp.AccountAccessAuthorizer
	enricher    ELBBackendResourceEnricher
	timeout     time.Duration
	now         func() time.Time
}

func NewELBBackendHealthCollector(accounts AccountResolver, credentials AKSKResolver, client huawei.ELBBackendHealthClient, access aiapp.AccountAccessAuthorizer, enricher ELBBackendResourceEnricher, timeout time.Duration) *ELBBackendHealthCollector {
	if client == nil {
		client = huawei.NewELBBackendHealthClient()
	}
	if timeout <= 0 {
		timeout = defaultELBBackendHealthTimeout
	}
	return &ELBBackendHealthCollector{
		accounts: accounts, credentials: credentials, client: client, access: access, enricher: enricher,
		timeout: timeout, now: time.Now,
	}
}

var _ aiapp.ELBBackendHealthPort = (*ELBBackendHealthCollector)(nil)

func (c *ELBBackendHealthCollector) degraded(status, reason string, q aiapp.ELBBackendHealthQuery) *evidence.ELBBackendHealthResult {
	return &evidence.ELBBackendHealthResult{
		SchemaVersion: evidence.ELBBackendHealthSchemaV1, Status: status, Reason: reason,
		ResourceID: q.ResourceID, CloudResourceID: q.CloudResourceID, PoolID: q.PoolID,
		CollectedAt: time.Now().Unix(), Backends: []evidence.ELBBackendHealthMember{},
	}
}

func (c *ELBBackendHealthCollector) Collect(ctx context.Context, userID string, q aiapp.ELBBackendHealthQuery) (*evidence.ELBBackendHealthResult, error) {
	if c == nil || c.accounts == nil || c.credentials == nil || c.client == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "elb backend health collector is not configured")
	}
	q.AccountID = strings.TrimSpace(q.AccountID)
	q.Region = strings.TrimSpace(q.Region)
	q.ProjectID = strings.TrimSpace(q.ProjectID)
	q.CloudResourceID = strings.TrimSpace(q.CloudResourceID)
	q.PoolID = strings.TrimSpace(q.PoolID)
	if q.AccountID == "" {
		return c.degraded(aiapp.EvidenceStatusSkipped, "no_account", q), nil
	}
	if q.Region == "" {
		return c.degraded(aiapp.EvidenceStatusSkipped, "no_region", q), nil
	}
	if q.CloudResourceID == "" {
		return c.degraded(aiapp.EvidenceStatusSkipped, "no_load_balancer_id", q), nil
	}
	snapshot, err := c.accounts.ResolveAccount(ctx, q.AccountID)
	if err != nil {
		return c.degraded(aiapp.EvidenceStatusError, evidenceErrorReason(err, "resolve integration account failed"), q), nil
	}
	if snapshot == nil {
		return c.degraded(aiapp.EvidenceStatusError, "integration account not found", q), nil
	}
	if !strings.EqualFold(strings.TrimSpace(snapshot.AuthType), "ak_sk") {
		return c.degraded(aiapp.EvidenceStatusUnsupported, "elb backend health query requires ak_sk auth", q), nil
	}
	if c.access != nil && strings.TrimSpace(userID) != "" {
		ref := aiapp.AccountRef{AccountID: snapshot.AccountID, OwnerTeam: snapshot.OwnerTeam, Regions: append([]string(nil), snapshot.Regions...)}
		if err := c.access.Authorize(ctx, userID, ref); err != nil {
			return c.degraded(aiapp.EvidenceStatusPermissionDenied, "no access to integration account for elb backend health", q), nil
		}
	}
	if q.ProjectID == "" {
		cfg := obsapp.ParseSyncModeConfig(snapshot.ExtraConfig)
		q.ProjectID = strings.TrimSpace(cfg.ResolveProjectID(q.Region, strings.TrimSpace(snapshot.ProjectID)))
	}
	if q.ProjectID == "" {
		return c.degraded(aiapp.EvidenceStatusError, "project_id is required", q), nil
	}
	cred, err := c.credentials.ResolveAKSK(ctx, *snapshot)
	if err != nil {
		return c.degraded(aiapp.EvidenceStatusError, evidenceErrorReason(err, "resolve huawei credential failed"), q), nil
	}
	queryCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	backendSnapshot, err := c.client.FetchLoadBalancerBackends(queryCtx, cred, q.ProjectID, q.Region, q.CloudResourceID)
	if err != nil {
		status := aiapp.EvidenceStatusError
		if strings.Contains(strings.ToLower(err.Error()), "permission denied") || apperr.CodeOf(err) == apperr.CodePermissionDenied {
			status = aiapp.EvidenceStatusPermissionDenied
		}
		return c.degraded(status, evidenceErrorReason(err, "elb backend health query failed"), q), nil
	}
	if backendSnapshot == nil {
		return c.degraded(aiapp.EvidenceStatusError, "empty elb backend health result", q), nil
	}
	pool := selectELBPool(backendSnapshot.Pools, q.PoolID)
	if pool == nil {
		return c.degraded(aiapp.EvidenceStatusSkipped, "elb_pool_not_found", q), nil
	}
	listener := selectELBListener(backendSnapshot.Listeners, pool)
	now := time.Now()
	if c.now != nil {
		now = c.now()
	}
	out := &evidence.ELBBackendHealthResult{
		SchemaVersion: evidence.ELBBackendHealthSchemaV1, Status: aiapp.EvidenceStatusOK,
		CollectedAt: now.Unix(), ResourceID: q.ResourceID, CloudResourceID: q.CloudResourceID,
		PoolID: pool.ID, PoolName: pool.Name, PoolProtocol: pool.Protocol,
		PoolAlgorithm: pool.LBAlgorithm, PoolDescription: pool.Description,
		Backends: make([]evidence.ELBBackendHealthMember, 0, len(pool.Members)),
	}
	if listener != nil {
		out.ListenerID = listener.ID
		out.ListenerName = listener.Name
		out.ListenerProtocol = listener.Protocol
		out.ListenerPort = listener.ProtocolPort
		if clusterID, serviceID := parseELBListenerDescription(listener.Description); clusterID != "" || serviceID != "" {
			out.ClusterID, out.ServiceID = clusterID, serviceID
		}
	}
	if out.ClusterID == "" {
		if clusterID, serviceID := parseELBListenerDescription(pool.Description); clusterID != "" || serviceID != "" {
			out.ClusterID, out.ServiceID = clusterID, serviceID
		}
	}
	if ns := parseELBPoolNamespace(pool.Name); ns != "" {
		out.K8sNamespace = ns
	}
	for _, member := range pool.Members {
		item := evidence.ELBBackendHealthMember{
			MemberID: member.ID, Name: member.Name, Address: member.Address,
			ProtocolPort: member.ProtocolPort, InstanceID: member.InstanceID, MemberType: member.MemberType,
			OperatingStatus: member.OperatingStatus, ReasonCode: member.ReasonCode,
			ExpectedResponse: member.ExpectedResponse, HealthcheckResponse: member.HealthcheckResponse,
			ListenerID: member.ListenerID, UpdatedAt: member.UpdatedAt,
			Healthy: strings.EqualFold(strings.TrimSpace(member.OperatingStatus), "ONLINE"),
		}
		switch strings.ToUpper(strings.TrimSpace(member.OperatingStatus)) {
		case "ONLINE":
			out.HealthyCount++
		case "NO_MONITOR":
			out.NoMonitorCount++
		case "OFFLINE", "ERROR":
			out.UnhealthyCount++
		default:
			out.UnknownCount++
		}
		out.Backends = append(out.Backends, item)
	}
	if c.enricher != nil {
		c.enricher.EnrichELBBackendHealth(ctx, snapshot.AccountID, out)
	}
	return out, nil
}

func selectELBPool(pools []huawei.ELBBackendHealthPool, poolID string) *huawei.ELBBackendHealthPool {
	if len(pools) == 0 {
		return nil
	}
	if strings.TrimSpace(poolID) != "" {
		for i := range pools {
			if pools[i].ID == strings.TrimSpace(poolID) {
				return &pools[i]
			}
		}
		return nil
	}
	return &pools[0]
}

func selectELBListener(listeners []huawei.ELBBackendHealthListener, pool *huawei.ELBBackendHealthPool) *huawei.ELBBackendHealthListener {
	if pool == nil {
		return nil
	}
	for i := range listeners {
		if listeners[i].DefaultPoolID == pool.ID {
			return &listeners[i]
		}
		for _, id := range pool.ListenerIDs {
			if id == listeners[i].ID {
				return &listeners[i]
			}
		}
	}
	return nil
}

func parseELBListenerDescription(raw string) (clusterID, serviceID string) {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "{") {
		return "", ""
	}
	var payload struct {
		ClusterID string `json:"cluster_id"`
		ServiceID string `json:"service_id"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return "", ""
	}
	return strings.TrimSpace(payload.ClusterID), strings.TrimSpace(payload.ServiceID)
}

func parseELBPoolNamespace(poolName string) string {
	name := strings.TrimSpace(poolName)
	if !strings.HasPrefix(name, "k8s_") {
		return ""
	}
	parts := strings.Split(name, "_")
	if len(parts) < 3 || strings.TrimSpace(parts[1]) == "" {
		return ""
	}
	return strings.TrimSpace(parts[1])
}
