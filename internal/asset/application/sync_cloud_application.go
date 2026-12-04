package application

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"strings"
)

func cloudApplicationID(accountID string) string {
	id := strings.TrimSpace(accountID)
	hash := sha1.Sum([]byte(id))
	suffix := hex.EncodeToString(hash[:])[:12]
	if len(id) > 17 {
		id = id[:17]
	}
	return "cloud-" + id + "-" + suffix
}

// cloudApplicationName 返回云同步应用名的契约格式 "<provider>-cloud-<account_id>"
// （迁移 0036/0038 归一化口径），保证多账号场景名称唯一、告警默认匹配不歧义。
func cloudApplicationName(provider, accountID string) string {
	return fmt.Sprintf("%s-cloud-%s", strings.TrimSpace(provider), strings.TrimSpace(accountID))
}
