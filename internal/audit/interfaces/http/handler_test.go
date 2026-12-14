package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	auditapp "github.com/734965549/aiops/internal/audit/application"
	"github.com/734965549/aiops/internal/audit/domain"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	"github.com/gin-gonic/gin"
)

type fakeExportStreamer struct {
	batches [][]domain.OperationAudit
	err     error
}

func (f *fakeExportStreamer) StreamExport(_ context.Context, _ domain.OperationAuditFilter, _ int, consume func(batch []domain.OperationAudit) error) error {
	for _, batch := range f.batches {
		if err := consume(batch); err != nil {
			return err
		}
	}
	return f.err
}

func newExportTestService(streamer auditapp.ExportStreamer) *auditapp.OperationAuditService {
	svc := auditapp.NewOperationAuditService(nil)
	svc.SetExportStreamer(streamer)
	return svc
}

func newAuditTestContext(method, path, userID string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	req := httptest.NewRequest(method, path, nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	if userID != "" {
		c.Set(middleware.CtxKeyUserID, userID)
	}
	return c, w
}

func TestExportAudits_StreamsCSV(t *testing.T) {
	streamer := &fakeExportStreamer{batches: [][]domain.OperationAudit{{
		{
			ID: "aud-1", UserID: "u-1", ResourceType: "alert", ResourceID: "a-1",
			Action: "close", Payload: map[string]any{"trace_id": "tr-1"}, CreatedAt: time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC),
		},
	}}}
	h := NewHandler(newExportTestService(streamer))
	c, w := newAuditTestContext(http.MethodGet, "/api/audits/export?resource_type=alert", "admin")

	h.ExportAudits(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/csv") {
		t.Fatalf("content type mismatch: %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, "audit-export-") {
		t.Fatalf("content disposition mismatch: %q", cd)
	}
	body := w.Body.String()
	if !strings.HasPrefix(body, "\xEF\xBB\xBF") {
		t.Fatal("missing BOM")
	}
	if !strings.Contains(body, "aud-1") || !strings.Contains(body, "# export_completed rows=1") {
		t.Fatalf("body mismatch: %s", body)
	}
}

func TestExportAudits_UnavailableWithoutService(t *testing.T) {
	h := NewHandler(nil)
	c, w := newAuditTestContext(http.MethodGet, "/api/audits/export", "admin")

	h.ExportAudits(c)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}
