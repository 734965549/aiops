package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/alert/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

const maxCommentLen = 2000
const maxSilenceDuration = 30 * 24 * time.Hour

// 详情时间线读取上限：高频重复触发告警可能累计上万条 updated 事件，
// 全量返回会拖慢接口并导致前端一次性渲染上万条时间线卡死。
const (
	defaultDetailEventLimit = 200
	maxDetailEventLimit     = 1000
)

// AlertListQuery 告警列表查询。
type AlertListQuery struct {
	Page           int
	PageSize       int
	Status         string
	Severity       string
	Source         string
	SourceID       string
	BusinessLine   string
	Environment    string
	ApplicationID  string
	ResourceID     string
	AssigneeUserID string
	Keyword        string
	ActiveOnly     bool
	From           int64
	To             int64
	// ActorUserID 操作者用户 ID（批次 2 数据范围过滤）；
	// 空值时不做数据范围收窄（内部调用方无用户语义的既有行为不变）。
	ActorUserID string
}

// Actor 用户操作者信息。
type Actor struct {
	UserID      string
	DisplayName string
}

// AlertService 告警查询与人工处理状态流转（ops/alert-contract.md §1、§8）。
//
// 覆盖：列表/详情/时间线、认领/转派/开始处理/恢复/关闭/静默/取消静默/备注；
// 每次动作写入 AlertEvent，AuditRecorder 预留审计写入点（§9.4）。
type AlertService struct {
	alerts        domain.AlertRepository
	events        domain.AlertEventRepository
	silences      domain.AlertSilenceRepository
	audit         AuditRecorder
	recoveryHooks []AlertRecoveryHook
	// candidates 是 T1/T2 候选归属读时派生端口（adr-cmdb-trust-provenance 决策 3），可选。
	candidates AssetCandidateAttributor
	ownerTeamScope OwnerTeamScopeResolver
}

// SetCandidateAttributor 注入候选归属派生端口；nil 表示关闭（详情不含候选归属）。
func (s *AlertService) SetCandidateAttributor(attributor AssetCandidateAttributor) {
	s.candidates = attributor
}

// AddRecoveryHook 注册手动恢复补记钩子；钩子必须只入队，不执行慢采集。
func (s *AlertService) AddRecoveryHook(hook AlertRecoveryHook) {
	if hook != nil {
		s.recoveryHooks = append(s.recoveryHooks, hook)
	}
}

// SetOwnerTeamScopeResolver 注入数据范围解析端口（批次 2）。
// 未注入时列表不做 owner_team 过滤，保持接入前行为。
func (s *AlertService) SetOwnerTeamScopeResolver(resolver OwnerTeamScopeResolver) {
	s.ownerTeamScope = resolver
}

// NewAlertService 构造告警服务；audit 为 nil 时使用 NoopAuditRecorder。
func NewAlertService(
	alerts domain.AlertRepository,
	events domain.AlertEventRepository,
	silences domain.AlertSilenceRepository,
	audit AuditRecorder,
) *AlertService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	return &AlertService{alerts: alerts, events: events, silences: silences, audit: audit}
}

// List 分页查询告警列表。
func (s *AlertService) List(ctx context.Context, q AlertListQuery) ([]AlertDTO, int64, error) {
	if s == nil || s.alerts == nil {
		return nil, 0, apperr.New(apperr.CodeUnavailable, "alert service is not enabled")
	}
	filter, err := buildAlertFilter(q)
	if err != nil {
		return nil, 0, err
	}
	// 批次 2 数据范围过滤：非 all 用户按归属账号 owner_team 收窄；
	// 仅非 team 范围（teams 空）时严格语义返回空集，不查询库。
	if s.ownerTeamScope != nil && strings.TrimSpace(q.ActorUserID) != "" {
		teams, hasAll, scopeErr := s.ownerTeamScope.ResolveAccessibleOwnerTeams(ctx, strings.TrimSpace(q.ActorUserID))
		if scopeErr != nil {
			return nil, 0, wrapAlertOpError(scopeErr, "resolve data scope failed")
		}
		if !hasAll {
			if len(teams) == 0 {
				return []AlertDTO{}, 0, nil
			}
			filter.OwnerTeams = teams
		}
	}
	rows, err := s.alerts.List(ctx, filter)
	if err != nil {
		return nil, 0, wrapAlertOpError(err, "list alerts failed")
	}
	total, err := s.alerts.Count(ctx, filter)
	if err != nil {
		return nil, 0, wrapAlertOpError(err, "count alerts failed")
	}
	out := make([]AlertDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, ToAlertDTO(row))
	}
	return out, total, nil
}

// GetDetail 返回告警详情、时间线（升序）及 related 占位对象；时间线默认返回最近 200 条。
// 批次 Z4a 对象级收窄：actorUserID 非空且装配了数据范围端口时，team 范围用户
// 只能读取归属账号 owner_team 在允许集合内的告警——派生链与列表过滤完全同构
// （labels.account_id 直连 + resource_id 兜底），范围外拒绝 403 PERMISSION_DENIED
// 不返回任何告警字段；无归属载体的告警对非 all 用户同样不可见（fail-closed 严格语义）。
func (s *AlertService) GetDetail(ctx context.Context, alertID, actorUserID string) (*AlertDetailDTO, error) {
	return s.GetDetailWithEventLimit(ctx, alertID, actorUserID, 0)
}

// GetDetailWithEventLimit 同 GetDetail，eventLimit<=0 使用默认 200 条，超过上限按 1000 截断。
func (s *AlertService) GetDetailWithEventLimit(ctx context.Context, alertID, actorUserID string, eventLimit int) (*AlertDetailDTO, error) {
	if s == nil || s.alerts == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "alert service is not enabled")
	}
	alertID = strings.TrimSpace(alertID)
	alert, err := s.alerts.GetByID(ctx, alertID)
	if err != nil {
		return nil, wrapAlertOpError(err, "load alert failed")
	}
	// 语义分离与证据详情先例一致：不存在 404 先于范围拒绝 403（§8.2 契约登记）。
	if err := s.checkDetailScope(ctx, alertID, actorUserID); err != nil {
		return nil, err
	}
	limit := eventLimit
	if limit <= 0 {
		limit = defaultDetailEventLimit
	}
	if limit > maxDetailEventLimit {
		limit = maxDetailEventLimit
	}
	eventDTOs := []AlertEventDTO{}
	var eventsTotal int64
	if s.events != nil {
		total, err := s.events.CountByAlertID(ctx, alert.ID)
		if err != nil {
			return nil, wrapAlertOpError(err, "count alert events failed")
		}
		eventsTotal = total
		events, err := s.events.ListRecentByAlertID(ctx, alert.ID, limit)
		if err != nil {
			return nil, wrapAlertOpError(err, "list alert events failed")
		}
		eventDTOs = make([]AlertEventDTO, 0, len(events))
		for _, e := range events {
			eventDTOs = append(eventDTOs, ToAlertEventDTO(e))
		}
	}
	related := map[string]any{}
	// 决策 3：权威归属缺失但存在 T1/T2 边唯一指向时，详情展示"候选归属/待确认"；
	// 读时派生不落库，绝不写入告警权威 application_id。
	if candidate := s.deriveCandidateAttribution(ctx, alert); candidate != nil {
		related["candidate_application"] = map[string]any{
			"application_id":   candidate.ApplicationID,
			"application_name": candidate.ApplicationName,
			"trust_level":      candidate.TrustLevel,
			"unverified":       true,
		}
	}
	return &AlertDetailDTO{
		Alert:           ToAlertDTO(*alert),
		Events:          eventDTOs,
		EventsTotal:     eventsTotal,
		EventsTruncated: eventsTotal > int64(len(eventDTOs)),
		EventLimit:      limit,
		Related:         related,
	}, nil
}

// checkDetailScope 详情对象级数据范围判定：与列表过滤共用 owner_team 派生链。
// 无端口或无操作者时保持接入前行为（平台内部调用/未装配场景）；端口错误 fail-closed 不放行。
func (s *AlertService) checkDetailScope(ctx context.Context, alertID, actorUserID string) error {
	if s.ownerTeamScope == nil || strings.TrimSpace(actorUserID) == "" {
		return nil
	}
	teams, hasAll, err := s.ownerTeamScope.ResolveAccessibleOwnerTeams(ctx, strings.TrimSpace(actorUserID))
	if err != nil {
		return wrapAlertOpError(err, "resolve data scope failed")
	}
	if hasAll {
		return nil
	}
	if len(teams) == 0 {
		// 仅非 team 范围（department/region/tag/custom）用户：v1 无 team 约束载体，严格语义拒绝。
		return apperr.New(apperr.CodePermissionDenied, "alert is outside your data scope")
	}
	visible, err := s.alerts.VisibleInOwnerTeams(ctx, alertID, teams)
	if err != nil {
		return wrapAlertOpError(err, "check alert data scope failed")
	}
	if !visible {
		return apperr.New(apperr.CodePermissionDenied, "alert is outside your data scope")
	}
	return nil
}

// deriveCandidateAttribution 读时派生候选归属：仅当告警挂了资源但权威应用缺失
// （空或 cloud-* 账号容器）时才存在候选语义；失败静默降级为无候选，绝不影响详情主链路。
func (s *AlertService) deriveCandidateAttribution(ctx context.Context, alert *domain.Alert) *AssetCandidateAttribution {
	if s == nil || s.candidates == nil || alert == nil {
		return nil
	}
	if alert.ResourceID == "" {
		return nil
	}
	if appID := strings.TrimSpace(alert.ApplicationID); appID != "" && !strings.HasPrefix(appID, "cloud-") {
		return nil
	}
	candidate, err := s.candidates.ResolveCandidateApplication(ctx, alert.ResourceID)
	if err != nil || candidate == nil || candidate.ApplicationID == "" {
		return nil
	}
	return candidate
}

// Acknowledge 认领告警：new → acknowledged。
func (s *AlertService) Acknowledge(ctx context.Context, alertID string, actor Actor, message string) (*AlertDTO, error) {
	alert, err := s.getMutableAlert(ctx, alertID, actor.UserID)
	if err != nil {
		return nil, err
	}
	if !domain.CanAcknowledge(alert.Status) {
		return nil, apperr.Newf(apperr.CodeInvalidArgument, "alert status cannot transition from %s to acknowledged", alert.Status)
	}
	now := time.Now()
	alert.Status = domain.StatusAcknowledged
	alert.AcknowledgedAt = &now
	alert.AssigneeUserID = strings.TrimSpace(actor.UserID)
	if err := s.alerts.Update(ctx, alert); err != nil {
		return nil, wrapAlertOpError(err, "update alert failed")
	}
	msg := strings.TrimSpace(message)
	if msg == "" {
		msg = "告警已认领"
	}
	if err := s.recordEvent(ctx, alert.ID, domain.EventAcknowledged, domain.ActorUser, actor.UserID, actor.DisplayName, msg, nil); err != nil {
		return nil, err
	}
	s.recordAudit(ctx, alert.ID, actor.UserID, AuditAcknowledge, map[string]any{"message": msg})
	out := ToAlertDTO(*alert)
	return &out, nil
}

// Assign 转派处理人，非 closed 状态均可转派。
func (s *AlertService) Assign(ctx context.Context, alertID string, actor Actor, assigneeUserID, message string) (*AlertDTO, error) {
	alert, err := s.getMutableAlert(ctx, alertID, actor.UserID)
	if err != nil {
		return nil, err
	}
	if !domain.CanAssign(alert.Status) {
		return nil, apperr.Newf(apperr.CodeInvalidArgument, "alert status cannot assign from %s", alert.Status)
	}
	assigneeUserID = strings.TrimSpace(assigneeUserID)
	if assigneeUserID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "assignee_user_id is required")
	}
	alert.AssigneeUserID = assigneeUserID
	if err := s.alerts.Update(ctx, alert); err != nil {
		return nil, wrapAlertOpError(err, "update alert assignment failed")
	}
	msg := strings.TrimSpace(message)
	if msg == "" {
		msg = "告警已转派"
	}
	payload := map[string]any{"assignee_user_id": assigneeUserID}
	if err := s.recordEvent(ctx, alert.ID, domain.EventAssigned, domain.ActorUser, actor.UserID, actor.DisplayName, msg, payload); err != nil {
		return nil, err
	}
	s.recordAudit(ctx, alert.ID, actor.UserID, AuditAssign, payload)
	out := ToAlertDTO(*alert)
	return &out, nil
}

// StartProcessing 开始处理：acknowledged → processing。
func (s *AlertService) StartProcessing(ctx context.Context, alertID string, actor Actor) (*AlertDTO, error) {
	alert, err := s.getMutableAlert(ctx, alertID, actor.UserID)
	if err != nil {
		return nil, err
	}
	if !domain.CanStartProcessing(alert.Status) {
		return nil, apperr.Newf(apperr.CodeInvalidArgument, "alert status cannot transition from %s to processing", alert.Status)
	}
	alert.Status = domain.StatusProcessing
	if err := s.alerts.Update(ctx, alert); err != nil {
		return nil, wrapAlertOpError(err, "update alert status failed")
	}
	if err := s.recordEvent(ctx, alert.ID, domain.EventProcessingStarted, domain.ActorUser, actor.UserID, actor.DisplayName, "开始处理告警", nil); err != nil {
		return nil, err
	}
	s.recordAudit(ctx, alert.ID, actor.UserID, AuditStartProcessing, nil)
	out := ToAlertDTO(*alert)
	return &out, nil
}

// Recover 手动标记恢复 → recovered。
func (s *AlertService) Recover(ctx context.Context, alertID string, actor Actor, message string) (*AlertDTO, error) {
	alert, err := s.getMutableAlert(ctx, alertID, actor.UserID)
	if err != nil {
		return nil, err
	}
	if !domain.CanRecover(alert.Status) {
		return nil, apperr.Newf(apperr.CodeInvalidArgument, "alert status cannot transition from %s to recovered", alert.Status)
	}
	now := time.Now()
	alert.Status = domain.StatusRecovered
	alert.RecoveredAt = &now
	if err := s.alerts.Update(ctx, alert); err != nil {
		return nil, wrapAlertOpError(err, "update alert status failed")
	}
	msg := strings.TrimSpace(message)
	if msg == "" {
		msg = "告警已恢复"
	}
	if err := s.recordEvent(ctx, alert.ID, domain.EventRecovered, domain.ActorUser, actor.UserID, actor.DisplayName, msg, nil); err != nil {
		return nil, err
	}
	s.recordAudit(ctx, alert.ID, actor.UserID, AuditRecover, map[string]any{"message": msg})
	notifyAlertRecoveryHooks(ctx, s.recoveryHooks, alert)
	out := ToAlertDTO(*alert)
	return &out, nil
}

// Close 关闭告警 → closed（最终态）。
func (s *AlertService) Close(ctx context.Context, alertID string, actor Actor, resolution string) (*AlertDTO, error) {
	alert, err := s.getMutableAlert(ctx, alertID, actor.UserID)
	if err != nil {
		return nil, err
	}
	if !domain.CanClose(alert.Status) {
		return nil, apperr.Newf(apperr.CodeInvalidArgument, "alert status cannot transition from %s to closed", alert.Status)
	}
	resolution = strings.TrimSpace(resolution)
	if resolution == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "resolution is required")
	}
	now := time.Now()
	alert.Status = domain.StatusClosed
	alert.ClosedAt = &now
	if err := s.alerts.Update(ctx, alert); err != nil {
		return nil, wrapAlertOpError(err, "update alert status failed")
	}
	payload := map[string]any{"resolution": resolution}
	if err := s.recordEvent(ctx, alert.ID, domain.EventClosed, domain.ActorUser, actor.UserID, actor.DisplayName, resolution, payload); err != nil {
		return nil, err
	}
	s.recordAudit(ctx, alert.ID, actor.UserID, AuditClose, payload)
	out := ToAlertDTO(*alert)
	return &out, nil
}

// Silence 静默告警并写入 alert_silence 记录；duration_s 最大 30 天。
func (s *AlertService) Silence(ctx context.Context, alertID string, actor Actor, reason string, durationS int64) (*AlertDTO, error) {
	alert, err := s.getMutableAlert(ctx, alertID, actor.UserID)
	if err != nil {
		return nil, err
	}
	if !domain.CanSilence(alert.Status) {
		return nil, apperr.Newf(apperr.CodeInvalidArgument, "alert status cannot transition from %s to silenced", alert.Status)
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "reason is required")
	}
	if durationS <= 0 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "duration_s must be greater than 0")
	}
	duration := time.Duration(durationS) * time.Second
	if duration > maxSilenceDuration {
		return nil, apperr.New(apperr.CodeInvalidArgument, "duration_s exceeds maximum 30d")
	}
	now := time.Now()
	endsAt := now.Add(duration)
	alert.Status = domain.StatusSilenced
	alert.SilencedUntil = &endsAt
	if err := s.alerts.Update(ctx, alert); err != nil {
		return nil, wrapAlertOpError(err, "update alert status failed")
	}
	if s.silences != nil {
		silence := &domain.AlertSilence{
			ID:        newEventID(),
			AlertID:   alert.ID,
			Reason:    reason,
			StartsAt:  now,
			EndsAt:    endsAt,
			CreatedBy: actor.UserID,
		}
		if err := s.silences.Create(ctx, silence); err != nil {
			return nil, wrapAlertOpError(err, "create alert silence failed")
		}
	}
	payload := map[string]any{"reason": reason, "duration_s": durationS, "ends_at": endsAt.Unix()}
	if err := s.recordEvent(ctx, alert.ID, domain.EventSilenced, domain.ActorUser, actor.UserID, actor.DisplayName, reason, payload); err != nil {
		return nil, err
	}
	s.recordAudit(ctx, alert.ID, actor.UserID, AuditSilence, payload)
	out := ToAlertDTO(*alert)
	return &out, nil
}

// Unsilence 取消静默：silenced → new。
func (s *AlertService) Unsilence(ctx context.Context, alertID string, actor Actor) (*AlertDTO, error) {
	alert, err := s.getMutableAlert(ctx, alertID, actor.UserID)
	if err != nil {
		return nil, err
	}
	if !domain.CanUnsilence(alert.Status) {
		return nil, apperr.Newf(apperr.CodeInvalidArgument, "alert status cannot transition from %s to new", alert.Status)
	}
	alert.Status = domain.StatusNew
	alert.SilencedUntil = nil
	if err := s.alerts.Update(ctx, alert); err != nil {
		return nil, wrapAlertOpError(err, "update alert status failed")
	}
	if err := s.recordEvent(ctx, alert.ID, domain.EventUnsilenced, domain.ActorUser, actor.UserID, actor.DisplayName, "取消静默", nil); err != nil {
		return nil, err
	}
	s.recordAudit(ctx, alert.ID, actor.UserID, AuditUnsilence, nil)
	out := ToAlertDTO(*alert)
	return &out, nil
}

// Comment 添加备注，写入 commented 事件（§8.10）。
func (s *AlertService) Comment(ctx context.Context, alertID string, actor Actor, message string) (*AlertEventDTO, error) {
	if s == nil || s.events == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "alert event service is not enabled")
	}
	alert, err := s.getMutableAlert(ctx, alertID, actor.UserID)
	if err != nil {
		return nil, err
	}
	if !domain.CanComment(alert.Status) {
		return nil, apperr.Newf(apperr.CodeInvalidArgument, "alert status %s cannot accept comments", alert.Status)
	}
	message = limitString(strings.TrimSpace(message), maxCommentLen)
	if message == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "message is required")
	}
	if err := s.recordEvent(ctx, alert.ID, domain.EventCommented, domain.ActorUser, actor.UserID, actor.DisplayName, message, nil); err != nil {
		return nil, err
	}
	s.recordAudit(ctx, alert.ID, actor.UserID, AuditComment, map[string]any{"message": message})
	events, err := s.events.ListRecentByAlertID(ctx, alert.ID, 1)
	if err != nil {
		return nil, wrapAlertOpError(err, "list alert events failed")
	}
	if len(events) == 0 {
		return nil, apperr.New(apperr.CodeInternal, "comment event not found")
	}
	last := events[len(events)-1]
	dto := ToAlertEventDTO(last)
	return &dto, nil
}

// AIAnalysisInput AI 分析入口参数（§9.2）；alert_id 由路径提供。
type AIAnalysisInput struct {
	TimeRange      string
	IncludeLogs    bool
	IncludeMetrics bool
	IncludeChanges bool
}

// RecordExecutionTimelineEvent 供 Execution 模块回写告警时间线（ops/execution-contract.md §7）。
func (s *AlertService) RecordExecutionTimelineEvent(ctx context.Context, alertID string, eventType domain.AlertEventType, actor Actor, message string, payload map[string]any) error {
	if s == nil || s.events == nil {
		return apperr.New(apperr.CodeUnavailable, "alert event service is not enabled")
	}
	if !eventType.IsValid() {
		return apperr.New(apperr.CodeInvalidArgument, "invalid alert event type")
	}
	alert, err := s.alerts.GetByID(ctx, strings.TrimSpace(alertID))
	if err != nil {
		return wrapAlertOpError(err, "load alert failed")
	}
	if err := s.recordEvent(ctx, alert.ID, eventType, domain.ActorUser, actor.UserID, actor.DisplayName, message, payload); err != nil {
		return err
	}
	return nil
}

// RequestAIAnalysis 记录 AI 分析入口动作，写入 ai_analysis_requested 事件（§9.2）。
// 实际分析由前端再调 AI 模块 POST /api/ai/analyze-alert；closed 告警不可发起。
func (s *AlertService) RequestAIAnalysis(ctx context.Context, alertID string, actor Actor, in AIAnalysisInput) (*AlertEventDTO, error) {
	if s == nil || s.events == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "alert event service is not enabled")
	}
	alert, err := s.getMutableAlert(ctx, alertID, actor.UserID)
	if err != nil {
		return nil, err
	}
	if !domain.CanRequestAIAnalysis(alert.Status) {
		return nil, apperr.Newf(apperr.CodeInvalidArgument, "alert status %s cannot request ai analysis", alert.Status)
	}
	timeRange := strings.TrimSpace(in.TimeRange)
	if timeRange == "" {
		timeRange = "30m"
	}
	payload := map[string]any{
		"time_range":      timeRange,
		"include_logs":    in.IncludeLogs,
		"include_metrics": in.IncludeMetrics,
		"include_changes": in.IncludeChanges,
	}
	msg := "发起 AI 分析"
	if err := s.recordEvent(ctx, alert.ID, domain.EventAIAnalysisRequested, domain.ActorUser, actor.UserID, actor.DisplayName, msg, payload); err != nil {
		return nil, err
	}
	s.recordAudit(ctx, alert.ID, actor.UserID, AuditAIAnalysis, payload)
	events, err := s.events.ListRecentByAlertID(ctx, alert.ID, 1)
	if err != nil {
		return nil, wrapAlertOpError(err, "list alert events failed")
	}
	if len(events) == 0 {
		return nil, apperr.New(apperr.CodeInternal, "ai analysis event not found")
	}
	last := events[len(events)-1]
	dto := ToAlertEventDTO(last)
	return &dto, nil
}

// getMutableAlert 装载待变更告警并做写动作对象级数据范围判定（批次 G2）：
// 与详情同一 owner_team 派生链；存在性先行（404 先于 403）。
// 无端口/无操作者保持接入前行为（平台内部调用与未装配场景，同 checkDetailScope 口径）。
func (s *AlertService) getMutableAlert(ctx context.Context, alertID, actorUserID string) (*domain.Alert, error) {
	if s == nil || s.alerts == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "alert service is not enabled")
	}
	alert, err := s.alerts.GetByID(ctx, strings.TrimSpace(alertID))
	if err != nil {
		return nil, wrapAlertOpError(err, "load alert failed")
	}
	if err := s.checkDetailScope(ctx, alertID, actorUserID); err != nil {
		return nil, err
	}
	return alert, nil
}

func buildAlertFilter(q AlertListQuery) (domain.AlertFilter, error) {
	statuses, err := parseStatusFilter(q.Status)
	if err != nil {
		return domain.AlertFilter{}, err
	}
	severities, err := parseSeverityFilter(q.Severity)
	if err != nil {
		return domain.AlertFilter{}, err
	}
	filter := domain.AlertFilter{
		Source:         strings.TrimSpace(q.Source),
		SourceID:       strings.TrimSpace(q.SourceID),
		BusinessLine:   strings.TrimSpace(q.BusinessLine),
		Environment:    strings.TrimSpace(q.Environment),
		ApplicationID:  strings.TrimSpace(q.ApplicationID),
		ResourceID:     strings.TrimSpace(q.ResourceID),
		AssigneeUserID: strings.TrimSpace(q.AssigneeUserID),
		Keyword:        strings.TrimSpace(q.Keyword),
		ActiveOnly:     q.ActiveOnly,
		Statuses:       statuses,
		Severities:     severities,
		Limit:          q.PageSize,
		Offset:         (q.Page - 1) * q.PageSize,
	}
	if q.From > 0 {
		t := time.Unix(q.From, 0)
		filter.FromFirstSeen = &t
	}
	if q.To > 0 {
		t := time.Unix(q.To, 0)
		filter.ToFirstSeen = &t
	}
	return filter, nil
}

// parseStatusFilter 解析列表 status 过滤；支持逗号分隔，大小写不敏感。
func parseStatusFilter(raw string) ([]domain.AlertStatus, error) {
	parts := splitCSV(raw)
	if len(parts) == 0 {
		return nil, nil
	}
	out := make([]domain.AlertStatus, 0, len(parts))
	for _, p := range parts {
		st := domain.AlertStatus(strings.ToLower(p))
		if !st.IsValid() {
			return nil, apperr.Newf(apperr.CodeInvalidArgument, "invalid status filter: %s", p)
		}
		out = append(out, st)
	}
	return out, nil
}

// parseSeverityFilter 解析列表 severity 过滤；P1 等展示值会先转小写再校验。
func parseSeverityFilter(raw string) ([]domain.AlertSeverity, error) {
	parts := splitCSV(raw)
	if len(parts) == 0 {
		return nil, nil
	}
	out := make([]domain.AlertSeverity, 0, len(parts))
	for _, p := range parts {
		sev := domain.AlertSeverity(strings.ToLower(p))
		if !sev.IsValid() {
			return nil, apperr.Newf(apperr.CodeInvalidArgument, "invalid severity filter: %s", p)
		}
		out = append(out, sev)
	}
	return out, nil
}

func splitCSV(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
