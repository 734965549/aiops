package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
)

type dependencyRelationCreator interface {
	CreateRelation(ctx context.Context, actor Actor, input CreateResourceRelationInput) (*ResourceRelationDTO, error)
}

// DependencyCandidateService 管理证据驱动的依赖候选。候选不是权威拓扑；只有 confirm 才创建手工关系。
type DependencyCandidateService struct {
	apps            domain.ApplicationRepository
	resources       domain.ResourceRepository
	relations       domain.ResourceRelationRepository
	candidates      domain.DependencyCandidateRepository
	identities      domain.ServiceIdentityCandidateRepository
	negatives       domain.ResolutionNegativeSampleRepository
	relationCreator dependencyRelationCreator
	// bindings 是服务名-工作负载机器观测绑定仓储（P1-7 trace 扫描 k8sattributes 锚定）；
	// nil 时源端退回纯别名解析。
	bindings domain.ServiceWorkloadBindingRepository
	// hostResolver 是 trace 目标端 hostname→IP 的扫描时解析函数（P1-7 RDS 域名解析）；
	// 默认 net.DefaultResolver，测试注入 fake。解析只在扫描内存阶段使用。
	hostResolver func(ctx context.Context, host string) ([]string, error)
	// automationTrigger 是可选异步钩子；仅在新服务身份首次收录后触发 Slice 5 双模型判定。
	automationTrigger     func(context.Context, string)
	automationMinObserved int
	audit                 AuditRecorder
	now                   func() time.Time
	newID                 func() string
}

// SetServiceWorkloadBindings 装配机器观测绑定仓储（P1-7 trace 扫描源端 k8sattributes 锚定）。
func (s *DependencyCandidateService) SetServiceWorkloadBindings(bindings domain.ServiceWorkloadBindingRepository) {
	if s != nil {
		s.bindings = bindings
	}
}

// SetTraceHostResolver 覆盖目标端 hostname 解析函数（测试注入 fake；默认真实 DNS）。
func (s *DependencyCandidateService) SetTraceHostResolver(resolver func(ctx context.Context, host string) ([]string, error)) {
	if s != nil && resolver != nil {
		s.hostResolver = resolver
	}
}

// SetServiceIdentityAutomationTrigger 装配服务身份自动判定钩子； nil 表示保持纯人工登记。
func (s *DependencyCandidateService) SetServiceIdentityAutomationTrigger(trigger func(context.Context, string)) {
	if s != nil {
		s.automationTrigger = trigger
	}
}

func (s *DependencyCandidateService) SetServiceIdentityAutomationMinObserved(minObserved int) {
	if s != nil && minObserved > 0 {
		s.automationMinObserved = minObserved
	}
}

func (s *DependencyCandidateService) serviceIdentityAutomationThreshold() int {
	if s != nil && s.automationMinObserved > 0 {
		return s.automationMinObserved
	}
	return serviceIdentityAutomationMinObserved
}

func NewDependencyCandidateService(
	apps domain.ApplicationRepository,
	resources domain.ResourceRepository,
	relations domain.ResourceRelationRepository,
	candidates domain.DependencyCandidateRepository,
	audit AuditRecorder,
	creators ...dependencyRelationCreator,
) *DependencyCandidateService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	svc := &DependencyCandidateService{
		apps: apps, resources: resources, relations: relations, candidates: candidates, audit: audit,
		now: time.Now, newID: func() string { return uuid.NewString() },
		hostResolver: resolveHostIPs,
	}
	if len(creators) > 0 {
		svc.relationCreator = creators[0]
	}
	return svc
}

type ListDependencyCandidatesQuery struct {
	ApplicationID    string
	Status           string
	TargetResourceID string
	Page             int
	PageSize         int
}

type DependencyCandidateDTO struct {
	CandidateID           string                         `json:"candidate_id"`
	SourceResourceID      string                         `json:"source_resource_id"`
	SourceResourceName    string                         `json:"source_resource_name"`
	SourceApplicationID   string                         `json:"source_application_id,omitempty"`
	SourceApplicationName string                         `json:"source_application_name,omitempty"`
	TargetResourceID      string                         `json:"target_resource_id"`
	TargetResourceName    string                         `json:"target_resource_name"`
	TargetApplicationID   string                         `json:"target_application_id,omitempty"`
	TargetApplicationName string                         `json:"target_application_name,omitempty"`
	RelationType          string                         `json:"relation_type"`
	Status                string                         `json:"status"`
	Confidence            string                         `json:"confidence"`
	EvidenceRefs          []domain.DependencyEvidenceRef `json:"evidence_refs"`
	FirstSeenAt           int64                          `json:"first_seen_at"`
	LastSeenAt            int64                          `json:"last_seen_at"`
	ObservationCount      int                            `json:"observation_count"`
	SourceTypes           []string                       `json:"source_types"`
	ConflictReason        string                         `json:"conflict_reason,omitempty"`
	ConfirmedRelationID   string                         `json:"confirmed_relation_id,omitempty"`
	ConfirmedBy           string                         `json:"confirmed_by,omitempty"`
	ConfirmedAt           int64                          `json:"confirmed_at,omitempty"`
	RejectedBy            string                         `json:"rejected_by,omitempty"`
	RejectedAt            int64                          `json:"rejected_at,omitempty"`
	RejectReason          string                         `json:"reject_reason,omitempty"`
	CreatedAt             int64                          `json:"created_at"`
	UpdatedAt             int64                          `json:"updated_at"`
}

type ConfirmDependencyCandidateResult struct {
	Candidate       *DependencyCandidateDTO `json:"candidate"`
	Relation        *ResourceRelationDTO    `json:"relation"`
	RelationCreated bool                    `json:"relation_created"`
}

func (s *DependencyCandidateService) ready() error {
	if s == nil || s.apps == nil || s.resources == nil || s.relations == nil || s.candidates == nil {
		return apperr.New(apperr.CodeUnavailable, "dependency candidate service is not enabled")
	}
	return nil
}

func (s *DependencyCandidateService) ListCandidates(ctx context.Context, q ListDependencyCandidatesQuery) ([]DependencyCandidateDTO, int64, error) {
	if err := s.ready(); err != nil {
		return nil, 0, err
	}
	q.ApplicationID = strings.TrimSpace(q.ApplicationID)
	if q.ApplicationID == "" {
		return nil, 0, apperr.New(apperr.CodeInvalidArgument, "application_id is required")
	}
	q.Status = strings.TrimSpace(q.Status)
	if q.Status != "" && !domain.IsDependencyCandidateStatus(q.Status) {
		return nil, 0, apperr.New(apperr.CodeInvalidArgument, "invalid status")
	}
	page, pageSize := normalizeAssetPage(q.Page, q.PageSize)
	rows, total, err := s.candidates.List(ctx, domain.DependencyCandidateFilter{
		ApplicationID: q.ApplicationID, Status: q.Status, TargetResourceID: strings.TrimSpace(q.TargetResourceID),
		Limit: pageSize, Offset: (page - 1) * pageSize,
	})
	if err != nil {
		return nil, 0, wrapAssetError(err, "list dependency candidates failed")
	}
	out := make([]DependencyCandidateDTO, 0, len(rows))
	for i := range rows {
		dto, err := s.toCandidateDTO(ctx, &rows[i])
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *dto)
	}
	return out, total, nil
}

// relationProvenance 携带确认通道的写入来源；人工确认为零值（Origin 空 -> manual/T4）。
type relationProvenance struct {
	Origin            string
	TrustLevel        string
	AutomationBatchID string
}

// ConfirmCandidate 人工确认候选边：关系记 origin=manual（T4），操作者写入 decided_by，
// 候选证据随边持久化（adr-cmdb-trust-provenance 决策 2）。
func (s *DependencyCandidateService) ConfirmCandidate(ctx context.Context, id string, actor Actor) (*ConfirmDependencyCandidateResult, error) {
	return s.confirmCandidate(ctx, id, actor, relationProvenance{})
}

// confirmCandidateAuto 是 AI 自动判定通道的确认入口：关系记 origin=ai_auto，
// 级别按边级证据源推导（只有 T3 证据的边才允许走到这里，见 isLowRiskAutoDependencyCandidate）。
func (s *DependencyCandidateService) confirmCandidateAuto(ctx context.Context, id string, actor Actor, automationBatchID string) (*ConfirmDependencyCandidateResult, error) {
	candidate, err := s.loadCandidate(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.confirmCandidate(ctx, id, actor, relationProvenance{
		Origin:            domain.RelationOriginAIAuto,
		TrustLevel:        domain.DependencyEdgeTrustLevel(candidate.SourceTypes),
		AutomationBatchID: strings.TrimSpace(automationBatchID),
	})
}

func (s *DependencyCandidateService) confirmCandidate(ctx context.Context, id string, actor Actor, provenance relationProvenance) (*ConfirmDependencyCandidateResult, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if s.relationCreator == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "resource relation creator is not enabled")
	}
	candidate, err := s.loadCandidate(ctx, id)
	if err != nil {
		return nil, err
	}
	if candidate.Status == domain.DependencyCandidateStatusExpired {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "expired dependency candidate cannot be confirmed")
	}
	source, err := s.resources.GetByID(ctx, candidate.SourceResourceID)
	if err != nil {
		return nil, wrapAssetError(err, "load candidate source resource failed")
	}
	target, err := s.resources.GetByID(ctx, candidate.TargetResourceID)
	if err != nil {
		return nil, wrapAssetError(err, "load candidate target resource failed")
	}
	relation, err := s.findManualDependencyRelation(ctx, candidate.SourceResourceID, candidate.TargetResourceID)
	if err != nil {
		return nil, err
	}
	var relationDTO *ResourceRelationDTO
	relationCreated := false
	if relation == nil {
		relationDTO, err = s.relationCreator.CreateRelation(ctx, actor, CreateResourceRelationInput{
			SourceResourceID:  candidate.SourceResourceID,
			TargetResourceID:  candidate.TargetResourceID,
			RelationType:      domain.RelationDependsOn,
			Origin:            provenance.Origin,
			TrustLevel:        provenance.TrustLevel,
			EvidenceRefs:      dependencyEvidenceIDs(candidate.EvidenceRefs),
			AutomationBatchID: provenance.AutomationBatchID,
		})
		if err == nil {
			relationCreated = true
		}
		if err != nil {
			if apperr.CodeOf(err) != apperr.CodeAlreadyExists {
				return nil, err
			}
			relation, err = s.findManualDependencyRelation(ctx, candidate.SourceResourceID, candidate.TargetResourceID)
			if err != nil {
				return nil, err
			}
		}
	}
	if relationDTO == nil {
		if relation == nil {
			return nil, apperr.New(apperr.CodeInternal, "dependency relation was not created")
		}
		relationDTO = dependencyRelationDTO(*relation, *source, *target)
	}
	now := s.now().UTC()
	candidate.Status = domain.DependencyCandidateStatusConfirmed
	candidate.ConfirmedRelationID = relationDTO.ID
	candidate.ConfirmedBy = strings.TrimSpace(actor.UserID)
	candidate.ConfirmedAt = &now
	candidate.RejectedBy = ""
	candidate.RejectedAt = nil
	candidate.RejectReason = ""
	if err := s.candidates.Update(ctx, candidate); err != nil {
		return nil, wrapAssetError(err, "update dependency candidate failed")
	}
	s.recordCandidateAudit(ctx, candidate.ID, actor.UserID, AuditConfirmDependencyCandidate, map[string]any{
		"source_resource_id": candidate.SourceResourceID, "target_resource_id": candidate.TargetResourceID,
		"relation_id": relationDTO.ID, "result": "success",
	})
	dto, err := s.toCandidateDTO(ctx, candidate)
	if err != nil {
		return nil, err
	}
	return &ConfirmDependencyCandidateResult{Candidate: dto, Relation: relationDTO, RelationCreated: relationCreated}, nil
}

func (s *DependencyCandidateService) RejectCandidate(ctx context.Context, id string, actor Actor, reason string) (*DependencyCandidateDTO, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	candidate, err := s.loadCandidate(ctx, id)
	if err != nil {
		return nil, err
	}
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) > 256 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "reason must be at most 256 characters")
	}
	if candidate.Status == domain.DependencyCandidateStatusConfirmed {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "confirmed dependency candidate cannot be rejected")
	}
	if candidate.Status == domain.DependencyCandidateStatusExpired {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "expired dependency candidate cannot be rejected")
	}
	if candidate.Status != domain.DependencyCandidateStatusRejected {
		now := s.now().UTC()
		candidate.Status = domain.DependencyCandidateStatusRejected
		candidate.RejectedBy = strings.TrimSpace(actor.UserID)
		candidate.RejectedAt = &now
		candidate.RejectReason = reason
		if err := s.candidates.Update(ctx, candidate); err != nil {
			return nil, wrapAssetError(err, "update dependency candidate failed")
		}
		s.recordCandidateAudit(ctx, candidate.ID, actor.UserID, AuditRejectDependencyCandidate, map[string]any{
			"source_resource_id": candidate.SourceResourceID, "target_resource_id": candidate.TargetResourceID,
			"reason": reason, "result": "success",
		})
	}
	return s.toCandidateDTO(ctx, candidate)
}

// dependencyEvidenceIDs 提取候选证据 ID 列表（持久层限制最多 10 条）。
func dependencyEvidenceIDs(refs []domain.DependencyEvidenceRef) []string {
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		if id := strings.TrimSpace(ref.EvidenceID); id != "" {
			out = append(out, id)
		}
	}
	return out
}

func (s *DependencyCandidateService) loadCandidate(ctx context.Context, id string) (*domain.DependencyCandidate, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "candidate_id is required")
	}
	candidate, err := s.candidates.GetByID(ctx, id)
	if err != nil {
		return nil, wrapAssetError(err, "load dependency candidate failed")
	}
	return candidate, nil
}

func (s *DependencyCandidateService) findManualDependencyRelation(ctx context.Context, sourceID, targetID string) (*domain.ResourceRelation, error) {
	relations, err := s.relations.ListByResourceIDs(ctx, []string{sourceID, targetID})
	if err != nil {
		return nil, wrapAssetError(err, "load resource relations failed")
	}
	for i := range relations {
		rel := relations[i]
		if rel.SourceResourceID == sourceID && rel.TargetResourceID == targetID && rel.RelationType == domain.RelationDependsOn && rel.Origin == domain.RelationOriginManual {
			return &rel, nil
		}
	}
	return nil, nil
}

func dependencyRelationDTO(rel domain.ResourceRelation, source, target domain.Resource) *ResourceRelationDTO {
	dto := toResourceRelationDTO(rel, topologyResourceName(source), topologyResourceName(target))
	dto.SourceApplicationID = source.ApplicationID
	dto.TargetApplicationID = target.ApplicationID
	return &dto
}

func (s *DependencyCandidateService) toCandidateDTO(ctx context.Context, candidate *domain.DependencyCandidate) (*DependencyCandidateDTO, error) {
	source, sourceApp := s.loadEndpoint(ctx, candidate.SourceResourceID)
	target, targetApp := s.loadEndpoint(ctx, candidate.TargetResourceID)
	dto := &DependencyCandidateDTO{
		CandidateID: candidate.ID, SourceResourceID: candidate.SourceResourceID,
		SourceResourceName: candidate.SourceResourceID, TargetResourceID: candidate.TargetResourceID,
		TargetResourceName: candidate.TargetResourceID, RelationType: candidate.RelationType,
		Status: candidate.Status, Confidence: candidate.Confidence,
		EvidenceRefs: append([]domain.DependencyEvidenceRef(nil), candidate.EvidenceRefs...),
		FirstSeenAt:  candidate.FirstSeenAt.Unix(), LastSeenAt: candidate.LastSeenAt.Unix(),
		ObservationCount: candidate.ObservationCount, SourceTypes: append([]string(nil), candidate.SourceTypes...),
		ConflictReason: candidate.ConflictReason, ConfirmedRelationID: candidate.ConfirmedRelationID,
		ConfirmedBy: candidate.ConfirmedBy, RejectedBy: candidate.RejectedBy, RejectReason: candidate.RejectReason,
		CreatedAt: candidate.CreatedAt.Unix(), UpdatedAt: candidate.UpdatedAt.Unix(),
	}
	if source != nil {
		dto.SourceResourceName = topologyResourceName(*source)
		dto.SourceApplicationID = source.ApplicationID
	}
	if target != nil {
		dto.TargetResourceName = topologyResourceName(*target)
		dto.TargetApplicationID = target.ApplicationID
	}
	if sourceApp != nil {
		dto.SourceApplicationName = sourceApp.Name
	}
	if targetApp != nil {
		dto.TargetApplicationName = targetApp.Name
	}
	if candidate.ConfirmedAt != nil {
		dto.ConfirmedAt = candidate.ConfirmedAt.Unix()
	}
	if candidate.RejectedAt != nil {
		dto.RejectedAt = candidate.RejectedAt.Unix()
	}
	return dto, nil
}

func (s *DependencyCandidateService) loadEndpoint(ctx context.Context, resourceID string) (*domain.Resource, *domain.Application) {
	resource, err := s.resources.GetByID(ctx, resourceID)
	if err != nil || resource == nil {
		return nil, nil
	}
	app, err := s.apps.GetByID(ctx, resource.ApplicationID)
	if err != nil {
		return resource, nil
	}
	return resource, app
}

func (s *DependencyCandidateService) recordCandidateAudit(ctx context.Context, candidateID, userID string, action AuditAction, payload map[string]any) {
	if s == nil || s.audit == nil {
		return
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "dependency_candidate", ResourceID: candidateID,
		Action: action, UserID: userID, Payload: payload,
	})
}

func isDependencyCandidateNotFound(err error) bool {
	return errors.Is(err, domain.ErrNotFound)
}
