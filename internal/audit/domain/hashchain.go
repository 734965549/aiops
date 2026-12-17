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
//
// created_at 精度契约（2026-12-17 修复）：系统记录是 PostgreSQL timestamptz（微秒精度），
// 哈希输入必须等于落库后可精确回放的形式，因此此处统一截断到微秒再格式化。
// 修复前按纳秒原值入哈希、库存微秒——读回重算必失配（存量行修复见 audit-verify -repair）。
func ComputeEntryHash(resourceType, resourceID, action, userID string, payload map[string]any, createdAt time.Time, prevHash string) string {
	return computeEntryHashExact(resourceType, resourceID, action, userID, payload,
		createdAt.UTC().Truncate(time.Microsecond), prevHash)
}

// computeEntryHashExact 按调用方给定时间原值入哈希，不做精度规整。
// 仅 ComputeEntryHash 与 legacy 取证恢复使用；其他调用方不得直接调用。
func computeEntryHashExact(resourceType, resourceID, action, userID string, payload map[string]any, createdAt time.Time, prevHash string) string {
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

// RecoverLegacyPrecisionTime 面向微秒精度修复（2026-12-17）之前写入的链化行做取证恢复：
// 修复前 entry_hash 按纳秒精度 created_at 计算，而 timestamptz 落库仅保留微秒，
// 读回重算必然失配。本函数在库内微秒时间的 [-500ns, +999ns] 窗口内枚举候选纳秒时间
// （覆盖驱动截断 [0,+999] 与四舍五入 [-500,+499] 两类精度丢失语义），按修复前纳秒口径
// 逐一重算并比对存储的 entry_hash。
//
// 命中即证明：该行 resource/action/user/payload 等内容与写入时一致，断链纯由精度缺陷
// 造成——对这种行重链不掩盖篡改证据。未命中不能反推篡改（也可能落于窗口外），
// 但该行不再具备精度缺陷的完整解释，重链前必须人工研判（audit-verify -repair/-force）。
func RecoverLegacyPrecisionTime(resourceType, resourceID, action, userID string, payload map[string]any, dbCreatedAt time.Time, prevHash, entryHash string) (time.Time, bool) {
	if entryHash == "" {
		return time.Time{}, false
	}
	base := dbCreatedAt.UTC().Truncate(time.Microsecond)
	for offset := -500; offset <= 999; offset++ {
		candidate := base.Add(time.Duration(offset) * time.Nanosecond)
		if computeEntryHashExact(resourceType, resourceID, action, userID, payload, candidate, prevHash) == entryHash {
			return candidate, true
		}
	}
	return time.Time{}, false
}

// ChainUpdate 描述重链修复时单行需要写回的哈希字段（audit-verify -repair）。
type ChainUpdate struct {
	AuditID   string
	PrevHash  string
	EntryHash string
}

// ChainBreak 描述一次链校验断点。
type ChainBreak struct {
	AuditID string
	Reason  string
}

func (b ChainBreak) String() string {
	return fmt.Sprintf("%s: %s", b.AuditID, b.Reason)
}
