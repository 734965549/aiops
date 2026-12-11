package domain

import "testing"

func TestSeverityRankAndAtLeast(t *testing.T) {
	cases := []struct {
		level, min string
		want       bool
	}{
		{"error", "WARN", true}, {"Warning", "warn", true}, {"INFO", "WARN", false}, {"debug", "INFO", false},
		{"fatal", "ERROR", true}, {"", "WARN", true}, {"custom", "WARN", true}, {"info", "", true}, {"info", "bogus", true},
	}
	for _, tc := range cases {
		if got := SeverityAtLeast(tc.level, tc.min); got != tc.want {
			t.Errorf("SeverityAtLeast(%q,%q) = %v, want %v", tc.level, tc.min, got, tc.want)
		}
	}
	if SeverityRank("CRITICAL") != SeverityRankFatal || SeverityRank("warning") != SeverityRankWarn || SeverityRank("") != SeverityRankUnknown {
		t.Fatalf("rank mapping wrong")
	}
}

func TestSeverityTextsAtLeast(t *testing.T) {
	if got := SeverityTextsAtLeast("bogus"); got != nil {
		t.Fatalf("unrecognized floor must not filter: %v", got)
	}
	texts := SeverityTextsAtLeast("error")
	has := map[string]bool{}
	for _, text := range texts {
		has[text] = true
	}
	if !has["ERROR"] || !has["FATAL"] || has["WARN"] || has["INFO"] {
		t.Fatalf("error floor must include error/fatal only: %v", texts)
	}
}
