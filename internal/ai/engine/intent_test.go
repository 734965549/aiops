package engine

import "testing"

func TestRouteIntentFirstTurnRefreshes(t *testing.T) {
	if got := RouteIntent(RouteInput{FirstTurn: true, Question: "你好"}); got != IntentRefresh {
		t.Fatalf("first turn must refresh even for casual question: %s", got)
	}
}

func TestRouteIntentSubjectChangeRefreshes(t *testing.T) {
	if got := RouteIntent(RouteInput{SubjectChanged: true, Question: "继续"}); got != IntentRefresh {
		t.Fatalf("subject change must refresh: %s", got)
	}
}

func TestRouteIntentCasual(t *testing.T) {
	if got := RouteIntent(RouteInput{Question: "你好"}); got != IntentCasual {
		t.Fatalf("short greeting must be casual: %s", got)
	}
}

func TestRouteIntentDefaultsToReuse(t *testing.T) {
	if got := RouteIntent(RouteInput{Question: "这个告警的根因是什么？", HasEvidence: true}); got != IntentReuse {
		t.Fatalf("diagnostic follow-up must reuse: %s", got)
	}
	// 长问题即使含"谢谢"也不误判为闲聊。
	if got := RouteIntent(RouteInput{Question: "谢谢，不过我还想知道这个长事务为什么是 idle in transaction 状态"}); got != IntentReuse {
		t.Fatalf("long question must not be casual: %s", got)
	}
}
