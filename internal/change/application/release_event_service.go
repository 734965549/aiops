package application

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/734965549/aiops/internal/change/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

const (
	// ReleaseEventSyncSourceID 是发版事件采集租约/新鲜度的固定 source_id。
	ReleaseEventSyncSourceID = "cce_release_events"
	releaseCollectLeaseTTL   = 5 * time.Minute
	releaseStaleAfter        = 10 * time.Minute
	releaseAuditActionCreate = "create_release_event"
)

// ReleaseEventService 发版事件查询、手工补录与 CCE 采集编排。
type ReleaseEventService struct {
	repo         ReleaseEventRepository
	states       ReleaseWorkloadStateRepository
	leases       ReleaseSyncLeaseStore
	source       ReleaseEventSource
	registrar    WorkloadServiceRegistrar
	audit        AuditRecorder
	observer     *ReleaseObservationCollector
	observations ReleaseObservationRepository
	now          func() time.Time
	newID        func() string
	ownerID      string
	staleAfter   time.Duration
}

func NewReleaseEventService(repo ReleaseEventRepository) *ReleaseEventService {
	return &ReleaseEventService{
		repo: repo, now: time.Now, newID: uuid.NewString, staleAfter: releaseStaleAfter,
	}
}

func (s *ReleaseEventService) SetStateRepository(states ReleaseWorkloadStateRepository) {
	s.states = states
}

func (s *ReleaseEventService) SetLeaseStore(leases ReleaseSyncLeaseStore) {
	s.leases = leases
}

func (s *ReleaseEventService) SetSource(source ReleaseEventSource) {
	s.source = source
}

func (s *ReleaseEventService) SetWorkloadServiceRegistrar(registrar WorkloadServiceRegistrar) {
	s.registrar = registrar
}

func (s *ReleaseEventService) SetAuditRecorder(recorder AuditRecorder) {
	s.audit = recorder
}

func (s *ReleaseEventService) SetObservationCollector(collector *ReleaseObservationCollector) {
	s.observer = collector
}

func (s *ReleaseEventService) SetOwnerID(ownerID string) {
	s.ownerID = strings.TrimSpace(ownerID)
}

func (s *ReleaseEventService) SetStaleAfter(d time.Duration) {
	if d > 0 {
		s.staleAfter = d
	}
}

// ManualReleaseEventInput 手工补录输入（用于不在 CCE 上的服务）。
type ManualReleaseEventInput struct {
	ExternalID    string
	ApplicationID string
	ServiceName   string
	Environment   string
	ClusterID     string
	Namespace     string
	WorkloadKind  string
	WorkloadName  string
	ImagesBefore  []string
	ImagesAfter   []string
	Kind          string
	StartedAt     time.Time
	FinishedAt    *time.Time
	Status        string
	OperatorName  string
	CommitID      string
	ChangeURL     string
	ChangeID      string
}

func (s *ReleaseEventService) SetObservationRepository(repo ReleaseObservationRepository) {
	s.observations = repo
}

// GetReleaseObservation 查询单个发版事件的观测快照（工作负载/Pod 健康、事件、日志、镜像元数据）。
func (s *ReleaseEventService) GetReleaseObservation(ctx context.Context, eventID string) (*domain.ReleaseObservation, error) {
	if s == nil || s.observations == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "release observation is not enabled")
	}
	eventID = strings.TrimSpace(eventID)
	if eventID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "event_id is required")
	}
	obs, err := s.observations.GetByEventID(ctx, eventID)
	if err != nil {
		return nil, mapError(err)
	}
	return obs, nil
}

// ListReleaseObservations 按发版事件 ID 批量查询观测快照（AI 诊断证据补全用）。
func (s *ReleaseEventService) ListReleaseObservations(ctx context.Context, eventIDs []string) ([]domain.ReleaseObservation, error) {
	if s == nil || s.observations == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "release observation is not enabled")
	}
	ids := make([]string, 0, len(eventIDs))
	seen := map[string]bool{}
	for _, id := range eventIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		if len(ids) >= 200 {
			break
		}
	}
	if len(ids) == 0 {
		return []domain.ReleaseObservation{}, nil
	}
	rows, err := s.observations.ListByEventIDs(ctx, ids)
	if err != nil {
		return nil, mapError(err)
	}
	return rows, nil
}

// ListReleaseEvents 查询发版事件并附带采集数据新鲜度（stale 表示超过 10 分钟未成功更新或从未成功）。
func (s *ReleaseEventService) ListReleaseEvents(ctx context.Context, filter ReleaseEventFilter) (*ReleaseEventListResult, error) {
	if s == nil || s.repo == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "release event service is not enabled")
	}
	if err := validateReleaseEventFilter(filter); err != nil {
		return nil, err
	}
	items, total, err := s.repo.List(ctx, filter)
	if err != nil {
		return nil, mapError(err)
	}
	result := &ReleaseEventListResult{Items: items, Total: total, Stale: true}
	if s.leases != nil {
		freshness, freshErr := s.leases.Freshness(ctx, ReleaseEventSyncSourceID)
		if freshErr != nil {
			logger.From(ctx).Warn("release event freshness query failed", logger.Error(freshErr))
		} else if freshness != nil {
			result.LastSuccessAt = freshness.LastSuccessAt
			result.Stale = freshness.LastSuccessAt == nil || s.now().UTC().Sub(*freshness.LastSuccessAt) > s.staleAfter
		}
	}
	if result.Items == nil {
		result.Items = []domain.ReleaseEvent{}
	}
	return result, nil
}

// CreateManualReleaseEvent 手工补录发版事件；支持过去时间，写审计。
func (s *ReleaseEventService) CreateManualReleaseEvent(ctx context.Context, actor Actor, in ManualReleaseEventInput) (*domain.ReleaseEvent, error) {
	if s == nil || s.repo == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "release event service is not enabled")
	}
	now := s.now().UTC()
	kind := domain.ReleaseKind(strings.TrimSpace(in.Kind))
	if kind == "" {
		kind = domain.ReleaseKindRelease
	}
	status := domain.ReleaseStatus(strings.TrimSpace(in.Status))
	if status == "" {
		status = domain.ReleaseStatusSuccess
	}
	operator := strings.TrimSpace(in.OperatorName)
	if operator == "" {
		operator = strings.TrimSpace(actor.DisplayName)
	}
	if operator == "" {
		operator = strings.TrimSpace(actor.UserID)
	}
	externalID := strings.TrimSpace(in.ExternalID)
	if externalID == "" {
		externalID = "manual-" + s.newID()
	}
	event := &domain.ReleaseEvent{
		EventID:       "rel-" + s.newID(),
		SourceID:      domain.ReleaseEventSourceManual,
		ExternalID:    externalID,
		ApplicationID: strings.TrimSpace(in.ApplicationID),
		ServiceName:   strings.TrimSpace(in.ServiceName),
		Environment:   strings.TrimSpace(in.Environment),
		ClusterID:     strings.TrimSpace(in.ClusterID),
		Namespace:     strings.TrimSpace(in.Namespace),
		WorkloadKind:  strings.TrimSpace(in.WorkloadKind),
		WorkloadName:  strings.TrimSpace(in.WorkloadName),
		ImagesBefore:  nonNilImages(canonicalImages(in.ImagesBefore)),
		ImagesAfter:   nonNilImages(canonicalImages(in.ImagesAfter)),
		Kind:          kind,
		StartedAt:     in.StartedAt.UTC(),
		FinishedAt:    in.FinishedAt,
		Status:        status,
		OperatorName:  operator,
		CommitID:      strings.TrimSpace(in.CommitID),
		ChangeURL:     strings.TrimSpace(in.ChangeURL),
		ChangeID:      strings.TrimSpace(in.ChangeID),
		Origin:        domain.ReleaseOriginManual,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if err := event.Validate(); err != nil {
		return nil, apperr.New(apperr.CodeInvalidArgument, "invalid release event payload")
	}
	if err := validateReleaseEventFieldLengths(event); err != nil {
		return nil, err
	}
	if err := s.repo.CreateManual(ctx, event); err != nil {
		return nil, mapError(err)
	}
	s.recordAudit(ctx, actor, event.EventID, map[string]any{
		"event_id": event.EventID, "service_name": event.ServiceName, "environment": event.Environment,
		"kind": string(event.Kind), "status": string(event.Status), "origin": string(event.Origin),
		"started_at": event.StartedAt.Format(time.RFC3339),
	})
	return event, nil
}

// ReleaseCollectSummary 一轮 CCE 采集汇总。
type ReleaseCollectSummary struct {
	Targets            int
	Succeeded          int
	Failed             int
	Created            int
	StatusUpdated      int
	ServicesRegistered int
	Observations       int
	LeaseSkipped       bool
}

// CollectOnce 执行一轮 CCE 发版事件采集：租约 -> 列集群 -> 读快照 -> 检测 -> 幂等落库 -> 登记服务 -> 保存状态。
// 单集群失败只计数并保留旧状态/旧事件；全部目标成功才推进 last_success_at，否则保留上次成功时间并记录错误。
func (s *ReleaseEventService) CollectOnce(ctx context.Context) ReleaseCollectSummary {
	var summary ReleaseCollectSummary
	if s == nil || s.repo == nil || s.source == nil || s.states == nil || s.leases == nil || s.ownerID == "" {
		return summary
	}
	acquired, err := s.leases.Acquire(ctx, ReleaseEventSyncSourceID, s.ownerID, releaseCollectLeaseTTL)
	if err != nil {
		logger.From(ctx).Warn("release event lease acquire failed", logger.Error(err))
		return summary
	}
	if !acquired {
		summary.LeaseSkipped = true
		return summary
	}
	defer func() {
		if releaseErr := s.leases.Release(ctx, ReleaseEventSyncSourceID, s.ownerID); releaseErr != nil {
			logger.From(ctx).Warn("release event lease release failed", logger.Error(releaseErr))
		}
	}()
	targets, err := s.source.ListTargets(ctx)
	if err != nil {
		s.markResult(ctx, false, err.Error())
		logger.From(ctx).Warn("release event list targets failed", logger.Error(err))
		return summary
	}
	var failures []string
	for _, target := range targets {
		if ctx.Err() != nil {
			break
		}
		summary.Targets++
		snapshot, fetchErr := s.source.FetchSnapshot(ctx, target)
		if fetchErr != nil {
			summary.Failed++
			failures = append(failures, fmt.Sprintf("%s: %v", target.CloudClusterID, fetchErr))
			logger.From(ctx).Warn("release event fetch snapshot failed",
				logger.String("cluster_id", target.CloudClusterID), logger.Error(fetchErr))
			continue
		}
		prev, listErr := s.states.ListByCluster(ctx, target.AccountID, target.Region, target.CloudClusterID)
		if listErr != nil {
			summary.Failed++
			failures = append(failures, fmt.Sprintf("%s: state: %v", target.CloudClusterID, listErr))
			logger.From(ctx).Warn("release event load workload state failed",
				logger.String("cluster_id", target.CloudClusterID), logger.Error(listErr))
			continue
		}
		now := s.now().UTC()
		detection := DetectReleaseEvents(ReleaseDetectInput{
			Target: target, ObservedAt: now, Previous: prev, Snapshot: snapshot,
		})
		clusterFailed := false
		for i := range detection.Events {
			event := detection.Events[i]
			event.EventID = "rel-" + s.newID()
			event.CreatedAt = now
			event.UpdatedAt = now
			if validateErr := event.Validate(); validateErr != nil {
				clusterFailed = true
				failures = append(failures, fmt.Sprintf("%s: invalid detected event: %v", target.CloudClusterID, validateErr))
				continue
			}
			created, upsertErr := s.repo.UpsertDetected(ctx, &event)
			if upsertErr != nil {
				clusterFailed = true
				failures = append(failures, fmt.Sprintf("%s: upsert event: %v", target.CloudClusterID, upsertErr))
				logger.From(ctx).Warn("release event upsert failed",
					logger.String("cluster_id", target.CloudClusterID), logger.String("external_id", event.ExternalID), logger.Error(upsertErr))
				continue
			}
			if created {
				summary.Created++
			}
		}
		for _, update := range detection.StatusUpdates {
			updated, updateErr := s.repo.AdvanceStatus(ctx, update.SourceID, update.ExternalID, update.Status, update.FinishedAt, now)
			if updateErr != nil {
				logger.From(ctx).Warn("release event advance status failed",
					logger.String("cluster_id", target.CloudClusterID), logger.String("external_id", update.ExternalID), logger.Error(updateErr))
				continue
			}
			if updated {
				summary.StatusUpdated++
			}
		}
		if len(detection.States) > 0 {
			if upsertErr := s.states.UpsertStates(ctx, detection.States); upsertErr != nil {
				clusterFailed = true
				failures = append(failures, fmt.Sprintf("%s: upsert state: %v", target.CloudClusterID, upsertErr))
				logger.From(ctx).Warn("release event save workload state failed",
					logger.String("cluster_id", target.CloudClusterID), logger.Error(upsertErr))
			}
		}
		if s.registrar != nil {
			services := observedWorkloadServices(target, snapshot)
			if len(services) > 0 {
				if regErr := s.registrar.EnsureWorkloadServices(ctx, services); regErr != nil {
					logger.From(ctx).Warn("release event workload service registration failed",
						logger.String("cluster_id", target.CloudClusterID), logger.Error(regErr))
				} else {
					summary.ServicesRegistered += len(services)
				}
			}
		}
		if s.observer != nil {
			if observed, obsErr := s.observer.CollectForTarget(ctx, target, snapshot); obsErr != nil {
				logger.From(ctx).Warn("release observation collect failed",
					logger.String("cluster_id", target.CloudClusterID), logger.Error(obsErr))
			} else {
				summary.Observations += observed
			}
		}
		if clusterFailed {
			summary.Failed++
		} else {
			summary.Succeeded++
		}
	}
	success := summary.Failed == 0 && len(failures) == 0 && ctx.Err() == nil
	s.markResult(ctx, success, strings.Join(failures, "; "))
	logger.From(ctx).Info("release event collect cycle done",
		logger.Int("targets", summary.Targets), logger.Int("succeeded", summary.Succeeded),
		logger.Int("failed", summary.Failed), logger.Int("created", summary.Created),
		logger.Int("status_updated", summary.StatusUpdated), logger.Int("observations", summary.Observations),
		logger.Bool("lease_skipped", summary.LeaseSkipped))
	return summary
}

func (s *ReleaseEventService) markResult(ctx context.Context, success bool, detail string) {
	if s.leases == nil || s.ownerID == "" {
		return
	}
	if _, err := s.leases.MarkResult(ctx, ReleaseEventSyncSourceID, s.ownerID, s.now().UTC(), success, detail); err != nil {
		logger.From(ctx).Warn("release event mark result failed", logger.Error(err))
	}
}

func (s *ReleaseEventService) recordAudit(ctx context.Context, actor Actor, objectID string, payload map[string]any) {
	if s.audit == nil {
		return
	}
	s.audit.Record(ctx, AuditEntry{Action: releaseAuditActionCreate, ObjectID: objectID, Actor: actor, Payload: payload})
}

func observedWorkloadServices(target ReleaseEventTarget, snapshot *ReleaseClusterSnapshot) []ObservedWorkloadService {
	if snapshot == nil {
		return nil
	}
	out := make([]ObservedWorkloadService, 0, len(snapshot.Workloads))
	for _, wl := range snapshot.Workloads {
		name := strings.TrimSpace(wl.Name)
		ns := strings.TrimSpace(wl.Namespace)
		kind := strings.TrimSpace(wl.Kind)
		if name == "" || ns == "" || kind == "" {
			continue
		}
		out = append(out, ObservedWorkloadService{
			AccountID: target.AccountID, Provider: target.Provider, Region: target.Region,
			ClusterResourceID: target.ClusterResourceID, CloudClusterID: target.CloudClusterID,
			Namespace: ns, WorkloadKind: kind, WorkloadName: name,
		})
	}
	return out
}

func validateReleaseEventFilter(filter ReleaseEventFilter) error {
	if filter.Kind != "" && !domain.ReleaseKind(strings.TrimSpace(filter.Kind)).IsValid() {
		return apperr.New(apperr.CodeInvalidArgument, "invalid release event kind filter")
	}
	if filter.Status != "" && !domain.ReleaseStatus(strings.TrimSpace(filter.Status)).IsValid() {
		return apperr.New(apperr.CodeInvalidArgument, "invalid release event status filter")
	}
	if filter.Origin != "" && !domain.ReleaseOrigin(strings.TrimSpace(filter.Origin)).IsValid() {
		return apperr.New(apperr.CodeInvalidArgument, "invalid release event origin filter")
	}
	if filter.StartedFrom != nil && filter.StartedTo != nil && filter.StartedFrom.After(*filter.StartedTo) {
		return apperr.New(apperr.CodeInvalidArgument, "started_from must not be after started_to")
	}
	return nil
}

func validateReleaseEventFieldLengths(event *domain.ReleaseEvent) error {
	limits := []struct {
		field string
		value string
		max   int
	}{
		{"external_id", event.ExternalID, 255},
		{"service_name", event.ServiceName, 253},
		{"environment", event.Environment, 64},
		{"cluster_id", event.ClusterID, 64},
		{"namespace", event.Namespace, 253},
		{"workload_kind", event.WorkloadKind, 64},
		{"workload_name", event.WorkloadName, 253},
		{"operator_name", event.OperatorName, 128},
		{"commit_id", event.CommitID, 64},
		{"change_url", event.ChangeURL, 512},
		{"change_id", event.ChangeID, 64},
	}
	for _, item := range limits {
		if utf8.RuneCountInString(item.value) > item.max {
			return apperr.New(apperr.CodeInvalidArgument, item.field+" is too long")
		}
	}
	return nil
}

func nonNilImages(images []string) []string {
	if images == nil {
		return []string{}
	}
	return images
}
