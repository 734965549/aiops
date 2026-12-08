package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 进程发现（批次 X6，W10b 进程级指标，ops/ai-contract.md §10.25.1）。
// 发现只回答"有哪些进程被 agent 监控"——序列采集由 AI 编排层复用既有
// 指标证据链逐进程完成，账号数据权限与审计随既有链路生效。

// DiscoveredProcess 单个被 agent 监控的进程。
type DiscoveredProcess struct {
	Hash       string   // proc_<hash>_* 指标名内嵌 md5
	ProcessKey string   // origin_value 原样呈现；未反解时降级为 hash
	Resolved   bool     // hash 是否成功反解为 origin_value
	Aspects    []string // cpu/mem/file 中发现的方面
}

// ProcessDiscoveryResult 实例级进程发现结果。
type ProcessDiscoveryResult struct {
	InstanceID string
	Processes  []DiscoveredProcess
}

// processDiscoveryPort provider 进程发现能力端口（huawei adapter 结构化解）。
type processDiscoveryPort interface {
	DiscoverProcesses(ctx context.Context, pctx domain.ProviderContext, instanceID, region, projectID string) (*ProcessDiscoveryResult, error)
}

// DiscoverProcesses 发现 ECS 实例受 agent 监控的进程清单。
// 华为 AGT.ECS 专属能力：provider 不支持进程发现时返回 FailedPrecondition，
// 编排层按 unsupported 证据语义降级（非错误路径）。
func (s *QueryService) DiscoverProcesses(ctx context.Context, actor Actor, accountID, provider, instanceID, region, projectID string) (*ProcessDiscoveryResult, error) {
	accountID = strings.TrimSpace(accountID)
	instanceID = strings.TrimSpace(instanceID)
	if accountID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "account_id is required")
	}
	if instanceID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "instance_id is required")
	}
	pctx, entry, err := s.resolveEntry(ctx, accountID, provider, integdomain.CapabilityMetrics)
	if err != nil {
		return nil, err
	}
	port, ok := entry.(processDiscoveryPort)
	if !ok {
		return nil, apperr.Wrap(domain.ErrCapabilityUnsupported, apperr.CodeFailedPrecondition, "provider does not support process discovery")
	}
	result, err := port.DiscoverProcesses(ctx, pctx, instanceID, region, projectID)
	if err != nil {
		return nil, wrapProviderError(err, "process discovery failed")
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "observability_query",
		ResourceID:   instanceID,
		Action:       "process_discovery",
		UserID:       actor.UserID,
		Payload: map[string]any{
			"account_id": pctx.Account.AccountID, "provider": pctx.Account.Provider,
			"instance_id": instanceID, "process_count": len(result.Processes),
		},
	})
	return result, nil
}
