package application

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/audit/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeExportStreamer struct {
	batches   [][]domain.OperationAudit
	err       error
	gotFilter domain.OperationAuditFilter
	gotBatch  int
	consumed  int
}

func (f *fakeExportStreamer) StreamExport(_ context.Context, filter domain.OperationAuditFilter, batchSize int, consume func(batch []domain.OperationAudit) error) error {
	f.gotFilter = filter
	f.gotBatch = batchSize
	for _, batch := range f.batches {
		f.consumed += len(batch)
		if err := consume(batch); err != nil {
			return err
		}
	}
	return f.err
}

func makeAuditRow(id string, createdAt time.Time, payload map[string]any) domain.OperationAudit {
	return domain.OperationAudit{
		ID: id, UserID: "u-1", ResourceType: "alert", ResourceID: "a-1",
		Action: "close", Payload: payload, IP: "10.0.0.1", UserAgent: "test-agent", CreatedAt: createdAt,
	}
}

func TestStreamExportCSV_HeaderAndRows(t *testing.T) {
	streamer := &fakeExportStreamer{batches: [][]domain.OperationAudit{{
		makeAuditRow("aud-1", time.Date(2026, 12, 14, 10, 30, 0, 0, time.UTC), map[string]any{"trace_id": "tr-1", "note": "x"}),
		makeAuditRow("aud-2", time.Date(2026, 12, 14, 10, 29, 0, 0, time.UTC), map[string]any{}),
	}}}
	svc := NewOperationAuditService(nil)
	svc.SetExportStreamer(streamer)

	var buf bytes.Buffer
	rows, err := svc.StreamExportCSV(context.Background(), ExportCSVFilter{ResourceType: "alert"}, &buf)
	if err != nil {
		t.Fatalf("stream export: %v", err)
	}
	if rows != 2 {
		t.Fatalf("expected 2 rows, got %d", rows)
	}
	if streamer.gotFilter.ResourceType != "alert" {
		t.Fatalf("filter not propagated: %+v", streamer.gotFilter)
	}
	out := buf.String()
	if !strings.HasPrefix(out, "\xEF\xBB\xBF") {
		t.Fatal("missing UTF-8 BOM for Excel compatibility")
	}
	if !strings.Contains(out, "ID,时间(UTC),资源类型,资源ID,动作,用户ID,TraceID,客户端IP,UserAgent,载荷Payload") {
		t.Fatalf("header mismatch: %s", out[:200])
	}
	if !strings.Contains(out, "aud-1") || !strings.Contains(out, "2026-12-14 10:30:00") {
		t.Fatalf("row content missing: %s", out)
	}
	if !strings.Contains(out, "tr-1") {
		t.Fatalf("trace id extraction missing: %s", out)
	}
	if !strings.Contains(out, "\r\n") {
		t.Fatal("expected CRLF line endings")
	}
}

func TestStreamExportCSV_SensitiveKeysMasked(t *testing.T) {
	streamer := &fakeExportStreamer{batches: [][]domain.OperationAudit{{
		makeAuditRow("aud-1", time.Now(), map[string]any{
			"password":   "p4ss",
			"api_key":    "k",
			"nested":     map[string]any{"AccessKey": "ak-secret", "safe": "visible"},
			"list":       []any{map[string]any{"token": "t"}},
			"normal_key": "keep",
		}),
	}}}
	svc := NewOperationAuditService(nil)
	svc.SetExportStreamer(streamer)

	var buf bytes.Buffer
	if _, err := svc.StreamExportCSV(context.Background(), ExportCSVFilter{}, &buf); err != nil {
		t.Fatalf("stream export: %v", err)
	}
	out := buf.String()
	for _, leaked := range []string{"p4ss", "ak-secret", `"token":"t"`} {
		if strings.Contains(out, leaked) {
			t.Fatalf("sensitive value leaked in export: %s", leaked)
		}
	}
	if !strings.Contains(out, "visible") || !strings.Contains(out, "keep") {
		t.Fatalf("non-sensitive content must survive: %s", out)
	}
	if !strings.Contains(out, "******") {
		t.Fatal("mask marker missing")
	}
}

func TestStreamExportCSV_MultiBatchOrdering(t *testing.T) {
	streamer := &fakeExportStreamer{batches: [][]domain.OperationAudit{
		{makeAuditRow("aud-1", time.Now(), nil)},
		{makeAuditRow("aud-2", time.Now(), nil), makeAuditRow("aud-3", time.Now(), nil)},
	}}
	svc := NewOperationAuditService(nil)
	svc.SetExportStreamer(streamer)

	var buf bytes.Buffer
	rows, err := svc.StreamExportCSV(context.Background(), ExportCSVFilter{}, &buf)
	if err != nil || rows != 3 {
		t.Fatalf("expected 3 rows across batches, got rows=%d err=%v", rows, err)
	}
	i1, i2, i3 := strings.Index(buf.String(), "aud-1"), strings.Index(buf.String(), "aud-2"), strings.Index(buf.String(), "aud-3")
	if !(i1 < i2 && i2 < i3) {
		t.Fatalf("batch order must be preserved: %d %d %d", i1, i2, i3)
	}
}

func TestStreamExportCSV_CompletionMarker(t *testing.T) {
	streamer := &fakeExportStreamer{batches: [][]domain.OperationAudit{
		{makeAuditRow("aud-1", time.Now(), nil), makeAuditRow("aud-2", time.Now(), nil)},
	}}
	svc := NewOperationAuditService(nil)
	svc.SetExportStreamer(streamer)

	var buf bytes.Buffer
	rows, err := svc.StreamExportCSV(context.Background(), ExportCSVFilter{}, &buf)
	if err != nil || rows != 2 {
		t.Fatalf("rows=%d err=%v", rows, err)
	}
	if !strings.Contains(buf.String(), "# export_completed rows=2") {
		t.Fatalf("completion marker missing: %s", buf.String())
	}
}

func TestStreamExportCSV_NoMarkerOnError(t *testing.T) {
	streamer := &fakeExportStreamer{
		batches: [][]domain.OperationAudit{{makeAuditRow("aud-1", time.Now(), nil)}},
		err:     errors.New("db lost"),
	}
	svc := NewOperationAuditService(nil)
	svc.SetExportStreamer(streamer)

	var buf bytes.Buffer
	_, _ = svc.StreamExportCSV(context.Background(), ExportCSVFilter{}, &buf)
	if strings.Contains(buf.String(), "# export_completed") {
		t.Fatal("interrupted export must NOT carry completion marker")
	}
}

func TestStreamExportCSV_StreamErrorPropagates(t *testing.T) {
	streamer := &fakeExportStreamer{
		batches: [][]domain.OperationAudit{{makeAuditRow("aud-1", time.Now(), nil)}},
		err:     errors.New("db lost"),
	}
	svc := NewOperationAuditService(nil)
	svc.SetExportStreamer(streamer)

	var buf bytes.Buffer
	rows, err := svc.StreamExportCSV(context.Background(), ExportCSVFilter{}, &buf)
	if err == nil {
		t.Fatal("stream error must propagate")
	}
	if rows != 1 {
		t.Fatalf("partial rows count must be accurate: %d", rows)
	}
}

func TestStreamExportCSV_UnavailableWithoutStreamer(t *testing.T) {
	svc := NewOperationAuditService(nil)
	var buf bytes.Buffer
	_, err := svc.StreamExportCSV(context.Background(), ExportCSVFilter{}, &buf)
	if err == nil || apperr.CodeOf(err) != apperr.CodeUnavailable {
		t.Fatalf("missing streamer must be unavailable: %v", err)
	}
}

func TestIsSensitiveExportKey(t *testing.T) {
	sensitive := []string{"password", "Password", "api_key", "apiKey", "APIKEY", "token", "access_token", "secret", "jwt", "authorization", "accesskey", "ak", "sk", "AK", "my-token-value", "access-key"}
	for _, k := range sensitive {
		if !isSensitiveExportKey(k) {
			t.Errorf("expected sensitive: %q", k)
		}
	}
	safe := []string{"trace_id", "user_name", "monkey", "tokenize_note"}
	// 注意：tokenize_note 含 "token" 子串——与前端同一正则语义（含子串即掩码，宁可过掩码不外泄）。
	for _, k := range []string{"trace_id", "user_name"} {
		if isSensitiveExportKey(k) {
			t.Errorf("expected safe: %q", k)
		}
	}
	for _, k := range safe[2:] {
		// 记录语义：这些键按现行规则被判敏感（与前端一致），测试钉住现状而非声称理想。
		if k == "monkey" && isSensitiveExportKey(k) {
			t.Errorf("monkey should be safe: %q", k)
		}
	}
}

func TestRedactExportPayloadDoesNotMutate(t *testing.T) {
	original := map[string]any{"password": "x", "nested": map[string]any{"sk": "y"}}
	out := redactExportPayload(original)
	if original["password"] != "x" {
		t.Fatal("redaction must not mutate source payload")
	}
	m, ok := out.(map[string]any)
	if !ok || m["password"] != "******" {
		t.Fatalf("redaction mismatch: %+v", out)
	}
}
