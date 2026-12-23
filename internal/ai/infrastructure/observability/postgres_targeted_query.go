package observability

import (
	"context"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	huawei "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

var _ aiapp.PostgresTargetedQueryPort = (*PostgresCollector)(nil)

// P1-5 定点补查（design §7.2）：与全量确定性链采集同一账号解析、
// 数据范围授权、凭据解析与降级语义，但只执行工具语义所需的最小数据面拉取。

// rdsTargetedAccess 承载共享前导产物：status 非空表示应按 status/reason 降级。
type rdsTargetedAccess struct {
	cred     huawei.AKSKCredential
	snapshot *obsdomain.AccountSnapshot
	query    aiapp.PostgresEvidenceQuery
	queryCtx context.Context
	cancel   context.CancelFunc
	status   string
	reason   string
}

// prepareRDSAccess 是 Collect 与定点补查共享的前导：
// 查询规范化与校验、集成账号解析、ak_sk 检查、数据范围授权、project_id 解析、
// 凭据解析与超时上下文。降级路径不返回 error——与 Collect 一致，
// 由调用方按各自证据类型构造降级结果（fail-closed 语义保持一致）。
func (c *PostgresCollector) prepareRDSAccess(ctx context.Context, userID string, q aiapp.PostgresEvidenceQuery) (*rdsTargetedAccess, error) {
	if c == nil || c.accounts == nil || c.credentials == nil || c.history == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "postgres evidence collector is not configured")
	}
	access := &rdsTargetedAccess{}
	q = normalizePostgresEvidenceQuery(q, c.effectiveHistoryRowLimit())
	access.query = q
	if reason := validatePostgresEvidenceQuery(q); reason != "" {
		access.status = aiapp.EvidenceStatusSkipped
		access.reason = reason
		return access, nil
	}
	snapshot, err := c.accounts.ResolveAccount(ctx, q.AccountID)
	if err != nil {
		access.status = aiapp.EvidenceStatusError
		access.reason = evidenceErrorReason(err, "resolve integration account failed")
		return access, nil
	}
	if snapshot == nil {
		access.status = aiapp.EvidenceStatusError
		access.reason = "integration account not found"
		return access, nil
	}
	access.snapshot = snapshot
	if snapshot.AuthType != "ak_sk" {
		access.status = aiapp.EvidenceStatusUnsupported
		access.reason = "rds history session analysis requires ak_sk auth"
		return access, nil
	}
	if c.accountAccess != nil && strings.TrimSpace(userID) != "" {
		ref := aiapp.AccountRef{AccountID: snapshot.AccountID, OwnerTeam: snapshot.OwnerTeam, Regions: append([]string(nil), snapshot.Regions...)}
		if err := c.accountAccess.Authorize(ctx, userID, ref); err != nil {
			access.status = aiapp.EvidenceStatusPermissionDenied
			access.reason = "no access to integration account for postgres evidence"
			return access, nil
		}
	}
	q.ProjectID = resolvePostgresProjectID(snapshot, q)
	if q.ProjectID == "" {
		access.status = aiapp.EvidenceStatusError
		access.reason = "project_id is required"
		return access, nil
	}
	cred, err := c.credentials.ResolveAKSK(ctx, *snapshot)
	if err != nil {
		access.status = aiapp.EvidenceStatusError
		access.reason = evidenceErrorReason(err, "resolve huawei credential failed")
		return access, nil
	}
	access.cred = cred
	access.query = q
	access.queryCtx, access.cancel = context.WithTimeout(ctx, c.timeout)
	return access, nil
}

// CollectSessionActivity 实现 aiapp.PostgresTargetedQueryPort：
// 只拉取会话/等待事件/Top SQL，跳过 db 日志与检索子链。
func (c *PostgresCollector) CollectSessionActivity(ctx context.Context, userID string, q aiapp.PostgresEvidenceQuery) (*aiapp.PostgresEvidenceResult, error) {
	return c.collectWithScope(ctx, userID, q, true)
}

// CollectDBLogsTargeted 实现 aiapp.PostgresTargetedQueryPort：
// 在调用方给定的窄窗口内重查慢日志/错误日志（postgres.db_log.query）。
func (c *PostgresCollector) CollectDBLogsTargeted(ctx context.Context, userID string, q aiapp.PostgresEvidenceQuery) (*aiapp.PostgresDBLogEvidenceResult, error) {
	access, err := c.prepareRDSAccess(ctx, userID, q)
	if err != nil {
		return nil, err
	}
	if access.status != "" {
		return &aiapp.PostgresDBLogEvidenceResult{
			Status: access.status, Reason: access.reason,
			ProjectID: access.query.ProjectID, ResourceID: access.query.ResourceID, InstanceID: access.query.InstanceID,
			WindowStart: access.query.From, WindowEnd: access.query.To, CollectedAt: time.Now().Unix(),
			CollectionSource: "rds_slow_error_log_api",
		}, nil
	}
	defer access.cancel()
	return c.collectDBLogs(access.queryCtx, access.cred, access.snapshot.Provider, access.snapshot.ExtraConfig, access.query), nil
}

// ResolveSessionWorkloads 实现 aiapp.PostgresTargetedQueryPort：
// 重拉会话历史，在内存中为指定 pid 提取完整客户端 IP 并完成工作负载匹配。
// 完整 IP 只活在本次调用内存；证据只携带已脱敏的 /24 网段与解析结论。
func (c *PostgresCollector) ResolveSessionWorkloads(ctx context.Context, userID string, q aiapp.PostgresEvidenceQuery, pids []int32) (*aiapp.WorkloadResolutionEvidenceResult, error) {
	degraded := func(status, reason string) *aiapp.WorkloadResolutionEvidenceResult {
		return &aiapp.WorkloadResolutionEvidenceResult{
			Status: status, Reason: reason,
			SchemaVersion: aiapp.WorkloadResolutionEvidenceSchemaV1, CollectionSource: "cmdb_cluster_network+pod_ip_inventory",
		}
	}
	access, err := c.prepareRDSAccess(ctx, userID, q)
	if err != nil {
		return nil, err
	}
	if access.status != "" {
		return degraded(access.status, access.reason), nil
	}
	defer access.cancel()
	if c.workloads == nil {
		return degraded(aiapp.EvidenceStatusSkipped, "workload resolver is not configured"), nil
	}
	if len(pids) == 0 {
		return degraded(aiapp.EvidenceStatusSkipped, "no pids requested"), nil
	}
	raw, _, err := fetchHistoryPages(access.queryCtx, access.query.Limit, func(offset, limit int32) ([]rdsmodel.Session, int32, error) {
		return c.history.ListSessions(access.queryCtx, access.cred, access.query.ProjectID, access.query.Region, access.query.InstanceID, access.query.From*1000, access.query.To*1000, offset, limit)
	})
	if err != nil && len(raw) == 0 {
		return degraded(postgresStatusForError(err), evidenceErrorReason(err, "rds history session query failed")), nil
	}
	timezoneCtx, timezoneCancel := context.WithTimeout(access.queryCtx, postgresTimezoneLookupTimeout(c.timeout))
	sampleLoc, _, _ := resolvePostgresSampleTimeLocation(timezoneCtx, c.history, access.cred, access.query.ProjectID, access.query.Region, access.query.InstanceID)
	timezoneCancel()
	mapped := make([]aiapp.PostgresSession, 0, len(raw))
	for _, item := range raw {
		mapped = append(mapped, mapPostgresSession(item, sampleLoc))
	}
	clients := buildTargetedWorkloadClients(raw, mapped, pids)
	if len(clients) == 0 {
		return degraded(aiapp.EvidenceStatusSkipped, "no client addresses for requested pids in refresh window"), nil
	}
	resolveCtx, cancel := context.WithTimeout(ctx, workloadResolveTimeout)
	defer cancel()
	result, err := c.workloads.ResolveWorkloads(resolveCtx, userID, aiapp.WorkloadResolveQuery{AccountID: access.query.AccountID, Region: access.query.Region, Clients: clients})
	if err != nil || result == nil {
		logger.From(ctx).Warn("targeted workload resolution failed", logger.String("account_id", access.query.AccountID), logger.Error(err))
		return degraded(aiapp.EvidenceStatusError, "workload resolution failed"), nil
	}
	result.Provider = access.snapshot.Provider
	result.WindowStart = access.query.From
	result.WindowEnd = access.query.To
	result.CollectedAt = time.Now().Unix()
	return result, nil
}

// buildTargetedWorkloadClients 为显式指定的 pid 构建待解析来源（workload.resolve）。
// 与 buildWorkloadClients 的诊断优先级取舍不同：定点解析严格按请求 pid 集合，
// 数量上限沿用 workloadResolveMaxPIDs 控制外部清单刷新成本。
func buildTargetedWorkloadClients(raw []rdsmodel.Session, mapped []aiapp.PostgresSession, pids []int32) []aiapp.WorkloadResolveClient {
	if len(raw) == 0 || len(raw) != len(mapped) {
		return nil
	}
	wanted := map[int32]bool{}
	for _, pid := range pids {
		wanted[pid] = true
	}
	ips := map[int32]string{}
	for i, row := range raw {
		pid := mapped[i].SessionID
		if !wanted[pid] {
			continue
		}
		if _, exists := ips[pid]; exists {
			continue
		}
		if ip := strings.TrimSpace(stringValue(row.ClientIpAddress)); ip != "" {
			ips[pid] = ip
		}
	}
	if len(ips) == 0 {
		return nil
	}
	filtered := make([]aiapp.PostgresSession, 0, len(wanted))
	for _, row := range mapped {
		if wanted[row.SessionID] {
			filtered = append(filtered, row)
		}
	}
	matchedLifecycles, _ := evidence.BuildPostgresSessionLifecycles(filtered, nil)
	clients := make([]aiapp.WorkloadResolveClient, 0, len(matchedLifecycles))
	for _, lifecycle := range matchedLifecycles {
		if len(clients) >= workloadResolveMaxPIDs {
			break
		}
		ip, ok := ips[lifecycle.SessionID]
		if !ok {
			continue
		}
		clients = append(clients, aiapp.WorkloadResolveClient{
			PID: lifecycle.SessionID, IP: ip, ClientNetwork: lifecycle.FirstSample.ClientAddress,
			AtUnix: lifecycleAnchorUnix(lifecycle), AppName: strings.TrimSpace(lifecycle.FirstSample.AppName),
		})
	}
	return clients
}
