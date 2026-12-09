package huawei

import (
	"context"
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
		// 批次 X10：OBS 独立 SDK 错误细节入日志（StatusCode/Code/Message 不含凭证）——
		// 此前仅笼统 error_code，权限/签名类失败在现场不可诊断。
		var obsLogErr *obs.ObsError
		if errors.As(err, &obsLogErr) && obsLogErr != nil {
			fields = append(fields,
				logger.Int("obs_status", obsLogErr.StatusCode),
				logger.String("obs_code", strings.TrimSpace(obsLogErr.Code)),
				logger.String("obs_message", strings.TrimSpace(obsLogErr.Message)))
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
