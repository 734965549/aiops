package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

// ComputeEntryHash 计算审计条目哈希（批次 N3）。
//
// 输入：resource_type|resource_id|action|user_id|canonical(payload)|created_at(UTC RFC3339Nano)|prev_hash，
// 竖线分隔后取 sha256 hex。canonical JSON 为键序固定（字节序排序递归）、紧凑无空白、
// 数字按 json.Marshal 语义的确定性编码——与 payload 原始键序无关，相同内容必得相同哈希。
func ComputeEntryHash(resourceType, resourceID, action, userID string, payload map[string]any, createdAt time.Time, prevHash string) string {
	canonical := CanonicalJSON(payload)
	ts := createdAt.UTC().Format(time.RFC3339Nano)
	h := sha256.New()
	h.Write([]byte(resourceType))
	h.Write([]byte{0})
	h.Write([]byte(resourceID))
	h.Write([]byte{0})
	h.Write([]byte(action))
	h.Write([]byte{0})
	h.Write([]byte(userID))
	h.Write([]byte{0})
	h.Write(canonical)
	h.Write([]byte{0})
	h.Write([]byte(ts))
	h.Write([]byte{0})
	h.Write([]byte(prevHash))
	return hex.EncodeToString(h.Sum(nil))
}

// CanonicalJSON 输出键序固定的紧凑 JSON（递归排序对象键，字节序）。
// 值类型限定 JSON 可数类型；无法编码的值序列化为 null（不 panic）。
func CanonicalJSON(v any) []byte {
	var buf bytes.Buffer
	writeCanonical(&buf, v)
	return buf.Bytes()
}

func writeCanonical(buf *bytes.Buffer, v any) {
	switch val := v.(type) {
	case nil:
		buf.WriteString("null")
	case map[string]any:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			kb, _ := json.Marshal(k)
			buf.Write(kb)
			buf.WriteByte(':')
			writeCanonical(buf, val[k])
		}
		buf.WriteByte('}')
	case []any:
		buf.WriteByte('[')
		for i, item := range val {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeCanonical(buf, item)
		}
		buf.WriteByte(']')
	default:
		b, err := json.Marshal(val)
		if err != nil {
			buf.WriteString("null")
			return
		}
		buf.Write(b)
	}
}

// VerifyChainLink 校验单条链式审计条目哈希是否匹配（批次 N3）。
func VerifyChainLink(resourceType, resourceID, action, userID string, payload map[string]any, createdAt time.Time, prevHash, entryHash string) bool {
	return ComputeEntryHash(resourceType, resourceID, action, userID, payload, createdAt, prevHash) == entryHash
}

// ChainBreak 描述一次链校验断点。
type ChainBreak struct {
	AuditID string
	Reason  string
}

func (b ChainBreak) String() string {
	return fmt.Sprintf("%s: %s", b.AuditID, b.Reason)
}
