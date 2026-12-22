package hostsat

import (
	"fmt"
	"sort"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// scoredFact 让伴随/进程事实按证据强弱 deterministic 排序，顺序不依赖 map 遍历。
type scoredFact struct {
	Fact  engine.Fact
	Score float64
	Order int
}

func topScoredFacts(candidates []scoredFact, limit int) []engine.Fact {
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score > candidates[j].Score
		}
		return candidates[i].Order < candidates[j].Order
	})
	if limit > 0 && len(candidates) > limit {
		candidates = candidates[:limit]
	}
	out := make([]engine.Fact, 0, len(candidates))
	for _, candidate := range candidates {
		out = append(out, candidate.Fact)
	}
	return out
}

func firstEvidenceID(series *evidence.MetricEvidence, result *evidence.MetricEvidenceResult, item engine.Evidence) string {
	for _, id := range []string{series.EvidenceID, result.EvidenceID, item.EvidenceID} {
		if strings.TrimSpace(id) != "" {
			return strings.TrimSpace(id)
		}
	}
	return ""
}

func seriesDedupeKey(purpose string, result *evidence.MetricEvidenceResult, series *evidence.MetricEvidence, index int) string {
	// 同一 CES 查询可返回多条序列（典型：disk_usedPercent 按 mount_point 拆分），
	// 而快照语义是整个查询共享一个 evidence_id。因此 key 必须包含序列下标；
	// 聚合 payload 被多个序列级信封重复引用时下标稳定，仍能正确去重。
	if series.EvidenceID != "" {
		return fmt.Sprintf("%s|ev|%s|%d", purpose, series.EvidenceID, index)
	}
	keys := make([]string, 0, len(series.Labels))
	for key := range series.Labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var labels strings.Builder
	for _, key := range keys {
		labels.WriteString(key)
		labels.WriteByte('=')
		labels.WriteString(series.Labels[key])
		labels.WriteByte(';')
	}
	return fmt.Sprintf("%s|series|%s|%s|%s|%d", purpose, series.Namespace, series.Metric, labels.String(), index)
}

// companionLoadFact 陈述伴随资源峰值的直接测量事实。只有百分比/IO wait
// 使用平台参考水位；带宽、速率与连接数没有跨实例通用容量阈值，不得臆造“高/低”。
func companionLoadFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, float64, bool) {
	if series.Peak == nil {
		return engine.Fact{}, 0, false
	}
	metric := strings.ToLower(strings.TrimSpace(series.Metric))
	parts := []string{fmt.Sprintf("伴随指标 %s 峰值 %s", series.Metric, formatMetricValue(*series.Peak, series.Unit))}
	if series.PeakAtLocal != "" {
		parts = append(parts, "峰值时刻 "+series.PeakAtLocal)
	}
	if series.Last != nil {
		parts = append(parts, "最新值 "+formatMetricValue(*series.Last, series.Unit))
	}
	score := 0.05
	switch metric {
	case "cpu_util", "cpu_usage", "mem_util", "mem_usedpercent", "disk_util", "disk_util_inband", "disk_usedpercent":
		score = *series.Peak / 100
		if *series.Peak >= 80 {
			parts = append(parts, "参考水位高位")
		} else if *series.Peak >= 60 {
			parts = append(parts, "参考水位中高位")
		}
	case "cpu_usage_iowait":
		score = *series.Peak / 20
		if *series.Peak >= 20 {
			parts = append(parts, "IO 等待参考水位高位")
		} else if *series.Peak >= 10 {
			parts = append(parts, "IO 等待参考水位升高")
		}
	}
	return engine.Fact{
		Kind:        "companion_load",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}, score, true
}

func formatMetricValue(value float64, unit string) string {
	return fmt.Sprintf("%g%s", value, displayUnit(unit))
}

func displayUnit(unit string) string {
	switch {
	case strings.EqualFold(strings.TrimSpace(unit), "percent") || strings.TrimSpace(unit) == "%":
		return "%"
	case strings.EqualFold(strings.TrimSpace(unit), "count"):
		return " 个"
	case strings.TrimSpace(unit) == "":
		return ""
	default:
		return " " + strings.TrimSpace(unit)
	}
}

func evidenceIDs(id string) []string {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	return []string{strings.TrimSpace(id)}
}

// periodicityFact 陈述 14 天 hourly 画像的直接统计；是否构成业务周期性
// 仍需结合任务/流量语义，平台只确认“是否跨日重复/集中在哪些时段”。
func periodicityFact(series *evidence.MetricEvidence, evidenceID, pointer string) (engine.Fact, bool) {
	parts := []string{}
	if series.BreachPoints > 0 {
		parts = append(parts, fmt.Sprintf("14 天逐小时画像中 %s 越限 %d 个聚合点", series.Metric, series.BreachPoints))
		if series.BreachDays >= 3 {
			parts = append(parts, fmt.Sprintf("跨 %d 个自然日反复出现", series.BreachDays))
		} else if series.BreachDays == 2 {
			parts = append(parts, "跨 2 个自然日出现")
		} else {
			parts = append(parts, "未呈跨日重复")
		}
		if series.BreachTopHours != "" {
			parts = append(parts, "越限集中时段 "+series.BreachTopHours)
		}
	} else {
		parts = append(parts, fmt.Sprintf("14 天逐小时画像中 %s 未观察到越限", series.Metric),
			"hourly 聚合可能平滑短时峰值，不能据此否定告警窗口内的越限")
	}
	return engine.Fact{
		Kind:        "metric_periodicity_profile",
		Statement:   strings.Join(parts, "；"),
		EvidenceIDs: evidenceIDs(evidenceID),
		Pointer:     pointer,
	}, true
}

func isProcessMetricSeries(metric string) bool {
	metric = strings.ToLower(strings.TrimSpace(metric))
	return strings.HasPrefix(metric, "proc_") &&
		(strings.HasSuffix(metric, "_cpu") || strings.HasSuffix(metric, "_mem"))
}

type processFactState struct {
	Key         string
	CPU         *float64
	Memory      *float64
	CPUUnit     string
	MemoryUnit  string
	EvidenceIDs []string
	Pointer     string
	pointerSet  bool
}

func collectProcessFactState(states map[string]*processFactState, series *evidence.MetricEvidence, evidenceID, pointer string) {
	key := strings.TrimSpace(series.Labels["ai_process_key"])
	if key == "" {
		key = processHashFromMetric(series.Metric)
	}
	if key == "" {
		return
	}
	state := states[key]
	if state == nil {
		state = &processFactState{Key: key}
		states[key] = state
	}
	if strings.HasSuffix(strings.ToLower(series.Metric), "_cpu") {
		state.CPU = series.Peak
		state.CPUUnit = series.Unit
	} else {
		state.Memory = series.Peak
		state.MemoryUnit = series.Unit
	}
	appendUniqueEvidenceID(&state.EvidenceIDs, evidenceID)
	// cpu/mem 通常是两个独立快照，二者都指向各自 payload 的 /metrics/0。
	// 若测试或未来采集把多条序列放进同一快照导致下标不一致，单 Pointer 字段
	// 无法同时准确表达两个锚点，此时置空比错误定位更诚实。
	if !state.pointerSet {
		state.Pointer = pointer
		state.pointerSet = true
	} else if state.Pointer != pointer {
		state.Pointer = ""
	}
}

func processHashFromMetric(metric string) string {
	metric = strings.ToLower(strings.TrimSpace(metric))
	metric = strings.TrimPrefix(metric, "proc_")
	metric = strings.TrimSuffix(metric, "_cpu")
	metric = strings.TrimSuffix(metric, "_mem")
	return metric
}

func appendUniqueEvidenceID(ids *[]string, id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	for _, existing := range *ids {
		if existing == id {
			return
		}
	}
	*ids = append(*ids, id)
}

// buildProcessFacts 合并同一进程的 cpu/mem 两条序列，避免事实数随采集面膨胀。
// 只陈述测量峰值；agent 16 进程上限与 top-N 截断语义在缺失证据/建议中说明。
// preferredAspect 用于排序：CPU 百分比可按核数超过 100，内存百分比是 0-100，
// 两种资源份额不能直接按数值比较；CPU/内存告警分别优先按对应维度排序。
func buildProcessFacts(states map[string]*processFactState, limit int, preferredAspect string) []engine.Fact {
	keys := make([]string, 0, len(states))
	for key := range states {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	candidates := make([]scoredFact, 0, len(states))
	for order, key := range keys {
		state := states[key]
		score := processFactScore(state, preferredAspect)
		measurements := []string{}
		if state.CPU != nil {
			measurements = append(measurements, "CPU "+formatMetricValue(*state.CPU, state.CPUUnit))
		}
		if state.Memory != nil {
			measurements = append(measurements, "内存 "+formatMetricValue(*state.Memory, state.MemoryUnit))
		}
		if len(measurements) == 0 {
			continue
		}
		candidates = append(candidates, scoredFact{
			Fact: engine.Fact{
				Kind:        "process_load",
				Statement:   "进程 " + state.Key + " 峰值 " + strings.Join(measurements, "，"),
				EvidenceIDs: append([]string(nil), state.EvidenceIDs...),
				Pointer:     state.Pointer,
			},
			Score: score, Order: order,
		})
	}
	return topScoredFacts(candidates, limit)
}

func processFactScore(state *processFactState, preferredAspect string) float64 {
	if state == nil {
		return 0
	}
	primary, secondary := state.CPU, state.Memory
	if preferredAspect == "memory" {
		primary, secondary = state.Memory, state.CPU
	}
	if preferredAspect == "cpu" || preferredAspect == "memory" {
		score := 0.0
		if primary != nil {
			// 大权重只表达排序优先级，不把两个资源份额当作同一物理量相加；
			// secondary 仅用于同为主维度缺失/相等时的稳定次序。
			score = *primary * 1_000_000
		}
		if secondary != nil {
			score += *secondary
		}
		return score
	}
	score := 0.0
	if state.CPU != nil {
		score = *state.CPU
	}
	if state.Memory != nil && *state.Memory > score {
		score = *state.Memory
	}
	return score
}
