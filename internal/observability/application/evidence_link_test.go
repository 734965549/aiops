package application

import (
	"context"
	"errors"
	"testing"

	"github.com/734965549/aiops/internal/observability/domain"
)

type fakeEvidenceRepoForLink struct {
	existing map[string]bool
	err      error
}

func (f *fakeEvidenceRepoForLink) Create(ctx context.Context, ref *domain.EvidenceRef) error {
	return errors.New("not implemented")
}

func (f *fakeEvidenceRepoForLink) GetByID(ctx context.Context, evidenceID string) (*domain.EvidenceRef, error) {
	if f.err != nil {
		return nil, f.err
	}
	if !f.existing[evidenceID] {
		return nil, domain.ErrNotFound
	}
	return &domain.EvidenceRef{EvidenceID: evidenceID, QueryType: "metrics"}, nil
}

type fakeLinkRepo struct {
	saved []*domain.EvidenceLink
	err   error
}

func (f *fakeLinkRepo) Link(ctx context.Context, link *domain.EvidenceLink) error {
	if f.err != nil {
		return f.err
	}
	f.saved = append(f.saved, link)
	return nil
}

func (f *fakeLinkRepo) ListBySubject(ctx context.Context, subjectType, subjectID string) ([]*domain.EvidenceLink, error) {
	out := []*domain.EvidenceLink{}
	for _, l := range f.saved {
		if l.SubjectType == subjectType && l.SubjectID == subjectID {
			out = append(out, l)
		}
	}
	return out, nil
}

func TestEvidenceLinkHappyPath(t *testing.T) {
	evidence := &fakeEvidenceRepoForLink{existing: map[string]bool{"ev-1": true}}
	links := &fakeLinkRepo{}
	svc := NewEvidenceLinkService(evidence, links)
	err := svc.Link(context.Background(), "ev-1", EvidenceSubjectAlert, "al-1", EvidenceRelationSupporting)
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	if len(links.saved) != 1 || links.saved[0].SubjectType != "alert" || links.saved[0].Relation != "supporting" {
		t.Fatalf("unexpected saved link: %+v", links.saved)
	}
}

func TestEvidenceLinkRejectsUnknownEvidence(t *testing.T) {
	evidence := &fakeEvidenceRepoForLink{existing: map[string]bool{}}
	links := &fakeLinkRepo{}
	svc := NewEvidenceLinkService(evidence, links)
	err := svc.Link(context.Background(), "ev-missing", EvidenceSubjectAlert, "al-1", EvidenceRelationSupporting)
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
	if len(links.saved) != 0 {
		t.Fatal("dangling evidence id must not be linked")
	}
}

func TestEvidenceLinkRejectsInvalidSubjectAndRelation(t *testing.T) {
	evidence := &fakeEvidenceRepoForLink{existing: map[string]bool{"ev-1": true}}
	svc := NewEvidenceLinkService(evidence, &fakeLinkRepo{})
	if err := svc.Link(context.Background(), "ev-1", "user", "u-1", EvidenceRelationSupporting); err == nil {
		t.Fatal("expected invalid subject type error")
	}
	if err := svc.Link(context.Background(), "ev-1", EvidenceSubjectAlert, "al-1", "caused_by"); err == nil {
		t.Fatal("expected invalid relation error")
	}
	if err := svc.Link(context.Background(), "", EvidenceSubjectAlert, "al-1", EvidenceRelationSupporting); err == nil {
		t.Fatal("expected empty evidence id error")
	}
}

func TestEvidenceLinkBestEffortSwallowsFailure(t *testing.T) {
	evidence := &fakeEvidenceRepoForLink{existing: map[string]bool{"ev-1": true}}
	svc := NewEvidenceLinkService(evidence, &fakeLinkRepo{err: errors.New("db down")})
	// 不应 panic 或阻断；失败只写日志。
	svc.LinkBestEffort(context.Background(), "ev-1", EvidenceSubjectAlert, "al-1", EvidenceRelationSupporting)
}
