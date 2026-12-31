package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	changeapp "github.com/734965549/aiops/internal/change/application"
	"github.com/734965549/aiops/internal/change/domain"
	identityapp "github.com/734965549/aiops/internal/identity/application"
	"github.com/734965549/aiops/internal/server"
	"github.com/734965549/aiops/pkg/auth"
	"github.com/734965549/aiops/pkg/config"
	"github.com/gin-gonic/gin"
)

type fakeReleaseHTTPAuthorizer struct {
	allowed bool
	last    identityapp.AuthorizationInput
}

func (f *fakeReleaseHTTPAuthorizer) Authorize(_ context.Context, in identityapp.AuthorizationInput) (*identityapp.AuthorizationResult, error) {
	f.last = in
	return &identityapp.AuthorizationResult{Allowed: f.allowed}, nil
}

type fakeReleaseHTTPRepo struct {
	rows map[string]*domain.ReleaseEvent
}

func (r *fakeReleaseHTTPRepo) CreateManual(_ context.Context, event *domain.ReleaseEvent) error {
	for _, row := range r.rows {
		if row.EventID == event.EventID || (row.SourceID == event.SourceID && row.ExternalID == event.ExternalID) {
			return domain.ErrReleaseEventExists
		}
	}
	cp := *event
	r.rows[event.SourceID+"\x00"+event.ExternalID] = &cp
	return nil
}

func (r *fakeReleaseHTTPRepo) UpsertDetected(_ context.Context, event *domain.ReleaseEvent) (bool, error) {
	key := event.SourceID + "\x00" + event.ExternalID
	if _, ok := r.rows[key]; ok {
		return false, nil
	}
	cp := *event
	r.rows[key] = &cp
	return true, nil
}

func (r *fakeReleaseHTTPRepo) UpdateEnrichment(_ context.Context, _, _, _, _ string, _ time.Time) (bool, error) {
	return false, nil
}

func (r *fakeReleaseHTTPRepo) AdvanceStatus(_ context.Context, _, _ string, _ domain.ReleaseStatus, _ *time.Time, _ time.Time) (bool, error) {
	return false, nil
}

func (r *fakeReleaseHTTPRepo) List(_ context.Context, filter changeapp.ReleaseEventFilter) ([]domain.ReleaseEvent, int64, error) {
	out := []domain.ReleaseEvent{}
	for _, row := range r.rows {
		if filter.Kind != "" && string(row.Kind) != filter.Kind {
			continue
		}
		if filter.ServiceName != "" && row.ServiceName != filter.ServiceName {
			continue
		}
		out = append(out, *row)
	}
	total := int64(len(out))
	if filter.Offset >= len(out) {
		return []domain.ReleaseEvent{}, total, nil
	}
	out = out[filter.Offset:]
	if filter.Limit > 0 && filter.Limit < len(out) {
		out = out[:filter.Limit]
	}
	return out, total, nil
}

type fakeReleaseHTTPLease struct {
	lastOK *time.Time
}

func (f *fakeReleaseHTTPLease) Acquire(context.Context, string, string, time.Duration) (bool, error) {
	return true, nil
}
func (f *fakeReleaseHTTPLease) Renew(context.Context, string, string, time.Duration) (bool, error) {
	return true, nil
}
func (f *fakeReleaseHTTPLease) Release(context.Context, string, string) error { return nil }
func (f *fakeReleaseHTTPLease) MarkResult(context.Context, string, string, time.Time, bool, string) (bool, error) {
	return true, nil
}
func (f *fakeReleaseHTTPLease) Freshness(context.Context, string) (*changeapp.ReleaseSyncFreshness, error) {
	return &changeapp.ReleaseSyncFreshness{LastSuccessAt: f.lastOK}, nil
}

func newReleaseHTTPEngine(t *testing.T, authz *fakeReleaseHTTPAuthorizer, lease *fakeReleaseHTTPLease) (*gin.Engine, string, *fakeReleaseHTTPRepo) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	jwtMgr, err := auth.NewJWTManager(auth.Options{
		Secret: "release-event-http-test-secret-length", Issuer: "aiops-test",
		AccessTTL: time.Hour, RefreshTTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("jwt manager: %v", err)
	}
	token, _, err := jwtMgr.IssueAccess(auth.IssueOptions{UserID: "user-1", Username: "alice"})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	repo := &fakeReleaseHTTPRepo{rows: map[string]*domain.ReleaseEvent{}}
	svc := changeapp.NewReleaseEventService(repo)
	svc.SetLeaseStore(lease)
	handler := NewHandler(nil)
	handler.SetReleaseEventService(svc)
	registrar := NewRegistrar(handler, authz)
	engine := server.NewEngine(server.Options{
		Cfg: &config.Config{
			App:      config.AppConfig{Env: "dev", Timezone: "Asia/Shanghai"},
			Server:   config.ServerConfig{Port: 8080},
			Database: config.DatabaseConfig{Host: "127.0.0.1", Name: "aiops", SSLMode: "disable"},
			Auth:     config.AuthConfig{JWTSecret: config.DefaultJWTSecretPlaceholder},
		},
		Authenticator: auth.NewJWTAuthenticator(jwtMgr),
		Registrars:    []server.RouteRegistrar{registrar},
		StartedAt:     time.Now(),
	})
	return engine, token, repo
}

type releaseHTTPEnvelope struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
	Data    json.RawMessage `json:"data"`
}

func decodeReleaseHTTPEnvelope(t *testing.T, body []byte) releaseHTTPEnvelope {
	t.Helper()
	var env releaseHTTPEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("decode envelope: %v body=%s", err, string(body))
	}
	return env
}

func TestReleaseEventsHTTP_UnauthenticatedAndPermissionDenied(t *testing.T) {
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/changes/release-events"},
		{http.MethodPost, "/api/changes/release-events"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		engine, _, _ := newReleaseHTTPEngine(t, &fakeReleaseHTTPAuthorizer{allowed: true}, &fakeReleaseHTTPLease{})
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s unauthenticated status=%d body=%s", tc.method, tc.path, w.Code, w.Body.String())
		}

		authz := &fakeReleaseHTTPAuthorizer{allowed: false}
		engine, token, _ := newReleaseHTTPEngine(t, authz, &fakeReleaseHTTPLease{})
		req = httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w = httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s forbidden status=%d body=%s", tc.method, tc.path, w.Code, w.Body.String())
		}
		wantAction := "read"
		if tc.method == http.MethodPost {
			wantAction = "write"
		}
		if authz.last.Resource != "changes" || authz.last.Action != wantAction {
			t.Fatalf("%s %s authz=%+v", tc.method, tc.path, authz.last)
		}
	}
}

func TestReleaseEventsHTTP_ManualCreateListAndStaticRoute(t *testing.T) {
	recent := time.Date(2026, 12, 31, 9, 55, 0, 0, time.UTC)
	authz := &fakeReleaseHTTPAuthorizer{allowed: true}
	engine, token, _ := newReleaseHTTPEngine(t, authz, &fakeReleaseHTTPLease{lastOK: &recent})
	started := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	body := `{"service_name":"legacy-billing","environment":"prod","kind":"release","started_at":"` + started.Format(time.RFC3339) + `","external_id":"manual-http-1","images_before":["repo/billing:v1"],"images_after":["repo/billing:v2"]}`
	req := httptest.NewRequest(http.MethodPost, "/api/changes/release-events", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	env := decodeReleaseHTTPEnvelope(t, w.Body.Bytes())
	if env.Code != "OK" {
		t.Fatalf("create envelope=%+v body=%s", env, w.Body.String())
	}
	var created struct {
		EventID      string   `json:"event_id"`
		Origin       string   `json:"origin"`
		Status       string   `json:"status"`
		OperatorName string   `json:"operator_name"`
		StartedAt    string   `json:"started_at"`
		ImagesAfter  []string `json:"images_after"`
	}
	if err := json.Unmarshal(env.Data, &created); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	if created.EventID == "" || created.Origin != "manual" || created.Status != "success" || created.OperatorName != "alice" {
		t.Fatalf("created = %+v", created)
	}
	if !strings.HasPrefix(created.StartedAt, "2026-12-01T03:00:00") || len(created.ImagesAfter) != 1 {
		t.Fatalf("created started/images = %+v", created)
	}

	// 重复 external_id 第二次 -> 409 ALREADY_EXISTS。
	req = httptest.NewRequest(http.MethodPost, "/api/changes/release-events", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusConflict || decodeReleaseHTTPEnvelope(t, w.Body.Bytes()).Code != "ALREADY_EXISTS" {
		t.Fatalf("duplicate status=%d body=%s", w.Code, w.Body.String())
	}

	// GET 列表：静态路径 `/release-events` 不被 `/:id` 吞掉，返回分页与新鲜度字段。
	req = httptest.NewRequest(http.MethodGet, "/api/changes/release-events?service_name=legacy-billing&kind=release&page=1&page_size=10", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", w.Code, w.Body.String())
	}
	env = decodeReleaseHTTPEnvelope(t, w.Body.Bytes())
	var list struct {
		Items []struct {
			EventID     string `json:"event_id"`
			ServiceName string `json:"service_name"`
		} `json:"items"`
		Total         int64   `json:"total"`
		Page          int     `json:"page"`
		PageSize      int     `json:"page_size"`
		LastSuccessAt *string `json:"last_success_at"`
		Stale         bool    `json:"stale"`
	}
	if err := json.Unmarshal(env.Data, &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].ServiceName != "legacy-billing" || list.Page != 1 || list.PageSize != 10 {
		t.Fatalf("list = %+v", list)
	}
	if list.LastSuccessAt == nil || list.Stale {
		t.Fatalf("freshness = %+v", list)
	}

	// 既有 /:id 路由仍能匹配（service 未装配时返回 503，而不是 404 或被静态路径抢占）。
	req = httptest.NewRequest(http.MethodGet, "/api/changes/chg-1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /api/changes/chg-1 status=%d body=%s, want 503 from change handler", w.Code, w.Body.String())
	}
}

func TestReleaseEventsHTTP_InvalidParameters(t *testing.T) {
	authz := &fakeReleaseHTTPAuthorizer{allowed: true}
	engine, token, _ := newReleaseHTTPEngine(t, authz, &fakeReleaseHTTPLease{})
	cases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"bad started_from", http.MethodGet, "/api/changes/release-events?started_from=not-a-time", ""},
		{"reversed range", http.MethodGet, "/api/changes/release-events?started_from=2026-12-02T00:00:00Z&started_to=2026-12-01T00:00:00Z", ""},
		{"invalid kind filter", http.MethodGet, "/api/changes/release-events?kind=nope", ""},
		{"missing service_name", http.MethodPost, "/api/changes/release-events", `{"started_at":"2026-12-01T03:00:00Z"}`},
		{"bad started_at", http.MethodPost, "/api/changes/release-events", `{"service_name":"svc","started_at":"yesterday"}`},
		{"bad finished_at", http.MethodPost, "/api/changes/release-events", `{"service_name":"svc","started_at":"2026-12-01T03:00:00Z","finished_at":"bad"}`},
		{"finished before started", http.MethodPost, "/api/changes/release-events", `{"service_name":"svc","started_at":"2026-12-01T03:00:00Z","finished_at":"2026-12-01T02:00:00Z"}`},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s status=%d body=%s, want 400", tc.name, w.Code, w.Body.String())
		}
		if code := decodeReleaseHTTPEnvelope(t, w.Body.Bytes()).Code; code != "INVALID_ARGUMENT" {
			t.Fatalf("%s code=%s, want INVALID_ARGUMENT", tc.name, code)
		}
	}
}
