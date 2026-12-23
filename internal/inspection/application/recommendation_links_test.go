package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/inspection/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeReferencePort struct {
	runbooks map[string]bool
	docs     map[string]bool
	err      error
}

func (f *fakeReferencePort) RunbookTemplateExists(_ context.Context, templateID string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	return f.runbooks[templateID], nil
}

func (f *fakeReferencePort) KnowledgeDocumentExists(_ context.Context, documentID string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	return f.docs[documentID], nil
}

type fakeKnowledgeFeedback struct {
	calls   int
	docID   string
	useful  bool
	err     error
	actorID string
}

func (f *fakeKnowledgeFeedback) RecordKnowledgeEffectFeedback(_ context.Context, actor Actor, documentID string, useful bool) error {
	f.calls++
	f.docID = documentID
	f.useful = useful
	f.actorID = actor.UserID
	return f.err
}

func stringPtr(v string) *string { return &v }

func TestUpdateLinksValidatesAndPersists(t *testing.T) {
	repo := &writebackRecRepo{rec: &domain.Recommendation{
		RecommendationID: "rec-1", FindingID: "f-1", RunID: "run-1", Title: "t",
		Status: domain.RecommendationOpen,
	}}
	refs := &fakeReferencePort{
		runbooks: map[string]bool{"rb-1": true},
		docs:     map[string]bool{"doc-1": true},
	}
	svc := NewRecommendationService(repo, nil, nil)
	svc.SetReferenceValidator(refs)
	rec, err := svc.UpdateLinks(context.Background(), Actor{UserID: "u1"}, "rec-1", UpdateRecommendationLinksInput{
		RunbookTemplateID: stringPtr(" rb-1 "), KnowledgeDocumentID: stringPtr("doc-1"),
	})
	if err != nil {
		t.Fatalf("update links: %v", err)
	}
	if rec.RunbookTemplateID != "rb-1" || rec.KnowledgeDocumentID != "doc-1" {
		t.Fatalf("links not persisted: %+v", rec)
	}
	// 省略字段保留原值，显式空串清空。
	rec, err = svc.UpdateLinks(context.Background(), Actor{UserID: "u1"}, "rec-1", UpdateRecommendationLinksInput{
		KnowledgeDocumentID: stringPtr(""),
	})
	if err != nil {
		t.Fatalf("clear knowledge link: %v", err)
	}
	if rec.RunbookTemplateID != "rb-1" || rec.KnowledgeDocumentID != "" {
		t.Fatalf("unexpected links after partial update: %+v", rec)
	}
}

func TestUpdateLinksRejectsUnknownReference(t *testing.T) {
	repo := &writebackRecRepo{rec: &domain.Recommendation{RecommendationID: "rec-1", Title: "t"}}
	svc := NewRecommendationService(repo, nil, nil)
	svc.SetReferenceValidator(&fakeReferencePort{runbooks: map[string]bool{}, docs: map[string]bool{}})
	_, err := svc.UpdateLinks(context.Background(), Actor{UserID: "u1"}, "rec-1", UpdateRecommendationLinksInput{
		RunbookTemplateID: stringPtr("rb-missing"),
	})
	if apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT, got %v", err)
	}
	if repo.rec.RunbookTemplateID != "" {
		t.Fatalf("unknown link must not be persisted: %q", repo.rec.RunbookTemplateID)
	}
}

func TestUpdateLinksWithoutValidatorRejectsNonEmpty(t *testing.T) {
	repo := &writebackRecRepo{rec: &domain.Recommendation{RecommendationID: "rec-1", Title: "t"}}
	svc := NewRecommendationService(repo, nil, nil)
	_, err := svc.UpdateLinks(context.Background(), Actor{UserID: "u1"}, "rec-1", UpdateRecommendationLinksInput{
		KnowledgeDocumentID: stringPtr("doc-1"),
	})
	if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("expected FAILED_PRECONDITION, got %v", err)
	}
	// 清空关联无需校验端口。
	if _, err := svc.UpdateLinks(context.Background(), Actor{UserID: "u1"}, "rec-1", UpdateRecommendationLinksInput{
		RunbookTemplateID: stringPtr(""), KnowledgeDocumentID: stringPtr(""),
	}); err != nil {
		t.Fatalf("clearing links must work without validator: %v", err)
	}
}

func TestSubmitEffectRequiresAcceptedOrExecutionCreated(t *testing.T) {
	for _, status := range []domain.RecommendationStatus{domain.RecommendationOpen, domain.RecommendationDismissed} {
		repo := &writebackRecRepo{rec: &domain.Recommendation{RecommendationID: "rec-1", Status: status}}
		svc := NewRecommendationService(repo, nil, nil)
		_, err := svc.SubmitEffect(context.Background(), Actor{UserID: "u1"}, "rec-1", SubmitRecommendationEffectInput{
			Status: "effective",
		})
		if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
			t.Fatalf("status %s: expected FAILED_PRECONDITION, got %v", status, err)
		}
	}
}

func TestSubmitEffectValidatesInputAndRecordsFeedback(t *testing.T) {
	repo := &writebackRecRepo{rec: &domain.Recommendation{
		RecommendationID: "rec-1", Status: domain.RecommendationAccepted,
		KnowledgeDocumentID: "doc-1",
	}}
	feedback := &fakeKnowledgeFeedback{}
	svc := NewRecommendationService(repo, nil, nil)
	svc.SetKnowledgeEffectFeedback(feedback)

	rec, err := svc.SubmitEffect(context.Background(), Actor{UserID: "u1", DisplayName: "运维"}, "rec-1", SubmitRecommendationEffectInput{
		Status: " Effective ", Note: " 负载回落 ",
	})
	if err != nil {
		t.Fatalf("submit effect: %v", err)
	}
	if rec.Effect.Status != domain.RecommendationEffectEffective || rec.Effect.Note != "负载回落" || rec.Effect.VerifiedBy != "u1" || rec.Effect.VerifiedAt == nil {
		t.Fatalf("effect not persisted: %+v", rec.Effect)
	}
	if feedback.calls != 1 || feedback.docID != "doc-1" || !feedback.useful || feedback.actorID != "u1" {
		t.Fatalf("unexpected knowledge feedback: %+v", feedback)
	}

	// ineffective 回写无效计数；inconclusive 不回写。
	rec, err = svc.SubmitEffect(context.Background(), Actor{UserID: "u2"}, "rec-1", SubmitRecommendationEffectInput{Status: "ineffective"})
	if err != nil {
		t.Fatalf("ineffective: %v", err)
	}
	if rec.Effect.Status != domain.RecommendationEffectIneffective || feedback.calls != 2 || feedback.useful {
		t.Fatalf("ineffective feedback mismatch: %+v calls=%d useful=%v", rec.Effect, feedback.calls, feedback.useful)
	}
	if _, err := svc.SubmitEffect(context.Background(), Actor{UserID: "u2"}, "rec-1", SubmitRecommendationEffectInput{Status: "inconclusive"}); err != nil {
		t.Fatalf("inconclusive: %v", err)
	}
	if feedback.calls != 2 {
		t.Fatalf("inconclusive must not update knowledge counts, calls=%d", feedback.calls)
	}

	for _, bad := range []SubmitRecommendationEffectInput{
		{Status: "unknown"},
		{Status: "effective", Note: strings.Repeat("x", 1001)},
	} {
		if _, err := svc.SubmitEffect(context.Background(), Actor{UserID: "u1"}, "rec-1", bad); apperr.CodeOf(err) != apperr.CodeInvalidArgument {
			t.Fatalf("expected INVALID_ARGUMENT for %+v, got %v", bad, err)
		}
	}
}

func TestSubmitEffectKnowledgeFeedbackFailureDoesNotBlock(t *testing.T) {
	repo := &writebackRecRepo{rec: &domain.Recommendation{
		RecommendationID: "rec-1", Status: domain.RecommendationAccepted, KnowledgeDocumentID: "doc-1",
	}}
	feedback := &fakeKnowledgeFeedback{err: errors.New("doc not published")}
	svc := NewRecommendationService(repo, nil, nil)
	svc.SetKnowledgeEffectFeedback(feedback)
	rec, err := svc.SubmitEffect(context.Background(), Actor{UserID: "u1"}, "rec-1", SubmitRecommendationEffectInput{Status: "effective"})
	if err != nil {
		t.Fatalf("feedback failure must not fail effect recording: %v", err)
	}
	if rec.Effect.Status != domain.RecommendationEffectEffective {
		t.Fatalf("effect not recorded: %+v", rec.Effect)
	}
}
