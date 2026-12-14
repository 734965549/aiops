package application

import (
	"strings"
	"testing"
)

func TestBuildResourceListQuery(t *testing.T) {
	query, status, reason := buildResourceListQuery(nil, map[string]any{
		"account_id": "acc-1", "resource_type": "RDS", "keyword": "orders",
	})
	if status != "" || reason != "" {
		t.Fatalf("unexpected status=%q reason=%q", status, reason)
	}
	if query.AccountID != "acc-1" || query.ResourceType != "rds" || query.Keyword != "orders" {
		t.Fatalf("query = %+v", query)
	}
	if query.Limit != chatResourceListDefaultLimit {
		t.Fatalf("limit = %d", query.Limit)
	}

	fallback, status, _ := buildResourceListQuery(resourceContextForTest(), map[string]any{
		"resource_type": "rds",
	})
	if status != "" || fallback.AccountID != "acc-1" || fallback.Region != "cn-north-4" {
		t.Fatalf("resource fallback = %+v status=%q", fallback, status)
	}

	if _, status, reason = buildResourceListQuery(nil, map[string]any{"resource_type": "rds"}); status != "skipped" || reason != "no_account" {
		t.Fatalf("status=%q reason=%q", status, reason)
	}
	if _, status, _ = buildResourceListQuery(nil, map[string]any{"account_id": "acc-1", "limit": chatResourceListMaxLimit + 1}); status != chatObservationStatusInvalidArgument {
		t.Fatalf("limit over max accepted: %q", status)
	}
	if _, status, _ = buildResourceListQuery(nil, map[string]any{"account_id": "acc-1", "resource_type": "RDS; DROP"}); status != chatObservationStatusInvalidArgument {
		t.Fatalf("invalid resource_type accepted: %q", status)
	}
	if _, status, _ = buildResourceListQuery(nil, map[string]any{"account_id": "acc-1", "keyword": strings.Repeat("x", chatResourceListMaxKeywordRune+1)}); status != chatObservationStatusInvalidArgument {
		t.Fatalf("long keyword accepted: %q", status)
	}
}
