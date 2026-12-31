package application

import (
	"errors"

	"github.com/734965549/aiops/internal/change/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// mapError 将 change domain 哨兵错误翻译为平台错误码（ticket 批次 X8 同一惯例：
// 已类型化错误与未识别错误原样透传——透传错误由 httpx 归 INTERNAL 并记日志，
// 不被二次包装掩盖原码）。批次 Y1 修复：本模块此前完全缺失翻译层，
// 变更不存在/非法类型等一律 500。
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
	case errors.Is(err, domain.ErrInvalidTransition):
		return apperr.New(apperr.CodeFailedPrecondition, err.Error())
	case errors.Is(err, domain.ErrInvalidType),
		errors.Is(err, domain.ErrInvalidRisk),
		errors.Is(err, domain.ErrInvalidReleaseEvent):
		return apperr.New(apperr.CodeInvalidArgument, err.Error())
	case errors.Is(err, domain.ErrReleaseEventExists):
		return apperr.New(apperr.CodeAlreadyExists, err.Error())
	case errors.Is(err, domain.ErrReleaseEventNotFound), errors.Is(err, domain.ErrReleaseObservationNotFound):
		return apperr.New(apperr.CodeNotFound, err.Error())
	}
	return err
}
