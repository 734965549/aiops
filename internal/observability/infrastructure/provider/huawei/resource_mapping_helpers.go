package huawei

// 新增资源类型共享的 label 取值 helper。这里只处理华为 SDK 常见的指针、
// 数组与 SDK 时间形态，不承载具体资源语义；各 mapper 仍自行决定字段名。

import (
	"strconv"
	"strings"

	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/sdktime"
)

func trimStringPtr(v *string) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(*v)
}

func joinStringPtrList(values *[]string) string {
	if values == nil || len(*values) == 0 {
		return ""
	}
	parts := make([]string, 0, len(*values))
	for _, value := range *values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return strings.Join(parts, ",")
}

func joinStrings(values []string) string {
	if len(values) == 0 {
		return ""
	}
	parts := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return strings.Join(parts, ",")
}

func sdkTimeLabel(v *sdktime.SdkTime) string {
	if v == nil {
		return ""
	}
	return v.String()
}

func int32PtrLabel(v *int32) string {
	if v == nil {
		return ""
	}
	return strconv.FormatInt(int64(*v), 10)
}

func int64Label(v int64) string {
	return strconv.FormatInt(v, 10)
}

func int32Label(v int32) string {
	return strconv.FormatInt(int64(v), 10)
}
