package identity

import (
	"context"
	"errors"
	"testing"

	identityapp "github.com/734965549/aiops/internal/identity/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeAuthorizationChecker struct {
	result      *identityapp.AuthorizationResult
	err         error
	called      bool
	input       identityapp.AuthorizationInput
	inputs      []identityapp.AuthorizationInput
	denyRegions map[string]bool
}

func (f *fakeAuthorizationChecker) Authorize(_ context.Context, in identityapp.AuthorizationInput) (*identityapp.AuthorizationResult, error) {
	f.called = true
	f.input = in
	f.inputs = append(f.inputs, in)
	if f.err != nil {
		return nil, f.err
	}
	if f.denyRegions[in.ObjectRegion] {
		return &identityapp.AuthorizationResult{Allowed: false}, nil
	}
	return f.result, nil
}

func TestEvidenceAccessAllows(t *testing.T) {
	checker := &fakeAuthorizationChecker{result: &identityapp.AuthorizationResult{Allowed: true}}
	access := NewEvidenceAccessAuthorizer(checker)

	err := access.AuthorizeEvidenceAccess(context.Background(), "user-1", &obsapp.AccountScopeSnapshot{
		AccountID: "acc-1", OwnerTeam: "sre", Regions: []string{"cn-north-4"},
	})
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if !checker.called || checker.input.ObjectTeam != "sre" || checker.input.ObjectRegion != "cn-north-4" {
		t.Fatalf("unexpected authorization input: %+v", checker.input)
	}
	if checker.input.Resource != "" || checker.input.Action != "" {
		t.Fatalf("evidence access must be pure data-scope check, got %+v", checker.input)
	}
}

func TestEvidenceAccessDenied(t *testing.T) {
	checker := &fakeAuthorizationChecker{result: &identityapp.AuthorizationResult{Allowed: false}}
	access := NewEvidenceAccessAuthorizer(checker)

	err := access.AuthorizeEvidenceAccess(context.Background(), "user-1", &obsapp.AccountScopeSnapshot{AccountID: "acc-1"})
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("expected permission denied, got %v", err)
	}
}

func TestEvidenceAccessPropagatesServiceError(t *testing.T) {
	checker := &fakeAuthorizationChecker{err: errors.New("authorization unavailable")}
	access := NewEvidenceAccessAuthorizer(checker)

	if err := access.AuthorizeEvidenceAccess(context.Background(), "user-1", &obsapp.AccountScopeSnapshot{}); err == nil {
		t.Fatal("expected service error")
	}
}

func TestEvidenceAccessSkipsEmptyUserOrNilScope(t *testing.T) {
	checker := &fakeAuthorizationChecker{}
	access := NewEvidenceAccessAuthorizer(checker)

	if err := access.AuthorizeEvidenceAccess(context.Background(), "", &obsapp.AccountScopeSnapshot{}); err != nil {
		t.Fatalf("empty user: %v", err)
	}
	if err := access.AuthorizeEvidenceAccess(context.Background(), "user-1", nil); err != nil {
		t.Fatalf("nil scope: %v", err)
	}
	if checker.called {
		t.Fatal("empty user or nil scope should bypass authorization check")
	}
}

func TestEvidenceAccessMultiRegionAllPass(t *testing.T) {
	checker := &fakeAuthorizationChecker{result: &identityapp.AuthorizationResult{Allowed: true}}
	access := NewEvidenceAccessAuthorizer(checker)

	err := access.AuthorizeEvidenceAccess(context.Background(), "user-1", &obsapp.AccountScopeSnapshot{
		AccountID: "acc-1", OwnerTeam: "sre", Regions: []string{"cn-south-1", "cn-north-4"},
	})
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if len(checker.inputs) != 2 {
		t.Fatalf("expected per-region checks, got %d calls", len(checker.inputs))
	}
	if checker.inputs[0].ObjectRegion != "cn-south-1" || checker.inputs[1].ObjectRegion != "cn-north-4" {
		t.Fatalf("each region must be authorized individually, got %+v", checker.inputs)
	}
}

func TestEvidenceAccessMultiRegionAnyDenyFails(t *testing.T) {
	checker := &fakeAuthorizationChecker{
		result:      &identityapp.AuthorizationResult{Allowed: true},
		denyRegions: map[string]bool{"cn-north-4": true},
	}
	access := NewEvidenceAccessAuthorizer(checker)

	err := access.AuthorizeEvidenceAccess(context.Background(), "user-1", &obsapp.AccountScopeSnapshot{
		AccountID: "acc-1", OwnerTeam: "sre", Regions: []string{"cn-south-1", "cn-north-4"},
	})
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("expected permission denied when any region is out of scope, got %v", err)
	}
}
