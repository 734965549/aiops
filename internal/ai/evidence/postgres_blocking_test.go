package evidence

import "testing"

func TestParsePostgresBlockingPIDsSharedSemantics(t *testing.T) {
	cases := []struct {
		raw   string
		want  []int32
		valid bool
	}{
		{raw: "", valid: true},
		{raw: "[]", valid: true},
		{raw: "{}", valid: true},
		{raw: "0", valid: true},
		{raw: "-1", valid: true},
		{raw: "[0,-1]", valid: true},
		{raw: "[102,103]", want: []int32{102, 103}, valid: true},
		{raw: "{102,103}", want: []int32{102, 103}, valid: true},
		{raw: "\"[102]\"", want: []int32{102}, valid: true},
		{raw: "102,102", want: []int32{102}, valid: true},
		{raw: "abc", valid: false},
		{raw: "[abc]", valid: false},
		{raw: "[102", valid: false},
	}
	for _, tc := range cases {
		got, valid := ParsePostgresBlockingPIDs(tc.raw)
		if valid != tc.valid {
			t.Fatalf("%q valid=%v, want %v", tc.raw, valid, tc.valid)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("%q pids=%v, want %v", tc.raw, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%q pids=%v, want %v", tc.raw, got, tc.want)
			}
		}
	}
}

func TestPostgresSessionHasLockWaitDoesNotTreatEmptySentinelAsSignal(t *testing.T) {
	for _, raw := range []string{"", "[]", "{}", "0", "-1", "0,-1", "[0,-1]", "{0,-1}"} {
		if PostgresSessionHasLockWait(PostgresSession{BlockedProcessID: raw}) {
			t.Fatalf("%q must not be a lock-wait signal", raw)
		}
	}
	for _, raw := range []string{"102", "[102]", "not-an-array"} {
		if !PostgresSessionHasLockWait(PostgresSession{BlockedProcessID: raw}) {
			t.Fatalf("%q must remain a lock-wait signal", raw)
		}
	}
	if !PostgresSessionHasLockWait(PostgresSession{WaitEventType: "Lock"}) {
		t.Fatal("Lock wait event must remain a lock-wait signal")
	}
}
