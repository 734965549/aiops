package domain

import "testing"

func TestStatusTransitions(t *testing.T) {
	cases := []struct {
		from, to Status
		want     bool
	}{
		{StatusOpen, StatusMitigating, true},
		{StatusOpen, StatusResolved, false},   // 未处置不能解决
		{StatusOpen, StatusPostmortem, false}, // 复盘必须经 resolved
		{StatusMitigating, StatusResolved, true},
		{StatusMitigating, StatusOpen, true},      // 降级退回
		{StatusResolved, StatusMitigating, true},  // 复发重开
		{StatusResolved, StatusPostmortem, true},
		{StatusPostmortem, StatusOpen, false},      // 终态冻结
		{StatusPostmortem, StatusMitigating, false},
		{StatusOpen, StatusOpen, false},
	}
	for _, tc := range cases {
		if got := CanTransition(tc.from, tc.to); got != tc.want {
			t.Errorf("CanTransition(%s,%s) = %v, want %v", tc.from, tc.to, got, tc.want)
		}
	}
}

func TestValidateRejectsBadSeverity(t *testing.T) {
	i := &Incident{Title: "x", Severity: "critical"}
	if err := i.Validate(); err != ErrInvalidSeverity {
		t.Fatalf("want ErrInvalidSeverity, got %v", err)
	}
	i.Severity = SeverityP1
	if err := i.Validate(); err != nil {
		t.Fatalf("valid incident must pass: %v", err)
	}
}

func TestPostmortemIsTerminal(t *testing.T) {
	if !StatusPostmortem.IsTerminal() {
		t.Fatal("postmortem must be terminal")
	}
	if StatusResolved.IsTerminal() {
		t.Fatal("resolved must not be terminal (can reopen)")
	}
}
