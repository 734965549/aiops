package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
)

// 编织端点 HTTP 测试（W3）：鉴权/权限、触发主路径、列表分页形状。

// assetHTTPEmptyWeaveModel 测试模型：恒返回空边集——端点行为不依赖模型输出内容。
type assetHTTPEmptyWeaveModel struct{}

func (assetHTTPEmptyWeaveModel) Available() bool { return true }

func (assetHTTPEmptyWeaveModel) CompleteWeave(_ context.Context, _, _ string) (assetapp.WeaveModelResult, error) {
	return assetapp.WeaveModelResult{Content: `{"edges":[]}`, Tokens: 10, ProviderID: "p-test", Model: "m-test"}, nil
}

type assetHTTPWeaveRunRepo struct {
	rows map[string]*assetdomain.TopologyWeaveRun
}

func newAssetHTTPWeaveRunRepo() *assetHTTPWeaveRunRepo {
	return &assetHTTPWeaveRunRepo{rows: map[string]*assetdomain.TopologyWeaveRun{}}
}

func (r *assetHTTPWeaveRunRepo) Create(_ context.Context, run *assetdomain.TopologyWeaveRun) error {
	cp := *run
	r.rows[run.RunID] = &cp
	return nil
}

func (r *assetHTTPWeaveRunRepo) Update(_ context.Context, run *assetdomain.TopologyWeaveRun) error {
	if _, ok := r.rows[run.RunID]; !ok {
		return assetdomain.ErrNotFound
	}
	cp := *run
	r.rows[run.RunID] = &cp
	return nil
}

func (r *assetHTTPWeaveRunRepo) GetByID(_ context.Context, runID string) (*assetdomain.TopologyWeaveRun, error) {
	if run, ok := r.rows[runID]; ok {
		cp := *run
		return &cp, nil
	}
	return nil, assetdomain.ErrNotFound
}

func (r *assetHTTPWeaveRunRepo) MarkRolledBack(_ context.Context, runID, userID string, at time.Time) error {
	if run, ok := r.rows[runID]; ok {
		t := at.UTC()
		run.RolledBackAt = &t
		run.RolledBackBy = userID
		return nil
	}
	return assetdomain.ErrNotFound
}

func (r *assetHTTPWeaveRunRepo) List(_ context.Context, filter assetdomain.WeaveRunFilter) ([]assetdomain.TopologyWeaveRun, int64, error) {
	out := make([]assetdomain.TopologyWeaveRun, 0, len(r.rows))
	for _, run := range r.rows {
		if filter.Status != "" && run.Status != filter.Status {
			continue
		}
		out = append(out, *run)
	}
	return out, int64(len(out)), nil
}

func (r *assetHTTPWeaveRunRepo) LatestFinishedByTrigger(_ context.Context, triggerType, excludeRunID string) (*assetdomain.TopologyWeaveRun, error) {
	var best *assetdomain.TopologyWeaveRun
	for _, run := range r.rows {
		if run.TriggerType != triggerType || run.RunID == excludeRunID {
			continue
		}
		if run.Status != assetdomain.WeaveRunStatusSuccess && run.Status != assetdomain.WeaveRunStatusFailed {
			continue
		}
		if best == nil || run.StartedAt.After(best.StartedAt) {
			best = run
		}
	}
	if best == nil {
		return nil, assetdomain.ErrNotFound
	}
	cp := *best
	return &cp, nil
}

func TestWeaveRuns_UnauthenticatedAndPermissionDenied(t *testing.T) {
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/assets/topology/weave-runs"},
		{http.MethodGet, "/api/assets/topology/weave-runs"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		engine, _, _, _ := newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: true})
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s unauthenticated status=%d, want 401", tc.method, tc.path, w.Code)
		}

		engine, token, _, _ := newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: false})
		req = httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w = httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s forbidden status=%d, want 403", tc.method, tc.path, w.Code)
		}
	}
}

func TestWeaveTriggerAndListLifecycle(t *testing.T) {
	engine, token, apps, resources := newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: true})
	apps.apps = append(apps.apps, assetdomain.Application{ID: "app-1", Name: "payment"})
	// 两个活跃云资源构成最小可编织分区。
	resources.rows = append(resources.rows,
		assetdomain.Resource{ID: "res-1", ApplicationID: "app-1", Name: "ecs-a", Source: assetdomain.ResourceSourceCloudSync,
			IntegrationAccountID: "acc-1", Region: "cn-north-4", CloudResourceType: "ecs", CloudResourceID: "c1", SyncStatus: "active"},
		assetdomain.Resource{ID: "res-2", ApplicationID: "app-1", Name: "rds-a", Source: assetdomain.ResourceSourceCloudSync,
			IntegrationAccountID: "acc-1", Region: "cn-north-4", CloudResourceType: "rds", CloudResourceID: "c2", SyncStatus: "active"},
	)

	req := httptest.NewRequest(http.MethodPost, "/api/assets/topology/weave-runs", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("trigger status=%d body=%s", w.Code, w.Body.String())
	}
	var triggered weaveRunDTO
	if err := json.Unmarshal(decodeAssetEnvelope(t, w.Body.Bytes()).Data, &triggered); err != nil {
		t.Fatalf("decode triggered run: %v", err)
	}
	if triggered.RunID == "" || triggered.TriggerType != "manual" {
		t.Fatalf("unexpected triggered run: %+v", triggered)
	}

	// 后台执行（in-memory 依赖毫秒级完成）：轮询列表直至 success。
	deadline := time.Now().Add(3 * time.Second)
	var listed []weaveRunDTO
	for time.Now().Before(deadline) {
		listed = listWeaveRunsForTest(t, engine, token)
		if len(listed) == 1 && listed[0].Status == "success" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(listed) != 1 {
		t.Fatalf("list should have 1 run, got %d", len(listed))
	}
	final := listed[0]
	if final.Status != "success" {
		t.Fatalf("run never reached success: %+v", final)
	}
	if final.ProviderID != "p-test" || final.TokensUsed == 0 || final.FinishedAt == nil {
		t.Fatalf("run audit fields incomplete: %+v", final)
	}
	if final.ResourceCount != 2 || final.BatchCount != 1 {
		t.Fatalf("run scale counters wrong: %+v", final)
	}
}

func listWeaveRunsForTest(t *testing.T, engine interface {
	ServeHTTP(http.ResponseWriter, *http.Request)
}, token string) []weaveRunDTO {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/assets/topology/weave-runs", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", w.Code, w.Body.String())
	}
	var page struct {
		Items []weaveRunDTO `json:"items"`
	}
	if err := json.Unmarshal(decodeAssetEnvelope(t, w.Body.Bytes()).Data, &page); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	return page.Items
}

// 回滚端点 HTTP 测试（W5）：API 面全链路——触发→回滚→幂等→不存在批次。
// 边删除语义由服务层测试钉扎（fake 模型产出空边集，此处删除计数恒 0）。

func weaveRollbackForTest(t *testing.T, engine interface {
	ServeHTTP(http.ResponseWriter, *http.Request)
}, token, runID string) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/assets/topology/weave-runs/"+runID+"/rollback", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w.Code, w.Body.Bytes()
}

func TestWeaveRollbackEndpointLifecycle(t *testing.T) {
	engine, token, apps, resources := newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: true})
	apps.apps = append(apps.apps, assetdomain.Application{ID: "app-1", Name: "payment"})
	resources.rows = append(resources.rows,
		assetdomain.Resource{ID: "res-1", ApplicationID: "app-1", Name: "ecs-a", Source: assetdomain.ResourceSourceCloudSync,
			IntegrationAccountID: "acc-1", Region: "cn-north-4", CloudResourceType: "ecs", CloudResourceID: "c1", SyncStatus: "active"},
	)

	// 触发一轮并等终态。
	req := httptest.NewRequest(http.MethodPost, "/api/assets/topology/weave-runs", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("trigger status=%d", w.Code)
	}
	var triggered weaveRunDTO
	if err := json.Unmarshal(decodeAssetEnvelope(t, w.Body.Bytes()).Data, &triggered); err != nil {
		t.Fatalf("decode: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		listed := listWeaveRunsForTest(t, engine, token)
		if len(listed) == 1 && listed[0].Status == "success" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 回滚：成功形状——run 投影带回滚留痕、edges_deleted、already_rolled_back=false。
	code, body := weaveRollbackForTest(t, engine, token, triggered.RunID)
	if code != http.StatusOK {
		t.Fatalf("rollback status=%d body=%s", code, string(body))
	}
	var result struct {
		Run               weaveRunDTO `json:"run"`
		EdgesDeleted      int64       `json:"edges_deleted"`
		AlreadyRolledBack bool        `json:"already_rolled_back"`
	}
	if err := json.Unmarshal(decodeAssetEnvelope(t, body).Data, &result); err != nil {
		t.Fatalf("decode rollback: %v", err)
	}
	if result.AlreadyRolledBack || result.Run.RolledBackAt == nil {
		t.Fatalf("first rollback should stamp run: %+v", result)
	}

	// 重复回滚幂等：already_rolled_back=true，留痕不变。
	code, body = weaveRollbackForTest(t, engine, token, triggered.RunID)
	if code != http.StatusOK {
		t.Fatalf("repeat rollback status=%d", code)
	}
	var repeat struct {
		AlreadyRolledBack bool `json:"already_rolled_back"`
	}
	if err := json.Unmarshal(decodeAssetEnvelope(t, body).Data, &repeat); err != nil {
		t.Fatalf("decode repeat: %v", err)
	}
	if !repeat.AlreadyRolledBack {
		t.Fatalf("repeat should be marked already_rolled_back")
	}

	// 列表投影可见回滚状态（运维不翻审计即知）。
	listed := listWeaveRunsForTest(t, engine, token)
	if len(listed) != 1 || listed[0].RolledBackAt == nil || listed[0].RolledBackBy == "" {
		t.Fatalf("list projection should carry rollback stamp: %+v", listed)
	}

	// 不存在批次：404。
	code, _ = weaveRollbackForTest(t, engine, token, "run-nonexistent")
	if code != http.StatusNotFound {
		t.Fatalf("nonexistent run rollback status=%d want 404", code)
	}

	// 未认证：401。
	req = httptest.NewRequest(http.MethodPost, "/api/assets/topology/weave-runs/x/rollback", strings.NewReader(`{}`))
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated rollback status=%d want 401", w.Code)
	}
}
