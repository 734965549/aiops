package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

const (
	serviceIdentityAutomationActor         = "system:service-identity-ai"
	serviceIdentityAutomationMinObserved   = 2
	serviceIdentityAutomationMinConfidence = 0.8
)

// ServiceIdentityJudgeInput 是送给模型的结构化脱敏证据；不包含 SQL、数据库用户名、客户端 IP 或凭据。
type ServiceIdentityJudgeInput struct {
	IdentityName        string                              `json:"identity_name"`
	ObservationCount    int                                 `json:"observation_count"`
	FirstSeenAt         int64                               `json:"first_seen_at"`
	LastSeenAt          int64                               `json:"last_seen_at"`
	EvidenceRefs        []domain.ServiceIdentityEvidenceRef `json:"evidence_refs"`
	IndependentEvidence ServiceIdentityIndependentEvidence  `json:"independent_evidence"`
}

type ServiceIdentityIndependentEvidence struct {
	Source      string `json:"source"`
	Matched     bool   `json:"matched"`
	ServiceName string `json:"service_name"`
	AccountID   string `json:"account_id,omitempty"`
	EvidenceID  string `json:"evidence_id,omitempty"`
	EntryCount  int    `json:"entry_count,omitempty"`
	Warning     string `json:"warning,omitempty"`
	// AllSources 记录全部命中的独立证据源（组合验证器聚合）；单源验证时只有主源。
	AllSources []string `json:"all_sources,omitempty"`
	// ReferenceIDs 是源相关的引用坐标：cmdb_cloud_resource 为命中的资源业务 ID。
	ReferenceIDs []string `json:"reference_ids,omitempty"`
}

type ServiceIdentityEvidenceVerifier interface {
	VerifyServiceName(ctx context.Context, identityName string) (*ServiceIdentityIndependentEvidence, error)
}

type ServiceIdentityModelRawJudgment struct {
	ProviderID   string
	ProviderName string
	Model        string
	Raw          string
	Err          error
}

// ServiceIdentityDualJudge 由 AI 上下文适配；必须选择两个不同 provider 并返回原始 JSON 文本。
type ServiceIdentityDualJudge interface {
	JudgeServiceIdentity(ctx context.Context, input ServiceIdentityJudgeInput) []ServiceIdentityModelRawJudgment
}

type ServiceIdentityAutomationRollbackExecutor interface {
	RollbackAtomic(ctx context.Context, batchID, userID string, at time.Time) (*domain.ServiceIdentityAutomationBatch, error)
}

type ServiceIdentityAutomationService struct {
	identities          domain.ServiceIdentityCandidateRepository
	batches             domain.ServiceIdentityAutomationBatchRepository
	registration        *ServiceIdentityCandidateService
	verifier            ServiceIdentityEvidenceVerifier
	judge               ServiceIdentityDualJudge
	rollback            ServiceIdentityAutomationRollbackExecutor
	audit               AuditRecorder
	now                 func() time.Time
	newID               func() string
	minObservationCount int
	minConfidence       float64
	// 自动降级策略（设计 §5）：近 degradationWindow 个批次内登记失败率或回滚率
	// 超过阈值时降回"仅预填"（manual_required），人工接管，并写审计。
	degradationWindow     int
	maxRegisterFailurePct float64
	maxRollbackPct        float64
}

func NewServiceIdentityAutomationService(
	identities domain.ServiceIdentityCandidateRepository,
	batches domain.ServiceIdentityAutomationBatchRepository,
	registration *ServiceIdentityCandidateService,
	verifier ServiceIdentityEvidenceVerifier,
	judge ServiceIdentityDualJudge,
	rollback ServiceIdentityAutomationRollbackExecutor,
	audit AuditRecorder,
) *ServiceIdentityAutomationService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	return &ServiceIdentityAutomationService{
		identities: identities, batches: batches, registration: registration,
		verifier: verifier, judge: judge, rollback: rollback, audit: audit,
		now: time.Now, newID: uuid.NewString,
		minObservationCount: serviceIdentityAutomationMinObserved, minConfidence: serviceIdentityAutomationMinConfidence,
		degradationWindow: 20, maxRegisterFailurePct: 0.3, maxRollbackPct: 0.3,
	}
}

// SetDegradationPolicy 配置自动降级窗口与阈值；非法值忽略，便于运维收紧而不改代码。
func (s *ServiceIdentityAutomationService) SetDegradationPolicy(window int, maxRegisterFailurePct, maxRollbackPct float64) {
	if s == nil {
		return
	}
	if window >= 5 {
		s.degradationWindow = window
	}
	if maxRegisterFailurePct > 0 && maxRegisterFailurePct <= 1 {
		s.maxRegisterFailurePct = maxRegisterFailurePct
	}
	if maxRollbackPct > 0 && maxRollbackPct <= 1 {
		s.maxRollbackPct = maxRollbackPct
	}
}

// SetPolicy 配置自动判定门槛；非法值回退默认，便于运维灰度和紧急收紧。
func (s *ServiceIdentityAutomationService) SetPolicy(minObservationCount int, minConfidence float64) {
	if s == nil {
		return
	}
	if minObservationCount > 0 {
		s.minObservationCount = minObservationCount
	}
	if minConfidence > 0 && minConfidence <= 1 {
		s.minConfidence = minConfidence
	}
}

type ServiceIdentityAutomationBatchDTO struct {
	BatchID         string         `json:"batch_id"`
	IdentityID      string         `json:"identity_id"`
	IdentityName    string         `json:"identity_name"`
	Status          string         `json:"status"`
	DecisionPayload map[string]any `json:"decision_payload"`
	ApplicationID   string         `json:"application_id,omitempty"`
	ResourceID      string         `json:"resource_id,omitempty"`
	ErrorMessage    string         `json:"error_message,omitempty"`
	CreatedBy       string         `json:"created_by"`
	RolledBackBy    string         `json:"rolled_back_by,omitempty"`
	RolledBackAt    int64          `json:"rolled_back_at,omitempty"`
	CreatedAt       int64          `json:"created_at"`
	UpdatedAt       int64          `json:"updated_at"`
}

type ServiceIdentityAutomationResult struct {
	Batch          *ServiceIdentityAutomationBatchDTO `json:"batch"`
	Registration   *RegisterServiceIdentityResult     `json:"registration,omitempty"`
	AutoRegistered bool                               `json:"auto_registered"`
	ManualRequired bool                               `json:"manual_required"`
}

func (s *ServiceIdentityAutomationService) ready() error {
	if s == nil || s.identities == nil || s.batches == nil || s.registration == nil || s.verifier == nil || s.judge == nil {
		return apperr.New(apperr.CodeUnavailable, "service identity automation is not enabled")
	}
	return nil
}

// EvaluateTriggeredCandidate 是观测钩子自动触发入口（adr-cmdb-trust-provenance 决策 6 重判）。
// 与手动 auto-evaluate 的区别：仅在首次判定或上次因第二证据缺失（independent_evidence_missing）
// 进入 manual_required 时才继续评估；模型已给出 reject/uncertain 等结论的候选不随每次新观测
// 重复调用模型，需人工显式 auto-evaluate 重判。返回 (nil, nil) 表示按防护规则跳过。
func (s *ServiceIdentityAutomationService) EvaluateTriggeredCandidate(ctx context.Context, identityID string) (*ServiceIdentityAutomationResult, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	latest, err := s.batches.GetLatestByIdentity(ctx, strings.TrimSpace(identityID))
	if err == nil && latest != nil && !automationBatchHadEvidenceMissing(latest) {
		return nil, nil
	}
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, wrapAssetError(err, "load latest automation batch failed")
	}
	return s.EvaluateAndRegisterCandidate(ctx, identityID, Actor{})
}

// automationBatchHadEvidenceMissing 判定上次批次是否因第二证据缺失而未自动登记。
func automationBatchHadEvidenceMissing(batch *domain.ServiceIdentityAutomationBatch) bool {
	if batch == nil || batch.DecisionPayload == nil {
		return false
	}
	// 持久层经 JSON 往返后元素类型是 []any；内存直存（测试/同进程回放）可能是 []string。
	switch raw := batch.DecisionPayload["validation_failures"].(type) {
	case []any:
		for _, item := range raw {
			if text, ok := item.(string); ok && text == "independent_evidence_missing" {
				return true
			}
		}
	case []string:
		for _, item := range raw {
			if item == "independent_evidence_missing" {
				return true
			}
		}
	}
	return false
}

// EvaluateAndRegisterCandidate 执行双证据+双模型判定；只有完全一致时才调用 Slice 4 登记事务自动建资产。
func (s *ServiceIdentityAutomationService) EvaluateAndRegisterCandidate(ctx context.Context, identityID string, actor Actor) (*ServiceIdentityAutomationResult, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	identity, err := s.identities.GetByID(ctx, strings.TrimSpace(identityID))
	if err != nil {
		return nil, wrapAssetError(err, "load service identity candidate failed")
	}
	if identity.Status != domain.ServiceIdentityStatusProposed {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "only proposed service identity can be auto-evaluated")
	}
	actorID := strings.TrimSpace(actor.UserID)
	if actorID == "" {
		actorID = serviceIdentityAutomationActor
	}

	// 先用确定性规则过滤低成熟度候选，避免每个噪声身份都产生 SigNoz 查询与双模型成本。
	if identity.ObservationCount < s.minObservationCount {
		batch := s.newAutomationBatch(identity, ServiceIdentityJudgeInput{IdentityName: identity.IdentityName, ObservationCount: identity.ObservationCount}, nil, []string{"insufficient_observations"}, domain.ServiceIdentityAutomationManualRequired, actorID)
		if err := s.batches.Create(ctx, batch); err != nil {
			return nil, wrapAssetError(err, "record service identity automation failed")
		}
		s.recordAutomationAudit(ctx, batch, actorID, AuditEvaluateServiceIdentityAutomation)
		return &ServiceIdentityAutomationResult{Batch: serviceIdentityAutomationDTO(batch), ManualRequired: true}, nil
	}

	verification, verifyErr := s.verifier.VerifyServiceName(ctx, identity.IdentityName)
	if verifyErr != nil {
		verification = &ServiceIdentityIndependentEvidence{Source: "signoz_service_name", ServiceName: identity.IdentityName, Warning: "verification_error"}
	}
	input := ServiceIdentityJudgeInput{
		IdentityName: identity.IdentityName, ObservationCount: identity.ObservationCount,
		FirstSeenAt: identity.FirstSeenAt.Unix(), LastSeenAt: identity.LastSeenAt.Unix(),
		EvidenceRefs:        append([]domain.ServiceIdentityEvidenceRef(nil), identity.EvidenceRefs...),
		IndependentEvidence: *verification,
	}
	// 双源证据不满足时不调用模型：单源 PG application_name 最高只能预填/人工确认，不能进入自动通道。
	if !verification.Matched {
		batch := s.newAutomationBatch(identity, input, nil, []string{"independent_evidence_missing"}, domain.ServiceIdentityAutomationManualRequired, actorID)
		if err := s.batches.Create(ctx, batch); err != nil {
			return nil, wrapAssetError(err, "record service identity automation failed")
		}
		s.recordAutomationAudit(ctx, batch, actorID, AuditEvaluateServiceIdentityAutomation)
		return &ServiceIdentityAutomationResult{Batch: serviceIdentityAutomationDTO(batch), ManualRequired: true}, nil
	}

	rawJudgments := s.judge.JudgeServiceIdentity(ctx, input)
	judgments, failureReasons := parseServiceIdentityJudgments(rawJudgments, identity)
	auto, decision := serviceIdentityAutomationDecision(identity, verification, judgments, failureReasons, s.minObservationCount, s.minConfidence)
	batch := s.newAutomationBatch(identity, input, judgments, failureReasons, decision, actorID)
	if !auto {
		if err := s.batches.Create(ctx, batch); err != nil {
			return nil, wrapAssetError(err, "record service identity automation failed")
		}
		s.recordAutomationAudit(ctx, batch, actorID, AuditEvaluateServiceIdentityAutomation)
		return &ServiceIdentityAutomationResult{Batch: serviceIdentityAutomationDTO(batch), ManualRequired: true}, nil
	}

	// 设计 §5 自动降级：近窗口批次登记失败率/回滚率超阈值时降回仅预填阶段，
	// 不再自动建资产；降级原因写入批次 validation_failures 并随批次审计。
	if reason := s.degradationReason(ctx); reason != "" {
		batch.Status = domain.ServiceIdentityAutomationManualRequired
		batch.DecisionPayload = serviceIdentityAutomationPayload(input, judgments, append(failureReasons, reason), batch.Status, s.minObservationCount, s.minConfidence)
		if err := s.batches.Create(ctx, batch); err != nil {
			return nil, wrapAssetError(err, "record service identity automation failed")
		}
		s.recordAutomationAudit(ctx, batch, actorID, AuditEvaluateServiceIdentityAutomation)
		logger.From(ctx).Warn("service identity automation degraded to manual",
			logger.String("identity_id", identity.ID), logger.String("reason", reason))
		return &ServiceIdentityAutomationResult{Batch: serviceIdentityAutomationDTO(batch), ManualRequired: true}, nil
	}

	registration, err := s.registration.RegisterCandidate(ctx, identity.ID, Actor{UserID: actorID}, RegisterServiceIdentityInput{
		ApplicationName: identity.IdentityName, ResourceName: identity.IdentityName, ResourceType: "service", AutoCreated: true,
		PreVerifiedEvidence: verification,
	})
	if err != nil {
		batch.Status = domain.ServiceIdentityAutomationRegisterFailed
		batch.ErrorMessage = string(apperr.CodeOf(err))
		if createErr := s.batches.Create(ctx, batch); createErr != nil {
			return nil, wrapAssetError(createErr, "record service identity automation failed")
		}
		s.recordAutomationAudit(ctx, batch, actorID, AuditRegisterServiceIdentity)
		return &ServiceIdentityAutomationResult{Batch: serviceIdentityAutomationDTO(batch), ManualRequired: true}, nil
	}
	batch.Status = domain.ServiceIdentityAutomationAutoRegistered
	batch.ApplicationID = registration.Application.ID
	batch.ResourceID = registration.Resource.ID
	// 依赖边仍采用更保守门槛：只对双模型共同引用证据支撑的单证据 high 边自动确认。
	// 自动确认复用 Slice 3 状态机/关系创建；不满足条件的边保持 proposed 人工确认。
	if len(judgments) > 0 && len(registration.CandidateIDs) > 0 && s.registration.dependencyGenerator != nil {
		confirmedCandidates, createdRelations, skippedDependencies := s.registration.dependencyGenerator.AutoConfirmLowRiskPostgresCandidates(ctx, registration.CandidateIDs, Actor{UserID: actorID}, judgments[0].EvidenceIDs, batch.ID)
		batch.DecisionPayload["auto_confirmed_dependency_candidate_ids"] = confirmedCandidates
		batch.DecisionPayload["auto_created_relation_ids"] = createdRelations
		batch.DecisionPayload["dependency_auto_confirm_skipped"] = skippedDependencies
	}
	if err := s.batches.Create(ctx, batch); err != nil {
		return nil, wrapAssetError(err, "record service identity automation failed")
	}
	s.recordAutomationAudit(ctx, batch, actorID, AuditAutoRegisterServiceIdentity)
	return &ServiceIdentityAutomationResult{Batch: serviceIdentityAutomationDTO(batch), Registration: registration, AutoRegistered: true}, nil
}

func (s *ServiceIdentityAutomationService) ListBatches(ctx context.Context, page, pageSize int) ([]ServiceIdentityAutomationBatchDTO, int64, error) {
	if s == nil || s.batches == nil {
		return nil, 0, apperr.New(apperr.CodeUnavailable, "service identity automation is not enabled")
	}
	page, pageSize = normalizeAssetPage(page, pageSize)
	rows, total, err := s.batches.List(ctx, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, 0, wrapAssetError(err, "list service identity automation batches failed")
	}
	out := make([]ServiceIdentityAutomationBatchDTO, 0, len(rows))
	for i := range rows {
		out = append(out, *serviceIdentityAutomationDTO(&rows[i]))
	}
	return out, total, nil
}

func (s *ServiceIdentityAutomationService) RollbackBatch(ctx context.Context, batchID string, actor Actor) (*ServiceIdentityAutomationBatchDTO, error) {
	if s == nil || s.rollback == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "service identity automation rollback is not enabled")
	}
	batch, err := s.rollback.RollbackAtomic(ctx, strings.TrimSpace(batchID), strings.TrimSpace(actor.UserID), s.now().UTC())
	if err != nil {
		return nil, wrapServiceIdentityError(err, "rollback service identity automation failed")
	}
	s.recordAutomationAudit(ctx, batch, actor.UserID, AuditRollbackServiceIdentityAutomation)
	return serviceIdentityAutomationDTO(batch), nil
}

// degradationReason 统计近窗口批次的登记失败率与回滚率；任一超阈值返回降级原因，
// 样本不足（少于 5 个相关批次）时不降级，避免冷启动噪声误伤。
func (s *ServiceIdentityAutomationService) degradationReason(ctx context.Context) string {
	if s == nil || s.batches == nil || s.degradationWindow <= 0 {
		return ""
	}
	rows, _, err := s.batches.List(ctx, s.degradationWindow, 0)
	if err != nil {
		return ""
	}
	autoRegistered, rolledBack, registerFailed, attempts := 0, 0, 0, 0
	for i := range rows {
		switch rows[i].Status {
		case domain.ServiceIdentityAutomationAutoRegistered:
			autoRegistered++
			attempts++
			if rows[i].RolledBackAt != nil || rows[i].RolledBackBy != "" {
				rolledBack++
			}
		case domain.ServiceIdentityAutomationRegisterFailed:
			registerFailed++
			attempts++
		}
	}
	const minSamples = 5
	if attempts >= minSamples && float64(registerFailed)/float64(attempts) > s.maxRegisterFailurePct {
		return "auto_degraded_register_failure_rate"
	}
	if autoRegistered >= minSamples && float64(rolledBack)/float64(autoRegistered) > s.maxRollbackPct {
		return "auto_degraded_rollback_rate"
	}
	return ""
}

func (s *ServiceIdentityAutomationService) newAutomationBatch(identity *domain.ServiceIdentityCandidate, input ServiceIdentityJudgeInput, judgments []parsedIdentityJudgment, failures []string, status, actorID string) *domain.ServiceIdentityAutomationBatch {
	return &domain.ServiceIdentityAutomationBatch{
		ID: s.newID(), IdentityID: identity.ID, IdentityName: identity.IdentityName,
		Status: status, DecisionPayload: serviceIdentityAutomationPayload(input, judgments, failures, status, s.minObservationCount, s.minConfidence),
		CreatedBy: actorID,
	}
}

func serviceIdentityAutomationDTO(batch *domain.ServiceIdentityAutomationBatch) *ServiceIdentityAutomationBatchDTO {
	if batch == nil {
		return nil
	}
	out := &ServiceIdentityAutomationBatchDTO{
		BatchID: batch.ID, IdentityID: batch.IdentityID, IdentityName: batch.IdentityName,
		Status: batch.Status, DecisionPayload: batch.DecisionPayload,
		ApplicationID: batch.ApplicationID, ResourceID: batch.ResourceID,
		ErrorMessage: batch.ErrorMessage, CreatedBy: batch.CreatedBy,
		RolledBackBy: batch.RolledBackBy, CreatedAt: batch.CreatedAt.Unix(), UpdatedAt: batch.UpdatedAt.Unix(),
	}
	if batch.RolledBackAt != nil {
		out.RolledBackAt = batch.RolledBackAt.Unix()
	}
	return out
}

func (s *ServiceIdentityAutomationService) recordAutomationAudit(ctx context.Context, batch *domain.ServiceIdentityAutomationBatch, userID string, action AuditAction) {
	if s == nil || s.audit == nil || batch == nil {
		return
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "service_identity_candidate", ResourceID: batch.IdentityID,
		Action: action, UserID: strings.TrimSpace(userID),
		Payload: map[string]any{"identity_name": batch.IdentityName, "automation_batch_id": batch.ID, "automation_status": batch.Status},
	})
}

type parsedIdentityJudgment struct {
	ProviderID   string   `json:"provider_id"`
	ProviderName string   `json:"provider_name,omitempty"`
	Model        string   `json:"model,omitempty"`
	Decision     string   `json:"decision"`
	Confidence   float64  `json:"confidence"`
	Reason       string   `json:"reason"`
	EvidenceIDs  []string `json:"cited_evidence_ids"`
}

func parseServiceIdentityJudgments(raw []ServiceIdentityModelRawJudgment, identity *domain.ServiceIdentityCandidate) ([]parsedIdentityJudgment, []string) {
	valid := map[string]bool{}
	for _, ref := range identity.EvidenceRefs {
		valid[ref.EvidenceID] = true
	}
	out := make([]parsedIdentityJudgment, 0, len(raw))
	failures := make([]string, 0)
	for _, item := range raw {
		judgment := parsedIdentityJudgment{ProviderID: item.ProviderID, ProviderName: item.ProviderName, Model: item.Model, Decision: "uncertain"}
		if item.Err != nil {
			failures = append(failures, item.ProviderID+":model_error")
			out = append(out, judgment)
			continue
		}
		var decoded struct {
			Decision    *string   `json:"decision"`
			Confidence  *float64  `json:"confidence"`
			Reason      *string   `json:"reason"`
			EvidenceIDs *[]string `json:"cited_evidence_ids"`
		}
		text := strings.TrimSpace(item.Raw)
		if start, end := strings.Index(text, "{"), strings.LastIndex(text, "}"); start >= 0 && end > start {
			text = text[start : end+1]
		}
		decoder := json.NewDecoder(strings.NewReader(text))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&decoded); err != nil {
			failures = append(failures, item.ProviderID+":invalid_json")
			out = append(out, judgment)
			continue
		}
		if decoded.Decision == nil || decoded.Confidence == nil || decoded.Reason == nil || decoded.EvidenceIDs == nil {
			failures = append(failures, item.ProviderID+":invalid_schema")
			out = append(out, judgment)
			continue
		}
		decisionValue := strings.ToLower(strings.TrimSpace(*decoded.Decision))
		confidenceValue := *decoded.Confidence
		reasonValue := *decoded.Reason
		evidenceValues := *decoded.EvidenceIDs
		if decisionValue != "accept" && decisionValue != "reject" && decisionValue != "uncertain" {
			decisionValue = "uncertain"
			failures = append(failures, item.ProviderID+":invalid_decision")
		}
		if confidenceValue < 0 || confidenceValue > 1 {
			confidenceValue = 0
			failures = append(failures, item.ProviderID+":invalid_confidence")
		}
		cleanEvidence := make([]string, 0, len(evidenceValues))
		seen := map[string]bool{}
		for _, id := range evidenceValues {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			if !valid[id] {
				failures = append(failures, item.ProviderID+":unknown_evidence")
				continue
			}
			cleanEvidence = append(cleanEvidence, id)
		}
		judgment.Decision = decisionValue
		judgment.Confidence = confidenceValue
		judgment.Reason = truncateAutomationString(reasonValue, 512)
		judgment.EvidenceIDs = cleanEvidence
		out = append(out, judgment)
	}
	return out, failures
}

func serviceIdentityAutomationDecision(identity *domain.ServiceIdentityCandidate, verification *ServiceIdentityIndependentEvidence, judgments []parsedIdentityJudgment, failures []string, minObserved int, minConfidence float64) (bool, string) {
	if identity.ObservationCount < minObserved || verification == nil || !verification.Matched || len(failures) > 0 || len(judgments) < 2 {
		return false, domain.ServiceIdentityAutomationManualRequired
	}
	providers := map[string]bool{}
	accepts := 0
	rejects := 0
	for _, judgment := range judgments {
		if judgment.ProviderID == "" || providers[judgment.ProviderID] {
			return false, domain.ServiceIdentityAutomationManualRequired
		}
		providers[judgment.ProviderID] = true
		switch judgment.Decision {
		case "accept":
			if judgment.Confidence < minConfidence || len(judgment.EvidenceIDs) == 0 {
				return false, domain.ServiceIdentityAutomationManualRequired
			}
			accepts++
		case "reject":
			rejects++
		}
	}
	if rejects > 0 {
		return false, domain.ServiceIdentityAutomationRejected
	}
	if accepts >= 2 {
		first := map[string]bool{}
		for _, id := range judgments[0].EvidenceIDs {
			first[id] = true
		}
		for _, judgment := range judgments[1:] {
			current := map[string]bool{}
			for _, id := range judgment.EvidenceIDs {
				current[id] = true
			}
			if len(current) != len(first) {
				return false, domain.ServiceIdentityAutomationManualRequired
			}
			for id := range current {
				if !first[id] {
					return false, domain.ServiceIdentityAutomationManualRequired
				}
			}
		}
		return true, domain.ServiceIdentityAutomationAutoRegistered
	}
	return false, domain.ServiceIdentityAutomationManualRequired
}

func serviceIdentityAutomationPayload(input ServiceIdentityJudgeInput, judgments []parsedIdentityJudgment, failures []string, status string, minObserved int, minConfidence float64) map[string]any {
	return map[string]any{
		"schema_version": "service_identity_ai_judgment_v1",
		"policy":         map[string]any{"mode": "auto_register_assets", "min_confidence": minConfidence, "min_observation_count": minObserved, "second_evidence": secondEvidencePolicy(input.IndependentEvidence)},
		"identity_name":  input.IdentityName, "observation_count": input.ObservationCount,
		"independent_evidence": input.IndependentEvidence, "judgments": judgments,
		"validation_failures": failures, "decision_status": status,
	}
}

// secondEvidencePolicy 记录组合验证器的实际命中来源与级别（adr-cmdb-trust-provenance
// 决策 1/6），不再固定写 signoz_service_name。名称类来源（signoz service.name、
// CMDB 云资源同名）属 T2；IP 精确关联/trace 属 T3（落地后自动升级）。
func secondEvidencePolicy(evidence ServiceIdentityIndependentEvidence) map[string]any {
	sources := append([]string(nil), evidence.AllSources...)
	if len(sources) == 0 && strings.TrimSpace(evidence.Source) != "" {
		sources = []string{strings.TrimSpace(evidence.Source)}
	}
	level := ""
	if evidence.Matched {
		level = domain.TrustT2
		for _, source := range sources {
			if strings.Contains(source, "client_ip") || strings.Contains(source, "trace") {
				level = domain.TrustT3
				break
			}
		}
	}
	return map[string]any{
		"matched": evidence.Matched, "sources": sources, "trust_level": level,
	}
}

func truncateAutomationString(value string, max int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= max {
		return string(runes)
	}
	return string(runes[:max])
}
