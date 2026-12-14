// Package totp 实现 RFC 6238 TOTP（HMAC-SHA1 / 6 位 / 30 秒步长）与备份码生成哈希。
// 构造仅使用标准库 HMAC——密码学原语不自研；正确性由 RFC 6238 附录 B 测试向量钉住。
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 规定的标准算法，非弱用法
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
)

const (
	// StepSeconds 时间步长（RFC 6238 默认 30s）。
	StepSeconds = 30
	// Digits 动态口令位数。
	Digits = 6
	// secretBytes 秘密长度（160bit，与 RFC 4226/6238 参考实现一致）。
	secretBytes = 20
	// window 校验窗口：允许前后各 1 步漂移，容忍客户端时钟偏差。
	window = 1
)

var base32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateSecret 生成 crypto/rand 随机秘密并返回 base32（无填充）编码——
// 该编码直接展示给用户扫码/手输，明文形态只在 enrollment 响应出现一次。
func GenerateSecret() (string, error) {
	buf := make([]byte, secretBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate totp secret: %w", err)
	}
	return base32NoPad.EncodeToString(buf), nil
}

// Verify 校验 6 位 TOTP 码：unix 时间戳 ±window 步内任一匹配即通过。
// secretBase32 非法或 code 非 6 位数字直接 false（调用方统一映射 UNAUTHENTICATED）。
func Verify(secretBase32, code string, unix int64) bool {
	secret, err := base32NoPad.DecodeString(strings.ToUpper(strings.TrimSpace(secretBase32)))
	if err != nil || len(secret) == 0 {
		return false
	}
	if len(code) != Digits {
		return false
	}
	for _, ch := range code {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	counter := unix / StepSeconds
	for offset := -window; offset <= window; offset++ {
		if hotp(secret, counter+int64(offset)) == code {
			return true
		}
	}
	return false
}

// hotp RFC 4226 动态截断：HMAC-SHA1(secret, counter) 取低 4 位偏移的 31bit，模 10^Digits。
func hotp(secret []byte, counter int64) string {
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, uint64(counter))
	mac := hmac.New(sha1.New, secret)
	mac.Write(buf)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (uint32(sum[offset])&0x7f)<<24 |
		uint32(sum[offset+1])<<16 |
		uint32(sum[offset+2])<<8 |
		uint32(sum[offset+3])
	mod := uint32(1)
	for i := 0; i < Digits; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", Digits, value%mod)
}

// GenerateBackupCodes 生成 count 个一次性备份码，格式 XXXX-XXXX-XXXX（12 位字母数字，
// 字符集去除易混淆 0/O/1/I）；明文只返回一次，存储侧只用 HashBackupCode 的 SHA-256。
func GenerateBackupCodes(count int) ([]string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	codes := make([]string, 0, count)
	for i := 0; i < count; i++ {
		buf := make([]byte, 12)
		if _, err := rand.Read(buf); err != nil {
			return nil, fmt.Errorf("generate backup code: %w", err)
		}
		chars := make([]byte, 12)
		for j, b := range buf {
			chars[j] = alphabet[int(b)%len(alphabet)]
		}
		codes = append(codes, fmt.Sprintf("%s-%s-%s", chars[0:4], chars[4:8], chars[8:12]))
	}
	return codes, nil
}

// HashBackupCode SHA-256 备份码哈希。备份码为 12 位高熵随机串（32 字符集^12≈60bit 熵），
// 无口令猜测面，按平台口径不额外加盐（与契约 §10.2 一致）。
func HashBackupCode(code string) string {
	normalized := strings.ToUpper(strings.TrimSpace(code))
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}

// NormalizeBackupCode 归一化用户输入的备份码（去空格、统一连字符形态）。
func NormalizeBackupCode(code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	code = strings.ReplaceAll(code, " ", "")
	compact := strings.ReplaceAll(code, "-", "")
	if len(compact) == 12 {
		return compact[0:4] + "-" + compact[4:8] + "-" + compact[8:12]
	}
	return code
}

// IsBackupCodeFormat 判断输入是否为备份码形态（与 6 位 TOTP 区分）。
func IsBackupCodeFormat(code string) bool {
	compact := strings.ReplaceAll(strings.TrimSpace(code), "-", "")
	if len(compact) != 12 {
		return false
	}
	for _, ch := range compact {
		isDigit := ch >= '0' && ch <= '9'
		isAlpha := ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z'
		if !isDigit && !isAlpha {
			return false
		}
	}
	return true
}
