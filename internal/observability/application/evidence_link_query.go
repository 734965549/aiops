package application

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// AuditEvidenceLinksList 按主体反查证据的审计动作。
const AuditEvidenceLinksList AuditAction = "evidence_links_list"

// evidenceLinksListMaxItems 单次反查返回上限；超出截断，防止主体热点证据爆炸。
const evidenceLinksListMaxItems = 100

// EvidenceLinkItem 回放导航条目：关联元数据 + 证据摘要，不含 payload。
// payload 仍走证据详情接口（逐条对象级鉴权 + 审计）。
type EvidenceLinkItem struct {
	EvidenceID   string `json:"evidence_id"`
	Relation     string `json:"relation"`
	EvidenceType string `json:"evidence_type,omitempty"`
	Provider     string `json:"provider,omitempty"`
	Collector    string `json:"collector,omitempty"`
	Status       string `json:"status"`
	Reason       string `json:"reason,omitempty"`
	AccountID    string `json:"account_id,omitempty"`
	ResourceID   string `json:"resource_id,omitempty"`
	WindowStart  int64  `json:"window_start,omitempty"`
	WindowEnd    int64  `json:"window_end,omitempty"`
	CollectedAt  int64  `json:"collected_at,omitempty"`
}

// SetEvidenceLinks 注入关联仓储用于按主体反查；未注入时反查接口不可用。
func (s *EvidenceDetailService) SetEvidenceLinks(links domain.EvidenceLinkRepository) {
	s.links = links
}

// ListEvidenceBySubject 按主体反查关联证据（回放导航元数据，design §5.7）。
// 权限模型与证据详情一致：路由层 RBAC + 逐条账号数据范围校验；
// 校验不通过的条目静默排除——列表是导航便利，详情接口才是强制点（契约登记）。
// 已不存在的证据行（悬空关联）跳过，不影响其余条目。
func (s *EvidenceDetailService) ListEvidenceBySubject(ctx context.Context, actor Actor, subjectType, subjectID string) ([]*EvidenceLinkItem, error) {
	if s == nil || s.evidence == nil || s.links == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "observability evidence service is not enabled")
	}
	subjectType = strings.TrimSpace(subjectType)
	subjectID = strings.TrimSpace(subjectID)
	if !validEvidenceSubjectType(subjectType) {
		return nil, apperr.New(apperr.CodeInvalidArgument, "unsupported evidence subject type")
	}
	if subjectID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "subject_id is required")
	}
	links, err := s.links.ListBySubject(ctx, subjectType, subjectID)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "list evidence links failed")
	}
	if len(links) > evidenceLinksListMaxItems {
		// 关联仓储按插入顺序返回。独立快照增多后不能先截断最旧 100 条再排序，
		// 否则最新的 context/supporting 证据会被旧关联挤出导航窗口。
		selected := make([]*domain.EvidenceLink, 0, evidenceLinksListMaxItems)
		for i := len(links) - 1; i >= 0 && len(selected) < evidenceLinksListMaxItems; i-- {
			selected = append(selected, links[i])
		}
		links = selected
	}
	items := make([]*EvidenceLinkItem, 0, len(links))
	for _, link := range links {
		ref, err := s.evidence.GetByID(ctx, link.EvidenceID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				continue // 悬空关联跳过；写入侧已校验存在性，此行防御未来清理 worker
			}
			return nil, apperr.Wrap(err, apperr.CodeInternal, "load linked evidence failed")
		}
		if ref == nil {
			continue
		}
		if err := s.authorizeAccountScope(ctx, actor, ref); err != nil {
			continue // 无权限条目静默排除，详情接口仍是强制点
		}
		items = append(items, &EvidenceLinkItem{
			EvidenceID:   ref.EvidenceID,
			Relation:     link.Relation,
			EvidenceType: ref.EvidenceType,
			Provider:     ref.Provider,
			Collector:    ref.Collector,
			Status:       ref.Status,
			Reason:       ref.Reason,
			AccountID:    ref.AccountID,
			ResourceID:   ref.ResourceID,
			WindowStart:  evidenceUnixSeconds(ref.WindowStart),
			WindowEnd:    evidenceUnixSeconds(ref.WindowEnd),
			CollectedAt:  evidenceUnixSeconds(ref.CollectedAt),
		})
	}
	// 采集时间倒序：最新的现场/诊断证据在前，便于回放导航。
	sort.SliceStable(items, func(i, j int) bool { return items[i].CollectedAt > items[j].CollectedAt })
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "observability_evidence",
		ResourceID:   subjectType + "/" + subjectID,
		Action:       AuditEvidenceLinksList,
		UserID:       actor.UserID,
		Payload: map[string]any{
			"subject_type": subjectType,
			"subject_id":   subjectID,
			"link_count":   len(links),
			"item_count":   len(items),
		},
	})
	return items, nil
}
