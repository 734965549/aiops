package metricstats

import (
	"math"
	"testing"
	"time"
)

func TestSummarizeRisingTrendAndCapacity(t *testing.T) {
	base := int64(1_700_000_000)
	points := make([]Point, 0, 24)
	for i := 0; i < 24; i++ {
		points = append(points, Point{TS: base + int64(i*3600), Value: 40 + float64(i)*2})
	}
	st := Summarize(points, Options{
		Operator: ">", Threshold: 70, HasThreshold: true,
		PeriodSeconds: 3600, CapacityThreshold: 100,
	})
	if st.PointCount != 24 {
		t.Fatalf("point count=%d", st.PointCount)
	}
	if st.Trend != "rising" || !st.SustainedRise {
		t.Fatalf("expected sustained rising, got trend=%s sustained=%v r2=%v", st.Trend, st.SustainedRise, st.R2)
	}
	if math.Abs(st.SlopePerHour-2) > 0.01 {
		t.Fatalf("slope=%v", st.SlopePerHour)
	}
	if st.R2 < 0.99 {
		t.Fatalf("r2=%v", st.R2)
	}
	if st.BreachPoints != 8 {
		t.Fatalf("breach points=%d", st.BreachPoints)
	}
	if st.Last != 86 || st.Peak != 86 {
		t.Fatalf("last=%v peak=%v", st.Last, st.Peak)
	}
	// 86 -> 100 at 2%/h = 7h
	if math.Abs(st.HoursToThreshold-7) > 0.1 {
		t.Fatalf("hours to threshold=%v", st.HoursToThreshold)
	}
	if st.PredictedExhaustAt != base+int64(23*3600)+7*3600 {
		t.Fatalf("predicted exhaust at=%d", st.PredictedExhaustAt)
	}
}

func TestSummarizePeriodicBreachByHourAndDay(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, loc).Unix()
	points := make([]Point, 0, 7*24)
	for day := 0; day < 7; day++ {
		for hour := 0; hour < 24; hour++ {
			value := 20.0
			// 每天 14-15 点出现尖峰，跨 4 天越限。
			if day >= 1 && day <= 4 && (hour == 14 || hour == 15) {
				value = 90
			}
			points = append(points, Point{TS: start + int64(day*24+hour)*3600, Value: value})
		}
	}
	st := Summarize(points, Options{
		Operator: ">", Threshold: 80, HasThreshold: true,
		PeriodSeconds: 3600, Location: loc,
	})
	if st.BreachPoints != 8 || st.BreachDays != 4 || st.BreachEpisodes != 4 {
		t.Fatalf("breach points=%d days=%d episodes=%d", st.BreachPoints, st.BreachDays, st.BreachEpisodes)
	}
	if !st.Periodic {
		t.Fatal("expected periodic breach")
	}
	if len(st.BreachTopHours) < 1 || st.BreachTopHours[0] != 14 {
		t.Fatalf("top hours=%v", st.BreachTopHours)
	}
	if st.LongestBreachSec != 2*3600 {
		t.Fatalf("longest breach=%d", st.LongestBreachSec)
	}
	if st.BreachByHour[14] != 4 || st.BreachByHour[15] != 4 {
		t.Fatalf("by hour=%v", st.BreachByHour)
	}
}

func TestSummarizeFallingAndFlat(t *testing.T) {
	base := int64(1_700_000_000)
	falling := []Point{{TS: base, Value: 80}, {TS: base + 3600, Value: 60}, {TS: base + 7200, Value: 40}}
	st := Summarize(falling, Options{PeriodSeconds: 3600})
	if st.Trend != "falling" || st.SustainedRise {
		t.Fatalf("expected falling, got %+v", st)
	}
	flat := []Point{{TS: base, Value: 50}, {TS: base + 3600, Value: 50}, {TS: base + 7200, Value: 50}}
	st = Summarize(flat, Options{})
	if st.Trend != "flat" {
		t.Fatalf("expected flat, got %s", st.Trend)
	}
	if st.PointCount != 3 || st.P95 != 50 {
		t.Fatalf("stats=%+v", st)
	}
}

func TestSummarizeEmptyAndSanitize(t *testing.T) {
	if st := Summarize(nil, Options{}); st.PointCount != 0 {
		t.Fatalf("expected zero stats, got %+v", st)
	}
	points := []Point{
		{TS: 2, Value: 20},
		{TS: 1, Value: 10},
		{TS: 3, Value: math.NaN()},
		{TS: 4, Value: math.Inf(1)},
	}
	st := Summarize(points, Options{PeriodSeconds: 60, Operator: ">=", Threshold: 10, HasThreshold: true})
	if st.PointCount != 2 || st.First != 10 || st.Last != 20 {
		t.Fatalf("unexpected sanitize result: %+v", st)
	}
	if st.BreachPoints != 2 || st.Operator != ">=" {
		t.Fatalf("breach=%d op=%s", st.BreachPoints, st.Operator)
	}
}

func TestDownsampleKeepsPeakAndOrder(t *testing.T) {
	base := int64(1_700_000_000)
	points := make([]Point, 0, 100)
	for i := 0; i < 100; i++ {
		v := float64(i)
		if i == 57 {
			v = 1000
		}
		points = append(points, Point{TS: base + int64(i)*60, Value: v})
	}
	out := Downsample(points, 20)
	if len(out) != 20 {
		t.Fatalf("len=%d", len(out))
	}
	foundPeak := false
	for i, p := range out {
		if p.Value == 1000 {
			foundPeak = true
		}
		if i > 0 && out[i-1].TS >= p.TS {
			t.Fatalf("not sorted at %d", i)
		}
	}
	if !foundPeak {
		t.Fatal("peak dropped")
	}
	// input must not be modified
	if points[0].TS != base {
		t.Fatal("input mutated")
	}
}

func TestCapacityNotPredictedWhenFallingOrPoorFit(t *testing.T) {
	base := int64(1_700_000_000)
	noisy := []Point{
		{TS: base, Value: 30}, {TS: base + 3600, Value: 90}, {TS: base + 7200, Value: 20},
		{TS: base + 10800, Value: 85}, {TS: base + 14400, Value: 25}, {TS: base + 18000, Value: 30},
	}
	st := Summarize(noisy, Options{CapacityThreshold: 100})
	if st.HoursToThreshold != 0 || st.PredictedExhaustAt != 0 {
		t.Fatalf("unexpected prediction: %+v", st)
	}
}
