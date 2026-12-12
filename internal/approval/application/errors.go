package application

import (
	"errors"

	"github.com/734965549/aiops/internal/approval/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// mapError 将 approval domain 哨兵错误翻译为平台错误码（ticket 批次 X8 同一惯例：
// 已类型化错误与未识别错误原样透传——透传错误由 httpx 归 INTERNAL 并记日志，
// 不被二次包装掩盖原码）。批次 Y1 修复：本模块此前完全缺失翻译层，
// 审批单不存在一律 500。ErrNotCurrentApprover 对齐 Decide 既有显式包装
// （PERMISSION_DENIED——审批人身份不符是权限语义而非状态语义）。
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
	case errors.Is(err, domain.ErrInvalidTransition),
		errors.Is(err, domain.ErrAlreadyDecided):
		return apperr.New(apperr.CodeFailedPrecondition, err.Error())
	case errors.Is(err, domain.ErrNotCurrentApprover):
		return apperr.New(apperr.CodePermissionDenied, err.Error())
	case errors.Is(err, domain.ErrInvalidObjectType):
		return apperr.New(apperr.CodeInvalidArgument, err.Error())
	}
	return err
}
