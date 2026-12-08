package application

import (
	"context"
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

// processMetricsTopN 单实例采集的进程数上限（按发现顺序截断，控制模型输入预算）。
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
) ([]ChatObservation, *MetricEvidenceResult) {
	if discovery == nil || collector == nil {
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
	type outcome struct {
		proc   ProcessEvidenceItem
		aspect string
		query  MetricEvidenceQuery
		result *MetricEvidenceResult
	}
	var outcomes []outcome
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, proc := range processes {
		for _, aspect := range proc.Aspects {
			if aspect != "cpu" && aspect != "mem" {
				continue // file 句柄数为 Linux-only 且诊断价值次于 cpu/mem，首版不采集
			}
			wg.Add(1)
			go func(p ProcessEvidenceItem, a string) {
				defer wg.Done()
				q := base
				q.Namespace = "AGT.ECS"
				q.Metric = "proc_" + p.Hash + "_" + a
				q.Threshold = nil
				q.Operator = ""
				res, err := collector.Collect(ctx, userID, q)
				if err != nil {
					res = &MetricEvidenceResult{Status: EvidenceStatusError, Reason: "evidence_collect_failed"}
				}
				res = finalizeMetricEvidence(ctx, store, q, res, opts)
				mu.Lock()
				outcomes = append(outcomes, outcome{proc: p, aspect: a, query: q, result: res})
				mu.Unlock()
			}(proc, aspect)
		}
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
	return "进程 " + key + " " + aspect + " 序列已采集"
}
