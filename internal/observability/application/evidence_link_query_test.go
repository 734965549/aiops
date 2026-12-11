package application

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// mapEvidenceRepo 按 ID 存取的多证据 fake。
type mapEvidenceRepo struct {
	refs map[string]*domain.EvidenceRef
}

func (r mapEvidenceRepo) Create(context.Context, *domain.EvidenceRef) error { return nil }
func (r mapEvidenceRepo) GetByID(_ context.Context, id string) (*domain.EvidenceRef, error) {
	ref, ok := r.refs[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return ref, nil
}

func linkQueryFixture() (mapEvidenceRepo, *fakeLinkRepo) {
	collected1 := time.Unix(1700000000, 0).UTC()
	collected2 := time.Unix(1700003600, 0).UTC()
	refs := map[string]*domain.EvidenceRef{
		"ev-1": {EvidenceID: "ev-1", AccountID: "acc-1", EvidenceType: "postgres_activity", Status: "ok", CollectedAt: &collected1},
		"ev-2": {EvidenceID: "ev-2", AccountID: "acc-1", EvidenceType: "metrics", Status: "error", Reason: "timeout", CollectedAt: &collected2},
	}
	links := &fakeLinkRepo{saved: []*domain.EvidenceLink{
		{EvidenceID: "ev-1", SubjectType: "alert", SubjectID: "al-1", Relation: "context"},
		{EvidenceID: "ev-2", SubjectType: "alert", SubjectID: "al-1", Relation: "missing"},
		{EvidenceID: "ev-1", SubjectType: "alert", SubjectID: "al-other", Relation: "context"},
	}}
	return mapEvidenceRepo{refs: refs}, links
}

func newLinkQueryService(refs mapEvidenceRepo, links *fakeLinkRepo, access EvidenceAccessAuthorizer, audit AuditRecorder) *EvidenceDetailService {
	svc := NewEvidenceDetailService(refs,
		stubScopePort{scope: &AccountScopeSnapshot{AccountID: "acc-1", OwnerTeam: "sre", Regions: []string{"cn-north-4"}}},
		access, audit)
	svc.SetEvidenceLinks(links)
	return svc
}

func TestListEvidenceBySubjectHappyPath(t *testing.T) {
	refs, links := linkQueryFixture()
	audit := &captureAudit{}
	svc := newLinkQueryService(refs, links, &stubEvidenceAccess{}, audit)
	items, err := svc.ListEvidenceBySubject(context.Background(), Actor{UserID: "u-1"}, "alert", "al-1")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %+v", items)
	}
	// 采集时间倒序：ev-2（较新）在前。
	if items[0].EvidenceID != "ev-2" || items[1].EvidenceID != "ev-1" {
		t.Fatalf("ordering wrong: %+v", items)
	}
	if items[0].Relation != "missing" || items[1].Relation != "context" {
		t.Fatalf("relation lost: %+v", items)
	}
	// 审计一次，含主体与计数。
	if audit.last.Action != AuditEvidenceLinksList {
		t.Fatalf("audit action wrong: %+v", audit.last)
	}
	if audit.last.Payload["subject_id"] != "al-1" || audit.last.Payload["item_count"] != 2 {
		t.Fatalf("audit payload wrong: %+v", audit.last.Payload)
	}
}

func TestListEvidenceBySubjectFiltersOtherSubject(t *testing.T) {
	refs, links := linkQueryFixture()
	svc := newLinkQueryService(refs, links, &stubEvidenceAccess{}, &captureAudit{})
	items, err := svc.ListEvidenceBySubject(context.Background(), Actor{UserID: "u-1"}, "alert", "al-other")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 1 || items[0].EvidenceID != "ev-1" {
		t.Fatalf("subject filter broken: %+v", items)
	}
}

func TestListEvidenceBySubjectSkipsDanglingAndDenied(t *testing.T) {
	refs, links := linkQueryFixture()
	// 悬空关联：evidence 行不存在。
	links.saved = append(links.saved, &domain.EvidenceLink{EvidenceID: "ev-gone", SubjectType: "alert", SubjectID: "al-1", Relation: "supporting"})
	svc := newLinkQueryService(refs, links, &stubEvidenceAccess{}, &captureAudit{})
	items, err := svc.ListEvidenceBySubject(context.Background(), Actor{UserID: "u-1"}, "alert", "al-1")
	if err != nil {
		t.Fatalf("dangling must not fail list: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("dangling row must be skipped: %+v", items)
	}
	// 数据范围拒绝的条目静默排除。
	denied := &stubEvidenceAccess{err: apperr.New(apperr.CodePermissionDenied, "no scope")}
	svc2 := newLinkQueryService(refs, links, denied, &captureAudit{})
	items2, err := svc2.ListEvidenceBySubject(context.Background(), Actor{UserID: "u-1"}, "alert", "al-1")
	if err != nil {
		t.Fatalf("denied items must not fail list: %v", err)
	}
	if len(items2) != 0 {
		t.Fatalf("denied items must be excluded: %+v", items2)
	}
}

func TestListEvidenceBySubjectPrioritizesNewestLinksWithinLimit(t *testing.T) {
	refs := mapEvidenceRepo{refs: map[string]*domain.EvidenceRef{}}
	links := &fakeLinkRepo{}
	evidenceIDs := make([]string, 0, evidenceLinksListMaxItems+1)
	for i := 0; i < evidenceLinksListMaxItems+1; i++ {
		id := fmt.Sprintf("ev-%03d", i)
		evidenceIDs = append(evidenceIDs, id)
		collected := time.Unix(1700000000+int64(i), 0).UTC()
		refs.refs[id] = &domain.EvidenceRef{EvidenceID: id, AccountID: "acc-1", EvidenceType: "postgres_activity", Status: "ok", CollectedAt: &collected}
		links.saved = append(links.saved, &domain.EvidenceLink{EvidenceID: id, SubjectType: "alert", SubjectID: "al-hot", Relation: "context"})
	}
	svc := newLinkQueryService(refs, links, &stubEvidenceAccess{}, &captureAudit{})
	items, err := svc.ListEvidenceBySubject(context.Background(), Actor{UserID: "u-1"}, "alert", "al-hot")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != evidenceLinksListMaxItems {
		t.Fatalf("items len=%d want %d", len(items), evidenceLinksListMaxItems)
	}
	for _, item := range items {
		if item.EvidenceID == evidenceIDs[0] {
			t.Fatalf("oldest link must not consume the hot-subject navigation window: %+v", item)
		}
	}
	if items[0].EvidenceID != evidenceIDs[len(evidenceIDs)-1] {
		t.Fatalf("newest evidence must be first after truncation: first=%+v", items[0])
	}
}

func TestListEvidenceBySubjectValidation(t *testing.T) {
	refs, links := linkQueryFixture()
	svc := newLinkQueryService(refs, links, &stubEvidenceAccess{}, &captureAudit{})
	if _, err := svc.ListEvidenceBySubject(context.Background(), Actor{UserID: "u-1"}, "bogus", "x"); err == nil {
		t.Fatal("invalid subject type must fail")
	} else if apperr.FromError(err).Code != apperr.CodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT, got %v", err)
	}
	if _, err := svc.ListEvidenceBySubject(context.Background(), Actor{UserID: "u-1"}, "alert", " "); err == nil {
		t.Fatal("empty subject id must fail")
	}
}
