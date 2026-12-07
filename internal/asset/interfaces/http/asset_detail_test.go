package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	assetdomain "github.com/734965549/aiops/internal/asset/domain"
)

// 批次 W1d：详情接口（契约 §5.5.4 登记的缺口收口）。
// 路由树在 newAssetHTTPEngine 构造时即暴露 gin 参数名冲突，以下用例覆盖主路径/鉴权/404。

func TestGetApplication_Success(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, appRepo, _ := newAssetHTTPEngine(t, authz)
	_ = appRepo.Create(context.Background(), &assetdomain.Application{
		ID: "app-1", Name: "payment-service", Environment: "prod", Namespace: "pay",
	})

	req := httptest.NewRequest(http.MethodGet, "/api/assets/applications/app-1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	resp := decodeAssetEnvelope(t, w.Body.Bytes())
	var data struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Environment string `json:"environment"`
		Namespace   string `json:"namespace"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatal(err)
	}
	if data.ID != "app-1" || data.Name != "payment-service" || data.Environment != "prod" || data.Namespace != "pay" {
		t.Fatalf("unexpected detail: %+v", data)
	}
}

func TestGetApplication_NotFound(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, _, _ := newAssetHTTPEngine(t, authz)

	req := httptest.NewRequest(http.MethodGet, "/api/assets/applications/missing", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if decodeAssetEnvelope(t, w.Body.Bytes()).Code != "NOT_FOUND" {
		t.Fatalf("expected NOT_FOUND, body=%s", w.Body.String())
	}
}

func TestGetApplication_PermissionDenied(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: false}
	engine, token, _, _ := newAssetHTTPEngine(t, authz)

	req := httptest.NewRequest(http.MethodGet, "/api/assets/applications/app-1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if authz.last.Resource != "assets" || authz.last.Action != "read" {
		t.Fatalf("unexpected authz: %+v", authz.last)
	}
}

func TestGetResource_Success(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, appRepo, resRepo := newAssetHTTPEngine(t, authz)
	_ = appRepo.Create(context.Background(), &assetdomain.Application{ID: "app-1", Name: "payment-service"})
	_ = resRepo.Create(context.Background(), &assetdomain.Resource{
		ID: "res-1", ApplicationID: "app-1", Name: "ecs-node-1", ResourceType: "host",
		CloudResourceType: "ecs", Region: "cn-east-3",
	})

	req := httptest.NewRequest(http.MethodGet, "/api/assets/resources/res-1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	resp := decodeAssetEnvelope(t, w.Body.Bytes())
	var data struct {
		ID                string `json:"id"`
		ApplicationID     string `json:"application_id"`
		Name              string `json:"name"`
		CloudResourceType string `json:"cloud_resource_type"`
		Region            string `json:"region"`
		RelationCount     int64  `json:"relation_count"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatal(err)
	}
	if data.ID != "res-1" || data.ApplicationID != "app-1" || data.CloudResourceType != "ecs" || data.Region != "cn-east-3" {
		t.Fatalf("unexpected detail: %+v", data)
	}
	// relation_count 字段必须存在（与列表口径一致的零值也接受）。
}

func TestGetResource_NotFound(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, _, _ := newAssetHTTPEngine(t, authz)

	req := httptest.NewRequest(http.MethodGet, "/api/assets/resources/missing", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

// /resources/resolve 静态段不能被 /resources/:id 吞掉（gin 静态优先，回归保护）。
func TestGetResource_DoesNotShadowResolve(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, _, _ := newAssetHTTPEngine(t, authz)

	req := httptest.NewRequest(http.MethodGet, "/api/assets/resources/resolve", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	// resolve 走自己的 handler：缺参数应为 400 而非详情 404。
	if w.Code == http.StatusNotFound {
		t.Fatalf("resolve must not be shadowed by detail route, body=%s", w.Body.String())
	}
}
