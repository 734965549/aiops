// Package metricstats 提供指标时间序列的通用统计能力：峰值/分位、
// 线性趋势与拟合优度、基线偏移、阈值越限画像（按小时/天/片段）、
// 容量耗尽预测与展示用降采样。
//
// 包只做纯数值计算，不依赖具体云厂商、数据库或 HTTP 层，供巡检、AI 诊断
// 与告警分析复用。
package metricstats

import (
	"math"
	"sort"
	"strings"
	"time"
)

// Point 是时间序列上的一个采样点。
type Point struct {
	TS    int64   `json:"ts"`
	Value float64 `json:"value"`
}

// Options 控制统计口径。零值使用保守默认值。
type Options struct {
	// Operator/Threshold/HasThreshold 描述阈值越限口径（如 util > 80）。
	Operator     string
	Threshold    float64
	HasThreshold bool
	// PeriodSeconds 是采样周期，用于把越限点数换算为持续时长。
	PeriodSeconds int
	// Location 是越限时段统计使用的时区；nil 按 UTC。
	Location *time.Location
	// CapacityThreshold 是容量耗尽目标水位（如利用率 100）；<=0 不预测。
	CapacityThreshold float64
	// CapacityHorizonHours 是容量预测有效期（小时）；<=0 默认 7 天。
	CapacityHorizonHours float64
	// MaxSeriesPoints 是 Downsample 后保留的最大点数；<=0 不截断。
	MaxSeriesPoints int
}

// Stats 是一条时间序列的确定性统计结果。
// 所有字段均为可序列化的基础类型，便于直接进入证据摘要与前端曲线。
type Stats struct {
	PointCount int `json:"point_count"`
	// Window 是实际参与统计的首末采样时间。
	WindowStart int64 `json:"window_start,omitempty"`
	WindowEnd   int64 `json:"window_end,omitempty"`

	First       float64 `json:"first"`
	Last        float64 `json:"last"`
	Min         float64 `json:"min"`
	Max         float64 `json:"max"`
	Peak        float64 `json:"peak"`
	PeakAt      int64   `json:"peak_at,omitempty"`
	PeakAtLocal string  `json:"peak_at_local,omitempty"`
	Avg         float64 `json:"avg"`
	P95         float64 `json:"p95"`
	Unit        string  `json:"unit,omitempty"`

	// Delta 是首末差值（last - first），DeltaRatio 为相对首值的比例。
	Delta      float64 `json:"delta"`
	DeltaRatio float64 `json:"delta_ratio"`
	// SlopePerHour 是最小二乘线性回归斜率（单位/小时），R2 为拟合优度。
	SlopePerHour float64 `json:"slope_per_hour"`
	R2           float64 `json:"r2"`
	// Trend 为 rising/falling/flat。
	Trend string `json:"trend"`
	// SustainedRise 表示曲线呈较稳定的持续上升（正斜率且拟合优度达标）。
	SustainedRise bool `json:"sustained_rise,omitempty"`

	// Baseline 是前 25% 采样点的均值；BaselineDeviationRatio 是末值相对基线的偏移比例。
	Baseline                 float64 `json:"baseline"`
	BaselineDeviationRatio   float64 `json:"baseline_deviation_ratio"`

	// 阈值越限画像（仅 HasThreshold 且 Operator 合法时填充）。
	HasThreshold       bool `json:"has_threshold,omitempty"`
	Threshold          float64 `json:"threshold,omitempty"`
	Operator           string  `json:"operator,omitempty"`
	BreachPoints       int     `json:"breach_points,omitempty"`
	BreachRatio        float64 `json:"breach_ratio,omitempty"`
	BreachEpisodes     int     `json:"breach_episodes,omitempty"`
	BreachDays         int     `json:"breach_days,omitempty"`
	BreachByHour       []int   `json:"breach_by_hour,omitempty"`
	BreachTopHours     []int   `json:"breach_top_hours,omitempty"`
	FirstBreachAt      int64   `json:"first_breach_at,omitempty"`
	FirstBreachAtLocal string  `json:"first_breach_at_local,omitempty"`
	LongestBreachSec   int64   `json:"longest_breach_seconds,omitempty"`
	// Periodic 表示越限跨多天、多片段重复出现，符合周期性/反复性隐患特征。
	Periodic bool `json:"periodic,omitempty"`

	// 容量预测（仅 CapacityThreshold > 0 且趋势上升、拟合可信时填充）。
	CapacityThreshold  float64 `json:"capacity_threshold,omitempty"`
	HoursToThreshold   float64 `json:"hours_to_threshold,omitempty"`
	PredictedExhaustAt int64   `json:"predicted_exhaust_at,omitempty"`
}

// Breach 判断单点是否触发阈值条件；未知操作符返回 false。
func Breach(operator string, value, threshold float64) bool {
	switch strings.TrimSpace(operator) {
	case ">":
		return value > threshold
	case ">=":
		return value >= threshold
	case "<":
		return value < threshold
	case "<=":
		return value <= threshold
	case "==":
		return value == threshold
	case "!=":
		return value != threshold
	default:
		return false
	}
}

// Summarize 计算时间序列统计。输入不修改，按 TS 升序处理；少于 1 个有效点
// 时返回零值 Stats（PointCount=0），调用方据此跳过分析。
func Summarize(points []Point, opts Options) Stats {
	clean := sanitize(points)
	if len(clean) == 0 {
		return Stats{}
	}
	loc := opts.Location
	if loc == nil {
		loc = time.UTC
	}
	period := opts.PeriodSeconds

	st := Stats{
		PointCount: len(clean),
		WindowStart: clean[0].TS,
		WindowEnd:   clean[len(clean)-1].TS,
		First:       clean[0].Value,
		Last:        clean[len(clean)-1].Value,
		Min:         clean[0].Value,
		Max:         clean[0].Value,
		Peak:        clean[0].Value,
		PeakAt:      clean[0].TS,
		PeakAtLocal: LocalTime(clean[0].TS, loc),
	}

	sum := 0.0
	values := make([]float64, 0, len(clean))
	for _, p := range clean {
		values = append(values, p.Value)
		sum += p.Value
		if p.Value < st.Min {
			st.Min = p.Value
		}
		if p.Value > st.Peak {
			st.Peak = p.Value
			st.PeakAt = p.TS
			st.PeakAtLocal = LocalTime(p.TS, loc)
		}
	}
	st.Max = st.Peak
	st.Avg = sum / float64(len(clean))
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	st.P95 = percentile(sorted, 0.95)

	st.Delta = st.Last - st.First
	st.DeltaRatio = ratio(st.Delta, math.Abs(st.First))

	// 基线取前 25% 采样点（至少 1 个）的均值，避免单点噪声。
	baseN := len(clean) / 4
	if baseN < 1 {
		baseN = 1
	}
	baseSum := 0.0
	for i := 0; i < baseN; i++ {
		baseSum += clean[i].Value
	}
	st.Baseline = baseSum / float64(baseN)
	st.BaselineDeviationRatio = ratio(st.Last-st.Baseline, math.Abs(st.Baseline))

	st.SlopePerHour, st.R2 = linearTrend(clean)
	// 趋势判定同时看斜率方向与相对基线的显著偏移，避免微小噪声抖动。
	const minDeviation = 0.10
	switch {
	case st.SlopePerHour > 0 && st.BaselineDeviationRatio >= minDeviation:
		st.Trend = "rising"
	case st.SlopePerHour < 0 && st.BaselineDeviationRatio <= -minDeviation:
		st.Trend = "falling"
	default:
		st.Trend = "flat"
	}
	if st.SlopePerHour > 0 && st.R2 >= 0.5 && st.BaselineDeviationRatio >= minDeviation {
		st.SustainedRise = true
	}

	normalizedOp := strings.TrimSpace(opts.Operator)
	if opts.HasThreshold && normalizedOp != "" {
		st.HasThreshold = true
		st.Threshold = opts.Threshold
		st.Operator = normalizedOp
		st.BreachByHour, _, _ = applyBreach(&st, clean, normalizedOp, opts.Threshold, period, loc)
		st.Periodic = st.BreachDays >= 3 && st.BreachEpisodes >= 3
	}

	if opts.CapacityThreshold > 0 && st.SlopePerHour > 0 && st.Peak <= opts.CapacityThreshold {
		horizon := opts.CapacityHorizonHours
		if horizon <= 0 {
			horizon = 7 * 24
		}
		if st.PointCount >= 6 && st.R2 >= 0.5 && st.Last < opts.CapacityThreshold {
			hours := (opts.CapacityThreshold - st.Last) / st.SlopePerHour
			if hours > 0 && hours <= horizon {
				st.CapacityThreshold = opts.CapacityThreshold
				st.HoursToThreshold = round(hours, 2)
				st.PredictedExhaustAt = st.WindowEnd + int64(math.Round(hours*3600))
			}
		}
	}
	return st
}

// applyBreach 填充越限字段并返回按小时计数与按天集合（供测试/内部复用）。
func applyBreach(st *Stats, points []Point, operator string, threshold float64, period int, loc *time.Location) ([]int, map[string]struct{}, int64) {
	byHour := make([]int, 24)
	days := map[string]struct{}{}
	episodes, run, longestRun := 0, 0, 0
	inBreach := false
	var firstBreach int64
	for _, p := range points {
		if !Breach(operator, p.Value, threshold) {
			inBreach = false
			continue
		}
		st.BreachPoints++
		if !inBreach {
			episodes++
			inBreach = true
			run = 0
		}
		run++
		if run > longestRun {
			longestRun = run
		}
		local := time.Unix(p.TS, 0).In(loc)
		byHour[local.Hour()]++
		days[local.Format("2006-01-02")] = struct{}{}
		if firstBreach == 0 || p.TS < firstBreach {
			firstBreach = p.TS
		}
	}
	st.BreachEpisodes = episodes
	st.BreachDays = len(days)
	st.BreachByHour = byHour
	st.BreachRatio = ratio(float64(st.BreachPoints), float64(len(points)))
	st.BreachTopHours = topHours(byHour)
	if period > 0 {
		st.LongestBreachSec = int64(longestRun) * int64(period)
	}
	if firstBreach > 0 {
		st.FirstBreachAt = firstBreach
		st.FirstBreachAtLocal = LocalTime(firstBreach, loc)
	}
	return byHour, days, firstBreach
}

// Downsample 保留趋势与尖峰：按桶选取值最大的采样点（保持时间顺序）。
// maxPoints<=0 或点数不超过上限时返回按 TS 排序的副本。
func Downsample(points []Point, maxPoints int) []Point {
	clean := sanitize(points)
	if maxPoints <= 0 || len(clean) <= maxPoints {
		return clean
	}
	if maxPoints == 1 {
		peak := clean[0]
		for _, p := range clean[1:] {
			if p.Value > peak.Value {
				peak = p
			}
		}
		return []Point{peak}
	}
	out := make([]Point, 0, maxPoints)
	for i := 0; i < maxPoints; i++ {
		start := i * len(clean) / maxPoints
		end := (i + 1) * len(clean) / maxPoints
		if end <= start {
			end = start + 1
		}
		if end > len(clean) {
			end = len(clean)
		}
		peak := clean[start]
		for _, p := range clean[start:end] {
			if p.Value > peak.Value {
				peak = p
			}
		}
		out = append(out, peak)
	}
	return out
}

// LocalTime 返回按指定时区格式化的 local 时间文本。
func LocalTime(ts int64, loc *time.Location) string {
	if ts <= 0 {
		return ""
	}
	if loc == nil {
		loc = time.UTC
	}
	return time.Unix(ts, 0).In(loc).Format("2006-01-02 15:04:05")
}

func sanitize(points []Point) []Point {
	out := make([]Point, 0, len(points))
	for _, p := range points {
		if math.IsNaN(p.Value) || math.IsInf(p.Value, 0) {
			continue
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Round(p * float64(len(sorted)-1)))
	if idx < 0 || idx >= len(sorted) {
		return sorted[len(sorted)-1]
	}
	return sorted[idx]
}

func linearTrend(points []Point) (slopePerHour, r2 float64) {
	n := len(points)
	if n < 2 {
		return 0, 0
	}
	baseTS := points[0].TS
	xs := make([]float64, n)
	ys := make([]float64, n)
	var sumX, sumY float64
	for i, p := range points {
		xs[i] = float64(p.TS-baseTS) / 3600.0
		ys[i] = p.Value
		sumX += xs[i]
		sumY += ys[i]
	}
	meanX, meanY := sumX/float64(n), sumY/float64(n)
	var num, denX, denY float64
	for i := 0; i < n; i++ {
		dx, dy := xs[i]-meanX, ys[i]-meanY
		num += dx * dy
		denX += dx * dx
		denY += dy * dy
	}
	if denX == 0 {
		return 0, 0
	}
	slope := num / denX
	if denY == 0 {
		// 常数序列：斜率为 0，完全拟合。
		return 0, 1
	}
	r := num / math.Sqrt(denX*denY)
	return slope, r * r
}

func topHours(byHour []int) []int {
	type hourCount struct {
		hour  int
		count int
	}
	items := make([]hourCount, 0, 24)
	for h, c := range byHour {
		if c > 0 {
			items = append(items, hourCount{hour: h, count: c})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].count != items[j].count {
			return items[i].count > items[j].count
		}
		return items[i].hour < items[j].hour
	})
	if len(items) > 3 {
		items = items[:3]
	}
	out := make([]int, 0, len(items))
	for _, it := range items {
		out = append(out, it.hour)
	}
	return out
}

func ratio(num, den float64) float64 {
	if den <= 1e-9 {
		if math.Abs(num) <= 1e-9 {
			return 0
		}
		if num > 0 {
			return math.Inf(1)
		}
		return math.Inf(-1)
	}
	return round(num/den, 4)
}

func round(v float64, digits int) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	p := math.Pow(10, float64(digits))
	return math.Round(v*p) / p
}
