package huawei

// 华为云 SDK 调用退避重试共享核心（native-first N1）。
// CES 路径（callCESWithRetry）与原生 List 路径（callNativeListWithRetry）共用同一
// 退避策略：429/502/503/504/网络超时按 cesRetryDelays 逐次退避，重试期间尊重 ctx 取消。
// 原生路径此前无重试，华为云 API 频控下大清单同步会显性失败，见 ADR §4 缺口表。

import (
	"context"
	"errors"
	"time"

	"github.com/huaweicloud/huaweicloud-sdk-go-obs/obs"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/sdkerr"

	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// huaweiRetryLoop 共享退避重试核心。只负责调用与退避：最终错误不做映射、不打日志，
// 由调用方按各自路径（CES/原生）的口径处理。onRetry 在每次退避前回调（attempt 从 1 起）。
func huaweiRetryLoop[T any](ctx context.Context, onRetry func(attempt int, err error), call func() (*T, error)) (*T, error) {
	var lastErr error
	for attempt := 0; attempt <= len(cesRetryDelays); attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		resp, err := callWithContext(ctx, call)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if !isRetryableHuaweiError(err) || attempt == len(cesRetryDelays) {
			break
		}
		if onRetry != nil {
			onRetry(attempt+1, err)
		}
		timer := time.NewTimer(cesRetryDelays[attempt])
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return nil, lastErr
}

// isRetryableHuaweiError 判断华为云 API 错误是否可重试：429（频控）/502/503/504/网络超时。
// 覆盖统一 SDK 的 ServiceResponseError 与 OBS 独立 SDK 的 ObsError（指针/值两种形态）。
func isRetryableHuaweiError(err error) bool {
	if err == nil {
		return false
	}
	var svcErr *sdkerr.ServiceResponseError
	if errors.As(err, &svcErr) && svcErr != nil {
		return svcErr.StatusCode == 429 || svcErr.StatusCode == 502 || svcErr.StatusCode == 503 || svcErr.StatusCode == 504
	}
	if status := obsErrorStatusCode(err); status != 0 {
		return status == 429 || status == 502 || status == 503 || status == 504
	}
	var netErr interface{ Timeout() bool }
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return false
}

// obsErrorStatusCode 提取 OBS 独立 SDK 错误的 HTTP 状态码；非 OBS 错误返回 0。
func obsErrorStatusCode(err error) int {
	var obsErrPtr *obs.ObsError
	if errors.As(err, &obsErrPtr) && obsErrPtr != nil {
		return obsErrPtr.StatusCode
	}
	var obsErr obs.ObsError
	if errors.As(err, &obsErr) {
		return obsErr.StatusCode
	}
	return 0
}

// callNativeListWithRetry 原生 List API 分页调用的退避重试包装（N1 对齐 CES 路径纪律）。
// 返回的是未映射的原始错误：调用方需先 logResourceError 提取 SDK 错误细节，
// 再经 mapHuaweiAPIError 脱敏返回（映射后 ServiceResponseError/ObsError 细节丢失）。
func callNativeListWithRetry[T any](ctx context.Context, region, op string, call func() (*T, error)) (*T, error) {
	resp, err := huaweiRetryLoop(ctx, func(attempt int, retryErr error) {
		logger.From(ctx).Warn("huawei native resource list retry",
			logger.String("region", region),
			logger.String("op", op),
			logger.Int("attempt", attempt),
			logger.String("error_code", string(apperr.CodeOf(mapHuaweiAPIError(retryErr)))),
		)
	}, call)
	if err != nil {
		return nil, err
	}
	return resp, nil
}
