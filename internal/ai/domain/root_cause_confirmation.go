package domain

import (
	"context"
	"errors"
	"strings"
	"time"
)

// ai 域此前无通用错误哨兵；根因确认首批引入（域内自用，跨域错误仍走 apperr 映射）。
var (
	ErrNotFound      = errors.New("record not found")
	ErrAlreadyExists = errors.New("record already exists")
)

// RootCauseConfirmationStatus 人工确认生命周期：active 有效 / revoked 已撤销。
const (
	RCConfirmationActive  = "active"
	RCConfirmationRevoked = "revoked"
)

// RootCauseConfirmation 根因人工确认（批次 W10c，P0-3 遗留）。
// 告警维度：一次确认代表"某人认定该告警的根因为快照内容"；
// 快照语义——确认后告警再分析产出新诊断不回写本记录，confirmed 分类状态机语义不受影响。
type RootCauseConfirmation struct {
	ConfirmationID     string    `json:"confirmation_id"`
	AlertID            string    `json:"alert_id"`
	RootCauseCode      string    `json:"root_cause_code"`
	RootCauseStatement string    `json:"root_cause_statement"`
	EvidenceRefs       []string  `json:"evidence_refs"`
	Note               string    `json:"note"`
	Status             string    `json:"status"`
	ConfirmedBy        string    `json:"confirmed_by"`
	ConfirmedByName    string    `json:"confirmed_by_name"`
	ConfirmedAt        time.Time `json:"confirmed_at"`
	RevokedBy          string    `json:"revoked_by,omitempty"`
	RevokedAt          *time.Time `json:"revoked_at,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// Validate 不变量：告警与根因快照必备；code/statement 至少其一非空（undetermined 也可确认——
// "人工确认根因未定"本身是有效治理结论）。
func (c *RootCauseConfirmation) Validate() error {
	if strings.TrimSpace(c.AlertID) == "" {
		return errRCValidation("alert_id is required")
	}
	if strings.TrimSpace(c.RootCauseCode) == "" && strings.TrimSpace(c.RootCauseStatement) == "" {
		return errRCValidation("root cause snapshot is required")
	}
	if strings.TrimSpace(c.ConfirmedBy) == "" {
		return errRCValidation("confirmed_by is required")
	}
	return nil
}

type rcValidationError string

func (e rcValidationError) Error() string { return string(e) }
func errRCValidation(msg string) error    { return rcValidationError(msg) }

// RootCauseConfirmationRepository 持久化端口。
type RootCauseConfirmationRepository interface {
	Create(ctx context.Context, c *RootCauseConfirmation) error
	ListByAlert(ctx context.Context, alertID string, includeRevoked bool) ([]RootCauseConfirmation, error)
	GetByID(ctx context.Context, confirmationID string) (*RootCauseConfirmation, error)
	Revoke(ctx context.Context, confirmationID, revokedBy string, at time.Time) error
}
