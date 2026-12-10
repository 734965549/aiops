package application

import (
	"strings"
	"testing"
)

func TestBuildShellScriptQuotesEachArgvElement(t *testing.T) {
	script := buildShellScript([]string{"echo", "hello world", "a*b"}, "")
	if !strings.HasPrefix(script, "#!/bin/sh\n") {
		t.Fatalf("expected shebang, got %q", script)
	}
	if !strings.Contains(script, "'echo' 'hello world' 'a*b'") {
		t.Fatalf("expected quoted argv, got %q", script)
	}
	// 单引号包裹下 glob/空格均不展开——脚本语义与 exec argv 等价。
}

func TestBuildShellScriptEscapesEmbeddedQuotes(t *testing.T) {
	script := buildShellScript([]string{"echo", "it's"}, "")
	if !strings.Contains(script, `'it'\''s'`) {
		t.Fatalf("expected quote escaping, got %q", script)
	}
}

func TestBuildShellScriptEmptyArgRendersAsEmptyQuotes(t *testing.T) {
	script := buildShellScript([]string{"echo", ""}, "")
	if !strings.Contains(script, "'echo' ''") {
		t.Fatalf("expected empty arg quotes, got %q", script)
	}
}

func TestBuildShellScriptWorkingDirPrefix(t *testing.T) {
	script := buildShellScript([]string{"ls"}, "/opt/app")
	if !strings.Contains(script, "cd '/opt/app' && 'ls'") {
		t.Fatalf("expected cd prefix, got %q", script)
	}
	if strings.Contains(buildShellScript([]string{"ls"}, ""), "cd ") {
		t.Fatal("empty working dir must not emit cd")
	}
}

func TestCloudRunScriptNameDeterministicAndCompliant(t *testing.T) {
	a := cloudrunScriptName("step-uuid-1")
	b := cloudrunScriptName("step-uuid-1")
	if a != b {
		t.Fatal("script name must be deterministic")
	}
	if !strings.HasPrefix(a, "aiops_") || len(a) != 22 {
		t.Fatalf("unexpected name shape %q", a)
	}
	for _, r := range a {
		if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '_' {
			t.Fatalf("name contains COC-noncompliant char %q in %q", r, a)
		}
	}
	// 不同步骤不同名——脚本不复用。
	if cloudrunScriptName("step-uuid-2") == a {
		t.Fatal("distinct steps must not share script name")
	}
}

func TestClampCOCTimeout(t *testing.T) {
	cases := map[int]int{0: 600, -5: 600, 5: 6, 60: 60, 1799: 1799, 1800: 1799, 5000: 1799}
	for in, want := range cases {
		if got := clampCOCTimeout(in); got != want {
			t.Fatalf("clamp(%d)=%d want %d", in, got, want)
		}
	}
}
