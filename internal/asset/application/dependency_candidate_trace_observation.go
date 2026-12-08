package application

import (
	"context"
	"net"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// ObservedTraceDependencyInput 是一条 trace 依赖证据观测（批次 X5b，
// adr-cmdb-trust-provenance 步骤 6/决策 1 T3）。
// 安全边界：ServerAddress 只在内存内做命中解析——不落日志/审计明文/证据摘要。
type ObservedTraceDependencyInput struct {
	AccountID     string
	ServiceName   string // span 服务名 → CMDB observability_service_names 精确解析
	DBSystem      string
	ServerAddress string // IP 字面量；hostname 形式 v1 不解析（契约登记边界）
	ServerPort    string
	EvidenceID    string
	ObservedAt    int64 // Unix 秒
}

// RecordObservedTraceDependency 把 trace span 观测转为 T3 源类型的依赖候选。
// 解析双端确定性：source 经 observability_service_names（显式验证层）精确解析应用资源；
// target 经 server.address IP 精确命中同账号私网 IP 一等字段（W9c 已就位）。
// 幂等/合并/手工边跳过语义与网络观测链一致（复用 upsertPostgresCandidate）。
func (s *DependencyCandidateService) RecordObservedTraceDependency(ctx context.Context, input ObservedTraceDependencyInput) (created bool, err error) {
	if s == nil || s.apps == nil || s.resources == nil || s.relations == nil || s.candidates == nil {
		return false, nil
	}
	serviceName := strings.TrimSpace(input.ServiceName)
	evidenceID := strings.TrimSpace(input.EvidenceID)
	serverIP := strings.TrimSpace(input.ServerAddress)
	if serviceName == "" || evidenceID == "" || serverIP == "" || strings.TrimSpace(input.AccountID) == "" {
		return false, nil
	}
	// 只接受 IP 字面量——hostname 形式的 server.address 无私网 IP 精确命中通道，
	// v1 跳过（契约登记；DNS 解析引入时-变性与额外外部依赖，不做）。
	if net.ParseIP(serverIP) == nil {
		return false, nil
	}
	source, err := s.resolveTraceDependencySource(ctx, serviceName)
	if err != nil {
		return false, wrapAssetError(err, "resolve trace dependency source failed")
	}
	if source == nil {
		return false, nil
	}
	target, ok, err := s.resolveTraceDependencyTarget(ctx, input.AccountID, serverIP)
	if err != nil {
		return false, wrapAssetError(err, "resolve trace dependency target failed")
	}
	if !ok || target.ID == source.ID {
		return false, nil
	}
	exists, err := s.manualDependencyExists(ctx, source.ID, target.ID)
	if err != nil {
		logger.From(ctx).Warn("check trace dependency manual edge failed", logger.String("target_resource_id", target.ID), logger.Error(err))
		return false, nil
	}
	if exists {
		return false, nil
	}
	observedAt := s.now().UTC()
	if input.ObservedAt > 0 {
		observedAt = time.Unix(input.ObservedAt, 0).UTC()
	}
	resolution := &dependencySourceResolution{
		resource: *source, sourceType: domain.DependencySourceTraceServerAddress, baseConfidence: domain.DependencyConfidenceHigh,
	}
	ref := domain.DependencyEvidenceRef{
		EvidenceID: evidenceID, EvidenceType: "traces", ObservedAt: input.ObservedAt,
	}
	return s.upsertPostgresCandidate(ctx, resolution, target.ID, ref, observedAt)
}

// resolveTraceDependencySource 按 service.name 精确命中应用 observability_service_names
// （显式验证层——未验证别名不参与），再按既有资源选择规则定位唯一源资源。
func (s *DependencyCandidateService) resolveTraceDependencySource(ctx context.Context, serviceName string) (*domain.Resource, error) {
	apps, err := s.apps.List(ctx)
	if err != nil {
		return nil, err
	}
	resourcesForApp := func(applicationID string) ([]domain.Resource, error) {
		return s.resources.ListByApplicationID(ctx, applicationID)
	}
	for _, app := range apps {
		if !isDependencyBusinessApplication(app) {
			continue
		}
		matched := false
		for _, name := range app.ObservabilityServiceNames {
			if name == serviceName {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		resource, err := selectPostgresDependencyResource(serviceName, app, resourcesForApp)
		if err != nil {
			return nil, err
		}
		// 命中即返回——同一 service.name 映射多应用属配置冲突，取首命中保守处理；
		// 多应用冲突的治理登记在 service identity 链，不在此放大。
		if resource != nil {
			return resource, nil
		}
		return nil, nil
	}
	return nil, nil
}

// resolveTraceDependencyTarget 按私网 IP 精确命中同账号云同步资源；不唯一/缺失/stale 跳过。
func (s *DependencyCandidateService) resolveTraceDependencyTarget(ctx context.Context, accountID, serverIP string) (*domain.Resource, bool, error) {
	rows, err := s.resources.ListByPrivateIP(ctx, strings.TrimSpace(accountID), "", serverIP)
	if err != nil {
		return nil, false, err
	}
	matches := make([]domain.Resource, 0, len(rows))
	for _, row := range rows {
		if row.SyncStatus == domain.SyncStatusStale {
			continue
		}
		matches = append(matches, row)
	}
	if len(matches) != 1 {
		return nil, false, nil
	}
	return &matches[0], true, nil
}
