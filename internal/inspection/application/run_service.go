package application

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/inspection/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
)

type RunService struct {
	notifier  NotificationSender
	catalog   ApplicationCatalogPort
	accounts  AccountScopePort
	topology  ResourceTopologyPort
	resources ResourceCatalogPort
	policies  domain.PolicyRepository
	runs      domain.RunRepository
	findings  domain.FindingRepository
	recs      domain.RecommendationRepository
	artifacts domain.ArtifactUnitOfWork
	analyzer  Analyzer
	audit     AuditRecorder
	// serviceResolver 是可选的服务候选解析端口（CMDB 别名 + 应用名回退），
	// 解决别名层为空时 traces/logs 检查跑空。
	serviceResolver ServiceResolutionPort
	// changes 是可选变更证据端口（近期发布/回滚/变更进入巡检上下文）。
	changes ChangeEvidencePort
}

// SetResourceCatalog 注入资源目录端口（批次 N7 metrics dimensions 真实化）。
// 不注入时 metrics 检查按 no_dimension_resources 诚实缺失语义处理。
func (s *RunService) SetResourceCatalog(resources ResourceCatalogPort) {
	s.resources = resources
}

// SetServiceResolver 注入服务候选解析端口（CMDB 别名 + 应用名回退）。
// 不注入时保持仅使用应用已验证观测别名的既有语义。
func (s *RunService) SetServiceResolver(resolver ServiceResolutionPort) {
	s.serviceResolver = resolver
}

// SetChangeEvidence 注入近期变更证据端口；不注入时跳过变更上下文采集。
func (s *RunService) SetChangeEvidence(changes ChangeEvidencePort) {
	s.changes = changes
}

func NewRunService(
	policies domain.PolicyRepository,
	runs domain.RunRepository,
	findings domain.FindingRepository,
	recs domain.RecommendationRepository,
	analyzer Analyzer,
	audit AuditRecorder,
	artifacts domain.ArtifactUnitOfWork,
	notifier NotificationSender,
	catalog ApplicationCatalogPort,
	accounts AccountScopePort,
	topology ResourceTopologyPort,
) *RunService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	if analyzer == nil {
		analyzer = &noopAnalyzer{}
	}
	return &RunService{
		policies: policies, runs: runs, findings: findings, recs: recs, notifier: notifier,
		artifacts: artifacts, analyzer: analyzer, audit: audit,
		catalog: catalog, accounts: accounts, topology: topology,
	}
}

type ListRunsQuery struct {
	Page     int
	PageSize int
	PolicyID string
	Status   string
}

type ListFindingsQuery struct {
	Page      int
	PageSize  int
	RunID     string
	PolicyID  string
	RiskLevel string
}

func (s *RunService) TriggerRun(ctx context.Context, actor Actor, policyID string, trigger domain.TriggerType) (*RunDTO, error) {
	if s == nil || s.runs == nil || s.policies == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "inspection run service is not enabled")
	}
	policy, err := s.policies.GetByID(ctx, policyID)
	if err != nil {
		return nil, mapDomainErr(err)
	}
	if !policy.Enabled {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "policy is disabled")
	}
	runID := "run-" + uuid.NewString()
	run := &domain.InspectionRun{
		RunID:       runID,
		PolicyID:    policyID,
		Status:      domain.RunStatusPending,
		TriggerType: trigger,
		Summary:     "pending",
	}
	run.AppendTimeline("created", fmt.Sprintf("trigger=%s", trigger))
	if err := s.runs.Create(ctx, run); err != nil {
		return nil, mapDomainErr(err)
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "inspection_run", ResourceID: runID, Action: AuditRunCreate, UserID: actor.UserID,
		Payload: map[string]any{"policy_id": policyID, "trigger_type": trigger},
	})
	if err := s.executeRun(ctx, actor, policy, run); err != nil {
		// 协作式取消（W1b）：运行已被外部取消是如实终态而非执行失败——
		// 返回 cancelled 运行供调用方按 status 展示。
		if errors.Is(err, errRunCancelled) {
			dto := toRunDTO(run)
			return &dto, nil
		}
		return nil, executionErr(err)
	}
	dto := toRunDTO(run)
	return &dto, nil
}

func (s *RunService) GetRun(ctx context.Context, runID string) (*RunDTO, error) {
	if s == nil || s.runs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "inspection run service is not enabled")
	}
	run, err := s.runs.GetByID(ctx, runID)
	if err != nil {
		return nil, mapDomainErr(err)
	}
	dto := toRunDTO(run)
	return &dto, nil
}

// errRunCancelled 协作式取消信号：执行流检测运行已被外部取消后中止在途工作。
var errRunCancelled = errors.New("inspection run cancelled")

// CancelRun 取消在途运行（W1b）。仅 pending/running 可取消——终态运行返回
// 412；取消经条件更新原子收口，与终态保存互斥（先到者赢）。已取消的运行
// 执行流在协作点/终态保存时检测并丢弃在途结果，不再覆盖 cancelled 状态。
func (s *RunService) CancelRun(ctx context.Context, actor Actor, runID string) (*RunDTO, error) {
	if s == nil || s.runs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "inspection run service is not enabled")
	}
	run, err := s.runs.GetByID(ctx, runID)
	if err != nil {
		return nil, mapDomainErr(err)
	}
	if !run.CanTransitionTo(domain.RunStatusCancelled) {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "run is already finished")
	}
	if err := run.TransitionTo(domain.RunStatusCancelled); err != nil {
		return nil, mapDomainErr(err)
	}
	run.AppendTimeline("cancelled", fmt.Sprintf("by=%s", actor.UserID))
	run.Summary = "cancelled by user"
	if err := s.runs.UpdateInFlight(ctx, run); err != nil {
		if errors.Is(err, domain.ErrNotInFlight) {
			return nil, apperr.New(apperr.CodeFailedPrecondition, "run is already finished")
		}
		return nil, mapDomainErr(err)
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "inspection_run", ResourceID: run.RunID, Action: AuditRunCancel, UserID: actor.UserID,
		Payload: map[string]any{"policy_id": run.PolicyID},
	})
	dto := toRunDTO(run)
	return &dto, nil
}

func (s *RunService) ListRuns(ctx context.Context, q ListRunsQuery) ([]RunDTO, int64, error) {
	if s == nil || s.runs == nil {
		return nil, 0, apperr.New(apperr.CodeUnavailable, "inspection run service is not enabled")
	}
	filter := domain.RunFilter{
		PolicyID: q.PolicyID, Status: q.Status,
		Limit: q.PageSize, Offset: (q.Page - 1) * q.PageSize,
	}
	if filter.Limit <= 0 {
		filter.Limit = 20
	}
	items, err := s.runs.List(ctx, filter)
	if err != nil {
		return nil, 0, mapDomainErr(err)
	}
	total, err := s.runs.Count(ctx, filter)
	if err != nil {
		return nil, 0, mapDomainErr(err)
	}
	out := make([]RunDTO, 0, len(items))
	for i := range items {
		out = append(out, toRunDTO(&items[i]))
	}
	return out, total, nil
}

// GetFindingDetail 返回单发现完整详情（含证据曲线快照与结构化建议）。
func (s *RunService) GetFindingDetail(ctx context.Context, findingID string) (*FindingDTO, error) {
	if s == nil || s.findings == nil || s.recs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "inspection finding service is not enabled")
	}
	f, err := s.findings.GetByID(ctx, findingID)
	if err != nil {
		return nil, mapDomainErr(err)
	}
	recs, err := s.recs.ListByFindingID(ctx, findingID)
	if err != nil {
		return nil, mapDomainErr(err)
	}
	dto := toFindingDTO(f, recs)
	dto.EvidenceDetails = toEvidenceDetailDTOs(f.EvidenceDetails)
	return &dto, nil
}

func (s *RunService) ListFindings(ctx context.Context, q ListFindingsQuery) ([]FindingDTO, int64, error) {
	if s == nil || s.findings == nil || s.recs == nil {
		return nil, 0, apperr.New(apperr.CodeUnavailable, "inspection finding service is not enabled")
	}
	filter := domain.FindingFilter{
		RunID: q.RunID, PolicyID: q.PolicyID, RiskLevel: q.RiskLevel,
		Limit: q.PageSize, Offset: (q.Page - 1) * q.PageSize,
	}
	if filter.Limit <= 0 {
		filter.Limit = 20
	}
	items, err := s.findings.List(ctx, filter)
	if err != nil {
		return nil, 0, mapDomainErr(err)
	}
	total, err := s.findings.Count(ctx, filter)
	if err != nil {
		return nil, 0, mapDomainErr(err)
	}
	out := make([]FindingDTO, 0, len(items))
	for i := range items {
		recs, err := s.recs.ListByFindingID(ctx, items[i].FindingID)
		if err != nil {
			return nil, 0, mapDomainErr(err)
		}
		out = append(out, toFindingDTO(&items[i], recs))
	}
	return out, total, nil
}

func (s *RunService) executeRun(ctx context.Context, actor Actor, policy *domain.InspectionPolicy, run *domain.InspectionRun) error {
	if err := run.TransitionTo(domain.RunStatusRunning); err != nil {
		return mapDomainErr(err)
	}
	run.AppendTimeline("started", "collecting observability evidence")
	if err := s.runs.Update(ctx, run); err != nil {
		return mapDomainErr(err)
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "inspection_run", ResourceID: run.RunID, Action: AuditRunStart, UserID: actor.UserID,
	})

	from, to := defaultTimeWindow()

	// 3.7d 范围真实化：region 取账号登记值（无登记则透传空串，由 provider
	// 语义处理）；服务目标只来自 CMDB 已验证观测别名层——应用 ID 不是
	// 服务名，未验证别名不得使用，无任何已验证服务时服务依赖型检查显式
	// 失败（reason=no_verified_service_names），不再伪造占位服务证据。
	region := s.resolveRegion(ctx, policy.Scope.AccountID)
	services, serviceOwner, serviceFallback := s.resolveServiceTargetsWithOwnerMeta(ctx, policy.Scope.ApplicationIDs)
	if len(policy.Scope.ApplicationIDs) > 0 && len(services) == 0 {
		run.AppendTimeline("evidence_scope_gap", "no_verified_service_names: applications have no verified observability aliases or service candidates")
	} else if len(services) > 0 {
		detail := fmt.Sprintf("services=%d", len(services))
		if serviceFallback {
			detail += " fallback=cmdb_application_name"
		}
		run.AppendTimeline("service_targets_resolved", detail)
	}

	var evidence []EvidenceSummary
	var collectErrors int
	for _, check := range policy.Checks {
		// 协作式取消（W1b）：逐项检查前重读运行状态——外部取消后中止在途
		// 采集，避免真实云场景下数十次证据查询的浪费。重读失败不阻断执行。
		if fresh, err := s.runs.GetByID(ctx, run.RunID); err == nil && fresh.Status == domain.RunStatusCancelled {
			*run = *fresh
			return errRunCancelled
		}
		targets := []string{""}
		if isServiceDependentCheck(check) {
			targets = services
			if len(targets) == 0 {
				targets = []string{""} // 空目标触发分析器显式失败，如实记 timeline
			}
		}
		// 批次 N7：metrics 检查按 CMDB 资源维度逐目标采集；无维度目标时
		// 打 no_dimension_resources 诚实缺失，不回退 namespace 级聚合伪造证据。
		var dimTargets []metricDimensionTarget
		isMetricsCheck := strings.HasPrefix(check, "metrics.")
		if isMetricsCheck {
			namespace := namespaceForResourceTypes(policy.Scope.ResourceTypes)
			dimTargets = s.resolveMetricTargets(ctx, policy.Scope.ApplicationIDs, policy.Scope.ResourceTypes, namespace)
			if len(dimTargets) == 0 {
				run.AppendTimeline("evidence_scope_gap", fmt.Sprintf("check=%s no_dimension_resources: no cmdb resources with cloud_resource_id in scope", check))
				continue
			}
		}
		for _, service := range targets {
			// metrics 检查：service 维度不参与，按维度目标逐个采集。
			collectInputs := []CheckEvidenceInput{{
				Check: check, AccountID: policy.Scope.AccountID, Provider: policy.Scope.Provider,
				Region: region, Service: service, From: from, To: to,
			}}
			if isMetricsCheck {
				namespace := namespaceForResourceTypes(policy.Scope.ResourceTypes)
				collectInputs = make([]CheckEvidenceInput, 0, len(dimTargets))
				for _, dt := range dimTargets {
					collectInputs = append(collectInputs, CheckEvidenceInput{
						Check: check, AccountID: policy.Scope.AccountID, Provider: policy.Scope.Provider,
						Region: region, From: from, To: to,
						Namespace: namespace, Dimensions: dt.Dimensions, DimensionTarget: dt.Label,
					})
				}
			}
			for _, input := range collectInputs {
				ev, err := s.analyzer.CollectEvidence(ctx, actor, input)
				if err != nil {
					collectErrors++
					run.AppendTimeline("evidence_failed", fmt.Sprintf("check=%s service=%s reason=%s", check, serviceLabel(service), failureReason(err)))
					continue
				}
				if ev == nil {
					collectErrors++
					run.AppendTimeline("evidence_failed", fmt.Sprintf("check=%s service=%s reason=empty_evidence", check, serviceLabel(service)))
					continue
				}
				evidence = append(evidence, *ev)
				run.AppendTimeline("evidence_collected", fmt.Sprintf("check=%s evidence_id=%s", check, ev.EvidenceID))
			}
		}
	}

	// 上下文证据（调用拓扑 + CMDB T1+ 资源关系）进入分析输入，而不是仅作结果附注。
	contextEvidence := s.collectContextEvidence(ctx, actor, policy, from, to)
	for _, ev := range contextEvidence {
		evidence = append(evidence, ev)
		run.AppendTimeline("context_evidence_collected", fmt.Sprintf("type=%s evidence_id=%s", ev.Type, ev.EvidenceID))
	}

	run.AppendTimeline("analyzing", fmt.Sprintf("evidence_count=%d", len(evidence)))
	outcome, err := s.analyzer.Analyze(ctx, policy.Checks, evidence)
	if err != nil {
		if finishErr := s.finishRun(ctx, actor, run, domain.RunStatusFailed, "analysis failed"); finishErr != nil {
			return apperr.Wrap(finishErr, apperr.CodeInternal, "analysis failed and finish run failed")
		}
		return err
	}
	if outcome == nil {
		outcome = &AnalysisOutcome{Mode: AnalysisModeRule}
	}
	// 分析路径登记（批次 N1）：ai/rule/rule_fallback 进时间线与 finish 审计，
	// 观察期可区分 AI 结论与规则兜底结论的证据质量。
	analysisMode := outcome.Mode
	if analysisMode == "" {
		analysisMode = AnalysisModeRule
	}
	modeDetail := "mode=" + analysisMode
	if outcome.FallbackReason != "" {
		modeDetail += " reason=" + outcome.FallbackReason
	}
	run.AppendTimeline("analysis_completed", modeDetail)
	results := outcome.Results

	// 3.6d 拓扑上下文富化：按证据归因服务反查应用，读取 cloud_sync 派生
	// 拓扑边写进 Detail——只读已物化边，无边/无归属应用时保持原文不变。
	results = s.enrichTopologyContext(ctx, results, serviceOwner)

	var findings []domain.InspectionFinding
	var recs []domain.Recommendation
	for _, ar := range results {
		findingID := "fnd-" + uuid.NewString()
		var affected []domain.AffectedResource
		for _, r := range ar.AffectedResources {
			affected = append(affected, domain.AffectedResource{Type: r.Type, ID: r.ID, Name: r.Name})
		}
		findings = append(findings, domain.InspectionFinding{
			FindingID: findingID, RunID: run.RunID, PolicyID: policy.PolicyID,
			RiskLevel: domain.RiskLevel(ar.RiskLevel), Category: ar.Category,
			Summary: ar.Summary, Detail: ar.Detail, AffectedResources: affected,
			EvidenceRefs: ar.EvidenceRefs, EvidenceDetails: buildEvidenceDetails(evidence, ar.EvidenceRefs),
			Confidence: ar.Confidence, Uncertainty: ar.Uncertainty,
		})
		for _, draft := range ar.Recommendations {
			recs = append(recs, domain.Recommendation{
				RecommendationID: "rec-" + uuid.NewString(), FindingID: findingID, RunID: run.RunID,
				Title: draft.Title, Reason: draft.Reason, SuggestedAction: draft.SuggestedAction,
				RiskLevel: domain.RiskLevel(draft.RiskLevel), Status: domain.RecommendationOpen,
				CanCreateExecution: draft.CanCreateExecution, Confidence: draft.Confidence, Uncertainty: draft.Uncertainty,
				Solution: domain.RecommendationSolution{
					Steps: append([]string(nil), draft.Steps...), Impact: draft.Impact,
					Verification: draft.Verification, Rollback: draft.Rollback,
					ExpectedEffect: draft.ExpectedEffect,
				},
			})
		}
	}

	status := domain.RunStatusSuccess
	summary := fmt.Sprintf("completed with %d findings", len(findings))
	if collectErrors > 0 {
		status = domain.RunStatusPartial
		summary = fmt.Sprintf("partial: %d findings, %d evidence errors", len(findings), collectErrors)
	}
	if len(evidence) == 0 && collectErrors > 0 {
		status = domain.RunStatusFailed
		summary = "failed: no evidence collected"
	}
	if err := s.persistArtifactsAndFinish(ctx, run, status, summary, findings, recs); err != nil {
		// 外部取消获胜：结果已随事务回滚丢弃，运行保持 cancelled——
		// 不得再以 finishRun 覆盖，按取消语义收尾（W1b）。
		if errors.Is(err, domain.ErrNotInFlight) {
			if fresh, getErr := s.runs.GetByID(ctx, run.RunID); getErr == nil {
				*run = *fresh
			}
			return errRunCancelled
		}
		if finishErr := s.finishRun(ctx, actor, run, domain.RunStatusFailed, "persist inspection results failed"); finishErr != nil {
			return apperr.Wrap(finishErr, apperr.CodeInternal, "persist inspection results failed and finish run failed")
		}
		return mapDomainErr(err)
	}
	s.notifyRecommendationsGenerated(ctx, policy, run, recs)
	for _, rec := range recs {
		_ = s.audit.Record(ctx, AuditRecord{
			ResourceType: "inspection_recommendation", ResourceID: rec.RecommendationID,
			Action: AuditRecCreate, UserID: actor.UserID,
			Payload: map[string]any{"finding_id": rec.FindingID, "run_id": run.RunID, "risk_level": rec.RiskLevel},
		})
	}
	finishPayload := map[string]any{"status": status, "summary": summary, "analysis_mode": analysisMode}
	if outcome.FallbackReason != "" {
		finishPayload["ai_fallback_reason"] = outcome.FallbackReason
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "inspection_run", ResourceID: run.RunID, Action: AuditRunFinish, UserID: actor.UserID,
		Payload: finishPayload,
	})
	return nil
}

func (s *RunService) finishRun(ctx context.Context, actor Actor, run *domain.InspectionRun, status domain.RunStatus, summary string) error {
	finalRun, err := finalizedRun(run, status, summary)
	if err != nil {
		return err
	}
	if err := s.runs.UpdateInFlight(ctx, finalRun); err != nil {
		// 运行已被外部终结（取消）：终态不再覆盖，按既定事实收尾（W1b）。
		if errors.Is(err, domain.ErrNotInFlight) {
			if fresh, getErr := s.runs.GetByID(ctx, run.RunID); getErr == nil {
				*run = *fresh
			}
			return errRunCancelled
		}
		return mapDomainErr(err)
	}
	*run = *finalRun
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "inspection_run", ResourceID: run.RunID, Action: AuditRunFinish, UserID: actor.UserID,
		Payload: map[string]any{"status": status, "summary": summary},
	})
	return nil
}

func (s *RunService) persistArtifactsAndFinish(
	ctx context.Context,
	run *domain.InspectionRun,
	status domain.RunStatus,
	summary string,
	findings []domain.InspectionFinding,
	recs []domain.Recommendation,
) error {
	finalRun, err := finalizedRun(run, status, summary)
	if err != nil {
		return err
	}
	write := func(ctx context.Context, repos domain.ArtifactRepositories) error {
		if len(findings) > 0 {
			if err := repos.Findings.CreateBatch(ctx, findings); err != nil {
				return err
			}
		}
		if len(recs) > 0 {
			if err := repos.Recommendations.CreateBatch(ctx, recs); err != nil {
				return err
			}
		}
		// 条件终态写入（W1b）：仅在途状态可写终态——外部取消获胜时
		// 0 行命中，事务回滚丢弃 findings/recs，不覆盖 cancelled。
		return repos.Runs.UpdateInFlight(ctx, finalRun)
	}
	if s.artifacts != nil {
		if err := s.artifacts.WithinArtifactsTransaction(ctx, write); err != nil {
			return err
		}
	} else if err := write(ctx, domain.ArtifactRepositories{
		Runs: s.runs, Findings: s.findings, Recommendations: s.recs,
	}); err != nil {
		return err
	}
	*run = *finalRun
	return nil
}

func finalizedRun(run *domain.InspectionRun, status domain.RunStatus, summary string) (*domain.InspectionRun, error) {
	finalRun := *run
	finalRun.Timeline = append([]domain.TimelineEvent(nil), run.Timeline...)
	if err := finalRun.TransitionTo(status); err != nil {
		return nil, mapDomainErr(err)
	}
	finalRun.Summary = summary
	finalRun.AppendTimeline("finished", summary)
	return &finalRun, nil
}

func failureReason(err error) string {
	if err == nil {
		return "unknown"
	}
	var appErr *apperr.Error
	if errors.As(err, &appErr) {
		return string(appErr.Code)
	}
	if errors.Is(err, domain.ErrUnsupportedCheck) {
		return "unsupported_check"
	}
	return "internal_error"
}

func executionErr(err error) error {
	if err == nil {
		return nil
	}
	var appErr *apperr.Error
	if errors.As(err, &appErr) {
		return appErr
	}
	return apperr.Wrap(err, apperr.CodeInternal, "inspection run execution failed")
}

type noopAnalyzer struct{}

func (noopAnalyzer) CollectEvidence(context.Context, Actor, CheckEvidenceInput) (*EvidenceSummary, error) {
	return nil, apperr.New(apperr.CodeUnavailable, "inspection analyzer is not configured")
}
func (noopAnalyzer) Analyze(context.Context, []string, []EvidenceSummary) (*AnalysisOutcome, error) {
	return &AnalysisOutcome{Mode: AnalysisModeRule}, nil
}
