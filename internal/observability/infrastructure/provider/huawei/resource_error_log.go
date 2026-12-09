package huawei

import (
	"context"
	"fmt"
	"errors"
	"strings"

	sdkerr "github.com/huaweicloud/huaweicloud-sdk-go-v3/core/sdkerr"
	obs "github.com/huaweicloud/huaweicloud-sdk-go-obs/obs"

	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// 资源错误日志与映射辅助——自 resource_client.go 提取（批次 X10，800 行硬顶控制）。

func logResourceError(ctx context.Context, resourceType, region string, err error) {
	fields := []logger.Field{
		logger.String("resource_type", resourceType),
		logger.String("region", region),
	}
	var svcErr *sdkerr.ServiceResponseError
	if err != nil && err.Error() != "" {
		mapped := mapHuaweiAPIError(err)
		fields = append(fields, logger.String("error_code", string(apperr.CodeOf(mapped))))
	}
	if err != nil {
		// 批次 X11：非 ObsError 形态的类型与脱敏原文入日志——X10 两轮实测 obs_* 字段未出现，
		// 证明错误经 SDK 包装/端点初始化等其他路径返回，拿不到真实类型永远无法对症映射。
		// 原文截断 300 字符防刷屏；OBS/华为错误文案不含凭证（签名在请求头不在错误体）。
		fields = append(fields,
			logger.String("error_type", fmt.Sprintf("%T", err)),
			logger.String("error_text", truncateErrText(err.Error(), 300)))
		// 批次 X10：OBS 独立 SDK 错误细节入日志（StatusCode/Code/Message 不含凭证）——
		// 此前仅笼统 error_code，权限/签名类失败在现场不可诊断。
		// 批次 X12：补值态匹配——实测 error_type=obs.ObsError（值形态非指针），
		// 仅指针匹配使 obs_* 结构化字段对真实错误形态失效。
		var obsLogErr *obs.ObsError
		obsCode, obsMessage, obsStatus := "", "", 0
		if errors.As(err, &obsLogErr) && obsLogErr != nil {
			obsCode, obsMessage, obsStatus = obsLogErr.Code, obsLogErr.Message, obsLogErr.StatusCode
		} else {
			var obsValErr obs.ObsError
			if errors.As(err, &obsValErr) {
				obsCode, obsMessage, obsStatus = obsValErr.Code, obsValErr.Message, obsValErr.StatusCode
			}
		}
		if obsCode != "" || obsStatus != 0 {
			fields = append(fields,
				logger.Int("obs_status", obsStatus),
				logger.String("obs_code", strings.TrimSpace(obsCode)),
				logger.String("obs_message", strings.TrimSpace(obsMessage)))
		}
		var ok bool
		if svcErr, ok = err.(*sdkerr.ServiceResponseError); ok && svcErr != nil {
			fields = append(fields,
				logger.Int("huawei_status", svcErr.StatusCode),
				logger.String("huawei_error_code", strings.TrimSpace(svcErr.ErrorCode)),
			)
		}
	}
	logger.From(ctx).Warn("huawei resource list failed", fields...)
}

// truncateErrText 截断错误原文用于日志（按 rune 防多字节腰斩）。
func truncateErrText(text string, maxRunes int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= maxRunes {
		return string(runes)
	}
	return string(runes[:maxRunes]) + "..."
}
