package application

import "testing"

func TestDerivePostgresEvidenceQueryCarriesApplicationLogHints(t *testing.T) {
	alert := longTransactionTestAlert()
	query, skip := derivePostgresEvidenceQuery(alert, nil)
	if skip != "" {
		t.Skipf("fixture alert does not derive a postgres query (%s)", skip)
	}
	if query.AppLogHints == nil || query.AppLogHints.MinSeverity != "WARN" || query.AppLogHints.AnchorWindowSeconds != 120 || len(query.AppLogHints.Keywords) == 0 {
		t.Fatalf("scenario hints must reach the collector: %+v", query.AppLogHints)
	}
	other, _ := derivePostgresEvidenceQuery(alert, nil)
	other.AppLogHints.Keywords[0] = "mutated"
	if query.AppLogHints.Keywords[0] == "mutated" {
		t.Fatalf("each query must own its keyword slice")
	}
}

func TestDerivePostgresEvidenceQueryCarriesRDSConnectionHints(t *testing.T) {
	query, skip := derivePostgresEvidenceQuery(rdsConnectionTestAlert(), nil)
	if skip != "" {
		t.Skipf("fixture alert does not derive a postgres query (%s)", skip)
	}
	if query.AppLogHints == nil || query.AppLogHints.MinSeverity != "WARN" || query.AppLogHints.AnchorWindowSeconds != 120 {
		t.Fatalf("rdsconn scenario hints must reach the collector: %+v", query.AppLogHints)
	}
	foundPool := false
	for _, keyword := range query.AppLogHints.Keywords {
		if keyword == "hikari" || keyword == "连接池" {
			foundPool = true
		}
	}
	if !foundPool {
		t.Fatalf("connection pool keywords missing: %+v", query.AppLogHints.Keywords)
	}
}
