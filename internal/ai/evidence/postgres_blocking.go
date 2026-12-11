package evidence

import (
	"strconv"
	"strings"
)

// ParsePostgresBlockingPIDs 解析 RDS 返回的阻塞进程 ID 数组。
// 兼容 JSON 数组外观 [1,2]、PostgreSQL 数组外观 {1,2}、逗号串和单值；
// 空数组/空串以及 0/-1 哨兵是合法空结果，畸形内容返回 valid=false，
// 绝不把未知文本猜成 PID。
func ParsePostgresBlockingPIDs(raw string) (pids []int32, valid bool) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil, true
	}
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		value = strings.TrimSpace(value[1 : len(value)-1])
	}
	if strings.HasPrefix(value, "[") || strings.HasPrefix(value, "{") {
		open, close := value[0], byte(']')
		if open == '{' {
			close = '}'
		}
		if len(value) < 2 || value[len(value)-1] != close {
			return nil, false
		}
		value = strings.TrimSpace(value[1 : len(value)-1])
	}
	if value == "" {
		return nil, true
	}
	parts := []string{value}
	if strings.Contains(value, ",") {
		parts = strings.Split(value, ",")
	} else if fields := strings.Fields(value); len(fields) > 1 {
		parts = fields
	}
	seen := map[int32]struct{}{}
	for _, part := range parts {
		token := strings.Trim(strings.TrimSpace(part), "\"'")
		if token == "" || token == "0" || token == "-1" {
			continue
		}
		parsed, err := strconv.ParseInt(token, 10, 32)
		if err != nil || parsed <= 0 {
			return nil, false
		}
		pid := int32(parsed)
		if _, exists := seen[pid]; exists {
			continue
		}
		seen[pid] = struct{}{}
		pids = append(pids, pid)
	}
	return pids, true
}

// PostgresHasBlockedProcess 判断 blocked_process_id 是否代表真实或需留证的阻塞信号。
// 非空但畸形的值仍是锁信号（必须留下 collection_error）；空数组与 0/-1 哨兵不是阻塞者。
func PostgresHasBlockedProcess(raw string) bool {
	value := strings.TrimSpace(raw)
	if value == "" {
		return false
	}
	pids, valid := ParsePostgresBlockingPIDs(value)
	if len(pids) > 0 {
		return true
	}
	return !valid
}

// PostgresSessionHasLockWait 是会话锁等待信号的单一判定：
// Lock 类型等待事件，或 blocked_process_id 含有效/畸形阻塞者。
func PostgresSessionHasLockWait(session PostgresSession) bool {
	if strings.EqualFold(strings.TrimSpace(session.WaitEventType), "lock") {
		return true
	}
	return PostgresHasBlockedProcess(session.BlockedProcessID)
}
