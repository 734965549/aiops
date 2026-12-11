package application

import (
	"fmt"
	"sort"
	"strings"
)

const (
	postgresRoundSourceMetricBreach = "metric_breach_window"
	postgresRoundSourceFallback     = "evidence_window_fallback"
)

type postgresUnixWindow struct {
	start int64
	end   int64
}

// postgresSessionRounds 从主指标破限点推导会话生命周期轮次。
// 每个连续越限片段向前后扩展告警证据上下文窗口；无法取得逐点/阈值时退化为单一证据窗口组，
// 并显式标记 source，避免把回退组伪装成真实多轮识别。
func postgresSessionRounds(activity *PostgresEvidenceResult, metricEvidence *MetricEvidenceResult) []PostgresSessionRound {
	windows := postgresMetricBreachWindows(metricEvidence)
	rounds := make([]PostgresSessionRound, 0, len(windows))
	for i, window := range mergePostgresUnixWindows(clipPostgresUnixWindows(windows, activity)) {
		rounds = append(rounds, PostgresSessionRound{
			RoundID: fmt.Sprintf("round-%d", i+1), Source: postgresRoundSourceMetricBreach,
			WindowStart: window.start, WindowEnd: window.end,
		})
	}
	if len(rounds) > 0 {
		return rounds
	}
	if activity == nil || activity.WindowStart <= 0 || activity.WindowEnd < activity.WindowStart {
		return nil
	}
	return []PostgresSessionRound{{
		RoundID: "round-evidence-window", Source: postgresRoundSourceFallback,
		WindowStart: activity.WindowStart, WindowEnd: activity.WindowEnd,
	}}
}

func postgresMetricBreachWindows(result *MetricEvidenceResult) []postgresUnixWindow {
	if result == nil || result.Status != EvidenceStatusOK {
		return nil
	}
	period := int64(result.Period)
	if period <= 0 {
		period = defaultEvidencePeriod
	}
	gapTolerance := period * 2
	windows := []postgresUnixWindow{}
	for _, series := range result.Metrics {
		if series.Threshold == nil {
			continue
		}
		// finalize 已在全量点上推导并持久化紧凑破限片段；优先使用它，
		// 避免交互链路 points 被 stride 降采样后漏掉孤立短时破限。
		if len(series.BreachWindows) > 0 {
			for _, episode := range series.BreachWindows {
				start := episode.Start - evidenceWindowBefore
				end := episode.End + evidenceWindowAfter
				if end >= start {
					windows = append(windows, postgresUnixWindow{start: start, end: end})
				}
			}
			continue
		}
		if len(series.Points) == 0 {
			continue
		}
		points := append([][2]float64(nil), series.Points...)
		sort.SliceStable(points, func(i, j int) bool { return points[i][0] < points[j][0] })
		open := false
		var episodeStart, lastBreach int64
		closeEpisode := func() {
			if !open {
				return
			}
			start := episodeStart - evidenceWindowBefore
			end := lastBreach + evidenceWindowAfter
			if end >= start {
				windows = append(windows, postgresUnixWindow{start: start, end: end})
			}
			open = false
		}
		for _, point := range points {
			ts := int64(point[0])
			if !isPostgresMetricBreachPoint(series.Operator, point[1], series.Threshold) {
				// 指标已经回落到阈值内时必须关闭片段；不能因为下一个破限点
				// 与上一个破限点间隔很小，就把两次独立越限错误合并。
				closeEpisode()
				continue
			}
			if open && ts-lastBreach > gapTolerance {
				closeEpisode()
			}
			if !open {
				episodeStart = ts
				open = true
			}
			lastBreach = ts
		}
		closeEpisode()
	}
	return windows
}

func clipPostgresUnixWindows(windows []postgresUnixWindow, activity *PostgresEvidenceResult) []postgresUnixWindow {
	if activity == nil || activity.WindowStart <= 0 || activity.WindowEnd <= 0 {
		return windows
	}
	out := make([]postgresUnixWindow, 0, len(windows))
	for _, window := range windows {
		if window.start < activity.WindowStart {
			window.start = activity.WindowStart
		}
		if window.end > activity.WindowEnd {
			window.end = activity.WindowEnd
		}
		if window.end >= window.start {
			out = append(out, window)
		}
	}
	return out
}

func mergePostgresUnixWindows(windows []postgresUnixWindow) []postgresUnixWindow {
	if len(windows) == 0 {
		return nil
	}
	ordered := append([]postgresUnixWindow(nil), windows...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].start != ordered[j].start {
			return ordered[i].start < ordered[j].start
		}
		return ordered[i].end < ordered[j].end
	})
	out := []postgresUnixWindow{ordered[0]}
	for _, window := range ordered[1:] {
		last := &out[len(out)-1]
		if window.start <= last.end {
			if window.end > last.end {
				last.end = window.end
			}
			continue
		}
		out = append(out, window)
	}
	return out
}

func isPostgresMetricBreachPoint(operator string, value float64, threshold *float64) bool {
	if threshold == nil {
		return false
	}
	switch strings.TrimSpace(operator) {
	case ">":
		return value > *threshold
	case ">=":
		return value >= *threshold
	case "<":
		return value < *threshold
	case "<=":
		return value <= *threshold
	case "=", "==":
		return value == *threshold
	case "!=":
		return value != *threshold
	default:
		return false
	}
}
