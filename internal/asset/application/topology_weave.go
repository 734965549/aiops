package application

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// AI 拓扑编织服务（adr-huawei-native-first-sync §3.1/§3.5，W3）。
//
// 职责边界：服务负责装配推理输入（资源分区/既有边/证据候选）、分批调用模型、
// 结构化解析、经 W2 验证器管道定级、分级持久化与批次审计。
// 编织是平台发起的自动化分析，没有可继承的用户身份，不经用户工具权限网关
//（与服务身份双判/巡检 AI 分析同一先例）；安全边界由「只读分析 + 边按信任级
// 分级入图 + 执行链路只消费 verified（W4 门禁）」承载。
//
// v1 范围如实登记：只编织 source=cloud_sync 且 active 的云资源，
// 按（账号, Region）分区——分区是信任边界的同构（验证器同账号同 Region 才背书），
// 跨账号边与手工/身份登记资源的编织留待后续切片；分区超过 batch_size 时切块，
// 跨块关系本轮不可发现（成本与召回的有意识取舍，成本上限优先）。

// WeaveModelResult 一次编织推理的模型返回。
type WeaveModelResult struct {
	Content    string
	Tokens     int
	ProviderID string
	Model      string
}

// WeaveModelPort 编织模型调用端口（平台级结构化单发）。
// 实现由装配层提供（ai/infrastructure/asset 适配 providerRegistry）；
// fake LLM 注入实现全链路测试（ADR W3 验证要求）。
type WeaveModelPort interface {
	// Available 报告当前是否有可用编织模型（启用中的类型 b provider）。
	Available() bool
	// CompleteWeave 执行一次结构化单发推理，返回原始文本与 token 计数及模型身份。
	CompleteWeave(ctx context.Context, systemPrompt, userPrompt string) (WeaveModelResult, error)
}

// TopologyWeaveService 编织编排服务。
type TopologyWeaveService struct {
	resources  domain.ResourceRepository
	relations  domain.ResourceRelationRepository
	candidates domain.DependencyCandidateRepository
	runs       domain.TopologyWeaveRunRepository
	model      WeaveModelPort
	audit      AuditRecorder
	batchSize  int
	maxBatches int
	now        func() time.Time

	// running 是进程内并发守卫：同一时刻只允许一个编织批次
	//（与平台其他维护 worker 的单实例部署假设一致；手动触发与周期触发共用）。
	mu      sync.Mutex
	running bool
}

// NewTopologyWeaveService 构造编织服务；model 可 nil（nil 等价于无模型，触发即失败如实返回）。
func NewTopologyWeaveService(
	resources domain.ResourceRepository,
	relations domain.ResourceRelationRepository,
	candidates domain.DependencyCandidateRepository,
	runs domain.TopologyWeaveRunRepository,
	model WeaveModelPort,
	audit AuditRecorder,
	batchSize int,
	maxBatches int,
) *TopologyWeaveService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	if batchSize <= 0 {
		batchSize = 40
	}
	if maxBatches <= 0 {
		maxBatches = 20
	}
	return &TopologyWeaveService{
		resources: resources, relations: relations, candidates: candidates,
		runs: runs, model: model, audit: audit,
		batchSize: batchSize, maxBatches: maxBatches, now: time.Now,
	}
}

// TriggerWeaveInput 手动触发输入。v1 无范围参数——全量分区编织，
// 成本由 batch_size×max_batches 上限保护。
type TriggerWeaveInput struct{}

// TriggerWeave 手动触发一轮编织：立即创建 running 批次记录并后台执行，
// 返回批次快照（与云同步 TriggerSync 同一交互范式）。
// 并发守卫：已有批次在跑时拒绝（FAILED_PRECONDITION），不排队——
// 编织是幂等可重入的分析过程，重复触发无意义。
func (s *TopologyWeaveService) TriggerWeave(ctx context.Context, actor Actor, _ TriggerWeaveInput) (*domain.TopologyWeaveRun, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if s.model == nil || !s.model.Available() {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "no enabled chat model available for topology weave")
	}
	return s.startRun(ctx, domain.WeaveRunTriggerManual, actor.UserID)
}

// RunPeriodic 周期触发入口（worker 调用）：已在跑时静默跳过本轮，
// 不视为错误——周期触发的语义是"有机会就织一轮"，不是必须完成。
func (s *TopologyWeaveService) RunPeriodic(ctx context.Context) {
	if err := s.ready(); err != nil {
		return
	}
	if s.model == nil || !s.model.Available() {
		return
	}
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	// 周期触发失败只记日志（审计在 startRun 内部保证）；下轮重试。
	_, _ = s.startRun(ctx, domain.WeaveRunTriggerPeriodic, "")
}

func (s *TopologyWeaveService) ready() error {
	if s == nil || s.resources == nil || s.relations == nil || s.runs == nil {
		return apperr.New(apperr.CodeUnavailable, "topology weave service is not configured")
	}
	return nil
}

// startRun 抢占并发槽位、创建 running 批次并后台执行。
func (s *TopologyWeaveService) startRun(ctx context.Context, triggerType, triggeredBy string) (*domain.TopologyWeaveRun, error) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil, apperr.New(apperr.CodeFailedPrecondition, "a topology weave run is already in progress")
	}
	s.running = true
	s.mu.Unlock()

	run := &domain.TopologyWeaveRun{
		RunID:       newWeaveRunID(),
		TriggerType: triggerType,
		Status:      domain.WeaveRunStatusRunning,
		TriggeredBy: strings.TrimSpace(triggeredBy),
		StartedAt:   s.now().UTC(),
	}
	if err := s.runs.Create(ctx, run); err != nil {
		s.finishGuard()
		return nil, wrapAssetError(err, "create weave run failed")
	}

	// 后台执行：继承触发链路的 trace 上下文但脱离请求生命周期——
	// 与云同步批次同一范式（请求返回后编织继续，批次表是唯一事实来源）。
	runCtx := context.WithoutCancel(ctx)
	go func() {
		defer s.finishGuard()
		s.executeRun(runCtx, run)
	}()
	return run, nil
}

func (s *TopologyWeaveService) finishGuard() {
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
}

// ListWeaveRuns 批次列表（审计可见性入口）。
func (s *TopologyWeaveService) ListWeaveRuns(ctx context.Context, query WeaveRunListQuery) ([]domain.TopologyWeaveRun, int64, error) {
	if err := s.ready(); err != nil {
		return nil, 0, err
	}
	limit := query.PageSize
	if limit <= 0 {
		limit = 20
	}
	offset := 0
	if query.Page > 1 {
		offset = (query.Page - 1) * limit
	}
	return s.runs.List(ctx, domain.WeaveRunFilter{
		Status: strings.TrimSpace(query.Status), Limit: limit, Offset: offset,
	})
}

// WeaveRunListQuery 批次列表查询。
type WeaveRunListQuery struct {
	Page     int
	PageSize int
	Status   string
}
