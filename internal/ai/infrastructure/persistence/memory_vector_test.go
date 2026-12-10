package persistence

import (
	"strings"
	"testing"
)

func TestMarshalVectorFormat(t *testing.T) {
	got := marshalVector([]float32{0.1, -0.25, 1.0, 0})
	if !strings.HasPrefix(got, "[") || !strings.HasSuffix(got, "]") {
		t.Fatalf("pgvector literal bracketed: %q", got)
	}
	// pgvector 文本协议：逗号分隔无空格，float 精度损失可忽略。
	parts := strings.Split(strings.Trim(got, "[]"), ",")
	if len(parts) != 4 {
		t.Fatalf("4 components: %q", got)
	}
	if parts[1] != "-0.25" {
		t.Fatalf("negative sign preserved: %q", parts[1])
	}
	if strings.Contains(got, " ") {
		t.Fatalf("no spaces in literal: %q", got)
	}
}

func TestMarshalVectorEmpty(t *testing.T) {
	if got := marshalVector(nil); got != "[]" {
		t.Fatalf("empty vector literal: %q", got)
	}
}
