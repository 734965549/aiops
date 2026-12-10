package dbexec

import (
	"strings"
	"testing"
)

func TestPlanColumnsBinaryTypes(t *testing.T) {
	plans := PlanColumns(
		[]string{"id", "payload", "data"},
		[]string{"INT8", "BYTEA", "blob"},
	)
	if plans[0].Binary {
		t.Fatal("int is not binary")
	}
	if !plans[1].Binary || !plans[2].Binary {
		t.Fatal("bytea/blob must plan binary suppression")
	}
}

func TestPlanColumnsSensitiveNames(t *testing.T) {
	plans := PlanColumns(
		[]string{"id", "user_password", "api_token_hash", "config", "secret_key", "access_key_id"},
		[]string{"INT8", "TEXT", "TEXT", "TEXT", "TEXT", "TEXT"},
	)
	want := []bool{false, true, true, false, true, true}
	for i, w := range want {
		if plans[i].Masked != w {
			t.Fatalf("column %q masked=%v want %v", plans[i].Name, plans[i].Masked, w)
		}
	}
}

func TestFormatValueMaskedColumnAlwaysRedacted(t *testing.T) {
	plan := ColumnPlan{Name: "password", Masked: true}
	if got := FormatValue(plan, "not-a-secret-shape"); got != "****" {
		t.Fatalf("name-matched column must mask regardless of value: %q", got)
	}
	if got := FormatValue(plan, nil); got != "NULL" {
		t.Fatalf("NULL stays NULL even in masked column: %q", got)
	}
}

func TestFormatValueBinaryNeverRaw(t *testing.T) {
	plan := ColumnPlan{Name: "payload", Binary: true}
	got := FormatValue(plan, []byte{0x01, 0x02, 0x03})
	if got != "<binary 3 bytes>" {
		t.Fatalf("binary must be placeholder: %q", got)
	}
}

func TestFormatValueInvalidUTF8TreatedAsBinary(t *testing.T) {
	// 终端控制序列注入防护：即使列类型声明 text，内容非 UTF-8 也不输出原文。
	plan := ColumnPlan{Name: "note"}
	got := FormatValue(plan, []byte{0xff, 0xfe, 0x1b, 0x5b})
	if !strings.HasPrefix(got, "<binary") {
		t.Fatalf("invalid utf8 must suppress: %q", got)
	}
}

func TestMaskStringJWT(t *testing.T) {
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c"
	out, hit := MaskString("token is " + jwt + " ok")
	if !hit || strings.Contains(out, "SflKxw") {
		t.Fatalf("jwt must be masked: %q", out)
	}
}

func TestMaskStringPEMPrivateKey(t *testing.T) {
	out, hit := MaskString("-----BEGIN RSA PRIVATE KEY-----\nMIIE...")
	if !hit || strings.Contains(out, "PRIVATE KEY") {
		t.Fatalf("pem header must be masked: %q", out)
	}
}

func TestMaskStringAWSAccessKey(t *testing.T) {
	out, hit := MaskString("ak=AKIAIOSFODNN7EXAMPLE")
	if !hit || strings.Contains(out, "AKIAIOSFODNN7EXAMPLE") {
		t.Fatalf("aws ak must be masked: %q", out)
	}
}

func TestMaskStringBenignContentPasses(t *testing.T) {
	for _, s := range []string{
		"normal ops text",
		"token count is 42", // 词面出现 token 但非密钥形态
		"error: connect failed",
	} {
		out, hit := MaskString(s)
		if hit || out != s {
			t.Fatalf("benign content must pass verbatim: %q -> %q", s, out)
		}
	}
}

func TestFormatValueScalars(t *testing.T) {
	plan := ColumnPlan{Name: "n"}
	if got := FormatValue(plan, int64(42)); got != "42" {
		t.Fatalf("int: %q", got)
	}
	if got := FormatValue(plan, true); got != "true" {
		t.Fatalf("bool: %q", got)
	}
	if got := FormatValue(plan, nil); got != "NULL" {
		t.Fatalf("nil: %q", got)
	}
}
