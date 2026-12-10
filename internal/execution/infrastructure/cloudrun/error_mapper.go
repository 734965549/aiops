package cloudrun

import (
	"context"
	"errors"
	"net"
	"strings"

	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/sdkerr"
)

// mapCOCError 将华为云 SDK/网络错误映射为平台错误码，不向外暴露原始敏感错误文案。
// 与 observability huawei error_mapper 同语义，独立实现避免跨上下文 infrastructure 依赖。
func mapCOCError(err error) error {
	if err == nil {
		return nil
	}
	var svcErr *sdkerr.ServiceResponseError
	if errors.As(err, &svcErr) {
		return mapServiceResponseError(svcErr)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return apperr.New(apperr.CodeUnavailable, "huawei coc request timed out")
	}
	if errors.Is(err, context.Canceled) {
		return apperr.New(apperr.CodeUnavailable, "huawei coc request canceled")
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return apperr.New(apperr.CodeUnavailable, "huawei coc request timed out")
	}
	return apperr.New(apperr.CodeUnavailable, "huawei coc request failed")
}

func mapServiceResponseError(svcErr *sdkerr.ServiceResponseError) error {
	if svcErr == nil {
		return apperr.New(apperr.CodeUnavailable, "huawei coc request failed")
	}
	switch svcErr.StatusCode {
	case 400:
		return mapCOCClientError(svcErr)
	case 401:
		return apperr.New(apperr.CodeUnavailable, "huawei coc authentication failed")
	case 403:
		return apperr.New(apperr.CodePermissionDenied, "huawei coc permission denied")
	case 404:
		return apperr.New(apperr.CodeNotFound, "huawei coc script or order not found")
	case 429:
		return apperr.New(apperr.CodeResourceExhausted, "huawei coc rate limit exceeded")
	default:
		if svcErr.StatusCode >= 500 {
			return apperr.New(apperr.CodeUnavailable, "huawei coc service unavailable")
		}
		return mapCOCClientError(svcErr)
	}
}

func mapCOCClientError(svcErr *sdkerr.ServiceResponseError) error {
	code := strings.ToUpper(strings.TrimSpace(svcErr.ErrorCode))
	switch {
	case strings.Contains(code, "RATE"):
		return apperr.New(apperr.CodeResourceExhausted, "huawei coc rate limit exceeded")
	case strings.Contains(code, "NOT_FOUND"), strings.Contains(code, "NOTFOUND"):
		return apperr.New(apperr.CodeNotFound, "huawei coc script or order not found")
	case strings.Contains(code, "AUTH"), strings.Contains(code, "TOKEN"), strings.Contains(code, "CREDENTIAL"):
		return apperr.New(apperr.CodeUnavailable, "huawei coc authentication failed")
	case strings.Contains(code, "PERMISSION"), strings.Contains(code, "FORBIDDEN"):
		return apperr.New(apperr.CodePermissionDenied, "huawei coc permission denied")
	default:
		return apperr.New(apperr.CodeInvalidArgument, "huawei coc rejected request parameters")
	}
}
