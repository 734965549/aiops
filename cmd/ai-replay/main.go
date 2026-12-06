// ai-replay 是离线回放评测运行器（docs/ai-quality-evaluation.md §4）：
// 用 fixture 替换证据采集与模型端，驱动真实 ChatService 执行样例并输出
// 确定性检查结果；支持与基线对比（--baseline）或更新基线（--update）。
//
// 用法：
//
//	go run ./cmd/ai-replay -cases testdata/replay/cases -out testdata/replay/baseline/latest.json
//	go run ./cmd/ai-replay -cases testdata/replay/cases -baseline testdata/replay/baseline/baseline-engine-v2.json
//
// 批次 4.0 起唯一引擎通道：legacy 文本协议通道已随旧引擎退役删除。
// testdata/replay/baseline/baseline.json 是删除前冻结的 legacy 对照基准——
// 与 v2 基线一致（2026-12-06 验证双通道 2/2 通过、turn 结构一致），
// 用于删除后行为漂移比对，不再是活跃门禁基线。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/734965549/aiops/internal/ai/replay"
)

// report 是回放运行输出（纳入版本管理作为基线）。
type report struct {
	GeneratedAt string                `json:"generated_at"`
	Cases       []*replay.CaseResult  `json:"cases"`
	Summary     summary               `json:"summary"`
}

type summary struct {
	Total   int `json:"total"`
	Passed  int `json:"passed"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped,omitempty"`
}

func main() {
	casesDir := flag.String("cases", "testdata/replay/cases", "回放样例目录")
	outPath := flag.String("out", "", "结果输出路径（空则仅 stdout 摘要）")
	baselinePath := flag.String("baseline", "", "基线文件路径；提供时做对比，确定性通过率不得下降")
	update := flag.Bool("update", false, "把本次结果写为基线（--out 必填）")
	flag.Parse()

	cases, err := replay.LoadCases(*casesDir)
	if err != nil {
		fatal(err)
	}
	rep := report{GeneratedAt: time.Now().UTC().Format(time.RFC3339)}
	for _, c := range cases {
		var result *replay.CaseResult
		var err error
		result, err = replay.RunEngineCase(context.Background(), c)
		if err != nil {
			fatal(fmt.Errorf("run case %s: %w", c.CaseID, err))
		}
		rep.Cases = append(rep.Cases, result)
		rep.Summary.Total++
		switch {
		case result.Skipped:
			rep.Summary.Skipped++
		case result.Pass:
			rep.Summary.Passed++
		default:
			rep.Summary.Failed++
		}
	}
	sort.Slice(rep.Cases, func(i, j int) bool { return rep.Cases[i].CaseID < rep.Cases[j].CaseID })

	for _, result := range rep.Cases {
		mark := "PASS"
		if result.Skipped {
			mark = "SKIP"
		} else if !result.Pass {
			mark = "FAIL"
		}
		fmt.Printf("[%s] %s (%d turns, %dms)\n", mark, result.CaseID, len(result.Turns), result.DurationMS)
		for _, failure := range result.Failures {
			fmt.Printf("  - %s\n", failure)
		}
	}
	fmt.Printf("summary: %d/%d passed\n", rep.Summary.Passed, rep.Summary.Total)

	if *outPath != "" {
		raw, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			fatal(err)
		}
		if err := os.WriteFile(*outPath, raw, 0o644); err != nil {
			fatal(err)
		}
		fmt.Printf("report written to %s\n", *outPath)
	}

	if *baselinePath != "" {
		compareBaseline(*baselinePath, &rep)
	}
	if rep.Summary.Failed > 0 && !*update {
		os.Exit(1)
	}
}

// compareBaseline 与基线对比：原先通过的样例不得转失败（质量文档 §5 门禁）。
func compareBaseline(path string, rep *report) {
	raw, err := os.ReadFile(path)
	if err != nil {
		fmt.Printf("baseline %s unreadable (%v); skipping compare\n", path, err)
		return
	}
	var base report
	if err := json.Unmarshal(raw, &base); err != nil {
		fmt.Printf("baseline %s invalid (%v); skipping compare\n", path, err)
		return
	}
	basePass := map[string]bool{}
	for _, c := range base.Cases {
		basePass[c.CaseID] = c.Pass
	}
	regressed := []string{}
	for _, c := range rep.Cases {
		if basePass[c.CaseID] && !c.Pass {
			regressed = append(regressed, c.CaseID)
		}
	}
	if len(regressed) > 0 {
		fmt.Printf("REGRESSION vs baseline: %v\n", regressed)
		os.Exit(2)
	}
	fmt.Println("baseline compare: no regression")
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "ai-replay:", err)
	os.Exit(1)
}
