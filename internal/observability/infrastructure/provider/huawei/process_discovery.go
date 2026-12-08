package huawei

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 进程发现闭环（批次 X6，W10b，ops/ai-contract.md §10.25.1）：
// 凭证解析 → ListMetrics 发现 proc_<hash>_* 指标族 → ListAgentDimensionInfo 反解 hash。
// 只发现不取数——逐进程序列由编排层复用既有指标证据链采集，
// 证据持久化/审计/账号数据权限校验随既有链路免费获得。

// ProcessMetricsDiscoveryClient 进程发现客户端接口（生产实现 *CESProcessMetricsClient）。
type ProcessMetricsDiscoveryClient interface {
	DiscoverProcessMetrics(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string) ([]ProcessMetricDiscovery, error)
	ResolveProcessIdentities(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string, hashes []string) (map[string]ProcessIdentity, error)
}

// WithProcessMetricsDiscovery 注入进程发现客户端，主要用于测试。
func (a *Adapter) WithProcessMetricsDiscovery(client ProcessMetricsDiscoveryClient) *Adapter {
	if client != nil {
		a.processDiscovery = client
	}
	return a
}

// DiscoverProcesses 发现 ECS 实例的进程清单（hash + 原样 origin_value + 可用方面）。
// 语义边界（诚实登记）：
//   - 仅 AKSK 认证；agency 与 fake 不支持；
//   - 无 agent/未配置进程监控返回空清单非错误；
//   - origin_value 原样呈现不解析（格式未文档化）；
//   - 16 进程上限陷阱不在此层表达——由证据编排层写入证据限制语义。
func (a *Adapter) DiscoverProcesses(ctx context.Context, pctx domain.ProviderContext, instanceID, region, projectID string) (*obsapp.ProcessDiscoveryResult, error) {
	if a == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei adapter is not configured")
	}
	instanceID = strings.TrimSpace(instanceID)
	region = strings.TrimSpace(region)
	if instanceID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "instance_id is required")
	}
	if region == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "region is required")
	}
	authType := integdomain.AuthType(strings.TrimSpace(pctx.Account.AuthType))
	if authType != integdomain.AuthAKSK {
		return nil, apperr.Wrap(domain.ErrCapabilityUnsupported, apperr.CodeFailedPrecondition, "process discovery requires huawei ak/sk auth")
	}
	if a.credentials == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei credential provider is not configured")
	}
	client := a.processDiscovery
	if client == nil {
		client = NewCESProcessMetricsClient()
	}
	cfg := obsapp.ParseSyncModeConfig(pctx.Account.ExtraConfig)
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		projectID = cfg.ResolveProjectID(region, strings.TrimSpace(pctx.Account.ProjectID))
	}
	if projectID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "project_id is required")
	}
	cred, err := a.credentials.ResolveAKSK(ctx, pctx.Account)
	if err != nil {
		return nil, err
	}
	discoveries, err := client.DiscoverProcessMetrics(ctx, cred, projectID, region, instanceID)
	if err != nil {
		return nil, err
	}
	result := &obsapp.ProcessDiscoveryResult{
		InstanceID: instanceID,
		Processes:  []obsapp.DiscoveredProcess{},
	}
	if len(discoveries) == 0 {
		return result, nil
	}
	hashes := make([]string, 0, len(discoveries))
	for _, d := range discoveries {
		hashes = append(hashes, d.Hash)
	}
	// hash 反解失败不阻断——未反解的进程以 hash 本身作为标识降级呈现
	//（agent 维度索引时滞是文档承认的行为，不应放大为整体失败）。
	identities, err := client.ResolveProcessIdentities(ctx, cred, projectID, region, instanceID, hashes)
	if err != nil {
		identities = map[string]ProcessIdentity{}
	}
	for _, d := range discoveries {
		proc := obsapp.DiscoveredProcess{
			Hash:    d.Hash,
			Aspects: append([]string(nil), d.Aspects...),
		}
		if identity, ok := identities[d.Hash]; ok {
			proc.ProcessKey = identity.OriginValue
			proc.Resolved = true
		} else {
			proc.ProcessKey = d.Hash
		}
		result.Processes = append(result.Processes, proc)
	}
	return result, nil
}
