package application

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/734965549/aiops/pkg/logger"
)

// 进程级证据采集（批次 X6，W10b，ops/ai-contract.md §10.25.1）。
// 配置门控默认关闭。语义边界（诚实登记）：
//   - 仅 ECS + 华为 AGT.ECS agent 已配置进程监控时可用；
//   - agent 只采集用户最先配置的 16 个进程——阴性证据不代表无高负载进程；
//   - origin_value 原样呈现（格式未文档化，不解析）；未反解进程降级为 hash 标识；
//   - RDS 进程级证据永久不可得（托管实例无 agent），不在此链路尝试。

// ProcessMetricsSemanticCap agent 端进程监控数量上限（官方文档）——
// 写入证据限制语义，阴性证据不得被解读为"无高负载进程"。
const ProcessMetricsSemanticCap = 16

// EvidencePurposeProcessMetrics 是进程级 CES 指标证据的用途标注；
// 信封 Type 保持 metrics，Purpose 用于覆盖度/缺失证据语义。
const EvidencePurposeProcessMetrics = "process_metrics"

// processMetricsTopN 单实例采集的进程数上限（发现结果已按 hash 字典序稳定排序，控制模型输入预算与回放确定性）。
const processMetricsTopN = 5

// ProcessDiscoveryEvidencePort 进程发现证据端口，由 observability 适配。
// 失败语义与 MetricEvidencePort 一致：业务失败以 Result.Status 表达。
type ProcessDiscoveryEvidencePort interface {
	DiscoverProcesses(ctx context.Context, userID string, q ProcessDiscoveryQuery) (*ProcessDiscoveryEvidence, error)
}

// ProcessDiscoveryQuery 进程发现查询。
type ProcessDiscoveryQuery struct {
	AccountID  string
	Region     string
	ProjectID  string
	InstanceID string
}

// ProcessEvidenceItem 单个发现的进程。
type ProcessEvidenceItem struct {
	Hash       string
	ProcessKey string
	Resolved   bool
	Aspects    []string
}

// ProcessDiscoveryEvidence 进程发现结果。
type ProcessDiscoveryEvidence struct {
	Status    string // 复用 evidence 状态枚举
	Reason    string
	Processes []ProcessEvidenceItem
}

// deriveProcessDiscoveryQuery 从告警解析进程发现查询；不可解析时返回跳过原因。
func deriveProcessDiscoveryQuery(alert *AlertContext) (ProcessDiscoveryQuery, string) {
	if alert == nil {
		return ProcessDiscoveryQuery{}, "no_alert"
	}
	labels := alert.Labels
	if labels == nil {
		labels = map[string]string{}
	}
	namespace := strings.TrimSpace(labels["ces_namespace"])
	if namespace == "" {
		namespace = evidenceAnnotationString(alert.Annotations, "ces_namespace")
	}
	// 进程指标是 AGT.ECS（agent）命名空间能力；SYS.ECS 告警与 AGT.ECS 告警
	// 同一实例——只要是 ECS 实例即可尝试发现。
	if !strings.HasSuffix(strings.ToUpper(namespace), "ECS") {
		return ProcessDiscoveryQuery{}, "not_ecs"
	}
	instanceID := strings.TrimSpace(labels["instance_id"])
	if instanceID == "" {
		return ProcessDiscoveryQuery{}, "no_instance_id"
	}
	accountID := strings.TrimSpace(labels["account_id"])
	if accountID == "" {
		return ProcessDiscoveryQuery{}, "no_account"
	}
	region := strings.TrimSpace(labels["region"])
	if region == "" {
		return ProcessDiscoveryQuery{}, "no_region"
	}
	return ProcessDiscoveryQuery{
		AccountID:  accountID,
		Region:     region,
		ProjectID:  strings.TrimSpace(labels["project_id"]),
		InstanceID: instanceID,
	}, ""
}

// collectProcessMetrics 采集进程级证据（发现 + top-N 逐进程序列复用指标证据链）。
// 返回 observation 与聚合 evidence；任何前置不满足都返回空（缺失语义由
// EvidencePlan 派生层按既有机制表达，不在此重复）。
func collectProcessMetrics(
	ctx context.Context,
	discovery ProcessDiscoveryEvidencePort,
	collector MetricEvidencePort,
	store EvidenceSnapshotStore,
	userID string,
	alert *AlertContext,
	opts evidenceSnapshotOptions,
	windows ...AnalysisWindow,
) ([]ChatObservation, *MetricEvidenceResult) {
	if discovery == nil || collector == nil {
		return nil, nil
	}
	// EvidencePlan 是采集门控的权威来源：hostsat 明确声明进程级证据；
	// generic 或其他 ECS 告警即使同为主机也不应绕过场景计划扩大采集面。
	if !scenarioDeclaresEvidenceType(alert, "process_metrics") {
		return nil, nil
	}
	query, skip := deriveProcessDiscoveryQuery(alert)
	if skip != "" {
		return nil, nil
	}
	result, err := discovery.DiscoverProcesses(ctx, userID, query)
	if err != nil || result == nil {
		logger.From(ctx).Warn("process discovery evidence failed", logger.Error(err))
		return nil, nil
	}
	if result.Status != EvidenceStatusOK || len(result.Processes) == 0 {
		return nil, nil
	}
	// top-N 截断：进程数可至 16，全部采集会炸开模型输入预算；
	// 截断语义写入证据限制（cap 语义与 topN 语义区分）。
	processes := result.Processes
	truncated := false
	if len(processes) > processMetricsTopN {
		processes = processes[:processMetricsTopN]
		truncated = true
	}
	base, skipBase := deriveMetricEvidenceQuery(alert)
	if skipBase != "" {
		return nil, nil
	}
	if len(windows) > 0 && windows[0].Valid() {
		base.From, base.To = windows[0].From, windows[0].To
		base.Period = fitMetricPeriodForWindow(base.Period, base.From, base.To)
	}
	type outcome struct {
		proc   ProcessEvidenceItem
		aspect string
		query  MetricEvidenceQuery
		result *MetricEvidenceResult
	}
	type processCollectTask struct {
		proc   ProcessEvidenceItem
		aspect string
	}
	tasks := make([]processCollectTask, 0, len(processes)*2)
	for _, proc := range processes {
		for _, aspect := range proc.Aspects {
			if aspect != "cpu" && aspect != "mem" {
				continue // file 句柄数为 Linux-only 且诊断价值次于 cpu/mem，首版不采集
			}
			tasks = append(tasks, processCollectTask{proc: proc, aspect: aspect})
		}
	}
	// 并发只用于缩短采集耗时；outcomes 按任务下标回填，聚合视图/观测顺序保持确定性，
	// 否则同一证据输入会因 goroutine 完成顺序产生不同 prompt 与回放快照。
	outcomes := make([]outcome, len(tasks))
	var wg sync.WaitGroup
	for i, task := range tasks {
		wg.Add(1)
		go func(index int, p ProcessEvidenceItem, a string) {
			defer wg.Done()
			q := base
			q.Namespace = "AGT.ECS"
			q.Metric = "proc_" + p.Hash + "_" + a
			// proc_<hash>_* 的官方维度只有 instance_id；hash 已编码进程身份。
			// 告警主指标若是 disk_usedPercent，base 会带 mount_point，泄漏到进程查询必然无数据。
			q.Dimensions = map[string]string{"instance_id": query.InstanceID}
			q.Period = fitEvidencePeriod(60, q.To-q.From)
			q.Threshold = nil
			q.Operator = ""
			res, err := collector.Collect(ctx, userID, q)
			if err != nil {
				res = &MetricEvidenceResult{Status: EvidenceStatusError, Reason: "evidence_collect_failed"}
			}
			annotateProcessMetricEvidence(res, p)
			if res != nil && res.Purpose == "" {
				res.Purpose = EvidencePurposeProcessMetrics
			}
			res = finalizeMetricEvidence(ctx, store, q, res, opts)
			outcomes[index] = outcome{proc: p, aspect: a, query: q, result: res}
		}(i, task.proc, task.aspect)
	}
	wg.Wait()
	if len(outcomes) == 0 {
		return nil, nil
	}
	observations := make([]ChatObservation, 0, len(outcomes))
	aggregate := &MetricEvidenceResult{
		Status:        EvidenceStatusOK,
		SchemaVersion: resourceSaturationViewSchemaVersion,
		Metrics:       []MetricEvidence{},
	}
	for _, item := range outcomes {
		obs := buildMetricEvidenceObservation(item.query, item.result)
		obs.Data["process_metrics"] = true
		obs.Data["purpose"] = EvidencePurposeProcessMetrics
		obs.Data["process_key"] = item.proc.ProcessKey
		obs.Data["process_resolved"] = item.proc.Resolved
		obs.Data["optional_evidence"] = true
		obs.Data["agent_process_cap"] = ProcessMetricsSemanticCap
		obs.Summary = processMetricsObservationSummary(item.proc, item.aspect, item.result)
		observations = append(observations, *obs)
		if item.result == nil || item.result.Status != EvidenceStatusOK || item.result.OriginalCount == 0 {
			continue
		}
		mergeResourceSaturationResult(aggregate, item.result)
	}
	if len(aggregate.Metrics) == 0 {
		return observations, nil
	}
	capped, err := capMetricEvidenceBytes(aggregate, opts.MaxBytes)
	if err != nil || len(capped.Metrics) == 0 {
		return observations, nil
	}
	if truncated {
		for i := range observations {
			observations[i].Data["process_topn_truncated"] = true
		}
	}
	return observations, capped
}

func processMetricsObservationSummary(proc ProcessEvidenceItem, aspect string, result *MetricEvidenceResult) string {
	key := proc.ProcessKey
	if key == "" {
		key = proc.Hash
	}
	if result == nil || result.Status != EvidenceStatusOK {
		return "进程 " + key + " " + aspect + " 序列不可用"
	}
	if result.OriginalCount == 0 {
		return "进程 " + key + " " + aspect + " 序列已采集（无数据点）"
	}
	for i := range result.Metrics {
		series := &result.Metrics[i]
		if series.Peak == nil {
			continue
		}
		return fmt.Sprintf("进程 %s %s 序列已采集（%d 点，峰值 %g%s）", key, aspect, result.OriginalCount, *series.Peak, displayEvidenceUnit(series.Unit))
	}
	return fmt.Sprintf("进程 %s %s 序列已采集（%d 点）", key, aspect, result.OriginalCount)
}

// annotateProcessMetricEvidence 把进程发现阶段的反解结果写入序列 labels。
// ai_process_key 明确是平台派生标注，不冒充 CES 原始维度；它必须在 finalize/persist
// 前写入，诊断事实与回放才能引用同一进程标识。
func annotateProcessMetricEvidence(result *MetricEvidenceResult, proc ProcessEvidenceItem) {
	if result == nil {
		return
	}
	key := strings.TrimSpace(proc.ProcessKey)
	if key == "" {
		key = strings.TrimSpace(proc.Hash)
	}
	if key == "" {
		return
	}
	for i := range result.Metrics {
		if result.Metrics[i].Labels == nil {
			result.Metrics[i].Labels = map[string]string{}
		}
		result.Metrics[i].Labels["ai_process_key"] = key
	}
}
