package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	assetdomain "github.com/734965549/aiops/internal/asset/domain"
)

type assetHTTPTestWeaveSettingRepo struct {
	row *assetdomain.WeaveRuntimeSetting
}

func (r *assetHTTPTestWeaveSettingRepo) Get(context.Context) (*assetdomain.WeaveRuntimeSetting, error) {
	if r.row == nil {
		return nil, assetdomain.ErrNotFound
	}
	cp := *r.row
	return &cp, nil
}

func (r *assetHTTPTestWeaveSettingRepo) Upsert(_ context.Context, setting *assetdomain.WeaveRuntimeSetting) error {
	now := time.Now().UTC()
	cp := *setting
	cp.CreatedAt = now
	cp.UpdatedAt = now
	r.row = &cp
	return nil
}

type weaveSettingsResponse struct {
	WeaveEnabled             bool    `json:"weave_enabled"`
	LifecycleEnabled         bool    `json:"lifecycle_enabled"`
	ConfigWeaveEnabled       bool    `json:"config_weave_enabled"`
	ConfigLifecycleEnabled   bool    `json:"config_lifecycle_enabled"`
	WeaveIntervalSeconds     int     `json:"weave_interval_seconds"`
	LifecycleIntervalSeconds int     `json:"lifecycle_interval_seconds"`
	UpdatedBy                string  `json:"updated_by"`
	UpdatedAt                *string `json:"updated_at"`
}

func TestWeaveSettings_UnauthenticatedAndPermissionDenied(t *testing.T) {
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/assets/topology/weave-settings"},
		{http.MethodPut, "/api/assets/topology/weave-settings"},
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

func TestWeaveSettings_GetAndUpdate(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, _, _ := newAssetHTTPEngine(t, authz)

	req := httptest.NewRequest(http.MethodGet, "/api/assets/topology/weave-settings", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("get settings status=%d body=%s", w.Code, w.Body.String())
	}
	env := decodeAssetEnvelope(t, w.Body.Bytes())
	if env.Code != "OK" {
		t.Fatalf("get settings code=%s body=%s", env.Code, w.Body.String())
	}
	var got weaveSettingsResponse
	if err := json.Unmarshal(env.Data, &got); err != nil {
		t.Fatalf("decode settings data: %v", err)
	}
	if !got.WeaveEnabled || !got.LifecycleEnabled || !got.ConfigWeaveEnabled || !got.ConfigLifecycleEnabled {
		t.Fatalf("default settings should be enabled: %+v", got)
	}
	if got.WeaveIntervalSeconds != 21600 || got.LifecycleIntervalSeconds != 3600 {
		t.Fatalf("interval projection mismatch: %+v", got)
	}

	req = httptest.NewRequest(http.MethodPut, "/api/assets/topology/weave-settings", strings.NewReader(`{"weave_enabled":false}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("update settings status=%d body=%s", w.Code, w.Body.String())
	}
	env = decodeAssetEnvelope(t, w.Body.Bytes())
	if err := json.Unmarshal(env.Data, &got); err != nil {
		t.Fatalf("decode updated settings: %v", err)
	}
	if got.WeaveEnabled || !got.LifecycleEnabled {
		t.Fatalf("weave should be disabled while lifecycle stays enabled: %+v", got)
	}
	if got.UpdatedBy != "user-1" || got.UpdatedAt == nil {
		t.Fatalf("update metadata missing: %+v", got)
	}
	if authz.last.Resource != "assets" || authz.last.Action != "write" {
		t.Fatalf("update should require assets write permission: %+v", authz.last)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/assets/topology/weave-settings", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	env = decodeAssetEnvelope(t, w.Body.Bytes())
	if err := json.Unmarshal(env.Data, &got); err != nil {
		t.Fatalf("decode persisted settings: %v", err)
	}
	if got.WeaveEnabled || !got.LifecycleEnabled {
		t.Fatalf("persisted setting should be returned by GET: %+v", got)
	}
}

func TestWeaveSettings_UpdateRejectsInvalidBody(t *testing.T) {
	engine, token, _, _ := newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: true})
	req := httptest.NewRequest(http.MethodPut, "/api/assets/topology/weave-settings", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty body status=%d body=%s, want 400", w.Code, w.Body.String())
	}
	if decodeAssetEnvelope(t, w.Body.Bytes()).Code != "INVALID_ARGUMENT" {
		t.Fatalf("empty body code want INVALID_ARGUMENT, body=%s", w.Body.String())
	}
}
