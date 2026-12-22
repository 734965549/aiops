package application

import (
	"context"
	"testing"
)

func TestResolveObservabilityServiceCandidatesApplicationAnchor(t *testing.T) {
	svc, _, _, _ := newObservabilityResolutionFixture()
	resolved, err := svc.ResolveObservabilityServiceCandidates(context.Background(), "u-1", ObservabilityServiceResolutionQuery{
		ApplicationID: "app-payment",
	})
	if err != nil {
		t.Fatalf("resolve app anchor: %v", err)
	}
	if resolved.Status != observabilityResolutionResolved {
		t.Fatalf("app anchor must resolve candidates: %+v", resolved)
	}
	if len(resolved.Candidates) != 3 {
		t.Fatalf("candidate count = %d, want alias(2)+app name(1): %+v", len(resolved.Candidates), resolved.Candidates)
	}
	if resolved.Candidates[0].Name != "svc-payment" || resolved.Candidates[0].Source != "cmdb_alias" ||
		resolved.Candidates[2].Name != "payment-service" || resolved.Candidates[2].Source != "cmdb_application" {
		t.Fatalf("app anchor candidate provenance/order wrong: %+v", resolved.Candidates)
	}
}

func TestResolveObservabilityServiceCandidatesFallsBackToApplicationWhenResourceMissing(t *testing.T) {
	svc, _, _, _ := newObservabilityResolutionFixture()
	resolved, err := svc.ResolveObservabilityServiceCandidates(context.Background(), "u-1", ObservabilityServiceResolutionQuery{
		CloudResourceID: "missing-cloud-id", AccountID: "acc-cloud", ApplicationID: "app-payment",
	})
	if err != nil {
		t.Fatalf("resolve with fallback app: %v", err)
	}
	if resolved.Status != observabilityResolutionResolved || len(resolved.Candidates) != 3 {
		t.Fatalf("resource unregistered must still resolve via application anchor: %+v", resolved)
	}
}

func TestResolveObservabilityServiceCandidatesEmptyAnchorsRejected(t *testing.T) {
	svc, _, _, _ := newObservabilityResolutionFixture()
	if _, err := svc.ResolveObservabilityServiceCandidates(context.Background(), "u-1", ObservabilityServiceResolutionQuery{}); err == nil {
		t.Fatal("empty cloud and application anchors must be rejected")
	}
}
