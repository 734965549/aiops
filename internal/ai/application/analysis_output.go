package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

const (
	AnalysisOutputPurgeReasonRetentionExpired = "retention_expired"
	AnalysisOutputPurgeReasonStorageBudget    = "storage_budget"
	AuditAnalysisOutputRetention              = AuditAction("analysis_output_retention_cleanup")
)

// AnalysisOutputInput 是一次分析输出留存输入。RawOutput 是模型最终结构化 answer JSON
// 的原始对象字节；FinalAnswer 是服务端校验和确定性覆盖后的最终回答。
type AnalysisOutputInput struct {
	RunType       string
	RunID         string
	UserID        string
	AlertID       string
	SessionID     string
	MessageID     string
	TraceID       string
	ProviderID    string
	ProviderName  string
	Model         string
	PromptVersion string
	Status        string
	WindowStart   int64
	WindowEnd     int64
	RawOutput     json.RawMessage
	FinalAnswer   any
	Validation    any
	EvidenceRefs  any
	Coverage      any
}

// AnalysisOutputService 独立留存 AI 分析输出。写入失败不阻断主链路，
// 由调用方按 best-effort 记录日志；这与审计 hook 的可用性边界一致。
type AnalysisOutputService struct {
	repo     domain.AnalysisOutputRepository
	maxBytes int
	now      func() time.Time
}

func NewAnalysisOutputService(repo domain.AnalysisOutputRepository, maxBytes int) *AnalysisOutputService {
	if maxBytes <= 0 {
		maxBytes = 64 * 1024
	}
	return &AnalysisOutputService{repo: repo, maxBytes: maxBytes, now: time.Now}
}

func (s *AnalysisOutputService) Record(ctx context.Context, in AnalysisOutputInput) error {
	if s == nil || s.repo == nil || in.RunType == "" || in.RunID == "" {
		return nil
	}
	raw := compactJSON(in.RawOutput)
	final, err := marshalOptionalJSON(in.FinalAnswer)
	if err != nil {
		return err
	}
	validation, err := marshalOptionalJSON(in.Validation)
	if err != nil {
		return err
	}
	refs, err := marshalOptionalJSON(in.EvidenceRefs)
	if err != nil {
		return err
	}
	coverage, err := marshalOptionalJSON(in.Coverage)
	if err != nil {
		return err
	}
	originalBytes := len(raw) + len(final)
	rawHash, finalHash := sha256Hex(raw), sha256Hex(final)
	truncated := false
	if originalBytes > s.maxBytes {
		// 极端输出先舍弃 raw，保留服务端最终回答与原始 hash/字节数；
		// 若 final 本身超限则只保留元数据，避免单行无限增长。
		raw = nil
		truncated = true
		if len(final) > s.maxBytes {
			final = nil
		}
	}
	output := &domain.AnalysisOutput{
		OutputID: "ao-" + uuid.NewString(), RunType: in.RunType, RunID: in.RunID,
		UserID: in.UserID, AlertID: in.AlertID, SessionID: in.SessionID, MessageID: in.MessageID,
		TraceID: in.TraceID, ProviderID: in.ProviderID, ProviderName: in.ProviderName,
		Model: in.Model, PromptVersion: in.PromptVersion, Status: in.Status,
		RawOutput: raw, RawOutputHash: rawHash, FinalAnswer: final, FinalAnswerHash: finalHash,
		Validation: validation, EvidenceRefs: refs, Coverage: coverage,
		OutputBytes: originalBytes, Truncated: truncated,
	}
	if in.WindowStart > 0 {
		t := time.Unix(in.WindowStart, 0).UTC()
		output.WindowStart = &t
	}
	if in.WindowEnd > 0 {
		t := time.Unix(in.WindowEnd, 0).UTC()
		output.WindowEnd = &t
	}
	return s.repo.Save(ctx, output)
}

func compactJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || !json.Valid(raw) {
		return nil
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil
	}
	out, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return out
}

func marshalOptionalJSON(value any) (json.RawMessage, error) {
	if value == nil {
		return nil, nil
	}
	out, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if string(out) == "null" {
		return nil, nil
	}
	return out, nil
}

func sha256Hex(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// AnalysisOutputRetentionService 清理 raw/final 输出内容，保留输出元数据、hash、校验、证据锚点。
type AnalysisOutputRetentionService struct {
	repo      domain.AnalysisOutputRepository
	audit     AuditRecorder
	retention time.Duration
	budget    int64
	batch     int
	now       func() time.Time
}

func NewAnalysisOutputRetentionService(repo domain.AnalysisOutputRepository, audit AuditRecorder, retention time.Duration, budget int64) *AnalysisOutputRetentionService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	if retention <= 0 {
		retention = 180 * 24 * time.Hour
	}
	if budget <= 0 {
		budget = 1 << 30
	}
	return &AnalysisOutputRetentionService{repo: repo, audit: audit, retention: retention, budget: budget, batch: 200, now: time.Now}
}

func (s *AnalysisOutputRetentionService) RunOnce(ctx context.Context) (int, int) {
	if s == nil || s.repo == nil {
		return 0, 0
	}
	now := s.now().UTC()
	expiredPurged := 0
	for batch := 0; batch < 20; batch++ {
		expired, err := s.repo.ListExpiredOutputs(ctx, now.Add(-s.retention), s.batch)
		if err != nil {
			logger.From(ctx).Warn("analysis output retention list expired failed", logger.Error(err))
			break
		}
		if len(expired) == 0 {
			break
		}
		n := s.purge(ctx, expired, AnalysisOutputPurgeReasonRetentionExpired, now)
		expiredPurged += n
		if n == 0 || len(expired) < s.batch {
			break
		}
	}
	budgetPurged := 0
	for round := 0; round < 20; round++ {
		total, err := s.repo.ContentBytes(ctx)
		if err != nil {
			logger.From(ctx).Warn("analysis output content size failed", logger.Error(err))
			break
		}
		if total <= s.budget {
			break
		}
		candidates, listErr := s.repo.ListOldestOutputs(ctx, s.batch)
		if listErr != nil {
			logger.From(ctx).Warn("analysis output retention list budget candidates failed", logger.Error(listErr))
			break
		}
		if len(candidates) == 0 {
			break
		}
		excess := total - s.budget
		selected := make([]domain.AnalysisOutputCandidate, 0, len(candidates))
		var covered int64
		for _, candidate := range candidates {
			selected = append(selected, candidate)
			covered += candidate.Bytes
			if covered >= excess {
				break
			}
		}
		n := s.purge(ctx, selected, AnalysisOutputPurgeReasonStorageBudget, now)
		budgetPurged += n
		if n == 0 {
			break
		}
	}
	if expiredPurged > 0 || budgetPurged > 0 {
		logger.From(ctx).Info("analysis output retention cleanup finished",
			logger.Int("expired_purged", expiredPurged), logger.Int("budget_purged", budgetPurged))
		_ = s.audit.Record(ctx, AuditRecord{
			ResourceType: "ai_analysis_output", ResourceID: "retention",
			Action: AuditAnalysisOutputRetention,
			Payload: map[string]any{
				"expired_purged": expiredPurged, "budget_purged": budgetPurged,
				"budget_bytes": s.budget, "retention_days": int(s.retention.Hours() / 24), "result": "success",
			},
		})
	}
	return expiredPurged, budgetPurged
}

func (s *AnalysisOutputRetentionService) purge(ctx context.Context, candidates []domain.AnalysisOutputCandidate, reason string, now time.Time) int {
	ids := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.OutputID != "" {
			ids = append(ids, candidate.OutputID)
		}
	}
	n, err := s.repo.PurgeOutputs(ctx, ids, reason, now)
	if err != nil {
		logger.From(ctx).Warn("analysis output purge failed", logger.String("reason", reason), logger.Error(err))
		return 0
	}
	return n
}
