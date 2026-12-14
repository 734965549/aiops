package application

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"

	"github.com/734965549/aiops/internal/audit/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 服务端全量 CSV 导出（批次 F6a，ops/audit-contract.md §6.3 后继）。
//
// 边界（如实登记）：
//   - 流式 keyset 分页（created_at DESC, id DESC，与列表 API 同序），无行数硬顶——
//     超大数据集的实际上限是 HTTP 长连接/网关超时，导出中断只得到部分文件（登记边界）；
//   - 写入中的并发新行不保证进入导出（keyset 游标语义：只含游标之前已存在的行）；
//   - 敏感键掩码与前端展示同一规则——导出文件会离开平台边界，按展示口径掩码；
//   - 导出完成（含中断）写一条 audit_export 审计：批量数据外发是治理事件，
//     与浏览器端"重复读查询"的既有边界不同（契约 §2 已翻正）。

// ExportStreamer 审计全量导出的流式扫描端口（键集分页在持久化层内部完成，
// 游标不外泄——内部自增 id 不进 application 层语义）。
type ExportStreamer interface {
	StreamExport(ctx context.Context, filter domain.OperationAuditFilter, batchSize int, consume func(batch []domain.OperationAudit) error) error
}

// SetExportStreamer 注入导出扫描端口（批次 F6a）；nil 时导出不可用。
func (s *OperationAuditService) SetExportStreamer(streamer ExportStreamer) {
	if s != nil {
		s.exportStreamer = streamer
	}
}

// exportBatchSize 每批扫描行数：内存有界，DB 往返次数与行数平衡。
const exportBatchSize = 500

// exportCSVHeader 服务端导出列（时间列明示 UTC——与浏览器端 locale 格式差异如实登记）。
var exportCSVHeader = []string{"ID", "时间(UTC)", "资源类型", "资源ID", "动作", "用户ID", "TraceID", "客户端IP", "UserAgent", "载荷Payload"}

// ExportCSVFilter 导出筛选（与列表查询同参，无分页参数）。
type ExportCSVFilter struct {
	ResourceType string
	ResourceID   string
	UserID       string
	Action       string
	TraceID      string
}

// StreamExportCSV 流式导出 CSV（UTF-8 BOM 头 + CRLF 行尾，Excel 兼容）。
// 返回已写出行数与扫描/写入错误；中途失败时调用方已收到部分内容（流式语义）。
func (s *OperationAuditService) StreamExportCSV(ctx context.Context, filter ExportCSVFilter, w io.Writer) (int, error) {
	if s == nil || s.exportStreamer == nil {
		return 0, apperr.New(apperr.CodeUnavailable, "audit export is not enabled")
	}
	// UTF-8 BOM：Excel 无 BOM 时中文乱码。
	if _, err := w.Write([]byte("\xEF\xBB\xBF")); err != nil {
		return 0, err
	}
	cw := csv.NewWriter(w)
	cw.UseCRLF = true
	if err := cw.Write(exportCSVHeader); err != nil {
		return 0, err
	}
	cw.Flush()

	rows := 0
	repoFilter := domain.OperationAuditFilter{
		ResourceType: strings.TrimSpace(filter.ResourceType),
		ResourceID:   strings.TrimSpace(filter.ResourceID),
		UserID:       strings.TrimSpace(filter.UserID),
		Action:       strings.TrimSpace(filter.Action),
		TraceID:      strings.TrimSpace(filter.TraceID),
	}
	streamErr := s.exportStreamer.StreamExport(ctx, repoFilter, exportBatchSize, func(batch []domain.OperationAudit) error {
		for i := range batch {
			rec := batch[i]
			if err := cw.Write(exportCSVRow(rec)); err != nil {
				return err
			}
			rows++
		}
		cw.Flush()
		return cw.Error()
	})
	cw.Flush()
	if err := cw.Error(); err != nil && streamErr == nil {
		return rows, err
	}
	// 完成标记行：仅在扫描无错误时写出——缺该行的文件即部分导出（中断语义可自检），
	// 行数自检不依赖服务端审计交叉核对。数据行首列均为 audit_id（aud- 前缀业务 ID），
	// "#" 前缀行不会被误认为数据行。
	if streamErr == nil {
		_ = cw.Write([]string{fmt.Sprintf("# export_completed rows=%d", rows)})
		cw.Flush()
	}
	return rows, streamErr
}

func exportCSVRow(rec domain.OperationAudit) []string {
	payload := redactExportPayload(rec.Payload)
	raw, err := json.Marshal(payload)
	if err != nil {
		raw = []byte("{}")
	}
	return []string{
		rec.ID,
		rec.CreatedAt.UTC().Format("2006-01-02 15:04:05"),
		rec.ResourceType,
		rec.ResourceID,
		rec.Action,
		rec.UserID,
		extractExportTraceID(rec.Payload),
		rec.IP,
		rec.UserAgent,
		string(raw),
	}
}

func extractExportTraceID(payload map[string]any) string {
	if payload == nil {
		return ""
	}
	if tid, ok := payload["trace_id"].(string); ok {
		return tid
	}
	return ""
}

// ---- 敏感键掩码（与前端 auditFormat.ts 同一规则，两处必须同步） ----

var sensitiveKeyPattern = regexp.MustCompile(`password|secret|token|apikey|authorization|jwt|accesskey`)

func isSensitiveExportKey(key string) bool {
	normalized := strings.ToLower(key)
	// 与前端 auditFormat.ts 的 /[-_\s]/g 归一化规则对齐：连字符/下划线/全部空白字符。
	normalized = strings.Map(func(r rune) rune {
		if r == 45 || r == 95 || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, normalized)
	if normalized == "ak" || normalized == "sk" {
		return true
	}
	return sensitiveKeyPattern.MatchString(normalized)
}

// redactExportPayload 递归掩码敏感键值（******），不改动原对象。
func redactExportPayload(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			if isSensitiveExportKey(key) {
				out[key] = "******"
			} else {
				out[key] = redactExportPayload(item)
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = redactExportPayload(item)
		}
		return out
	default:
		return value
	}
}

// RecordExportAudit 导出完成后写治理审计（best-effort；导出流已发出，审计失败不翻转结果）。
func (s *OperationAuditService) RecordExportAudit(ctx context.Context, userID string, filter ExportCSVFilter, rows int, streamErr error) {
	if s == nil || s.repo == nil {
		return
	}
	payload := map[string]any{
		"rows_exported": rows,
		"completed":     streamErr == nil,
	}
	if filter.ResourceType != "" {
		payload["filter_resource_type"] = filter.ResourceType
	}
	if filter.ResourceID != "" {
		payload["filter_resource_id"] = filter.ResourceID
	}
	if filter.UserID != "" {
		payload["filter_user_id"] = filter.UserID
	}
	if filter.Action != "" {
		payload["filter_action"] = filter.Action
	}
	if filter.TraceID != "" {
		payload["filter_trace_id"] = filter.TraceID
	}
	if streamErr != nil {
		payload["error"] = "stream interrupted"
	}
	// IP/UA 由 Record 从请求 context 回填（既有统一语义）。
	_ = s.Record(ctx, RecordInput{
		UserID:       userID,
		ResourceType: "audit_operation",
		ResourceID:   "export",
		Action:       "audit_export",
		Payload:      payload,
	})
}
