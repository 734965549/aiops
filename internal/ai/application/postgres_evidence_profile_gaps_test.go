package application

import (
	"strings"
	"testing"

	aievidence "github.com/734965549/aiops/internal/ai/evidence"
)

func gapItems(coverage *EvidenceCoverage) map[string]EvidenceCoverageItem {
	out := map[string]EvidenceCoverageItem{}
	for _, item := range coverage.Items {
		out[item.Evidence] = item
	}
	return out
}

func gapTestData(postgres *PostgresEvidenceResult) *chatContextData {
	return &chatContextData{Alert: longTransactionTestAlert(), Postgres: postgres}
}

func TestCoverageV2NonOKItemsCarryKnownGapCodes(t *testing.T) {
	coverage := evaluatePostgresLongTransactionProfile(gapTestData(&PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1"}))
	if coverage.Profile != PostgresLongTransactionProfileV2 {
		t.Fatalf("profile: %s", coverage.Profile)
	}
	for _, item := range coverage.Items {
		switch item.Status {
		case EvidenceCoverageOK, EvidenceCoverageContext, EvidenceCoverageNotApplicable:
			if item.GapCode != "" {
				t.Errorf("%s: %s item must not carry a gap code: %q", item.Evidence, item.Status, item.GapCode)
			}
		default:
			if !aievidence.IsKnownGapCode(item.GapCode) {
				t.Errorf("%s: non-ok item needs a registered gap code, got %q", item.Evidence, item.GapCode)
			}
		}
	}
	items := gapItems(coverage)
	if items["client_workload_resolution"].GapCode != aievidence.GapWorkloadResolutionUnavail || items["call_chain_trace"].GapCode != aievidence.GapCallChainTraceUnavail {
		t.Fatalf("identity chain gaps must be honest about missing platform capability: %+v", items)
	}
	if items["session_end"].Level != EvidenceLevelApplicationCause || items["application_logs"].Level != EvidenceLevelApplicationCause {
		t.Fatalf("application cause group levels: %+v", items)
	}
	if coverage.ApplicationCause == nil || coverage.ApplicationCause.Satisfied {
		t.Fatalf("application cause group cannot be satisfied without workload resolution: %+v", coverage.ApplicationCause)
	}
}

func TestCoverageV2GapCodesDistinguishFailureKinds(t *testing.T) {
	coverage := evaluatePostgresLongTransactionProfile(&chatContextData{
		Alert:    longTransactionTestAlert(),
		Evidence: &MetricEvidenceResult{Status: EvidenceStatusError, Reason: "ces query timeout"},
		Postgres: &PostgresEvidenceResult{
			Status: EvidenceStatusPermissionDenied, Reason: "permission denied", ResourceID: "res-1",
		},
	})
	items := gapItems(coverage)
	if items["ces_metric_points"].GapCode != aievidence.GapCollectorTimeout {
		t.Errorf("timeout must be its own code: %+v", items["ces_metric_points"])
	}
	if items["postgres_activity"].GapCode != aievidence.GapCollectorFailed {
		t.Errorf("permission failures are collector failures: %+v", items["postgres_activity"])
	}
	if items["postgres_lock"].GapCode != aievidence.GapLockEdgeMissing {
		t.Errorf("lock gap: %+v", items["postgres_lock"])
	}
}

func TestSessionEndGapCodes(t *testing.T) {
	cases := []struct {
		name  string
		dbLog *PostgresDBLogEvidenceResult
		want  string
	}{
		{"not collected", nil, aievidence.GapEvidenceNotCollect},
		{"timeout", &PostgresDBLogEvidenceResult{Status: EvidenceStatusError, Reason: "rds error log query timeout"}, aievidence.GapCollectorTimeout},
		{"pid unparsed", &PostgresDBLogEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-l", ErrorLogPIDUnparsed: 3}, aievidence.GapErrorLogPIDUnparsed},
		{"truncated", &PostgresDBLogEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-l", ErrorLogPIDParsed: 3, Truncated: true}, aievidence.GapEvidenceTruncated},
		{"absent", &PostgresDBLogEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-l", ErrorLogPIDParsed: 3}, aievidence.GapSessionEndLogAbsent},
	}
	for _, tc := range cases {
		coverage := evaluatePostgresLongTransactionProfile(gapTestData(&PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1", DBLogEvidence: tc.dbLog}))
		if got := gapItems(coverage)["session_end"].GapCode; got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestApplicationLogGapCodes(t *testing.T) {
	cases := []struct {
		name   string
		appLog *ApplicationLogEvidenceResult
		want   string
	}{
		{"not collected", nil, aievidence.GapEvidenceNotCollect},
		{"lts not configured", &ApplicationLogEvidenceResult{Status: EvidenceStatusUnsupported, Reason: "no real log backend configured", Limitations: []string{aievidence.LimitationLTSNotConfigured}}, aievidence.GapLTSNotConfigured},
		{"ok but empty beats a sibling lts gap", &ApplicationLogEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-a", Limitations: []string{aievidence.LimitationLTSNotConfigured}}, aievidence.GapApplicationLogNoEntries},
		{"no candidates", &ApplicationLogEvidenceResult{Status: EvidenceStatusSkipped, Reason: "no service candidates from cmdb or history sessions"}, aievidence.GapNoServiceCandidates},
		{"empty exact match", &ApplicationLogEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-a"}, aievidence.GapApplicationLogNoEntries},
		{"partial failure", &ApplicationLogEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-a", Limitations: []string{"some_service_queries_failed"}, CollectionErrors: []string{"search logs signoz/a failed: request timeout"}}, aievidence.GapCollectorTimeout},
		{"error", &ApplicationLogEvidenceResult{Status: EvidenceStatusError, Reason: "log queries failed or incomplete"}, aievidence.GapCollectorFailed},
	}
	for _, tc := range cases {
		coverage := evaluatePostgresLongTransactionProfile(gapTestData(&PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1", ApplicationLogEvidence: tc.appLog}))
		if got := gapItems(coverage)["application_logs"].GapCode; got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestSummarizeApplicationCauseCoverage(t *testing.T) {
	item := func(evidence, status string) EvidenceCoverageItem {
		return EvidenceCoverageItem{Evidence: evidence, Level: EvidenceLevelApplicationCause, Status: status}
	}
	satisfied := summarizeApplicationCauseCoverage([]EvidenceCoverageItem{
		item("session_end", EvidenceCoverageOK), item("client_workload_resolution", EvidenceCoverageOK),
		item("call_chain_trace", EvidenceCoverageMissing), item("application_logs", EvidenceCoverageOK),
	})
	if !satisfied.Satisfied || len(satisfied.Missing) != 0 {
		t.Fatalf("trace OR logs must satisfy the group: %+v", satisfied)
	}
	missing := summarizeApplicationCauseCoverage([]EvidenceCoverageItem{
		item("session_end", EvidenceCoveragePartial), item("client_workload_resolution", EvidenceCoverageOK),
		item("call_chain_trace", EvidenceCoverageMissing), item("application_logs", EvidenceCoverageOptional),
	})
	if missing.Satisfied || strings.Join(missing.Missing, ",") != "session_end,call_chain_trace_or_application_logs" {
		t.Fatalf("missing summary: %+v", missing)
	}
}
