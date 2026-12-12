package application

import (
	"errors"

	"github.com/734965549/aiops/internal/incident/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// mapError 将 incident domain 哨兵错误翻译为平台错误码（ticket 批次 X8 同一惯例：
// 已类型化错误与未识别错误原样透传——透传错误由 httpx 归 INTERNAL 并记日志，
// 不被二次包装掩盖原码）。批次 Y1 修复：本模块此前完全缺失翻译层，
// 事件不存在/非法参数等一律 500。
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
	case errors.Is(err, domain.ErrInvalidArgument),
		errors.Is(err, domain.ErrInvalidSeverity),
		errors.Is(err, domain.ErrInvalidObjectType):
		return apperr.New(apperr.CodeInvalidArgument, err.Error())
	}
	return err
}
