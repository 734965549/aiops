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

// GapProbeSigNozPort 探测 SigNoz 后端 k8sattributes 资源属性存在性。
type GapProbeSigNozPort interface {
	// ProbeK8sAttributes 返回窗口内观测总数与具备 k8s 工作负载属性的观测数。
	ProbeK8sAttributes(ctx context.Context, window time.Duration) (observed int, bindable int, err error)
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
//（采集器实现约定空 user 跳过用户态账号授权——探测是平台系统动作，语义与端口一致）。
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
	// 各状态行都保留语义码：聚合视图按码分组、按 status 区分计数，
	// ok 行计入 targets_total 但不计入 gap/error/unknown。
	if err := s.repo.Upsert(ctx, row); err != nil {
		summary.UpsertErr++
		logger.From(ctx).Warn("gap probe result upsert failed",
			logger.String("probe_type", probeType), logger.String("target_key", targetKey), logger.Error(err))
		return
	}
	summary.Upserted++
}

// probeSigNoz 探测 k8sattributes 属性存在性。口径：
//   - bindable>0 → ok（反证明确：属性真实出现在观测里）；
//   - observed>0 且 bindable==0 → gap（有服务观测但全部缺 k8s 属性）；
//   - observed==0 → unknown（窗口无观测无法判定，不伪装成无缺口）；
//   - 扫描失败 → error。
//
// 已知限界：scanner 对单账号/单数据源失败按既有语义降级跳过（只记日志），探测无法区分
// "扫描失败"与"确实无数据"——该情形下结果落 unknown 而非 ok，完整性方向正确。
func (s *GapProbeService) probeSigNoz(ctx context.Context, summary *GapProbeRunSummary) {
	if s.signoz == nil {
		return
	}
	const targetKey = "signoz:default"
	observed, bindable, err := s.signoz.ProbeK8sAttributes(ctx, s.signozWindow)
	detail := map[string]interface{}{"observed": observed, "bindable": bindable, "window_seconds": int(s.signozWindow.Seconds())}
	switch {
	case err != nil:
		detail["error"] = "scan failed"
		s.record(ctx, summary, domain.GapProbeTypeSigNozK8sAttributes, targetKey, domain.GapProbeStatusError, evidence.GapSigNozK8sAttributesAbsent, detail)
	case bindable > 0:
		s.record(ctx, summary, domain.GapProbeTypeSigNozK8sAttributes, targetKey, domain.GapProbeStatusOK, evidence.GapSigNozK8sAttributesAbsent, detail)
	case observed > 0:
		s.record(ctx, summary, domain.GapProbeTypeSigNozK8sAttributes, targetKey, domain.GapProbeStatusGap, evidence.GapSigNozK8sAttributesAbsent, detail)
	default:
		s.record(ctx, summary, domain.GapProbeTypeSigNozK8sAttributes, targetKey, domain.GapProbeStatusUnknown, evidence.GapSigNozK8sAttributesAbsent, detail)
	}
}

func (s *GapProbeService) probeCCE(ctx context.Context, summary *GapProbeRunSummary) {
	if s.cce == nil {
		return
	}
	clusters, err := s.cce.ListClusters(ctx)
	if err != nil {
		s.record(ctx, summary, domain.GapProbeTypeCCERBACPods, "cce:enumeration", domain.GapProbeStatusError, evidence.GapCCERBACDenied, map[string]interface{}{"error": "list clusters failed"})
		return
	}
	for _, cluster := range clusters {
		targetKey := "cce:" + cluster.AccountID + "/" + cluster.ClusterResourceID
		forbidden, probeErr := s.cce.ProbePodsReadonly(ctx, cluster)
		detail := map[string]interface{}{"region": cluster.Region, "cloud_cluster_id_present": cluster.CloudClusterID != ""}
		switch {
		case probeErr != nil && forbidden:
			s.record(ctx, summary, domain.GapProbeTypeCCERBACPods, targetKey, domain.GapProbeStatusGap, evidence.GapCCERBACDenied, detail)
		case probeErr != nil:
			detail["error"] = "pods readonly probe failed"
			s.record(ctx, summary, domain.GapProbeTypeCCERBACPods, targetKey, domain.GapProbeStatusError, evidence.GapCCERBACDenied, detail)
		default:
			s.record(ctx, summary, domain.GapProbeTypeCCERBACPods, targetKey, domain.GapProbeStatusOK, evidence.GapCCERBACDenied, detail)
		}
	}
}

func (s *GapProbeService) probeLTS(ctx context.Context, summary *GapProbeRunSummary) {
	if s.lts == nil {
		return
	}
	targets, err := s.lts.ListLTSConfigStates(ctx)
	if err != nil {
		s.record(ctx, summary, domain.GapProbeTypeLTSConfig, "lts:enumeration", domain.GapProbeStatusError, evidence.GapLTSNotConfigured, map[string]interface{}{"error": "list accounts failed"})
		return
	}
	for _, target := range targets {
		targetKey := "lts:" + target.AccountID
		if target.Configured {
			s.record(ctx, summary, domain.GapProbeTypeLTSConfig, targetKey, domain.GapProbeStatusOK, evidence.GapLTSNotConfigured, nil)
		} else {
			s.record(ctx, summary, domain.GapProbeTypeLTSConfig, targetKey, domain.GapProbeStatusGap, evidence.GapLTSNotConfigured, nil)
		}
	}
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
		s.record(ctx, summary, domain.GapProbeTypeRDSParameters, "rds:enumeration", domain.GapProbeStatusError, evidence.GapRDSLogDisconnectionsOff, map[string]interface{}{"error": "list instances failed"})
		return
	}
	for _, instance := range instances {
		s.probeRDSInstance(ctx, summary, instance)
	}
}

func (s *GapProbeService) probeRDSInstance(ctx context.Context, summary *GapProbeRunSummary, instance GapProbeRDSInstance) {
	targetKey := "rds:" + instance.AccountID + "/" + instance.InstanceID
	result, err := s.rdsParams.Query(ctx, "", RDSParametersQuery{
		AccountID: instance.AccountID, Region: instance.Region, InstanceID: instance.InstanceID,
		Names: []string{"log_disconnections"},
	})
	if err != nil {
		s.record(ctx, summary, domain.GapProbeTypeRDSParameters, targetKey, domain.GapProbeStatusError, evidence.GapRDSLogDisconnectionsOff, map[string]interface{}{"error": "parameters query transport failed"})
		return
	}
	if result == nil {
		s.record(ctx, summary, domain.GapProbeTypeRDSParameters, targetKey, domain.GapProbeStatusError, evidence.GapRDSLogDisconnectionsOff, map[string]interface{}{"error": "parameters query empty result"})
		return
	}
	detail := map[string]interface{}{"query_status": result.Status}
	if result.Status != EvidenceStatusOK {
		detail["reason"] = result.Reason
		s.record(ctx, summary, domain.GapProbeTypeRDSParameters, targetKey, domain.GapProbeStatusError, evidence.GapRDSLogDisconnectionsOff, detail)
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
