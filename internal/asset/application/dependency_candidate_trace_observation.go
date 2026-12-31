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
// adr-cmdb-trust-provenance 步骤 6/决策 1 T3；步骤 14.2 补充账号映射、命名空间/集群消歧、
// 协议数据库名与域名/代理标签解析）。
// 安全边界：ServerAddress 只在内存内做命中解析——不落日志/审计明文/证据摘要。
type ObservedTraceDependencyInput struct {
	AccountID     string // 扫描账号 ID（SigNoz）：仅作为证据归属坐标，不直接用于目标资源匹配
	ServiceName   string // span 服务名 → 绑定 / 别名 / 12.2 自动登记的工作负载资源精确解析
	DBSystem      string
	ServerAddress string // IP 字面量、host[:port] 或 hostname（内存内解析，不落库/日志）
	ServerPort    string
	DBName        string
	EvidenceID    string
	ObservedAt    int64 // Unix 秒（扫描轮次时间）
	// Namespace / ClusterName 来自 span 的 k8s 资源属性（步骤 14.2），用于同名工作负载消歧。
	Namespace   string
	ClusterName string
	// CloudAccountIDs 来自 SigNoz 账号 extra_config.cloud_account_ids（步骤 14.2 断点 2）：
	// 目标端只在映射的云账号内匹配；空表示全部云账号中唯一命中才采用。
	CloudAccountIDs []string
}

// RecordObservedTraceDependency 把 trace span 观测转为 T3 源类型的依赖候选。
// 解析双端确定性：source 经绑定/别名/精确名称唯一解析资源；target 经 server.address
// IP 精确命中私网 IP 一等字段或 RDS 内网域名/代理标签（步骤 14.2）。
// 幂等/合并/手工边跳过语义与网络观测链一致（复用 upsertPostgresCandidate）。
func (s *DependencyCandidateService) RecordObservedTraceDependency(ctx context.Context, input ObservedTraceDependencyInput) (created bool, err error) {
	if s == nil || s.apps == nil || s.resources == nil || s.relations == nil || s.candidates == nil {
		return false, nil
	}
	serviceName := strings.TrimSpace(input.ServiceName)
	evidenceID := strings.TrimSpace(input.EvidenceID)
	serverAddress := strings.TrimSpace(input.ServerAddress)
	if serviceName == "" || evidenceID == "" || serverAddress == "" || strings.TrimSpace(input.AccountID) == "" {
		return false, nil
	}
	source, err := s.resolveTraceDependencySource(ctx, serviceName, strings.TrimSpace(input.Namespace), strings.TrimSpace(input.ClusterName))
	if err != nil {
		return false, wrapAssetError(err, "resolve trace dependency source failed")
	}
	if source == nil {
		return false, nil
	}
	target, ok, err := s.resolveTraceDependencyTargetObserved(ctx, input)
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
	if dbName := strings.TrimSpace(input.DBName); dbName != "" {
		ref.DatabaseNames = []string{dbName}
	}
	return s.upsertPostgresCandidate(ctx, resolution, target.ID, ref, observedAt)
}

// resolveTraceDependencySource 解析源端资源（步骤 14.2）：
//  1. k8sattributes 锚定优先（机器观测绑定 service.name→工作负载，支持命名空间/集群提示过滤）；
//  2. 退回 observability_service_names 显式验证别名路径；
//  3. 新增精确名称回退：12.2 从 CCE 自动登记的 asset_resource 工作负载（source=cce_observation，
//     多同名工作负载时用 span 的 k8s.namespace.name / k8s.cluster.name 消歧，仍不唯一则跳过）。
func (s *DependencyCandidateService) resolveTraceDependencySource(ctx context.Context, serviceName, namespaceHint, clusterHint string) (*domain.Resource, error) {
	if resource, err := s.resolveTraceSourceByBindings(ctx, serviceName, namespaceHint, clusterHint); err != nil {
		return nil, err
	} else if resource != nil {
		return resource, nil
	}
	if resource, err := s.resolveTraceDependencySourceByAlias(ctx, serviceName); err != nil {
		return nil, err
	} else if resource != nil {
		return resource, nil
	}
	return s.resolveTraceSourceByName(ctx, serviceName, namespaceHint, clusterHint)
}

// traceBindingActiveWindow 是绑定的活跃窗口：超过窗口未见观测的绑定不参与锚定。
const traceBindingActiveWindow = 7 * 24 * time.Hour

// resolveTraceSourceByBindings 机器观测绑定锚定：service.name → 活跃绑定行 →
// 按 workload 名+命名空间在 CMDB 精确匹配活跃可依赖源资源；多工作负载命中同一资源
// 收敛为一份，命中不唯一或缺失返回 nil（退回别名路径，不按猜测放大）。
// 步骤 14.2：span 携带的 namespace / cluster 提示用于过滤同名服务跨命名空间/集群的绑定行。
func (s *DependencyCandidateService) resolveTraceSourceByBindings(ctx context.Context, serviceName, namespaceHint, clusterHint string) (*domain.Resource, error) {
	if s.bindings == nil {
		return nil, nil
	}
	bindings, err := s.bindings.ListByServiceName(ctx, serviceName, s.now().Add(-traceBindingActiveWindow))
	if err != nil {
		logger.From(ctx).Warn("list service workload bindings failed", logger.Error(err))
		return nil, nil
	}
	filtered := make([]domain.ServiceWorkloadBinding, 0, len(bindings))
	for _, binding := range bindings {
		if namespaceHint != "" && binding.Namespace != "" && binding.Namespace != namespaceHint {
			continue
		}
		if clusterHint != "" && binding.ClusterName != "" && binding.ClusterName != clusterHint {
			continue
		}
		filtered = append(filtered, binding)
	}
	bindings = filtered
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

// resolveTraceSourceByName 精确名称回退（步骤 14.2 断点 5）：12.2 起 CCE 工作负载已自动登记为
// asset_resource，按服务名精确匹配 active 可依赖源资源；同名多资源时用 span 的
// namespace / cluster 提示消歧，仍不唯一则返回 nil（不按名称猜测）。
func (s *DependencyCandidateService) resolveTraceSourceByName(ctx context.Context, serviceName, namespaceHint, clusterHint string) (*domain.Resource, error) {
	rows, err := s.resources.ListByExactNames(ctx, []string{serviceName})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	candidates := make([]domain.Resource, 0, len(rows))
	for _, row := range rows {
		if !isActiveDependencyResource(row) || !isDependencySourceResource(row) {
			continue
		}
		if namespaceHint != "" {
			rowNamespace := strings.TrimSpace(row.Namespace)
			if rowNamespace == "" {
				rowNamespace = strings.TrimSpace(row.Labels["namespace"])
			}
			if rowNamespace != "" && rowNamespace != namespaceHint {
				continue
			}
		}
		candidates = append(candidates, row)
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	if len(candidates) > 1 && clusterHint != "" {
		clusterIDs, clusterErr := s.traceClusterResourceIDs(ctx, clusterHint)
		if clusterErr != nil {
			return nil, clusterErr
		}
		if len(clusterIDs) > 0 {
			narrowed := make([]domain.Resource, 0, len(candidates))
			for _, row := range candidates {
				rowCluster := strings.TrimSpace(row.Labels["cluster_id"])
				rowClusterName := strings.TrimSpace(row.Labels["cluster_name"])
				if (rowCluster != "" && clusterIDs[rowCluster]) || (rowClusterName != "" && rowClusterName == clusterHint) {
					narrowed = append(narrowed, row)
				}
			}
			candidates = narrowed
		}
	}
	if len(candidates) != 1 {
		return nil, nil
	}
	out := candidates[0]
	return &out, nil
}

// traceClusterResourceIDs 把 k8s.cluster.name 解析为 CCE 集群云的 cloud_resource_id 集合
// （asset_resource 的云同步集群资源名与 labels.cluster_id 同源，可确定性对齐）。
func (s *DependencyCandidateService) traceClusterResourceIDs(ctx context.Context, clusterName string) (map[string]bool, error) {
	rows, err := s.resources.ListByExactNames(ctx, []string{clusterName})
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for _, row := range rows {
		if !strings.EqualFold(strings.TrimSpace(row.CloudResourceType), "cce") {
			continue
		}
		if row.SyncStatus == domain.SyncStatusStale {
			continue
		}
		if id := strings.TrimSpace(row.CloudResourceID); id != "" {
			ids[id] = true
		}
	}
	return ids, nil
}

// resolveTraceDependencyTargetObserved 解析目标端（步骤 14.2 断点 2/7）：
//   - 账号映射：CloudAccountIDs 非空时只在映射云账号内匹配；空时在全部云账号中唯一命中才采用；
//   - host:port 拆出 host；IP 字面量走私有 IP 精确匹配；hostname 先查资源 labels 的
//     内网域名/代理地址（private_dns_names/proxy_addresses/proxy_dns_names，步骤 14.2 断点 7），
//     再经扫描时 DNS 解析为 IP 走同一精确匹配通道；
//   - 所有来源命中收敛到唯一同一资源才采纳，任一未命中/命中多个/命中不同资源均保守跳过。
func (s *DependencyCandidateService) resolveTraceDependencyTargetObserved(ctx context.Context, input ObservedTraceDependencyInput) (*domain.Resource, bool, error) {
	host := traceServerHost(input.ServerAddress)
	if host == "" {
		return nil, false, nil
	}
	accountIDs := normalizeTraceCloudAccountIDs(input.CloudAccountIDs)
	// 1) hostname 域名标签匹配（RDS 内网域名 / 读写分离代理地址）。
	domainTarget, domainOK, err := s.resolveTraceTargetByDomainLabel(ctx, accountIDs, host)
	if err != nil {
		return nil, false, err
	}
	// 2) IP 字面量直接私网 IP 精确命中。
	if net.ParseIP(host) != nil {
		target, ok, err := s.resolveTraceTargetByIP(ctx, accountIDs, host)
		if err != nil {
			return nil, false, err
		}
		if domainOK && ok && domainTarget.ID != target.ID {
			return nil, false, nil
		}
		if ok {
			return target, true, nil
		}
		if domainOK {
			return domainTarget, true, nil
		}
		return nil, false, nil
	}
	// 3) hostname DNS 解析为 IP 后逐 IP 精确匹配（保留 P1-7 行为）。
	var dnsTarget *domain.Resource
	if s.hostResolver != nil {
		ips, resolveErr := s.hostResolver(ctx, host)
		if resolveErr != nil {
			logger.From(ctx).Warn("trace dependency host resolution failed", logger.Error(resolveErr))
		} else if len(ips) > 0 {
			valid := true
			var resolved *domain.Resource
			for _, ip := range ips {
				ip = strings.TrimSpace(ip)
				if net.ParseIP(ip) == nil {
					valid = false
					break
				}
				match, ok, matchErr := s.resolveTraceTargetByIP(ctx, accountIDs, ip)
				if matchErr != nil {
					return nil, false, matchErr
				}
				if !ok {
					valid = false
					break
				}
				if resolved == nil {
					resolved = match
				} else if resolved.ID != match.ID {
					valid = false
					break
				}
			}
			if valid {
				dnsTarget = resolved
			}
		}
	}
	if domainOK && dnsTarget != nil && domainTarget.ID != dnsTarget.ID {
		return nil, false, nil
	}
	if dnsTarget != nil {
		return dnsTarget, true, nil
	}
	if domainOK {
		return domainTarget, true, nil
	}
	return nil, false, nil
}

// traceServerHost 从 server.address 形式的地址中提取 host（去除 host:port 的端口部分）。
func traceServerHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if net.ParseIP(raw) != nil {
		return raw
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		return strings.TrimSpace(host)
	}
	return raw
}

func normalizeTraceCloudAccountIDs(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// tracePrivateIPAnyAccountLister 是可选仓储能力：跨账号按私网 IP 精确查询云同步资源
// （步骤 14.2：SigNoz 账号未配置 cloud_account_ids 时的“全部云账号唯一命中”通道）。
type tracePrivateIPAnyAccountLister interface {
	ListByPrivateIPAnyAccount(ctx context.Context, privateIP string) ([]domain.Resource, error)
}

// traceLabelTokenLister 是可选仓储能力：按逗号分隔 label 列表中的单个 token 精确查询 active 云同步资源。
type traceLabelTokenLister interface {
	ListActiveByCloudLabelToken(ctx context.Context, labelKey, token string) ([]domain.Resource, error)
}

// resolveTraceTargetByIP 在允许的云账号范围内按私网 IP 唯一解析目标资源。
func (s *DependencyCandidateService) resolveTraceTargetByIP(ctx context.Context, accountIDs []string, serverIP string) (*domain.Resource, bool, error) {
	if len(accountIDs) > 0 {
		matches := map[string]domain.Resource{}
		for _, accountID := range accountIDs {
			rows, err := s.resources.ListByPrivateIP(ctx, accountID, "", serverIP)
			if err != nil {
				return nil, false, err
			}
			for _, row := range rows {
				if row.SyncStatus == domain.SyncStatusStale {
					continue
				}
				matches[row.ID] = row
			}
		}
		if len(matches) != 1 {
			return nil, false, nil
		}
		for _, row := range matches {
			out := row
			return &out, true, nil
		}
		return nil, false, nil
	}
	// 全部云账号唯一命中：需要仓储支持跨账号私网 IP 查询；未实现时退回不匹配（保守）。
	lister, ok := s.resources.(tracePrivateIPAnyAccountLister)
	if !ok {
		return nil, false, nil
	}
	rows, err := lister.ListByPrivateIPAnyAccount(ctx, serverIP)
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
	out := matches[0]
	return &out, true, nil
}

// resolveTraceTargetByDomainLabel 按 RDS 内网域名/代理地址标签唯一解析目标（步骤 14.2 断点 7）。
// 标签值为逗号分隔列表，逐 token 精确匹配；命中多个不同资源时保守跳过。
func (s *DependencyCandidateService) resolveTraceTargetByDomainLabel(ctx context.Context, accountIDs []string, host string) (*domain.Resource, bool, error) {
	if net.ParseIP(host) != nil {
		return nil, false, nil
	}
	lister, ok := s.resources.(traceLabelTokenLister)
	if !ok {
		return nil, false, nil
	}
	lowerHost := strings.ToLower(strings.TrimSpace(host))
	allowed := map[string]bool{}
	for _, id := range accountIDs {
		allowed[id] = true
	}
	matches := map[string]domain.Resource{}
	for _, labelKey := range []string{"private_dns_names", "proxy_addresses", "proxy_dns_names"} {
		rows, err := lister.ListActiveByCloudLabelToken(ctx, labelKey, lowerHost)
		if err != nil {
			return nil, false, err
		}
		for _, row := range rows {
			if row.SyncStatus == domain.SyncStatusStale {
				continue
			}
			if len(allowed) > 0 && !allowed[row.IntegrationAccountID] {
				continue
			}
			matches[row.ID] = row
		}
	}
	if len(matches) != 1 {
		return nil, false, nil
	}
	for _, row := range matches {
		out := row
		return &out, true, nil
	}
	return nil, false, nil
}

// resolveHostIPs 默认 hostname 解析：net.DefaultResolver，3s 超时——扫描内逐条 span
// 解析必须有时耗硬顶，避免 DNS 卡死拖垮扫描轮。
func resolveHostIPs(ctx context.Context, host string) ([]string, error) {
	resolveCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return net.DefaultResolver.LookupHost(resolveCtx, host)
}
