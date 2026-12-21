package identity

import (
	"context"
	"errors"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	identityapp "github.com/734965549/aiops/internal/identity/application"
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

func TestAccountAccessAllows(t *testing.T) {
	checker := &fakeAuthorizationChecker{result: &identityapp.AuthorizationResult{Allowed: true}}
	access := NewAccountAccessAuthorizer(checker)

	err := access.Authorize(context.Background(), "user-1", aiapp.AccountRef{
		OwnerTeam: "sre", Regions: []string{"cn-north-4"},
	})
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if !checker.called || checker.input.ObjectTeam != "sre" || checker.input.ObjectRegion != "cn-north-4" {
		t.Fatalf("unexpected authorization input: %+v", checker.input)
	}
}

func TestAccountAccessDenied(t *testing.T) {
	checker := &fakeAuthorizationChecker{result: &identityapp.AuthorizationResult{Allowed: false}}
	access := NewAccountAccessAuthorizer(checker)

	err := access.Authorize(context.Background(), "user-1", aiapp.AccountRef{})
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("expected permission denied, got %v", err)
	}
}

func TestAccountAccessPropagatesServiceError(t *testing.T) {
	checker := &fakeAuthorizationChecker{err: errors.New("authorization unavailable")}
	access := NewAccountAccessAuthorizer(checker)

	if err := access.Authorize(context.Background(), "user-1", aiapp.AccountRef{}); err == nil {
		t.Fatal("expected service error")
	}
}

func TestAccountAccessSkipsEmptyUser(t *testing.T) {
	checker := &fakeAuthorizationChecker{}
	access := NewAccountAccessAuthorizer(checker)

	if err := access.Authorize(context.Background(), "", aiapp.AccountRef{}); err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if checker.called {
		t.Fatal("empty user should bypass authorization check")
	}
}

func TestAccountAccessMultiRegionAllPass(t *testing.T) {
	checker := &fakeAuthorizationChecker{result: &identityapp.AuthorizationResult{Allowed: true}}
	access := NewAccountAccessAuthorizer(checker)

	err := access.Authorize(context.Background(), "user-1", aiapp.AccountRef{
		OwnerTeam: "sre", Regions: []string{"cn-south-1", "cn-north-4"},
	})
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if len(checker.inputs) != 2 {
		t.Fatalf("expected per-region checks, got %d calls", len(checker.inputs))
	}
	regions := []string{checker.inputs[0].ObjectRegion, checker.inputs[1].ObjectRegion}
	if regions[0] != "cn-south-1" || regions[1] != "cn-north-4" {
		t.Fatalf("each region must be authorized individually, got %v", regions)
	}
	for _, in := range checker.inputs {
		if in.ObjectTeam != "sre" {
			t.Fatalf("owner team must be carried in every per-region check, got %+v", in)
		}
	}
}

func TestAccountAccessMultiRegionAnyDenyFails(t *testing.T) {
	checker := &fakeAuthorizationChecker{
		result:      &identityapp.AuthorizationResult{Allowed: true},
		denyRegions: map[string]bool{"cn-north-4": true},
	}
	access := NewAccountAccessAuthorizer(checker)

	err := access.Authorize(context.Background(), "user-1", aiapp.AccountRef{
		OwnerTeam: "sre", Regions: []string{"cn-south-1", "cn-north-4"},
	})
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("expected permission denied when any region is out of scope, got %v", err)
	}
}

func TestAccountAccessNoRegionsSingleTeamCheck(t *testing.T) {
	checker := &fakeAuthorizationChecker{result: &identityapp.AuthorizationResult{Allowed: true}}
	access := NewAccountAccessAuthorizer(checker)

	if err := access.Authorize(context.Background(), "user-1", aiapp.AccountRef{OwnerTeam: "sre"}); err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if len(checker.inputs) != 1 || checker.inputs[0].ObjectRegion != "" {
		t.Fatalf("empty regions must fall back to single team-only check, got %+v", checker.inputs)
	}
}
