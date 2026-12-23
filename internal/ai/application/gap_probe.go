package application

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

// 证据缺口周期探测（证据完备性 P2-1，design §9 闭环 C 探测）。
//
// 设计要点：
//   - 不等告警发生才发现缺口：四个探测项复用既有只读数据面，结果按 (probe_type, target_key) upsert 保界；
//   - 探测失败以 status=error 如实记录，证据不足以 unknown 表达——两者都不伪装成"无缺口"；
//   - 只有明确观测到反证才报 ok（如 k8s 工作负载属性真实出现在观测中）；
//   - 全部只读：不发任何写请求，凭据只经既有 credential 解析链路，不进 detail/日志。

// GapProbeSigNozScan k8sattributes 探测扫描结果（批次 G6 细化）：
// 观测计数之外携带扫描完整性——扫描降级跳过语义下，下游必须能区分
// "扫描失败/覆盖不全"与"确实无数据"，否则缺口判定会把未知外溢为 gap。
type GapProbeSigNozScan struct {
	Observed         int // 窗口内观测总数
	Bindable         int // 具备 k8s 工作负载属性的观测数
	AccountsTotal    int // 启用中的 SigNoz 账号数
	AccountsResolved int // 端点解析成功的账号数
	SourcesTotal     int // 数据源级扫描次数
	SourcesFailed    int // 数据源级失败次数
	WindowSeconds    int // 实际生效的扫描窗口（0 表示沿用探测请求窗口）
}

// ScanBroken 报告扫描完全不可用（没有任何一个扫描位置成功）：
// 账号存在但端点全部解析失败，或数据源级扫描全部失败。
func (s GapProbeSigNozScan) ScanBroken() bool {
	if s.AccountsTotal == 0 {
		return false
	}
	if s.AccountsResolved == 0 {
		return true
	}
	return s.SourcesTotal > 0 && s.SourcesFailed == s.SourcesTotal
}

// ScanPartial 报告扫描覆盖不全（部分账号/数据源失败但未全灭）。
func (s GapProbeSigNozScan) ScanPartial() bool {
	if s.ScanBroken() {
		return false
	}
	return s.AccountsResolved < s.AccountsTotal || s.SourcesFailed > 0
}

// GapProbeSigNozPort 探测 SigNoz 后端 k8sattributes 资源属性存在性。
type GapProbeSigNozPort interface {
	// ProbeK8sAttributes 返回窗口内观测与扫描完整性统计。
	ProbeK8sAttributes(ctx context.Context, window time.Duration) (GapProbeSigNozScan, error)
}

// GapProbeCCECluster 是一个待探测的 CCE 集群目标。
type GapProbeCCECluster struct {
	AccountID         string
	Region            string
	ClusterResourceID string
	CloudClusterID    string
}

// GapProbeCCEPort 探测 CCE 集群 pods 只读可达性。
type GapProbeCCEPort interface {
	ListClusters(ctx context.Context) ([]GapProbeCCECluster, error)
	// ProbePodsReadonly 探测单集群 pods 只读；forbidden=true 表示集群级 RBAC 拒绝（含签名被拒）。
	ProbePodsReadonly(ctx context.Context, cluster GapProbeCCECluster) (forbidden bool, err error)
}

// GapProbeLTSTarget 是一个华为 ak_sk 账号的 LTS 配置状态（不携带凭据/明文配置）。
type GapProbeLTSTarget struct {
	AccountID  string
	Configured bool
}

// GapProbeLTSPort 枚举华为 ak_sk 账号的 LTS 配置完整性。
type GapProbeLTSPort interface {
	ListLTSConfigStates(ctx context.Context) ([]GapProbeLTSTarget, error)
}

// GapProbeRDSInstance 是一个 CMDB 登记的 RDS 实例探测目标。
type GapProbeRDSInstance struct {
	AccountID  string
	Region     string
	InstanceID string
}

// GapProbeRDSInstanceSource 枚举 RDS 实例探测目标。
type GapProbeRDSInstanceSource interface {
	ListRDSInstances(ctx context.Context) ([]GapProbeRDSInstance, error)
}

// GapProbeRunSummary 汇总一轮探测。
type GapProbeRunSummary struct {
	Targets   int
	OK        int
	Gap       int
	Unknown   int
	Error     int
	Upserted  int
	UpsertErr int
}

// GapProbeService 探测编排：逐项目标隔离——单目标失败不影响其余目标。
type GapProbeService struct {
	repo         domain.GapProbeResultRepository
	signoz       GapProbeSigNozPort
	cce          GapProbeCCEPort
	lts          GapProbeLTSPort
	rdsParams    RDSParametersPort
	rdsInstances GapProbeRDSInstanceSource
	signozWindow time.Duration
	now          func() time.Time
}

func NewGapProbeService(repo domain.GapProbeResultRepository) *GapProbeService {
	return &GapProbeService{repo: repo, signozWindow: time.Hour, now: time.Now}
}

func (s *GapProbeService) SetSigNoz(port GapProbeSigNozPort) {
	if s != nil {
		s.signoz = port
	}
}

func (s *GapProbeService) SetCCE(port GapProbeCCEPort) {
	if s != nil {
		s.cce = port
	}
}

func (s *GapProbeService) SetLTS(port GapProbeLTSPort) {
	if s != nil {
		s.lts = port
	}
}

// SetRDS 注入参数查询端口与实例枚举源；RDSParametersPort 以空 userID 系统上下文调用
// （采集器实现约定空 user 跳过用户态账号授权——探测是平台系统动作，语义与端口一致）。
func (s *GapProbeService) SetRDS(port RDSParametersPort, instances GapProbeRDSInstanceSource) {
	if s != nil {
		s.rdsParams = port
		s.rdsInstances = instances
	}
}

// RunOnce 执行一轮全部探测项。仓储不可用时直接返回（探测不产生假数据）。
func (s *GapProbeService) RunOnce(ctx context.Context) GapProbeRunSummary {
	summary := GapProbeRunSummary{}
	if s == nil || s.repo == nil {
		return summary
	}
	s.probeSigNoz(ctx, &summary)
	s.probeCCE(ctx, &summary)
	s.probeLTS(ctx, &summary)
	s.probeRDS(ctx, &summary)
	return summary
}

func (s *GapProbeService) record(ctx context.Context, summary *GapProbeRunSummary, probeType, targetKey, status, gapCode string, detail map[string]interface{}) {
	summary.Targets++
	switch status {
	case domain.GapProbeStatusOK:
		summary.OK++
	case domain.GapProbeStatusGap:
		summary.Gap++
	case domain.GapProbeStatusUnknown:
		summary.Unknown++
	case domain.GapProbeStatusError:
		summary.Error++
	}
	var raw json.RawMessage
	if len(detail) > 0 {
		if encoded, err := json.Marshal(detail); err == nil {
			raw = encoded
		}
	}
	row := &domain.GapProbeResult{
		ProbeResultID: uuid.NewString(),
		ProbeType:     probeType, TargetKey: targetKey,
		Status: status, GapCode: gapCode,
		Detail: raw, ProbedAt: s.now().UTC(),
	}
	// ok/gap/unknown 行保留语义 gap_code（聚合按码分组、按 status 区分计数）；
	// error 行统一归入 collector_failed，避免把瞬时限流/网络故障误呈现为该数据源的缺口反证。
	if err := s.repo.Upsert(ctx, row); err != nil {
		summary.UpsertErr++
		logger.From(ctx).Warn("gap probe result upsert failed",
			logger.String("probe_type", probeType), logger.String("target_key", targetKey), logger.Error(err))
		return
	}
	summary.Upserted++
}

// probeSigNoz 探测 k8sattributes 属性存在性。口径（批次 G6 细化）：
//   - 扫描完全不可用（账号全部解析失败或数据源全部失败）→ error，不得以 unknown 掩饰基础设施故障；
//   - bindable>0 → ok（反证明确：属性真实出现在观测里，不受部分扫描失败影响）；
//   - observed>0 且 bindable==0 且扫描完整 → gap（全覆盖下确实无属性，结论性缺口）；
//   - observed>0 且 bindable==0 但扫描覆盖不全 → unknown（未扫到的部分可能持有 bindable，
//     缺口判定不得把覆盖缺口外溢为数据源缺口）；
//   - observed==0 → unknown（窗口无观测无法判定，不伪装成无缺口）；
//   - 扫描调用本身失败 → error。
func (s *GapProbeService) probeSigNoz(ctx context.Context, summary *GapProbeRunSummary) {
	if s.signoz == nil {
		return
	}
	const targetKey = "signoz:default"
	scan, err := s.signoz.ProbeK8sAttributes(ctx, s.signozWindow)
	windowSeconds := scan.WindowSeconds
	if windowSeconds <= 0 {
		windowSeconds = int(s.signozWindow.Seconds())
	}
	detail := map[string]interface{}{
		"observed": scan.Observed, "bindable": scan.Bindable, "window_seconds": windowSeconds,
		"accounts_total": scan.AccountsTotal, "accounts_resolved": scan.AccountsResolved,
		"sources_total": scan.SourcesTotal, "sources_failed": scan.SourcesFailed,
	}
	switch {
	case err != nil:
		detail["error"] = gapProbeErrorDetail(err)
		s.record(ctx, summary, domain.GapProbeTypeSigNozK8sAttributes, targetKey, domain.GapProbeStatusError, evidence.GapCollectorFailed, detail)
	case scan.ScanBroken():
		detail["error"] = "all scan positions failed"
		s.record(ctx, summary, domain.GapProbeTypeSigNozK8sAttributes, targetKey, domain.GapProbeStatusError, evidence.GapCollectorFailed, detail)
	case scan.Bindable > 0:
		s.record(ctx, summary, domain.GapProbeTypeSigNozK8sAttributes, targetKey, domain.GapProbeStatusOK, evidence.GapSigNozK8sAttributesAbsent, detail)
	case scan.Observed > 0 && !scan.ScanPartial():
		s.record(ctx, summary, domain.GapProbeTypeSigNozK8sAttributes, targetKey, domain.GapProbeStatusGap, evidence.GapSigNozK8sAttributesAbsent, detail)
	default:
		if scan.ScanPartial() {
			detail["partial_scan"] = true
		}
		s.record(ctx, summary, domain.GapProbeTypeSigNozK8sAttributes, targetKey, domain.GapProbeStatusUnknown, evidence.GapSigNozK8sAttributesAbsent, detail)
	}
}

func (s *GapProbeService) probeCCE(ctx context.Context, summary *GapProbeRunSummary) {
	if s.cce == nil {
		return
	}
	clusters, err := s.cce.ListClusters(ctx)
	if err != nil {
		s.record(ctx, summary, domain.GapProbeTypeCCERBACPods, "cce:enumeration", domain.GapProbeStatusError, evidence.GapCollectorFailed, map[string]interface{}{"error": gapProbeErrorDetail(err)})
		return
	}
	keep := make([]string, 0, len(clusters))
	for _, cluster := range clusters {
		targetKey := "cce:" + cluster.AccountID + "/" + cluster.ClusterResourceID
		keep = append(keep, targetKey)
		forbidden, probeErr := s.cce.ProbePodsReadonly(ctx, cluster)
		detail := map[string]interface{}{"region": cluster.Region, "cloud_cluster_id_present": cluster.CloudClusterID != ""}
		switch {
		case probeErr != nil && forbidden:
			detail["error"] = gapProbeErrorDetail(probeErr)
			s.record(ctx, summary, domain.GapProbeTypeCCERBACPods, targetKey, domain.GapProbeStatusGap, evidence.GapCCERBACDenied, detail)
		case probeErr != nil:
			detail["error"] = gapProbeErrorDetail(probeErr)
			s.record(ctx, summary, domain.GapProbeTypeCCERBACPods, targetKey, domain.GapProbeStatusError, evidence.GapCollectorFailed, detail)
		default:
			s.record(ctx, summary, domain.GapProbeTypeCCERBACPods, targetKey, domain.GapProbeStatusOK, evidence.GapCCERBACDenied, detail)
		}
	}
	s.pruneProbeTargets(ctx, domain.GapProbeTypeCCERBACPods, keep)
}

func (s *GapProbeService) probeLTS(ctx context.Context, summary *GapProbeRunSummary) {
	if s.lts == nil {
		return
	}
	targets, err := s.lts.ListLTSConfigStates(ctx)
	if err != nil {
		s.record(ctx, summary, domain.GapProbeTypeLTSConfig, "lts:enumeration", domain.GapProbeStatusError, evidence.GapCollectorFailed, map[string]interface{}{"error": gapProbeErrorDetail(err)})
		return
	}
	keep := make([]string, 0, len(targets))
	for _, target := range targets {
		targetKey := "lts:" + target.AccountID
		keep = append(keep, targetKey)
		if target.Configured {
			s.record(ctx, summary, domain.GapProbeTypeLTSConfig, targetKey, domain.GapProbeStatusOK, evidence.GapLTSNotConfigured, nil)
		} else {
			s.record(ctx, summary, domain.GapProbeTypeLTSConfig, targetKey, domain.GapProbeStatusGap, evidence.GapLTSNotConfigured, nil)
		}
	}
	s.pruneProbeTargets(ctx, domain.GapProbeTypeLTSConfig, keep)
}

// probeRDS 探测 RDS 关键参数当前值。口径（design §10 E10 的代码侧通道）：
//   - log_disconnections 命中且为 off/false 类值 → gap rds_log_disconnections_off；
//   - 命中且为 on → ok；
//   - 参数缺席（missing_names 含之，可能非 postgres 引擎）→ unknown 如实表达，不臆造引擎判定；
//   - 查询失败/降级 → error。
func (s *GapProbeService) probeRDS(ctx context.Context, summary *GapProbeRunSummary) {
	if s.rdsParams == nil || s.rdsInstances == nil {
		return
	}
	instances, err := s.rdsInstances.ListRDSInstances(ctx)
	if err != nil {
		s.record(ctx, summary, domain.GapProbeTypeRDSParameters, "rds:enumeration", domain.GapProbeStatusError, evidence.GapCollectorFailed, map[string]interface{}{"error": gapProbeErrorDetail(err)})
		return
	}
	keep := make([]string, 0, len(instances))
	for _, instance := range instances {
		keep = append(keep, gapProbeRDSTargetKey(instance))
		s.probeRDSInstance(ctx, summary, instance)
	}
	s.pruneProbeTargets(ctx, domain.GapProbeTypeRDSParameters, keep)
}

func gapProbeRDSTargetKey(instance GapProbeRDSInstance) string {
	return "rds:" + instance.AccountID + "/" + instance.InstanceID
}

func (s *GapProbeService) probeRDSInstance(ctx context.Context, summary *GapProbeRunSummary, instance GapProbeRDSInstance) {
	targetKey := gapProbeRDSTargetKey(instance)
	result, err := s.rdsParams.Query(ctx, "", RDSParametersQuery{
		AccountID: instance.AccountID, Region: instance.Region, InstanceID: instance.InstanceID,
		Names: []string{"log_disconnections"},
	})
	if err != nil {
		s.record(ctx, summary, domain.GapProbeTypeRDSParameters, targetKey, domain.GapProbeStatusError, evidence.GapCollectorFailed, map[string]interface{}{"error": gapProbeErrorDetail(err)})
		return
	}
	if result == nil {
		s.record(ctx, summary, domain.GapProbeTypeRDSParameters, targetKey, domain.GapProbeStatusError, evidence.GapCollectorFailed, map[string]interface{}{"error": "parameters query empty result"})
		return
	}
	detail := map[string]interface{}{"query_status": result.Status}
	if result.Status != EvidenceStatusOK {
		detail["reason"] = result.Reason
		s.record(ctx, summary, domain.GapProbeTypeRDSParameters, targetKey, domain.GapProbeStatusError, evidence.GapCollectorFailed, detail)
		return
	}
	for _, missing := range result.MissingNames {
		if strings.EqualFold(strings.TrimSpace(missing), "log_disconnections") {
			detail["missing_names"] = result.MissingNames
			s.record(ctx, summary, domain.GapProbeTypeRDSParameters, targetKey, domain.GapProbeStatusUnknown, evidence.GapRDSLogDisconnectionsOff, detail)
			return
		}
	}
	value := ""
	for _, param := range result.Parameters {
		if strings.EqualFold(strings.TrimSpace(param.Name), "log_disconnections") {
			value = strings.ToLower(strings.TrimSpace(param.Value))
			break
		}
	}
	detail["log_disconnections"] = value
	switch value {
	case "on", "true", "1", "yes":
		s.record(ctx, summary, domain.GapProbeTypeRDSParameters, targetKey, domain.GapProbeStatusOK, evidence.GapRDSLogDisconnectionsOff, detail)
	case "":
		s.record(ctx, summary, domain.GapProbeTypeRDSParameters, targetKey, domain.GapProbeStatusUnknown, evidence.GapRDSLogDisconnectionsOff, detail)
	default:
		s.record(ctx, summary, domain.GapProbeTypeRDSParameters, targetKey, domain.GapProbeStatusGap, evidence.GapRDSLogDisconnectionsOff, detail)
	}
}

// pruneProbeTargets 清理本轮枚举之外的历史探测行（如 RDS 引擎口径收窄为 PostgreSQL 后移除 MySQL 目标）。
// 清理失败只记 WARN，不阻断本轮探测结果写入。
func (s *GapProbeService) pruneProbeTargets(ctx context.Context, probeType string, keepTargetKeys []string) {
	if s == nil || s.repo == nil {
		return
	}
	if err := s.repo.DeleteExcept(ctx, probeType, keepTargetKeys); err != nil {
		logger.From(ctx).Warn("gap probe stale target cleanup failed",
			logger.String("probe_type", probeType), logger.Error(err))
	}
}

const gapProbeErrorDetailMaxRunes = 240

// gapProbeErrorDetail 保留真实错误原因（截断到有界长度）写入 probe detail，避免 429 等瞬态原因被固定文案掩盖。
func gapProbeErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	runes := []rune(msg)
	if len(runes) > gapProbeErrorDetailMaxRunes {
		msg = string(runes[:gapProbeErrorDetailMaxRunes]) + "..."
	}
	return msg
}
