package application

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// 证据缺口聚合视图（证据完备性 P2-1，design §9 闭环 C 汇总）。
//
// 汇总口径：扫描窗口内 ai_analysis_output.coverage（JSONB）的缺口项，按缺口码聚合；
// 合并 ai_gap_probe_result 的周期探测最新状态。只读查询不写审计（与 dashboard 读口径一致）。
// 扫描行数硬顶默认 2000：超限如实标注 truncated=true，不做全表无界扫描。
// v1 不做团队数据范围过滤——权限 app:ai:evidence-gaps:read 仅授予 admin（全平台治理视图语义）。

// errEvidenceGapUnknownCode 表示请求的缺口码不在登记闭集内。
var errEvidenceGapUnknownCode = errors.New("unknown evidence gap code")

// EvidenceGapUnknownCodeError 暴露给 handler 做 400 映射。
func EvidenceGapUnknownCodeError(err error) bool {
	return errors.Is(err, errEvidenceGapUnknownCode)
}

// AnalysisOutputCoverageRow 是一次分析输出的覆盖度扫描行。
type AnalysisOutputCoverageRow struct {
	OutputID  string
	AlertID   string
	RunType   string
	Coverage  json.RawMessage
	CreatedAt time.Time
}

// CoverageScanPort 覆盖度扫描端口；实现按 created_at DESC 截断到 limit。
type CoverageScanPort interface {
	ScanCoverageRows(ctx context.Context, since time.Time, limit int) ([]AnalysisOutputCoverageRow, error)
}

// CoverageGapDetailPort 明细分页端口（SQL JSONB 提取，DB 侧分页）。
type CoverageGapDetailPort interface {
	ListGapOccurrences(ctx context.Context, gapCode string, since time.Time, limit, offset int) ([]EvidenceGapOccurrence, int64, error)
}

// EvidenceGapOccurrence 是一条缺口明细（一次诊断输出中的一个覆盖度缺口项）。
type EvidenceGapOccurrence struct {
	OutputID   string    `json:"output_id"`
	AlertID    string    `json:"alert_id"`
	RunType    string    `json:"run_type"`
	Evidence   string    `json:"evidence"`
	ItemStatus string    `json:"item_status"`
	Reason     string    `json:"reason,omitempty"`
	OccurredAt time.Time `json:"occurred_at"`
}

// EvidenceGapProbeTarget 是周期探测的单个目标最新状态（明细抽屉展示 probe-only 缺口的目标清单）。
// target_key 是机器标识（rds:{account}/{instance} 等）；display_name/account_name/region/resource_id
// 由 ProbeTargetMetadataResolver 解析为人类可读目标信息，解析不到时前端回退展示 target_key。
type EvidenceGapProbeTarget struct {
	TargetKey   string          `json:"target_key"`
	ProbeType   string          `json:"probe_type"`
	Status      string          `json:"status"`
	Detail      json.RawMessage `json:"detail,omitempty"`
	ProbedAt    time.Time       `json:"probed_at"`
	DisplayName string          `json:"display_name,omitempty"`
	AccountName string          `json:"account_name,omitempty"`
	Region      string          `json:"region,omitempty"`
	ResourceID  string          `json:"resource_id,omitempty"`
}

// ProbeTargetMetadata 是探测目标的人类可读元数据（CMDB 资源名/云资源 ID 与集成账号名）。
type ProbeTargetMetadata struct {
	DisplayName string
	AccountName string
	Region      string
	ResourceID  string
}

// ProbeTargetMetadataResolver 跨上下文解析探测目标可读信息（装配层按账号/CMDB 资源实现）；
// 解析失败按空元数据降级，不阻断明细返回。
type ProbeTargetMetadataResolver interface {
	ResolveProbeTargets(ctx context.Context, targets []EvidenceGapProbeTarget) map[string]ProbeTargetMetadata
}

// EvidenceGapSampleAlert 是缺口影响的告警样例。
type EvidenceGapSampleAlert struct {
	AlertID    string    `json:"alert_id"`
	OccurredAt time.Time `json:"occurred_at"`
}

// EvidenceGapProbeAggregate 是一个缺口码在周期探测中的合并状态。
type EvidenceGapProbeAggregate struct {
	TargetsTotal   int       `json:"targets_total"`
	TargetsGap     int       `json:"targets_gap"`
	TargetsError   int       `json:"targets_error"`
	TargetsUnknown int       `json:"targets_unknown"`
	LatestProbedAt time.Time `json:"latest_probed_at,omitempty"`
	SampleTargets  []string  `json:"sample_targets,omitempty"`
	ProbeType      string    `json:"probe_type,omitempty"`
}

// EvidenceGapSummaryItem 是一个缺口码的窗口聚合。
type EvidenceGapSummaryItem struct {
	GapCode          string                     `json:"gap_code"`
	AlertCount       int                        `json:"alert_count"`
	OccurrenceCount  int                        `json:"occurrence_count"`
	EvidenceItems    []string                   `json:"evidence_items"`
	SampleAlerts     []EvidenceGapSampleAlert   `json:"sample_alerts,omitempty"`
	LatestOccurrence *time.Time                 `json:"latest_occurrence,omitempty"`
	Remediation      evidence.GapRemediation    `json:"remediation"`
	Probe            *EvidenceGapProbeAggregate `json:"probe,omitempty"`
}

// EvidenceGapSummary 是聚合视图顶层响应。
type EvidenceGapSummary struct {
	WindowHours int                      `json:"window_hours"`
	Truncated   bool                     `json:"truncated"`
	ScannedRows int                      `json:"scanned_rows"`
	Items       []EvidenceGapSummaryItem `json:"items"`
	GeneratedAt time.Time                `json:"generated_at"`
}

// EvidenceGapService 聚合服务。
type EvidenceGapService struct {
	scanner        CoverageScanPort
	details        CoverageGapDetailPort
	probes         domain.GapProbeResultRepository
	targetMetadata ProbeTargetMetadataResolver
	scanLimit      int
	now            func() time.Time
}

func NewEvidenceGapService(scanner CoverageScanPort, details CoverageGapDetailPort, probes domain.GapProbeResultRepository) *EvidenceGapService {
	return &EvidenceGapService{scanner: scanner, details: details, probes: probes, scanLimit: 2000, now: time.Now}
}

// SetProbeTargetMetadataResolver 注入探测目标可读信息解析器（装配层提供；未注入时明细仅含 target_key）。
func (s *EvidenceGapService) SetProbeTargetMetadataResolver(resolver ProbeTargetMetadataResolver) {
	if s != nil {
		s.targetMetadata = resolver
	}
}

// coverageScanItem/coverageScanPayload 只解析聚合所需字段，忽略其余。
type coverageScanItem struct {
	Evidence string `json:"evidence"`
	Status   string `json:"status"`
	Reason   string `json:"reason"`
	GapCode  string `json:"gap_code"`
}

type coverageScanPayload struct {
	Items []coverageScanItem `json:"items"`
}

const evidenceGapMaxSamples = 5

// Summary 聚合窗口内缺口码分布并合并探测状态。
func (s *EvidenceGapService) Summary(ctx context.Context, windowHours int) (*EvidenceGapSummary, error) {
	out := &EvidenceGapSummary{
		WindowHours: windowHours,
		Items:       []EvidenceGapSummaryItem{},
		GeneratedAt: s.now().UTC(),
	}
	if s == nil || s.scanner == nil {
		return out, nil
	}
	if windowHours <= 0 || windowHours > 24*90 {
		windowHours = 168
		out.WindowHours = windowHours
	}
	since := s.now().Add(-time.Duration(windowHours) * time.Hour)
	rows, err := s.scanner.ScanCoverageRows(ctx, since, s.scanLimit+1)
	if err != nil {
		return nil, err
	}
	if len(rows) > s.scanLimit {
		out.Truncated = true
		rows = rows[:s.scanLimit]
	}
	out.ScannedRows = len(rows)

	type agg struct {
		alerts      map[string]time.Time
		occurrences int
		evidence    map[string]bool
		latest      time.Time
	}
	byCode := map[string]*agg{}
	for _, row := range rows {
		if len(row.Coverage) == 0 {
			continue
		}
		var payload coverageScanPayload
		if err := json.Unmarshal(row.Coverage, &payload); err != nil || len(payload.Items) == 0 {
			continue
		}
		// 同一行同一码只计一次 occurrence；evidence 分布仍逐项累计。
		seen := map[string]bool{}
		for _, item := range payload.Items {
			code := strings.TrimSpace(item.GapCode)
			if code == "" {
				continue
			}
			a := byCode[code]
			if a == nil {
				a = &agg{alerts: map[string]time.Time{}, evidence: map[string]bool{}}
				byCode[code] = a
			}
			if item.Evidence != "" {
				a.evidence[item.Evidence] = true
			}
			if seen[code] {
				continue
			}
			seen[code] = true
			a.occurrences++
			if row.AlertID != "" {
				if t, ok := a.alerts[row.AlertID]; !ok || row.CreatedAt.After(t) {
					a.alerts[row.AlertID] = row.CreatedAt
				}
			}
			if row.CreatedAt.After(a.latest) {
				a.latest = row.CreatedAt
			}
		}
	}

	probeAggs := s.probeAggregates(ctx)

	codes := make([]string, 0, len(byCode))
	for code := range byCode {
		codes = append(codes, code)
	}
	// 探测发现 gap/error/unknown 的码即使窗口内无诊断缺口也进入视图（闭环 C：不等告警发生才发现）；
	// 全部目标 ok 且窗口内无缺口出现的健康码不作为缺口条目展示。
	for code := range probeAggs {
		if byCode[code] == nil {
			codes = append(codes, code)
			byCode[code] = &agg{alerts: map[string]time.Time{}, evidence: map[string]bool{}}
		}
	}
	sort.Strings(codes)

	for _, code := range codes {
		a := byCode[code]
		pa := probeAggs[code]
		if a.occurrences == 0 && pa != nil && pa.TargetsGap == 0 && pa.TargetsError == 0 && pa.TargetsUnknown == 0 {
			continue
		}
		item := EvidenceGapSummaryItem{
			GapCode:         code,
			AlertCount:      len(a.alerts),
			OccurrenceCount: a.occurrences,
			EvidenceItems:   sortedKeys(a.evidence),
		}
		if !a.latest.IsZero() {
			latest := a.latest
			item.LatestOccurrence = &latest
		}
		item.SampleAlerts = sampleAlerts(a.alerts, evidenceGapMaxSamples)
		if r, ok := evidence.RemediationForGap(code); ok {
			item.Remediation = r
		} else {
			item.Remediation = evidence.GapRemediation{GapCode: code, Action: "（闭集外缺口码：未登记整改映射）", Category: "platform", Priority: "p3", Owner: "platform_ops"}
		}
		if pa != nil {
			item.Probe = pa
		}
		out.Items = append(out.Items, item)
	}
	// 排序：p1 优先，同级按影响告警数降序，再按码字典序（确定性）。
	sort.SliceStable(out.Items, func(i, j int) bool {
		pi, pj := out.Items[i].Remediation.Priority, out.Items[j].Remediation.Priority
		if pi != pj {
			return pi < pj
		}
		if out.Items[i].AlertCount != out.Items[j].AlertCount {
			return out.Items[i].AlertCount > out.Items[j].AlertCount
		}
		return out.Items[i].GapCode < out.Items[j].GapCode
	})
	return out, nil
}

// probeAggregates 按缺口码合并探测最新状态；仓储不可用时返回空（聚合视图不因此失败）。
func (s *EvidenceGapService) probeAggregates(ctx context.Context) map[string]*EvidenceGapProbeAggregate {
	out := map[string]*EvidenceGapProbeAggregate{}
	if s.probes == nil {
		return out
	}
	rows, err := s.probes.ListLatest(ctx)
	if err != nil {
		return out
	}
	for _, row := range rows {
		code := strings.TrimSpace(row.GapCode)
		if code == "" {
			// ok 目标不带缺口码不进入按码聚合；error/unknown 行由探测实现保证带语义码。
			continue
		}
		a := out[code]
		if a == nil {
			a = &EvidenceGapProbeAggregate{ProbeType: row.ProbeType}
			out[code] = a
		}
		a.TargetsTotal++
		switch row.Status {
		case domain.GapProbeStatusGap:
			a.TargetsGap++
			if len(a.SampleTargets) < evidenceGapMaxSamples {
				a.SampleTargets = append(a.SampleTargets, row.TargetKey)
			}
		case domain.GapProbeStatusError:
			a.TargetsError++
		case domain.GapProbeStatusUnknown:
			a.TargetsUnknown++
		}
		if row.ProbedAt.After(a.LatestProbedAt) {
			a.LatestProbedAt = row.ProbedAt
		}
	}
	return out
}

// ProbeTargets 返回指定缺口码的周期探测目标最新状态（按缺口/探测失败/未知/正常、target_key 排序）。
// probe-only 缺口（窗口内无诊断覆盖度出现次数）由此在明细抽屉展示目标明细。
func (s *EvidenceGapService) ProbeTargets(ctx context.Context, gapCode string) ([]EvidenceGapProbeTarget, error) {
	code := strings.TrimSpace(gapCode)
	if code == "" || !evidence.IsKnownGapCode(code) {
		return nil, errEvidenceGapUnknownCode
	}
	out := []EvidenceGapProbeTarget{}
	if s == nil || s.probes == nil {
		return out, nil
	}
	rows, err := s.probes.ListLatest(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if strings.TrimSpace(row.GapCode) != code {
			continue
		}
		out = append(out, EvidenceGapProbeTarget{
			TargetKey: row.TargetKey,
			ProbeType: row.ProbeType,
			Status:    row.Status,
			Detail:    row.Detail,
			ProbedAt:  row.ProbedAt,
		})
	}
	statusOrder := map[string]int{
		domain.GapProbeStatusGap: 0, domain.GapProbeStatusError: 1,
		domain.GapProbeStatusUnknown: 2, domain.GapProbeStatusOK: 3,
	}
	sort.SliceStable(out, func(i, j int) bool {
		if statusOrder[out[i].Status] != statusOrder[out[j].Status] {
			return statusOrder[out[i].Status] < statusOrder[out[j].Status]
		}
		return out[i].TargetKey < out[j].TargetKey
	})
	if s.targetMetadata != nil {
		metadata := s.targetMetadata.ResolveProbeTargets(ctx, out)
		for i := range out {
			if meta, ok := metadata[out[i].TargetKey]; ok {
				out[i].DisplayName = meta.DisplayName
				out[i].AccountName = meta.AccountName
				out[i].Region = meta.Region
				out[i].ResourceID = meta.ResourceID
			}
		}
	}
	return out, nil
}

// Details 明细分页（DB 侧分页，不经扫描上限）。
func (s *EvidenceGapService) Details(ctx context.Context, gapCode string, windowHours, limit, offset int) ([]EvidenceGapOccurrence, int64, error) {
	if s == nil || s.details == nil {
		return nil, 0, nil
	}
	code := strings.TrimSpace(gapCode)
	if code == "" || !evidence.IsKnownGapCode(code) {
		return nil, 0, errEvidenceGapUnknownCode
	}
	if windowHours <= 0 || windowHours > 24*90 {
		windowHours = 168
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	since := s.now().Add(-time.Duration(windowHours) * time.Hour)
	return s.details.ListGapOccurrences(ctx, code, since, limit, offset)
}

func sortedKeys(in map[string]bool) []string {
	out := make([]string, 0, len(in))
	for k := range in {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sampleAlerts(alerts map[string]time.Time, max int) []EvidenceGapSampleAlert {
	type kv struct {
		id string
		t  time.Time
	}
	list := make([]kv, 0, len(alerts))
	for id, t := range alerts {
		list = append(list, kv{id, t})
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].t.Equal(list[j].t) {
			return list[i].t.After(list[j].t)
		}
		return list[i].id < list[j].id
	})
	out := make([]EvidenceGapSampleAlert, 0, max)
	for i, pair := range list {
		if i >= max {
			break
		}
		out = append(out, EvidenceGapSampleAlert{AlertID: pair.id, OccurredAt: pair.t})
	}
	return out
}
