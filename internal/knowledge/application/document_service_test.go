package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/knowledge/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type memDocRepo struct {
	byID map[string]*domain.Document
}

func newMemDocRepo() *memDocRepo { return &memDocRepo{byID: map[string]*domain.Document{}} }

func (r *memDocRepo) Create(_ context.Context, doc *domain.Document) error {
	cp := *doc
	r.byID[doc.DocumentID] = &cp
	return nil
}
func (r *memDocRepo) Update(_ context.Context, doc *domain.Document) error {
	if _, ok := r.byID[doc.DocumentID]; !ok {
		return domain.ErrNotFound
	}
	cp := *doc
	r.byID[doc.DocumentID] = &cp
	return nil
}
func (r *memDocRepo) GetByID(_ context.Context, id string) (*domain.Document, error) {
	doc, ok := r.byID[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *doc
	return &cp, nil
}
func (r *memDocRepo) List(_ context.Context, filter domain.DocumentFilter) ([]domain.Document, error) {
	out := make([]domain.Document, 0)
	for _, doc := range r.byID {
		if filter.Status != "" && string(doc.Status) != filter.Status {
			continue
		}
		out = append(out, *doc)
	}
	return out, nil
}
func (r *memDocRepo) Count(_ context.Context, filter domain.DocumentFilter) (int64, error) {
	items, _ := r.List(context.Background(), filter)
	return int64(len(items)), nil
}
func (r *memDocRepo) IncrementFeedback(_ context.Context, documentID string, useful bool) error {
	doc, ok := r.byID[documentID]
	if !ok {
		return domain.ErrNotFound
	}
	if useful {
		doc.UsefulCount++
	} else {
		doc.NotUsefulCount++
	}
	return nil
}

type memVersionRepo struct {
	byDoc map[string][]domain.Version
}

func newMemVersionRepo() *memVersionRepo { return &memVersionRepo{byDoc: map[string][]domain.Version{}} }

func (r *memVersionRepo) Create(_ context.Context, v *domain.Version) error {
	cp := *v
	r.byDoc[v.DocumentID] = append(r.byDoc[v.DocumentID], cp)
	return nil
}
func (r *memVersionRepo) ListByDocument(_ context.Context, docID string) ([]domain.Version, error) {
	out := make([]domain.Version, 0)
	for i := len(r.byDoc[docID]) - 1; i >= 0; i-- {
		out = append(out, r.byDoc[docID][i])
	}
	return out, nil
}
func (r *memVersionRepo) GetByVersion(_ context.Context, docID string, version int) (*domain.Version, error) {
	for _, v := range r.byDoc[docID] {
		if v.Version == version {
			cp := v
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

func newSvc() (*DocumentService, *memDocRepo, *memVersionRepo) {
	docs := newMemDocRepo()
	versions := newMemVersionRepo()
	return NewDocumentService(docs, versions, nil), docs, versions
}

func validInput() DocumentInput {
	return DocumentInput{
		Title: "数据库连接池耗尽处置", Summary: "RDS 连接数打满时的处置步骤",
		ContentMD: "# 处置步骤 1. 确认连接数", Tags: []string{"rds", "incident"},
		Entities: []domain.EntityRef{{Type: "service", ID: "svc-payment"}},
	}
}

func TestCreateDraftWithInitialVersion(t *testing.T) {
	svc, _, versions := newSvc()
	doc, err := svc.Create(context.Background(), Actor{UserID: "u-1"}, validInput())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if doc.Status != domain.StatusDraft || doc.CurrentVersion != 1 {
		t.Fatalf("expected draft v1, got %s v%d", doc.Status, doc.CurrentVersion)
	}
	vs, _ := versions.ListByDocument(context.Background(), doc.DocumentID)
	if len(vs) != 1 || vs[0].Version != 1 {
		t.Fatalf("expected initial snapshot, got %+v", vs)
	}
}

func TestUpdateIncrementsVersionAndSnapshots(t *testing.T) {
	svc, _, versions := newSvc()
	doc, _ := svc.Create(context.Background(), Actor{UserID: "u-1"}, validInput())
	in := validInput()
	in.ContentMD = "# 修订版"
	in.ChangeSummary = "补充第二步"
	updated, err := svc.Update(context.Background(), Actor{UserID: "u-1"}, doc.DocumentID, in)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.CurrentVersion != 2 {
		t.Fatalf("expected v2, got %d", updated.CurrentVersion)
	}
	vs, _ := versions.ListByDocument(context.Background(), doc.DocumentID)
	if len(vs) != 2 || vs[0].Version != 2 || vs[0].ChangeSummary != "补充第二步" {
		t.Fatalf("unexpected versions: %+v", vs)
	}
	// 历史快照不可变：v1 内容保持初始
	v1, _ := versions.GetByVersion(context.Background(), doc.DocumentID, 1)
	if v1.ContentMD != validInput().ContentMD {
		t.Fatal("v1 snapshot must be immutable")
	}
}

func TestPublishRequiresContent(t *testing.T) {
	svc, _, _ := newSvc()
	in := validInput()
	in.ContentMD = ""
	doc, _ := svc.Create(context.Background(), Actor{UserID: "u-1"}, in)
	_, err := svc.TransitionStatus(context.Background(), Actor{UserID: "u-1"}, doc.DocumentID, domain.StatusPublished)
	if err == nil || apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("expected FAILED_PRECONDITION, got %v", err)
	}
}

func TestPublishAndArchiveFlow(t *testing.T) {
	svc, _, _ := newSvc()
	doc, _ := svc.Create(context.Background(), Actor{UserID: "u-1"}, validInput())
	published, err := svc.TransitionStatus(context.Background(), Actor{UserID: "u-1"}, doc.DocumentID, domain.StatusPublished)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if published.Status != domain.StatusPublished {
		t.Fatalf("expected published, got %s", published.Status)
	}
	// 非法迁移：published -> published 不可
	if _, err := svc.TransitionStatus(context.Background(), Actor{UserID: "u-1"}, doc.DocumentID, domain.StatusPublished); err == nil {
		t.Fatal("expected invalid transition error")
	}
	archived, err := svc.TransitionStatus(context.Background(), Actor{UserID: "u-1"}, doc.DocumentID, domain.StatusArchived)
	if err != nil || archived.Status != domain.StatusArchived {
		t.Fatalf("archive: %v", err)
	}
}

func TestSearchPublishedForInjectionOnlyPublished(t *testing.T) {
	svc, _, _ := newSvc()
	doc, _ := svc.Create(context.Background(), Actor{UserID: "u-1"}, validInput())
	// draft 不应命中
	out, err := svc.SearchPublishedForInjection(context.Background(), "连接池", 3)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(out) != 0 {
		t.Fatal("draft must not appear in injection search")
	}
	_, _ = svc.TransitionStatus(context.Background(), Actor{UserID: "u-1"}, doc.DocumentID, domain.StatusPublished)
	// 内存仓储不支持 keyword 过滤语义，仅验证 published 过滤——真实 ILIKE 由 PG 集成覆盖
	out, _ = svc.SearchPublishedForInjection(context.Background(), "", 3)
	if len(out) != 1 {
		t.Fatalf("expected 1 published, got %d", len(out))
	}
}
