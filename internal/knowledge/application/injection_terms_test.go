package application

import (
	"reflect"
	"testing"
)

// TestExtractInjectionTerms 钉住分词语义（批次 X9）：ASCII 整词 + CJK 重叠二元组。
func TestExtractInjectionTerms(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  []string
	}{
		{"english words", "RDS CPU usage high", []string{"RDS", "CPU", "usage", "high"}},
		{"chinese bigrams", "告警处置", []string{"告警", "警处", "处置"}},
		{"two-char cjk", "告警", []string{"告警"}},
		{"mixed question", "X7INJ-MARKER 相关告警如何处置？", []string{"X7INJ-MARKER", "相关", "关告", "告警", "警如", "如何", "何处", "处置"}},
		{"single cjk char dropped", "啊", nil},
		{"punct only", "？？？", nil},
		{"dedupe", "CPU CPU cpu", []string{"CPU", "cpu"}},
		{"single ascii char dropped", "a b cd", []string{"cd"}},
		{"hyphen kept", "x7inj-marker", []string{"x7inj-marker"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractInjectionTerms(tc.input)
			if !reflect.DeepEqual(got, tc.want) && !(len(got) == 0 && len(tc.want) == 0) {
				t.Fatalf("extractInjectionTerms(%q) = %v, want %v", tc.input, got, tc.want)
			}
		})
	}
}

// TestExtractInjectionTermsCap 词数上限防爆查询。
func TestExtractInjectionTermsCap(t *testing.T) {
	got := extractInjectionTerms("一二是三四五为六七八九十个汉字连续输入无标点")
	if len(got) > maxInjectionTerms {
		t.Fatalf("expected cap %d, got %d", maxInjectionTerms, len(got))
	}
	if len(got) == 0 {
		t.Fatal("expected non-empty terms for long cjk run")
	}
}
