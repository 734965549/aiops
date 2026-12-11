package evidence

import "testing"

func TestParsePostgresLogPID(t *testing.T) {
	cases := []struct {
		name       string
		content    string
		wantPID    int32
		wantSource string
		wantOK     bool
	}{
		{"mixed prefix with bracket pid", "2026-12-09 15:50:01.123 UTC [1636385] LOG:  unexpected EOF on client connection with an open transaction", 1636385, PostgresLogPIDSourcePrefix, true},
		{"huawei style colon prefix", "2026-12-09 15:50:01 UTC:10.51.12.7(53422):jgcloud@aurora:[1638079]:FATAL:  terminating connection due to idle-in-transaction timeout", 1638079, PostgresLogPIDSourcePrefix, true},
		{"pid field", "pid=1638712 user=u db=d LOG:  disconnection: session time: 0:44:01.020", 1638712, PostgresLogPIDSourceField, true},
		{"process text fallback", "LOG:  process 4242 still waiting for ShareLock on transaction 99 after 1000.123 ms", 4242, PostgresLogPIDSourceText, true},
		{"bracket after level marker is ignored", "ERROR:  value [123] out of range", 0, "", false},
		{"no pid", "LOG:  checkpoint starting: time", 0, "", false},
		{"pid out of range", "[99999999] LOG:  something", 0, "", false},
		{"empty", "", 0, "", false},
		{"multi-line only first line considered", "2026-12-09 UTC [11] LOG:  hello\nDETAIL: process 22 waits", 11, PostgresLogPIDSourcePrefix, true},
	}
	for _, tc := range cases {
		pid, source, ok := ParsePostgresLogPID(tc.content)
		if pid != tc.wantPID || source != tc.wantSource || ok != tc.wantOK {
			t.Errorf("%s: got (%d,%q,%v) want (%d,%q,%v)", tc.name, pid, source, ok, tc.wantPID, tc.wantSource, tc.wantOK)
		}
	}
}

func TestClassifySessionEnd(t *testing.T) {
	cases := map[string]string{
		"unexpected EOF on client connection with an open transaction":               SessionEndClientEOFOpenTx,
		"unexpected EOF on client connection":                                        SessionEndConnectionReset,
		"could not receive data from client: Connection reset by peer":               SessionEndConnectionReset,
		"terminating connection due to idle-in-transaction timeout":                  SessionEndIdleInTxTimeout,
		"terminating connection due to idle-session timeout":                         SessionEndIdleSessionTO,
		"terminating connection due to administrator command":                        SessionEndAdminTerminate,
		"disconnection: session time: 0:44:01.020 user=u-abc database=d host=10.0.0": SessionEndDisconnection,
		"checkpoint starting: time":                                                  "",
		"":                                                                           "",
	}
	for input, want := range cases {
		if got := ClassifySessionEnd(input); got != want {
			t.Errorf("ClassifySessionEnd(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestParseSessionTimeSeconds(t *testing.T) {
	if got, ok := ParseSessionTimeSeconds("disconnection: session time: 1:02:03.456 user=u"); !ok || got != 3723 {
		t.Fatalf("got (%d,%v)", got, ok)
	}
	if _, ok := ParseSessionTimeSeconds("disconnection: session time: 1:99:03"); ok {
		t.Fatalf("invalid minutes must not parse")
	}
	if _, ok := ParseSessionTimeSeconds("no duration here"); ok {
		t.Fatalf("missing duration must not parse")
	}
}

func TestParsePostgresLogTimeUnixCompactOffset(t *testing.T) {
	compact, ok1 := ParsePostgresLogTimeUnix("2026-12-09T15:50:01+0000")
	plain, ok2 := ParsePostgresLogTimeUnix("2026-12-09 15:50:01")
	if !ok1 || !ok2 || compact != plain {
		t.Fatalf("compact=%d(%v) plain=%d(%v)", compact, ok1, plain, ok2)
	}
	if _, ok := ParsePostgresLogTimeUnix("not-a-time"); ok {
		t.Fatalf("garbage must not parse")
	}
}

func TestPostgresErrorLogTimeRange(t *testing.T) {
	start, end, ok := PostgresErrorLogTimeRange([]PostgresErrorLogEntry{
		{Time: "2026-12-09 15:50:10"}, {Time: ""}, {Time: "2026-12-09 15:45:00"}, {Time: "x"}, {Time: "2026-12-09 16:30:00"},
	})
	if !ok || end-start != 45*60 {
		t.Fatalf("range=(%d,%d,%v)", start, end, ok)
	}
	if _, _, ok := PostgresErrorLogTimeRange(nil); ok {
		t.Fatalf("empty entries have no range")
	}
}

func lifecycleAt(pid int32, firstSeen string) PostgresSessionLifecycle {
	return PostgresSessionLifecycle{SessionID: pid, FirstSeen: firstSeen, LastSeen: firstSeen}
}

func TestDeriveSessionEndEvents(t *testing.T) {
	lifecycles := []PostgresSessionLifecycle{
		lifecycleAt(1636385, "2026-12-09 15:46:00"),
		lifecycleAt(1638079, "2026-12-09 16:21:00"),
		lifecycleAt(1638712, "2026-12-09 16:22:00"),
		lifecycleAt(7, "2026-12-09 16:22:00"),
	}
	logs := []PostgresErrorLogEntry{
		{Time: "2026-12-09T15:58:01+0000", Pid: 1636385, Level: "LOG", ContentSummary: "unexpected EOF on client connection with an open transaction"},
		{Time: "2026-12-09T15:58:01+0000", Pid: 1636385, Level: "LOG", ContentSummary: "disconnection: session time: 0:12:01.500 user=u-1 database=d host=10.0.0.0/24"},
		{Time: "2026-12-09T16:30:00+0000", Pid: 1638079, Level: "FATAL", ContentSummary: "terminating connection due to idle-in-transaction timeout"},
		{Time: "2026-12-09T16:31:00+0000", Pid: 1638712, Level: "FATAL", ContentSummary: "connection to client lost"},
		// pid 复用：日志早于该 pid 首次出现，不得归属。
		{Time: "2026-12-09T15:00:00+0000", Pid: 7, Level: "FATAL", ContentSummary: "terminating connection due to administrator command"},
		// 无 pid 的条目不参与关联。
		{Time: "2026-12-09T16:31:00+0000", Level: "FATAL", ContentSummary: "terminating connection due to administrator command"},
	}
	events := DeriveSessionEndEvents(lifecycles, logs, 10)
	if len(events) != 3 {
		t.Fatalf("events=%+v", events)
	}
	if events[0].PID != 1636385 || events[0].EndClass != SessionEndClientEOFOpenTx || events[0].SessionDurationSeconds != 721 || events[0].MatchedEntries != 2 {
		t.Fatalf("pid1 event: %+v", events[0])
	}
	if events[1].PID != 1638079 || events[1].EndClass != SessionEndIdleInTxTimeout {
		t.Fatalf("pid2 event: %+v", events[1])
	}
	if events[2].PID != 1638712 || events[2].EndClass != SessionEndUnknown || events[2].Level != "FATAL" {
		t.Fatalf("pid3 unknown fatal event: %+v", events[2])
	}
	if limited := DeriveSessionEndEvents(lifecycles, logs, 1); len(limited) != 1 || limited[0].PID != 1636385 {
		t.Fatalf("topN must restrict to the first lifecycle: %+v", limited)
	}
	if got := DeriveSessionEndEvents(nil, logs, 10); got != nil {
		t.Fatalf("no lifecycles => nil, got %+v", got)
	}
}

func TestDeriveSessionEndEventsDisconnectionOnly(t *testing.T) {
	events := DeriveSessionEndEvents(
		[]PostgresSessionLifecycle{lifecycleAt(9, "2026-12-09 10:00:00")},
		[]PostgresErrorLogEntry{{Time: "2026-12-09 10:30:00", Pid: 9, ContentSummary: "disconnection: session time: 0:30:00.000"}},
		5,
	)
	if len(events) != 1 || events[0].EndClass != SessionEndDisconnection || events[0].SessionDurationSeconds != 1800 {
		t.Fatalf("events=%+v", events)
	}
}
