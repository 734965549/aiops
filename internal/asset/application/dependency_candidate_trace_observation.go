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
	ServerAddress string // IP 字面量或 hostname（P1-7 起 hostname 经扫描时 DNS 解析为 IP 后走同一精确匹配通道）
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
	source, err := s.resolveTraceDependencySource(ctx, serviceName)
	if err != nil {
		return false, wrapAssetError(err, "resolve trace dependency source failed")
	}
	if source == nil {
		return false, nil
	}
	target, ok, err := s.resolveTraceDependencyTargetObserved(ctx, input.AccountID, serverIP)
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

// resolveTraceDependencySource 解析源端资源（P1-7：k8sattributes 锚定优先）：
// 先按机器观测绑定 service.name→工作负载（k8sattributes 处理器产物，独立证据通道），
// 命中唯一活跃资源即返回；未命中时退回 observability_service_names 显式验证别名路径。
func (s *DependencyCandidateService) resolveTraceDependencySource(ctx context.Context, serviceName string) (*domain.Resource, error) {
	if resource, err := s.resolveTraceSourceByBindings(ctx, serviceName); err != nil {
		return nil, err
	} else if resource != nil {
		return resource, nil
	}
	return s.resolveTraceDependencySourceByAlias(ctx, serviceName)
}

// traceBindingActiveWindow 是绑定的活跃窗口：超过窗口未见观测的绑定不参与锚定。
const traceBindingActiveWindow = 7 * 24 * time.Hour

// resolveTraceSourceByBindings 机器观测绑定锚定：service.name → 活跃绑定行 →
// 按 workload 名+命名空间在 CMDB 精确匹配活跃可依赖源资源；多工作负载命中同一资源
// 收敛为一份，命中不唯一或缺失返回 nil（退回别名路径，不按猜测放大）。
func (s *DependencyCandidateService) resolveTraceSourceByBindings(ctx context.Context, serviceName string) (*domain.Resource, error) {
	if s.bindings == nil {
		return nil, nil
	}
	bindings, err := s.bindings.ListByServiceName(ctx, serviceName, s.now().Add(-traceBindingActiveWindow))
	if err != nil {
		logger.From(ctx).Warn("list service workload bindings failed", logger.Error(err))
		return nil, nil
	}
	if len(bindings) == 0 {
		return nil, nil
	}
	names := map[string]bool{}
	for _, binding := range bindings {
		if name := strings.TrimSpace(binding.WorkloadName); name != "" {
			names[name] = true
		}
	}
	lookup := make([]string, 0, len(names))
	for name := range names {
		lookup = append(lookup, name)
	}
	resources, err := s.resources.ListByExactNames(ctx, lookup)
	if err != nil {
		return nil, err
	}
	matched := map[string]domain.Resource{}
	for _, binding := range bindings {
		for _, row := range resources {
			if row.Name != strings.TrimSpace(binding.WorkloadName) {
				continue
			}
			if ns := strings.TrimSpace(binding.Namespace); ns != "" && strings.TrimSpace(row.Namespace) != ns {
				continue
			}
			if !isActiveDependencyResource(row) || !isDependencySourceResource(row) {
				continue
			}
			matched[row.ID] = row
		}
	}
	if len(matched) != 1 {
		return nil, nil
	}
	for _, row := range matched {
		out := row
		return &out, nil
	}
	return nil, nil
}

// resolveTraceDependencySourceByAlias 按 service.name 精确命中应用 observability_service_names
// （显式验证层——未验证别名不参与），再按既有资源选择规则定位唯一源资源。
func (s *DependencyCandidateService) resolveTraceDependencySourceByAlias(ctx context.Context, serviceName string) (*domain.Resource, error) {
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

// resolveTraceDependencyTargetObserved 解析目标端（P1-7 RDS 域名解析）：
// IP 字面量直接走私网 IP 精确命中；hostname 先经扫描时 DNS 解析为 IP 集合，
// 再逐 IP 精确命中——所有解析出的 IP 命中同一资源才采纳（解析时点收敛，
// 任一 IP 未命中/命中他资源均保守跳过，不按猜测放大）。
// DNS 只在扫描内存阶段使用；时-变性以扫描时点解析+人工确认门槛兜住。
func (s *DependencyCandidateService) resolveTraceDependencyTargetObserved(ctx context.Context, accountID, serverAddress string) (*domain.Resource, bool, error) {
	if net.ParseIP(serverAddress) != nil {
		return s.resolveTraceDependencyTarget(ctx, accountID, serverAddress)
	}
	if s.hostResolver == nil {
		return nil, false, nil
	}
	ips, err := s.hostResolver(ctx, serverAddress)
	if err != nil || len(ips) == 0 {
		if err != nil {
			logger.From(ctx).Warn("trace dependency host resolution failed", logger.Error(err))
		}
		return nil, false, nil
	}
	var target *domain.Resource
	for _, ip := range ips {
		if net.ParseIP(strings.TrimSpace(ip)) == nil {
			return nil, false, nil
		}
		match, ok, err := s.resolveTraceDependencyTarget(ctx, accountID, strings.TrimSpace(ip))
		if err != nil {
			return nil, false, err
		}
		if !ok {
			return nil, false, nil
		}
		if target == nil {
			target = match
			continue
		}
		if target.ID != match.ID {
			return nil, false, nil
		}
	}
	if target == nil {
		return nil, false, nil
	}
	return target, true, nil
}

// resolveHostIPs 默认 hostname 解析：net.DefaultResolver，3s 超时——扫描内逐条 span
// 解析必须有时耗硬顶，避免 DNS 卡死拖垮扫描轮。
func resolveHostIPs(ctx context.Context, host string) ([]string, error) {
	resolveCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return net.DefaultResolver.LookupHost(resolveCtx, host)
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
