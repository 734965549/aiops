package identity

import (
	"context"
	"errors"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	identityapp "github.com/734965549/aiops/internal/identity/application"
)

func TestChangeScopeAuthorizerMapsObjectFields(t *testing.T) {
	checker := &fakeAuthorizationChecker{result: &identityapp.AuthorizationResult{Allowed: true}}
	auth := NewChangeScopeAuthorizer(checker)
	allowed, err := auth.AuthorizeChangeScope(context.Background(), "u-1", aiapp.ChangeScopeRef{
		OwnerID: "owner-1", Tags: []string{"prod", "c1"},
	})
	if err != nil || !allowed {
		t.Fatalf("allowed=%v err=%v", allowed, err)
	}
	if checker.input.UserID != "u-1" || checker.input.ObjectOwner != "owner-1" || len(checker.input.ObjectTags) != 2 {
		t.Fatalf("scope fields not mapped: %+v", checker.input)
	}
	checker.result = &identityapp.AuthorizationResult{Allowed: false}
	if allowed, _ := auth.AuthorizeChangeScope(context.Background(), "u-1", aiapp.ChangeScopeRef{}); allowed {
		t.Fatal("denied result must return false")
	}
	checker.err = errors.New("authz down")
	if _, err := auth.AuthorizeChangeScope(context.Background(), "u-1", aiapp.ChangeScopeRef{}); err == nil {
		t.Fatal("checker error must propagate")
	}
}
