package huawei

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCodeArtsPipelineClientListsPipelinesAndRuns(t *testing.T) {
	var pipelineBodies []string
	var runBodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/pipeline-runs/list"):
			runBodies = append(runBodies, string(body))
			_, _ = w.Write([]byte(`{"pipeline_runs":[
				{"pipeline_id":"p1","pipeline_run_id":"r1","executor_name":"alice","status":"COMPLETED",
				 "build_params":{"commit_id":"abc123","message":"should-not-be-kept","git_url":"https://repo"},
				 "detail_url":"https://codearts/detail/1","start_time":1767225600000,"end_time":1767225900000}
			],"total":1}`))
		case strings.Contains(r.URL.Path, "/pipelines/list"):
			pipelineBodies = append(pipelineBodies, string(body))
			_, _ = w.Write([]byte(`{"pipelines":[{"pipeline_id":"p1","name":"orders"}],"total":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	from := time.Unix(1767220000, 0)
	to := time.Unix(1767230000, 0)
	runs, err := NewCodeArtsPipelineClient().ListPipelineRuns(context.Background(), testCredential(), "proj-1", "cn-south-1", "", from, to, []string{"orders"})
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("expected 1 run: %+v", runs)
	}
	run := runs[0]
	if run.PipelineName != "orders" || run.RunID != "r1" || run.OperatorName != "alice" || run.CommitID != "abc123" || run.ChangeURL != "https://codearts/detail/1" {
		t.Fatalf("run mapping wrong: %+v", run)
	}
	if run.StartTime == nil || run.StartTime.Unix() != 1767225600 || run.EndTime == nil || run.EndTime.Unix() != 1767225900 {
		t.Fatalf("time parsing wrong: start=%v end=%v", run.StartTime, run.EndTime)
	}
	if len(pipelineBodies) == 0 || !strings.Contains(pipelineBodies[0], `"name":"orders"`) {
		t.Fatalf("service name filter missing: %v", pipelineBodies)
	}
	if len(runBodies) == 0 {
		t.Fatal("pipeline runs not requested")
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(runBodies[0]), &sent); err != nil {
		t.Fatalf("decode run body: %v", err)
	}
	if _, ok := sent["start_time"]; !ok {
		t.Fatalf("run time window missing: %v", sent)
	}
	// 提交说明/代码仓地址不得进入规范化结果结构（结构无字段，仅验证序列化视图不包含）。
	raw, _ := json.Marshal(run)
	if strings.Contains(string(raw), "should-not-be-kept") || strings.Contains(string(raw), "git_url") {
		t.Fatalf("sensitive build params leaked: %s", raw)
	}
}
