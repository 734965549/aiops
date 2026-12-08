package application

import (
	"errors"

	"github.com/734965549/aiops/internal/ticket/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// mapError 将 ticket domain 哨兵错误翻译为平台错误码（alert/asset 同一惯例的
// 变体：已类型化错误与未识别错误原样透传——透传错误由 httpx 归 INTERNAL 并记日志，
// 不被二次包装掩盖原码）。批次 X8 修复：本模块此前完全缺失翻译层，
// 工单不存在/非法分类等一律 500（活体验收发现）。
func mapError(err error) error {
	if err == nil {
		return nil
	}
	var typed *apperr.Error
	if errors.As(err, &typed) {
		return err
	}
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return apperr.New(apperr.CodeNotFound, err.Error())
	case errors.Is(err, domain.ErrAttachmentNotFound):
		return apperr.New(apperr.CodeNotFound, err.Error())
	case errors.Is(err, domain.ErrInvalidTransition):
		return apperr.New(apperr.CodeFailedPrecondition, err.Error())
	case errors.Is(err, domain.ErrInvalidCategory),
		errors.Is(err, domain.ErrInvalidPriority),
		errors.Is(err, domain.ErrInvalidObjectType),
		errors.Is(err, domain.ErrInvalidArgument):
		return apperr.New(apperr.CodeInvalidArgument, err.Error())
	}
	return err
}
