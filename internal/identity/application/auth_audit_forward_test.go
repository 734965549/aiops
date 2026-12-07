package application

import (
	"context"
	"errors"
	"testing"

	"github.com/734965549/aiops/internal/identity/domain"
)

type fakeAuthAuditRepo struct {
	created []domain.AuthAudit
	err     error
}

func (f *fakeAuthAuditRepo) Create(ctx context.Context, audit *domain.AuthAudit) error {
	if f.err != nil {
		return f.err
	}
	f.created = append(f.created, *audit)
	return nil
}

func (f *fakeAuthAuditRepo) List(ctx context.Context, filter domain.AuthAuditFilter) ([]domain.AuthAudit, error) {
	return f.created, nil
}

func (f *fakeAuthAuditRepo) Count(ctx context.Context, filter domain.AuthAuditFilter) (int64, error) {
	return int64(len(f.created)), nil
}

type captureForwarder struct {
	audits []domain.AuthAudit
	err    error
}

func (c *captureForwarder) RecordAuth(ctx context.Context, audit domain.AuthAudit) error {
	if c.err != nil {
		return c.err
	}
	c.audits = append(c.audits, audit)
	return nil
}

func TestAuthAuditRecordForwardsToOperationAudit(t *testing.T) {
	repo := &fakeAuthAuditRepo{}
	fwd := &captureForwarder{}
	svc := NewAuthAuditService(repo).WithForwarder(fwd)

	err := svc.Record(context.Background(), domain.AuthAudit{
		UserID: "u-1", Username: "alice",
		Event: domain.AuthAuditEventLogin, Result: domain.AuthAuditResultSuccess,
	})
	if err != nil {
		t.Fatalf("record failed: %v", err)
	}
	if len(fwd.audits) != 1 {
		t.Fatalf("forwarder should capture exactly one event, got %d", len(fwd.audits))
	}
	if fwd.audits[0].Username != "alice" || fwd.audits[0].ID == "" {
		t.Fatalf("forwarded audit should carry generated id and trimmed fields: %+v", fwd.audits[0])
	}
}

func TestAuthAuditForwardFailureDoesNotBlock(t *testing.T) {
	repo := &fakeAuthAuditRepo{}
	fwd := &captureForwarder{err: errors.New("sink down")}
	svc := NewAuthAuditService(repo).WithForwarder(fwd)

	// 汇流失败不得影响认证主流程：Record 仍返回成功，原生认证审计已落库。
	if err := svc.Record(context.Background(), domain.AuthAudit{Username: "bob"}); err != nil {
		t.Fatalf("forward failure must not propagate: %v", err)
	}
	if len(repo.created) != 1 {
		t.Fatal("primary auth audit must still be persisted")
	}
}

func TestAuthAuditRepoFailureSkipsForward(t *testing.T) {
	repo := &fakeAuthAuditRepo{err: errors.New("db down")}
	fwd := &captureForwarder{}
	svc := NewAuthAuditService(repo).WithForwarder(fwd)

	if err := svc.Record(context.Background(), domain.AuthAudit{Username: "x"}); err == nil {
		t.Fatal("repo failure must surface")
	}
	if len(fwd.audits) != 0 {
		t.Fatal("no forward when primary write failed (no phantom operations audit)")
	}
}
