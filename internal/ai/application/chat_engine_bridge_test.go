package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

func TestEngineToolExecutorUnknownTool(t *testing.T) {
	// 未注册工具（含执行类）：拒绝观测落账（审计连续性与 legacy 一致），
	// 拒绝原因经工具结果如实反馈模型。
	data := &chatContextData{}
	x := &engineToolExecutor{
		svc:     &ChatService{},
		session: &domain.Session{},
		data:    data,
	}
	result, err := x.Execute(context.Background(), toolgateway.NativeToolCall{CallID: "c1", Name: "nonexistent.tool"})
	if err != nil {
		t.Fatal(err)
	}
	if result.CallID != "c1" || !strings.Contains(result.Content, "not allowed") {
		t.Fatalf("denial must be reported in content: %+v", result)
	}
	if len(data.ToolCalls) != 1 || data.ToolCalls[0].Allowed || data.ToolCalls[0].Status != "denied" {
		t.Fatalf("denied observation must be recorded: %+v", data.ToolCalls)
	}
}

func TestEngineToolExecutorHarvestsObservation(t *testing.T) {
	data := &chatContextData{}
	x := &engineToolExecutor{
		svc:     &ChatService{},
		session: &domain.Session{},
		data:    data,
	}
	// 用 alarm.analyze 路径验证收割：alerts 为 nil 时执行器产生 denied/unavailable 观测，
	// 桥接仍须把该观测内容回填模型而非报错——与文本协议循环语义一致。
	result, err := x.Execute(context.Background(), toolgateway.NativeToolCall{
		CallID: "c2", Name: chatToolAlarmAnalyze, ArgumentsJSON: `{}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Content, chatToolAlarmAnalyze) {
		t.Fatalf("result must carry tool code: %s", result.Content)
	}
	if len(data.Observations) == 0 {
		t.Fatal("executor must append observation to shared context")
	}
}

func TestToolResultContentIncludesReason(t *testing.T) {
	content := toolResultContent("metrics.query", false, "permission denied", nil)
	if !strings.Contains(content, "permission denied") || !strings.Contains(content, `"allowed":false`) {
		t.Fatalf("denied content must carry reason: %s", content)
	}
}

func TestNativeToolSpecsExcludeExecutionTools(t *testing.T) {
	specs := nativeToolSpecsFromRegistry()
	if len(specs) == 0 {
		t.Fatal("specs must not be empty")
	}
	for _, spec := range specs {
		if strings.Contains(spec.Name, "execution") || strings.Contains(spec.Name, "propose") {
			t.Fatalf("execution tools must never be model-visible: %s", spec.Name)
		}
		if spec.Description == "" {
			t.Fatalf("tool %s missing description", spec.Name)
		}
	}
}

func TestEngineEvidenceSinkNoop(t *testing.T) {
	if err := (engineEvidenceSink{}).Record(context.Background(), engine.Evidence{EvidenceID: "ev-1", Type: "metrics", Status: "ok"}); err != nil {
		t.Fatalf("sink must be idempotent noop: %v", err)
	}
}
