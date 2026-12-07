package domain

import "testing"

func TestStatusTransitions(t *testing.T) {
	cases := []struct {
		from, to Status
		want     bool
	}{
		{StatusOpen, StatusInProgress, true},
		{StatusOpen, StatusClosed, true},
		{StatusOpen, StatusResolved, false}, // 未处理不能直接解决
		{StatusInProgress, StatusResolved, true},
		{StatusInProgress, StatusOpen, true},     // 退回未开始
		{StatusResolved, StatusInProgress, true}, // 驳回重开
		{StatusResolved, StatusClosed, true},
		{StatusClosed, StatusOpen, false}, // 终态不可变
		{StatusClosed, StatusInProgress, false},
		{StatusOpen, StatusOpen, false}, // 同态不是合法转换
	}
	for _, tc := range cases {
		if got := CanTransition(tc.from, tc.to); got != tc.want {
			t.Errorf("CanTransition(%s,%s) = %v, want %v", tc.from, tc.to, got, tc.want)
		}
	}
}

func TestValidateRejectsBadCategoryPriority(t *testing.T) {
	ticket := &Ticket{Title: "x", Category: "nope", Priority: PriorityMedium}
	if err := ticket.Validate(); err != ErrInvalidCategory {
		t.Fatalf("want ErrInvalidCategory, got %v", err)
	}
	ticket.Category = CategoryAlert
	ticket.Priority = "urgent"
	if err := ticket.Validate(); err != ErrInvalidPriority {
		t.Fatalf("want ErrInvalidPriority, got %v", err)
	}
	ticket.Priority = PriorityHigh
	if err := ticket.Validate(); err != nil {
		t.Fatalf("valid ticket must pass: %v", err)
	}
}

func TestClosedIsTerminal(t *testing.T) {
	if !StatusClosed.IsTerminal() {
		t.Fatal("closed must be terminal")
	}
	if StatusOpen.IsTerminal() {
		t.Fatal("open must not be terminal")
	}
}

func TestLinkObjectTypeWhitelist(t *testing.T) {
	for _, valid := range []LinkObjectType{LinkAlert, LinkResource, LinkExecution, LinkChange, LinkIncident} {
		if !valid.IsValid() {
			t.Errorf("%s must be valid", valid)
		}
	}
	if LinkObjectType("pod").IsValid() {
		t.Fatal("unknown object type must be invalid")
	}
}
