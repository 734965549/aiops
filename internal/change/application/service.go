// Package application 变更与发布管理用例编排（批次 W4b/c/d）。
//
// 与审批引擎的衔接：draft 提交审批后进入 pending_approval；
// 审批终态经 DecisionListener 回推——approved 推进 approved、rejected/cancelled 打回 draft。
// 审批引擎不反向依赖变更模块（平台级共享语义不被单对象污染）。
package application

import (
	"context"
	"strings"
	"time"

	approvalapp "github.com/734965549/aiops/internal/approval/application"
	approvaldomain "github.com/734965549/aiops/internal/approval/domain"
	"github.com/734965549/aiops/internal/change/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
)

// Actor 操作者。
type Actor struct {
	UserID      string
	DisplayName string
}

// Repository 变更持久化端口。
type Repository interface {
	Create(ctx context.Context, c *domain.Change) error
	Update(ctx context.Context, c *domain.Change) error
	GetByID(ctx context.Context, changeID string) (*domain.Change, error)
	List(ctx context.Context, filter Filter) ([]domain.Change, error)
	Count(ctx context.Context, filter Filter) (int64, error)
	AddEvent(ctx context.Context, e *domain.Event) error
	ListEvents(ctx context.Context, changeID string) ([]domain.Event, error)
}

// Filter 列表过滤。
type Filter struct {
	Status        string
	ChangeType    string
	RiskLevel     string
	ApplicationID string
	// ResourceID 按 resource_ids（逗号分隔业务 ID 列表）精确 token 匹配（步骤 13，AI 变更证据）。
	ResourceID string
	OwnerID    string
	Keyword    string
	// BusinessLine/Environment/Cluster 全局维度过滤（adr-global-context-switcher）：
	// 精确匹配快照字段；哨兵值 'unknown' 与其他值同等参与匹配。
	BusinessLine string
	Environment  string
	Cluster      string
	Offset       int
	Limit        int
	// ActiveFrom/ActiveTo 活动重叠窗口（批次 J5b，AI changes.list）：
	// created_at/scheduled_at/finished_at 任一落入 [ActiveFrom, ActiveTo] 即命中。
	// 两者同时为零值时不启用；仅一端为零值时按开区间处理（见持久化实现）。
	ActiveFrom time.Time
	ActiveTo   time.Time
}

// AuditEntry 审计端口。
type AuditEntry struct {
	Action   string
	ObjectID string
	Actor    Actor
	Payload  map[string]any
}

// AuditRecorder 审计记录端口。
type AuditRecorder interface {
	Record(ctx context.Context, entry AuditEntry)
}

// ApprovalSubmitter 审批引擎提交端口（approval application service 适配）。
type ApprovalSubmitter interface {
	Submit(ctx context.Context, actor approvalapp.Actor, in approvalapp.SubmitInput) (*approvaldomain.Request, error)
}

// DimensionUnknown 是全局维度快照的哨兵值（adr-global-context-switcher 决策 1.2）：
// 无应用可解析或应用自身未登记该维度时写入，记录不因筛选静默消失、可被显式筛选，
// 且不以 '' 或真实环境值伪造归属。
const DimensionUnknown = "unknown"

// ApplicationDimensions 应用维度锚点快照。
type ApplicationDimensions struct {
	BusinessLine string
	Environment  string
	Cluster      string
}

// ApplicationDimensionResolver 应用维度解析端口（asset 上下文适配注入）：
// found=false 表示应用不存在/未登记；err 仅用于系统级失败。
type ApplicationDimensionResolver interface {
	ResolveDimensions(ctx context.Context, applicationID string) (dims ApplicationDimensions, found bool, err error)
}

type Service struct {
	repo        Repository
	audit       AuditRecorder
	approvals   ApprovalSubmitter
	stepRepo    StepRepository
	execCreator ExecutionTaskCreator
	riskStats   ChangeRiskStatsRepository
	alertRisk   AlertRiskPort
	dimResolver ApplicationDimensionResolver
	now         func() time.Time
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo, now: time.Now}
}

func (s *Service) SetAuditRecorder(recorder AuditRecorder) { s.audit = recorder }

// SetApplicationDimensionResolver 注入应用维度解析端口（adr-global-context-switcher）；
// 未注入时维度快照一律落 'unknown' 哨兵（降级安全且诚实）。
func (s *Service) SetApplicationDimensionResolver(resolver ApplicationDimensionResolver) {
	s.dimResolver = resolver
}

// snapshotDimensions 拷贝应用维度快照：应用可解析时取其值，空值归一为 'unknown'
// （存储维度值永不为空串——空串在任何筛选下都不可见，等于静默消失）；
// 应用不可解析/未注入端口时三维落 'unknown'；解析系统错误向上失败而非静默写 unknown（防腐蚀筛选语义）。
func (s *Service) snapshotDimensions(ctx context.Context, applicationID string) (ApplicationDimensions, error) {
	unknown := ApplicationDimensions{BusinessLine: DimensionUnknown, Environment: DimensionUnknown, Cluster: DimensionUnknown}
	if s.dimResolver == nil || strings.TrimSpace(applicationID) == "" {
		return unknown, nil
	}
	dims, found, err := s.dimResolver.ResolveDimensions(ctx, strings.TrimSpace(applicationID))
	if err != nil {
		return ApplicationDimensions{}, apperr.Wrap(err, apperr.CodeInternal, "resolve application dimensions failed")
	}
	if !found {
		return unknown, nil
	}
	if strings.TrimSpace(dims.BusinessLine) == "" {
		dims.BusinessLine = DimensionUnknown
	}
	if strings.TrimSpace(dims.Environment) == "" {
		dims.Environment = DimensionUnknown
	}
	if strings.TrimSpace(dims.Cluster) == "" {
		dims.Cluster = DimensionUnknown
	}
	return dims, nil
}

// SetApprovalSubmitter 注入审批引擎端口；同时调用方应把 s 注册为审批 listener。
func (s *Service) SetApprovalSubmitter(submitter ApprovalSubmitter) { s.approvals = submitter }

// ChangeInput 创建/编辑输入。
type ChangeInput struct {
	Title           string
	Description     string
	ChangeType      string
	RiskLevel       string
	ApplicationID   string
	ApplicationName string
	ResourceIDs     string
	Version         string
	ScheduledAt     *time.Time
	ReleasePlan     string
	RollbackPlan    string
	VerifyChecklist string
}

// Create 创建变更（draft）。
func (s *Service) Create(ctx context.Context, actor Actor, in ChangeInput) (*domain.Change, error) {
	changeType := domain.Type(strings.ToLower(strings.TrimSpace(in.ChangeType)))
	if changeType == "" {
		changeType = domain.TypeNormal
	}
	risk := strings.ToLower(strings.TrimSpace(in.RiskLevel))
	if risk == "" {
		risk = "medium"
	}
	c := &domain.Change{
		ChangeID:        "chg-" + uuid.NewString()[:8],
		Title:           strings.TrimSpace(in.Title),
		Description:     strings.TrimSpace(in.Description),
		ChangeType:      changeType,
		RiskLevel:       risk,
		Status:          domain.StatusDraft,
		ApplicationID:   strings.TrimSpace(in.ApplicationID),
		ApplicationName: strings.TrimSpace(in.ApplicationName),
		ResourceIDs:     strings.TrimSpace(in.ResourceIDs),
		Version:         strings.TrimSpace(in.Version),
		OwnerID:         actor.UserID,
		OwnerName:       actor.DisplayName,
		ScheduledAt:     in.ScheduledAt,
		ReleasePlan:     strings.TrimSpace(in.ReleasePlan),
		RollbackPlan:    strings.TrimSpace(in.RollbackPlan),
		VerifyChecklist: strings.TrimSpace(in.VerifyChecklist),
		CreatedAt:       s.now().UTC(),
		UpdatedAt:       s.now().UTC(),
	}
	if err := c.Validate(); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInvalidArgument, "invalid change")
	}
	dims, err := s.snapshotDimensions(ctx, c.ApplicationID)
	if err != nil {
		return nil, err
	}
	c.BusinessLine, c.Environment, c.Cluster = dims.BusinessLine, dims.Environment, dims.Cluster
	if err := s.repo.Create(ctx, c); err != nil {
		return nil, mapError(err)
	}
	s.addEvent(ctx, c.ChangeID, domain.EventCreated, actor, "")
	s.recordAudit(ctx, "create", c.ChangeID, actor, nil)
	return c, nil
}

// Update 编辑变更：仅 draft / pending_approval 打回后可编辑（审批中冻结内容防篡改）。
func (s *Service) Update(ctx context.Context, actor Actor, changeID string, in ChangeInput) (*domain.Change, error) {
	c, err := s.repo.GetByID(ctx, strings.TrimSpace(changeID))
	if err != nil {
		return nil, mapError(err)
	}
	if c.Status != domain.StatusDraft {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "only draft change can be edited")
	}
	if v := strings.TrimSpace(in.Title); v != "" {
		c.Title = v
	}
	c.Description = strings.TrimSpace(in.Description)
	if v := strings.ToLower(strings.TrimSpace(in.ChangeType)); v != "" {
		c.ChangeType = domain.Type(v)
	}
	if v := strings.ToLower(strings.TrimSpace(in.RiskLevel)); v != "" {
		c.RiskLevel = v
	}
	c.ApplicationID = strings.TrimSpace(in.ApplicationID)
	c.ApplicationName = strings.TrimSpace(in.ApplicationName)
	c.ResourceIDs = strings.TrimSpace(in.ResourceIDs)
	c.Version = strings.TrimSpace(in.Version)
	c.ReleasePlan = strings.TrimSpace(in.ReleasePlan)
	c.RollbackPlan = strings.TrimSpace(in.RollbackPlan)
	c.VerifyChecklist = strings.TrimSpace(in.VerifyChecklist)
	if in.ScheduledAt != nil {
		c.ScheduledAt = in.ScheduledAt
	}
	if err := c.Validate(); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInvalidArgument, "invalid change")
	}
	dims, err := s.snapshotDimensions(ctx, c.ApplicationID)
	if err != nil {
		return nil, err
	}
	c.BusinessLine, c.Environment, c.Cluster = dims.BusinessLine, dims.Environment, dims.Cluster
	c.UpdatedAt = s.now().UTC()
	if err := s.repo.Update(ctx, c); err != nil {
		return nil, mapError(err)
	}
	s.addEvent(ctx, c.ChangeID, domain.EventUpdated, actor, "")
	s.recordAudit(ctx, "update", c.ChangeID, actor, nil)
	return c, nil
}

// SubmitApproval 提交审批：draft -> pending_approval，经审批引擎建单。
// 幂等：审批引擎对同对象 pending 单去重（重复提交返回冲突）。
func (s *Service) SubmitApproval(ctx context.Context, actor Actor, changeID string, approverIDs []string) (*domain.Change, error) {
	if s.approvals == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "approval engine is not configured")
	}
	c, err := s.repo.GetByID(ctx, strings.TrimSpace(changeID))
	if err != nil {
		return nil, mapError(err)
	}
	if c.Status != domain.StatusDraft {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "only draft change can submit approval")
	}
	if strings.TrimSpace(c.ReleasePlan) == "" || strings.TrimSpace(c.RollbackPlan) == "" {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "release plan and rollback plan are required before approval")
	}
	req, err := s.approvals.Submit(ctx, approvalapp.Actor{UserID: actor.UserID, DisplayName: actor.DisplayName}, approvalapp.SubmitInput{
		ObjectType:  string(approvaldomain.ObjectChange),
		ObjectID:    c.ChangeID,
		Title:       "变更审批：" + c.Title,
		Reason:      c.Description,
		RiskLevel:   c.RiskLevel,
		ApproverIDs: approverIDs,
	})
	if err != nil {
		return nil, mapError(err)
	}
	c.ApprovalID = req.ApprovalID
	c.Status = domain.StatusPendingApproval
	c.UpdatedAt = s.now().UTC()
	if err := s.repo.Update(ctx, c); err != nil {
		return nil, mapError(err)
	}
	s.addEvent(ctx, c.ChangeID, domain.EventSubmitApproval, actor, "审批单 "+req.ApprovalID)
	s.recordAudit(ctx, "submit_approval", c.ChangeID, actor, map[string]any{"approval_id": req.ApprovalID})
	return c, nil
}

// OnApprovalDecided 实现审批引擎 DecisionListener：终态回推变更状态。
// approved -> approved；rejected/cancelled -> draft（打回可修改后重新提交）。
func (s *Service) OnApprovalDecided(ctx context.Context, req *approvaldomain.Request) error {
	if req.ObjectType != approvaldomain.ObjectChange {
		return nil
	}
	c, err := s.repo.GetByID(ctx, req.ObjectID)
	if err != nil {
		return mapError(err)
	}
	// 只回推仍处于 pending_approval 且审批单匹配的变更（防陈旧事件误推）。
	if c.Status != domain.StatusPendingApproval || c.ApprovalID != req.ApprovalID {
		return nil
	}
	actor := Actor{UserID: req.DecidedBy, DisplayName: req.DecidedBy}
	switch req.Status {
	case approvaldomain.StatusApproved:
		c.Status = domain.StatusApproved
		s.addEvent(ctx, c.ChangeID, domain.EventApproved, actor, req.DecisionComment)
	case approvaldomain.StatusRejected:
		c.Status = domain.StatusDraft
		s.addEvent(ctx, c.ChangeID, domain.EventApprovalRejected, actor, req.DecisionComment)
	case approvaldomain.StatusCancelled:
		c.Status = domain.StatusDraft
		s.addEvent(ctx, c.ChangeID, domain.EventApprovalCanceled, actor, "审批撤回")
	default:
		return nil
	}
	c.UpdatedAt = s.now().UTC()
	if err := s.repo.Update(ctx, c); err != nil {
		return mapError(err)
	}
	s.recordAudit(ctx, "approval_decided", c.ChangeID, actor, map[string]any{
		"approval_id": req.ApprovalID, "decision": string(req.Status),
	})
	return nil
}

// Transition 驱动发布生命周期流转（状态机校验 + 审计 + 事件）。
func (s *Service) Transition(ctx context.Context, actor Actor, changeID, target string, message string) (*domain.Change, error) {
	c, err := s.repo.GetByID(ctx, strings.TrimSpace(changeID))
	if err != nil {
		return nil, mapError(err)
	}
	to := domain.Status(strings.ToLower(strings.TrimSpace(target)))
	if !to.IsValid() {
		return nil, apperr.New(apperr.CodeInvalidArgument, "unknown change status")
	}
	// pending_approval 的状态推进只能由审批 listener 完成——防人工绕过审批。
	if c.Status == domain.StatusPendingApproval {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "pending approval change cannot transition manually")
	}
	if !domain.CanTransition(c.Status, to) {
		return nil, apperr.Wrap(domain.ErrInvalidTransition, apperr.CodeFailedPrecondition,
			"cannot transition from "+string(c.Status)+" to "+string(to))
	}
	if to == domain.StatusVerifying {
		if err := s.verifyStepsCompleted(ctx, c.ChangeID); err != nil {
			return nil, mapError(err)
		}
	}
	if to == domain.StatusDone || to == domain.StatusRolledBack {
		now := s.now().UTC()
		c.FinishedAt = &now
	}
	c.Status = to
	c.UpdatedAt = s.now().UTC()
	if err := s.repo.Update(ctx, c); err != nil {
		return nil, mapError(err)
	}
	if to == domain.StatusReleasing {
		s.activateInitialStep(ctx, actor, c.ChangeID)
	}
	eventType := transitionEventType(to)
	s.addEvent(ctx, c.ChangeID, eventType, actor, strings.TrimSpace(message))
	s.recordAudit(ctx, "transition", c.ChangeID, actor, map[string]any{"to": string(to)})
	return c, nil
}

func transitionEventType(to domain.Status) string {
	switch to {
	case domain.StatusScheduled:
		return domain.EventScheduled
	case domain.StatusReleasing:
		return domain.EventReleaseStarted
	case domain.StatusVerifying:
		return domain.EventVerifyStarted
	case domain.StatusDone:
		return domain.EventDone
	case domain.StatusRolledBack:
		return domain.EventRolledBack
	case domain.StatusCancelled:
		return domain.EventCancelled
	}
	return domain.EventUpdated
}

// RecordReport 写入变更报告（done/rolled_back 后补充，终态前均可完善）。
func (s *Service) RecordReport(ctx context.Context, actor Actor, changeID, report string) (*domain.Change, error) {
	c, err := s.repo.GetByID(ctx, strings.TrimSpace(changeID))
	if err != nil {
		return nil, mapError(err)
	}
	if c.Status != domain.StatusDone && c.Status != domain.StatusRolledBack {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "change report requires done or rolled_back status")
	}
	c.ChangeReport = strings.TrimSpace(report)
	c.UpdatedAt = s.now().UTC()
	if err := s.repo.Update(ctx, c); err != nil {
		return nil, mapError(err)
	}
	s.recordAudit(ctx, "record_report", c.ChangeID, actor, nil)
	return c, nil
}

func (s *Service) Get(ctx context.Context, changeID string) (*domain.Change, error) {
	c, err := s.repo.GetByID(ctx, strings.TrimSpace(changeID))
	if err != nil {
		return nil, mapError(err)
	}
	return c, nil
}

func (s *Service) List(ctx context.Context, filter Filter) ([]domain.Change, int64, error) {
	items, err := s.repo.List(ctx, filter)
	if err != nil {
		return nil, 0, mapError(err)
	}
	total, err := s.repo.Count(ctx, filter)
	if err != nil {
		return nil, 0, mapError(err)
	}
	return items, total, nil
}

func (s *Service) Events(ctx context.Context, changeID string) ([]domain.Event, error) {
	events, err := s.repo.ListEvents(ctx, strings.TrimSpace(changeID))
	if err != nil {
		return nil, mapError(err)
	}
	return events, nil
}

func (s *Service) addEvent(ctx context.Context, changeID, eventType string, actor Actor, message string) {
	_ = s.repo.AddEvent(ctx, &domain.Event{
		ChangeID: changeID, EventType: eventType,
		ActorID: actor.UserID, ActorName: actor.DisplayName,
		Message: message, CreatedAt: s.now().UTC(),
	})
}

func (s *Service) recordAudit(ctx context.Context, action, objectID string, actor Actor, payload map[string]any) {
	if s.audit == nil {
		return
	}
	s.audit.Record(ctx, AuditEntry{Action: action, ObjectID: objectID, Actor: actor, Payload: payload})
}
