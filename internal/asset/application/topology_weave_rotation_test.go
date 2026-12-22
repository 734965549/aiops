package application

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

func TestResolvePeriodicBatchOffset(t *testing.T) {
	prev := func(offset, completed, failed, capped int) *domain.TopologyWeaveRun {
		return &domain.TopologyWeaveRun{
			BatchOffset: offset, BatchesCompleted: completed, BatchesFailed: failed, BatchesCapped: capped,
		}
	}
	cases := []struct {
		name     string
		previous *domain.TopologyWeaveRun
		planned  int
		want     int
	}{
		{name: "no history starts at zero", previous: nil, planned: 5, want: 0},
		{name: "no planned batches starts at zero", previous: prev(4, 2, 0, 3), planned: 0, want: 0},
		{name: "previous run uncapped resets to zero", previous: prev(0, 5, 0, 0), planned: 5, want: 0},
		{name: "previous capped but nothing executed stays at offset", previous: prev(3, 0, 0, 2), planned: 5, want: 0},
		{name: "advances by completed batches", previous: prev(0, 2, 0, 3), planned: 5, want: 2},
		{name: "failed batches also consume window", previous: prev(0, 1, 1, 3), planned: 5, want: 2},
		{name: "wraps modulo planned batches", previous: prev(4, 2, 0, 3), planned: 5, want: 1},
		{name: "modulo follows current plan size", previous: prev(7, 3, 0, 2), planned: 6, want: 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolvePeriodicBatchOffset(tc.previous, tc.planned); got != tc.want {
				t.Fatalf("resolvePeriodicBatchOffset = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestSelectWeaveBatchWindow(t *testing.T) {
	batches := []weaveBatch{
		{accountID: "acc", region: "r", resources: []domain.Resource{{ID: "r0"}}},
		{accountID: "acc", region: "r", resources: []domain.Resource{{ID: "r1"}}},
		{accountID: "acc", region: "r", resources: []domain.Resource{{ID: "r2"}}},
		{accountID: "acc", region: "r", resources: []domain.Resource{{ID: "r3"}}},
		{accountID: "acc", region: "r", resources: []domain.Resource{{ID: "r4"}}},
	}
	idsOf := func(window []weaveBatch) string {
		ids := make([]string, 0, len(window))
		for _, batch := range window {
			for _, res := range batch.resources {
				ids = append(ids, res.ID)
			}
		}
		return strings.Join(ids, ",")
	}
	if got := idsOf(selectWeaveBatchWindow(batches, 0, 5)); got != "r0,r1,r2,r3,r4" {
		t.Fatalf("full window = %s", got)
	}
	if got := idsOf(selectWeaveBatchWindow(batches, 3, 2)); got != "r3,r4" {
		t.Fatalf("window offset 3 = %s", got)
	}
	if got := idsOf(selectWeaveBatchWindow(batches, 4, 2)); got != "r4,r0" {
		t.Fatalf("wrapping window = %s", got)
	}
	if got := idsOf(selectWeaveBatchWindow(batches, 7, 2)); got != "r2,r3" {
		t.Fatalf("modulo window = %s", got)
	}
	if got := selectWeaveBatchWindow(nil, 0, 2); got != nil {
		t.Fatalf("empty batches should return nil, got %+v", got)
	}
}

// TestPeriodicWeaveRotatesCappedBatchWindow 验证周期触发在 max_batches 上限下轮转覆盖全部
// 计划批次：连续周期轮次从上一已结束周期批次推进偏移，三轮覆盖 5/5 批次；手动触发保持
// 前缀窗口且不推进周期游标。
func TestPeriodicWeaveRotatesCappedBatchWindow(t *testing.T) {
	var mu sync.Mutex
	var prompts []string
	model := &fakeWeaveModelPort{available: true, respond: func(_, userPrompt string) (WeaveModelResult, error) {
		mu.Lock()
		prompts = append(prompts, userPrompt)
		mu.Unlock()
		return WeaveModelResult{Content: `{"edges":[]}`, Tokens: 10, ProviderID: "p-1", Model: "m-1"}, nil
	}}
	fx := newWeaveTestFixture(model, 1, 2)
	for i := 0; i < 5; i++ {
		fx.resources.rows = append(fx.resources.rows,
			weaveTestCloudResource(fmt.Sprintf("res-%d", i), "acc-1", "cn-north-4", "ecs", fmt.Sprintf("cloud-%d", i), nil))
	}
	ctx := context.Background()
	runPeriodic := func(id string, started time.Time) *domain.TopologyWeaveRun {
		run := &domain.TopologyWeaveRun{
			RunID: id, TriggerType: domain.WeaveRunTriggerPeriodic,
			Status: domain.WeaveRunStatusRunning, StartedAt: started,
		}
		if err := fx.runs.Create(ctx, run); err != nil {
			t.Fatalf("create run %s: %v", id, err)
		}
		fx.service.executeRun(ctx, run)
		return run
	}
	runManual := func(id string, started time.Time) *domain.TopologyWeaveRun {
		run := &domain.TopologyWeaveRun{
			RunID: id, TriggerType: domain.WeaveRunTriggerManual,
			Status: domain.WeaveRunStatusRunning, StartedAt: started,
		}
		if err := fx.runs.Create(ctx, run); err != nil {
			t.Fatalf("create run %s: %v", id, err)
		}
		fx.service.executeRun(ctx, run)
		return run
	}

	base := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	run1 := runPeriodic("periodic-1", base)
	if run1.Status != domain.WeaveRunStatusSuccess || run1.BatchCount != 5 ||
		run1.BatchOffset != 0 || run1.BatchesCompleted != 2 || run1.BatchesCapped != 3 {
		t.Fatalf("run1 counters wrong: %+v", run1)
	}
	run2 := runPeriodic("periodic-2", base.Add(time.Hour))
	if run2.BatchOffset != 2 || run2.BatchesCompleted != 2 || run2.BatchesCapped != 3 {
		t.Fatalf("run2 counters wrong: %+v", run2)
	}
	run3 := runPeriodic("periodic-3", base.Add(2*time.Hour))
	if run3.BatchOffset != 4 || run3.BatchesCompleted != 2 || run3.BatchesCapped != 3 {
		t.Fatalf("run3 counters wrong: %+v", run3)
	}
	// 三轮窗口：r0,r1 / r2,r3 / r4,r0 —— 5 个资源全部至少被编织一次。
	mu.Lock()
	allPrompts := strings.Join(prompts, "\n---\n")
	mu.Unlock()
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("res-%d", i)
		if !strings.Contains(allPrompts, id) {
			t.Fatalf("resource %s never appeared in any periodic batch prompt", id)
		}
	}

	// 手动触发仍从计划前缀开始，不消费/不推进周期偏移。
	manual := runManual("manual-1", base.Add(3*time.Hour))
	if manual.BatchOffset != 0 || manual.BatchesCompleted != 2 || manual.BatchesCapped != 3 {
		t.Fatalf("manual run should keep prefix window: %+v", manual)
	}
	// 下一次周期批次仍按上一周期批次（periodic-3 offset 4 + 2 = 1）推进，不受手动批次影响。
	run4 := runPeriodic("periodic-4", base.Add(4*time.Hour))
	if run4.BatchOffset != 1 {
		t.Fatalf("run4 offset = %d, want 1 (manual runs must not advance periodic cursor)", run4.BatchOffset)
	}

	// 全量覆盖（计划批次 <= 上限）时不轮转：offset 归零且全部执行。
	fullFx := newWeaveTestFixture(model, 2, 5)
	for i := 0; i < 4; i++ {
		fullFx.resources.rows = append(fullFx.resources.rows,
			weaveTestCloudResource(fmt.Sprintf("full-%d", i), "acc-1", "cn-north-4", "ecs", fmt.Sprintf("cloud-full-%d", i), nil))
	}
	fullRun := &domain.TopologyWeaveRun{
		RunID: "periodic-full", TriggerType: domain.WeaveRunTriggerPeriodic,
		Status: domain.WeaveRunStatusRunning, StartedAt: base.Add(5 * time.Hour),
	}
	if err := fullFx.runs.Create(ctx, fullRun); err != nil {
		t.Fatalf("create full run: %v", err)
	}
	fullFx.service.executeRun(ctx, fullRun)
	if fullRun.BatchOffset != 0 || fullRun.BatchCount != 2 || fullRun.BatchesCompleted != 2 || fullRun.BatchesCapped != 0 {
		t.Fatalf("uncapped periodic run should start at offset 0 and cover all batches: %+v", fullRun)
	}
}
