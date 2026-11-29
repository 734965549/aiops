package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// 证据关联主体类型枚举（design §5.1）。
const (
	EvidenceSubjectAlert         = "alert"
	EvidenceSubjectAISession     = "ai_session"
	EvidenceSubjectAIMessage     = "ai_message"
	EvidenceSubjectAnalysisRun   = "analysis_run"
	EvidenceSubjectAssetResource = "asset_resource"
)

// 证据关联语义枚举。
const (
	EvidenceRelationSupporting = "supporting" // 支撑事实/推断/根因
	EvidenceRelationMissing    = "missing"    // 缺失或被引为缺口
	EvidenceRelationContext    = "context"    // 上下文触发采集
)

// EvidenceLinkService 证据-主体关联写入。证据必须已存在，
// 防止把悬空 evidence_id 挂到主体上；写入按自然键幂等，重复关联不报错。
type EvidenceLinkService struct {
	evidence domain.EvidenceRepository
	links    domain.EvidenceLinkRepository
}

func NewEvidenceLinkService(evidence domain.EvidenceRepository, links domain.EvidenceLinkRepository) *EvidenceLinkService {
	return &EvidenceLinkService{evidence: evidence, links: links}
}

// Link 关联一条证据与一个主体。证据不存在返回 NOT_FOUND；
// subject_type/relation 非法返回 INVALID_ARGUMENT。
func (s *EvidenceLinkService) Link(ctx context.Context, evidenceID, subjectType, subjectID, relation string) error {
	if s == nil || s.evidence == nil || s.links == nil {
		return apperr.New("SERVICE_UNAVAILABLE", "evidence link service is not configured")
	}
	evidenceID = strings.TrimSpace(evidenceID)
	subjectType = strings.TrimSpace(subjectType)
	subjectID = strings.TrimSpace(subjectID)
	relation = strings.TrimSpace(relation)
	if evidenceID == "" || subjectID == "" {
		return apperr.New("INVALID_ARGUMENT", "evidence_id and subject_id are required")
	}
	if !validEvidenceSubjectType(subjectType) {
		return apperr.New("INVALID_ARGUMENT", "unsupported evidence subject type")
	}
	if !validEvidenceRelation(relation) {
		return apperr.New("INVALID_ARGUMENT", "unsupported evidence relation")
	}
	if _, err := s.evidence.GetByID(ctx, evidenceID); err != nil {
		return err
	}
	return s.links.Link(ctx, &domain.EvidenceLink{
		EvidenceID: evidenceID, SubjectType: subjectType, SubjectID: subjectID, Relation: relation,
	})
}

// LinkBestEffort 同 Link，但失败只写 Warn 日志不返回错误。
// 关联是回放/导航元数据，不能反过来阻断已完成的诊断主链路。
func (s *EvidenceLinkService) LinkBestEffort(ctx context.Context, evidenceID, subjectType, subjectID, relation string) {
	if err := s.Link(ctx, evidenceID, subjectType, subjectID, relation); err != nil {
		logger.From(ctx).Warn("evidence link write failed",
			logger.String("evidence_id", evidenceID),
			logger.String("subject_type", subjectType),
			logger.String("error", err.Error()))
	}
}

func validEvidenceSubjectType(value string) bool {
	switch value {
	case EvidenceSubjectAlert, EvidenceSubjectAISession, EvidenceSubjectAIMessage,
		EvidenceSubjectAnalysisRun, EvidenceSubjectAssetResource:
		return true
	}
	return false
}

func validEvidenceRelation(value string) bool {
	switch value {
	case EvidenceRelationSupporting, EvidenceRelationMissing, EvidenceRelationContext:
		return true
	}
	return false
}
