package totp

import (
	"strings"
	"testing"
)

// RFC 6238 附录 B 测试向量（SHA1 / 8 位输出在标准中，本平台用 6 位——
// 取标准向量的低 6 位校验动态截断与计数器语义；秘密为 ASCII "12345678901234567890" 的 base32）。
// 标准向量：T=59 → 94287082（8位），低 6 位 287082；T=1111111109 → 07081804 → 081804；
// T=1111111111 → 14050471 → 050471；T=1234567890 → 89005924 → 005924。
const rfcSecret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"

func TestVerifyRFC6238Vectors(t *testing.T) {
	cases := []struct {
		unix int64
		code string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
	}
	for _, tc := range cases {
		if !Verify(rfcSecret, tc.code, tc.unix) {
			t.Fatalf("RFC vector T=%d code=%s must verify", tc.unix, tc.code)
		}
	}
}

func TestVerifyWindowDrift(t *testing.T) {
	// ±1 步窗口：T=59 的码在 T=59+30 与 T=59-30 边界内仍可用（同 counter±1 覆盖）。
	if !Verify(rfcSecret, "287082", 59) {
		t.Fatal("exact step must verify")
	}
	// 窗口外（±2 步以上）不得通过——T=59 码在 T=59+90 已超出 ±1 步。
	if Verify(rfcSecret, "287082", 59+90) {
		t.Fatal("code outside window must not verify")
	}
}

func TestVerifyRejectsMalformed(t *testing.T) {
	if Verify(rfcSecret, "12345", 59) {
		t.Fatal("5-digit code must be rejected")
	}
	if Verify(rfcSecret, "abcdef", 59) {
		t.Fatal("non-numeric code must be rejected")
	}
	if Verify("!!!invalid-base32!!!", "287082", 59) {
		t.Fatal("invalid secret must be rejected")
	}
	if Verify(rfcSecret, "", 59) {
		t.Fatal("empty code must be rejected")
	}
}

func TestGenerateSecretFormat(t *testing.T) {
	secret, err := GenerateSecret()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	// 20 字节 base32 无填充 = 32 字符。
	if len(secret) != 32 {
		t.Fatalf("secret length: got %d want 32 (%q)", len(secret), secret)
	}
	other, _ := GenerateSecret()
	if secret == other {
		t.Fatal("secrets must be random")
	}
}

func TestBackupCodesFormatAndHash(t *testing.T) {
	codes, err := GenerateBackupCodes(10)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if len(codes) != 10 {
		t.Fatalf("count: %d", len(codes))
	}
	seen := map[string]bool{}
	for _, code := range codes {
		if len(code) != 14 || code[4] != '-' || code[9] != '-' {
			t.Fatalf("format XXXX-XXXX-XXXX expected: %q", code)
		}
		if seen[code] {
			t.Fatalf("duplicate backup code: %q", code)
		}
		seen[code] = true
		if !IsBackupCodeFormat(code) {
			t.Fatalf("generated code must match backup format: %q", code)
		}
		if len(HashBackupCode(code)) != 64 {
			t.Fatalf("hash must be sha256 hex: %q", code)
		}
	}
	// 哈希归一化：小写/无连字符输入与标准形态同哈希。
	code := codes[0]
	compact := strings.ToLower(strings.ReplaceAll(code, "-", ""))
	if HashBackupCode(NormalizeBackupCode(compact)) != HashBackupCode(code) {
		t.Fatal("normalize must produce identical hash")
	}
}

func TestIsBackupCodeFormat(t *testing.T) {
	if IsBackupCodeFormat("123456") {
		t.Fatal("6-digit totp must not be backup format")
	}
	if IsBackupCodeFormat("ABCD-EFGH-JKLM") != true {
		t.Fatal("12 alnum with dashes must be backup format")
	}
	if IsBackupCodeFormat("ABCD-EFGH-JK!M") {
		t.Fatal("symbols must reject")
	}
}
