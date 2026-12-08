package application

// 批次 W8a 测试：有效性反馈、分类校验/管理、实体类型扩展。

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/knowledge/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type memCategoryRepo struct {
	byName map[string]*domain.Category
}

func newMemCategoryRepo() *memCategoryRepo {
	return &memCategoryRepo{byName: map[string]*domain.Category{}}
}

func (r *memCategoryRepo) Create(_ context.Context, category *domain.Category) error {
	if _, ok := r.byName[category.Name]; ok {
		return domain.ErrAlreadyExists
	}
	cp := *category
	r.byName[category.Name] = &cp
	return nil
}

func (r *memCategoryRepo) GetByName(_ context.Context, name string) (*domain.Category, error) {
	c, ok := r.byName[name]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *c
	return &cp, nil
}

func (r *memCategoryRepo) List(_ context.Context, enabledOnly bool) ([]domain.Category, error) {
	out := make([]domain.Category, 0)
	for _, c := range r.byName {
		if enabledOnly && !c.Enabled {
			continue
		}
		out = append(out, *c)
	}
	return out, nil
}

func newW8Service() (*DocumentService, *memDocRepo, *memCategoryRepo) {
	docs := newMemDocRepo()
	cats := newMemCategoryRepo()
	svc := NewDocumentService(docs, newMemVersionRepo(), nil)
	svc.SetCategoryRepository(cats)
	return svc, docs, cats
}

func seedPublishedDoc(t *testing.T, svc *DocumentService) *domain.Document {
	t.Helper()
	actor := Actor{UserID: "u-1"}
	doc, err := svc.Create(context.Background(), actor, DocumentInput{
		Title: "Runbook X", ContentMD: "body content",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.TransitionStatus(context.Background(), actor, doc.DocumentID, domain.StatusPublished); err != nil {
		t.Fatalf("publish: %v", err)
	}
	return doc
}

func TestSubmitFeedbackUsefulIncrements(t *testing.T) {
	svc, docs, _ := newW8Service()
	doc := seedPublishedDoc(t, svc)
	actor := Actor{UserID: "u-2"}
	if err := svc.SubmitFeedback(context.Background(), actor, doc.DocumentID, true); err != nil {
		t.Fatalf("feedback: %v", err)
	}
	got, err := docs.GetByID(context.Background(), doc.DocumentID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.UsefulCount != 1 || got.NotUsefulCount != 0 {
		t.Fatalf("expected useful=1 notuseful=0, got %+v", got)
	}
}

func TestSubmitFeedbackNotUsefulIncrements(t *testing.T) {
	svc, docs, _ := newW8Service()
	doc := seedPublishedDoc(t, svc)
	actor := Actor{UserID: "u-2"}
	if err := svc.SubmitFeedback(context.Background(), actor, doc.DocumentID, false); err != nil {
		t.Fatalf("feedback: %v", err)
	}
	got, _ := docs.GetByID(context.Background(), doc.DocumentID)
	if got.NotUsefulCount != 1 {
		t.Fatalf("expected not_useful=1, got %d", got.NotUsefulCount)
	}
}

func TestSubmitFeedbackDraftRejected(t *testing.T) {
	svc, _, _ := newW8Service()
	actor := Actor{UserID: "u-1"}
	doc, err := svc.Create(context.Background(), actor, DocumentInput{Title: "draft doc", ContentMD: "x"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	err = svc.SubmitFeedback(context.Background(), actor, doc.DocumentID, true)
	if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("expected failed_precondition for draft feedback, got %v", err)
	}
}

func TestSubmitFeedbackNotFound(t *testing.T) {
	svc, _, _ := newW8Service()
	err := svc.SubmitFeedback(context.Background(), Actor{UserID: "u-1"}, "no-such-doc", true)
	if apperr.CodeOf(err) != apperr.CodeNotFound {
		t.Fatalf("expected not_found, got %v", err)
	}
}

func TestCreateDocumentUnknownCategoryRejected(t *testing.T) {
	svc, _, cats := newW8Service()
	cats.byName["runbook"] = &domain.Category{Name: "runbook", Enabled: true}
	_, err := svc.Create(context.Background(), Actor{UserID: "u-1"}, DocumentInput{
		Title: "doc", ContentMD: "x", Category: "nonexistent",
	})
	if apperr.CodeOf(err) != apperr.CodeNotFound {
		t.Fatalf("expected not_found for unknown category, got %v", err)
	}
}

func TestCreateDocumentDisabledCategoryRejected(t *testing.T) {
	svc, _, cats := newW8Service()
	cats.byName["archived-cat"] = &domain.Category{Name: "archived-cat", Enabled: false}
	_, err := svc.Create(context.Background(), Actor{UserID: "u-1"}, DocumentInput{
		Title: "doc", ContentMD: "x", Category: "archived-cat",
	})
	if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("expected failed_precondition for disabled category, got %v", err)
	}
}

func TestCreateDocumentValidCategoryAccepted(t *testing.T) {
	svc, docs, cats := newW8Service()
	cats.byName["runbook"] = &domain.Category{Name: "runbook", Enabled: true}
	doc, err := svc.Create(context.Background(), Actor{UserID: "u-1"}, DocumentInput{
		Title: "doc", ContentMD: "x", Category: "runbook",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	got, _ := docs.GetByID(context.Background(), doc.DocumentID)
	if got.Category != "runbook" {
		t.Fatalf("expected category persisted, got %q", got.Category)
	}
}

func TestCreateDocumentEmptyCategoryAllowed(t *testing.T) {
	svc, _, _ := newW8Service()
	_, err := svc.Create(context.Background(), Actor{UserID: "u-1"}, DocumentInput{
		Title: "doc", ContentMD: "x",
	})
	if err != nil {
		t.Fatalf("empty category should be allowed, got %v", err)
	}
}

func TestCreateCategoryAndDuplicateRejected(t *testing.T) {
	svc, _, _ := newW8Service()
	actor := Actor{UserID: "u-1"}
	cat, err := svc.CreateCategory(context.Background(), actor, " runbook ", "SOP 文档", 10)
	if err != nil {
		t.Fatalf("create category: %v", err)
	}
	if cat.Name != "runbook" {
		t.Fatalf("name should be trimmed, got %q", cat.Name)
	}
	if _, err := svc.CreateCategory(context.Background(), actor, "runbook", "", 0); apperr.CodeOf(err) != apperr.CodeAlreadyExists {
		t.Fatalf("duplicate category should fail with already_exists, got %v", err)
	}
}

func TestCreateCategoryInvalidNameRejected(t *testing.T) {
	svc, _, _ := newW8Service()
	if _, err := svc.CreateCategory(context.Background(), Actor{UserID: "u-1"}, "  ", "", 0); err == nil {
		t.Fatal("blank name should be rejected")
	}
	long := strings.Repeat("x", 129)
	if _, err := svc.CreateCategory(context.Background(), Actor{UserID: "u-1"}, long, "", 0); err == nil {
		t.Fatal("over-length name should be rejected")
	}
}

func TestListCategoriesEnabledOnly(t *testing.T) {
	svc, _, cats := newW8Service()
	cats.byName["a"] = &domain.Category{Name: "a", Enabled: true}
	cats.byName["b"] = &domain.Category{Name: "b", Enabled: false}
	all, err := svc.ListCategories(context.Background(), false)
	if err != nil || len(all) != 2 {
		t.Fatalf("expected 2 categories, got %d err %v", len(all), err)
	}
	enabled, err := svc.ListCategories(context.Background(), true)
	if err != nil || len(enabled) != 1 || enabled[0].Name != "a" {
		t.Fatalf("expected only enabled category, got %+v err %v", enabled, err)
	}
}

func TestEntityTypesIncidentAndTicketAccepted(t *testing.T) {
	for _, entityType := range []string{"incident", "ticket"} {
		if !domain.ValidateEntityType(entityType) {
			t.Fatalf("entity type %q should be whitelisted after W8a", entityType)
		}
	}
	doc := &domain.Document{
		DocumentID: "d-1", Title: "t", ContentMD: "x", Status: domain.StatusDraft,
		Entities: []domain.EntityRef{{Type: "incident", ID: "inc-1"}, {Type: "ticket", ID: "tkt-1"}},
	}
	if err := doc.Validate(); err != nil {
		t.Fatalf("document with incident/ticket entities should validate, got %v", err)
	}
}

func TestEntityTypeUnknownStillRejected(t *testing.T) {
	if domain.ValidateEntityType("dashboard") {
		t.Fatal("non-whitelisted entity type must stay rejected")
	}
}
