package application

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

// W3 fake LLM 全链路测试（adr-huawei-native-first-sync W3 验证要求）。
// 覆盖：装配分区 → 推理 → 解析 → 验证器定级 → 分级持久化 → 冲突让步 → 批次 finalize + 审计。

// ---- fake 基础设施 ----

type fakeWeaveModelPort struct {
	available bool
	respond   func(systemPrompt, userPrompt string) (WeaveModelResult, error)
	calls     int
	mu        sync.Mutex
	// block 非 nil 时 CompleteWeave 阻塞直到 channel 关闭（并发守卫测试 seam）。
	block chan struct{}
}

func (f *fakeWeaveModelPort) Available() bool { return f.available }

func (f *fakeWeaveModelPort) CompleteWeave(_ context.Context, systemPrompt, userPrompt string) (WeaveModelResult, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	if f.block != nil {
		<-f.block
	}
	return f.respond(systemPrompt, userPrompt)
}

type fakeWeaveRunRepo struct {
	mu   sync.Mutex
	rows map[string]*domain.TopologyWeaveRun
}

func newFakeWeaveRunRepo() *fakeWeaveRunRepo {
	return &fakeWeaveRunRepo{rows: map[string]*domain.TopologyWeaveRun{}}
}

func (r *fakeWeaveRunRepo) Create(_ context.Context, run *domain.TopologyWeaveRun) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *run
	r.rows[run.RunID] = &cp
	return nil
}

func (r *fakeWeaveRunRepo) Update(_ context.Context, run *domain.TopologyWeaveRun) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.rows[run.RunID]; !ok {
		return domain.ErrNotFound
	}
	cp := *run
	r.rows[run.RunID] = &cp
	return nil
}

func (r *fakeWeaveRunRepo) GetByID(_ context.Context, runID string) (*domain.TopologyWeaveRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if run, ok := r.rows[runID]; ok {
		cp := *run
		return &cp, nil
	}
	return nil, domain.ErrNotFound
}

func (r *fakeWeaveRunRepo) MarkRolledBack(_ context.Context, runID, userID string, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if run, ok := r.rows[runID]; ok {
		t := at.UTC()
		run.RolledBackAt = &t
		run.RolledBackBy = userID
		return nil
	}
	return domain.ErrNotFound
}

func (r *fakeWeaveRunRepo) List(_ context.Context, filter domain.WeaveRunFilter) ([]domain.TopologyWeaveRun, int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.TopologyWeaveRun, 0, len(r.rows))
	for _, run := range r.rows {
		if filter.Status != "" && run.Status != filter.Status {
			continue
		}
		out = append(out, *run)
	}
	return out, int64(len(out)), nil
}

// ---- 测试装配 ----

func weaveTestCloudResource(id, account, region, resType, cloudID string, labels map[string]string) domain.Resource {
	return domain.Resource{
		ID: id, ApplicationID: "app-1", Name: id + "-name", ResourceType: resType,
		Source: domain.ResourceSourceCloudSync, IntegrationAccountID: account,
		CloudResourceID: cloudID, CloudResourceType: resType, Region: region,
		SyncStatus: domain.SyncStatusActive, Labels: labels,
	}
}

type weaveTestFixture struct {
	service    *TopologyWeaveService
	resources  *fakeResRepo
	relations  *fakeRelationRepo
	candidates *fakeDependencyCandidateRepo
	runs       *fakeWeaveRunRepo
	model      *fakeWeaveModelPort
	audit      *captureAuditRecorder
}

func newWeaveTestFixture(model *fakeWeaveModelPort, batchSize, maxBatches int) *weaveTestFixture {
	resources := &fakeResRepo{}
	relations := &fakeRelationRepo{}
	candidates := &fakeDependencyCandidateRepo{}
	runs := newFakeWeaveRunRepo()
	audit := &captureAuditRecorder{}
	service := NewTopologyWeaveService(resources, relations, candidates, runs, model, audit, batchSize, maxBatches)
	return &weaveTestFixture{
		service: service, resources: resources, relations: relations,
		candidates: candidates, runs: runs, model: model, audit: audit,
	}
}

// runWeaveSync 同步执行一轮编织（测试 seam：绕过 startRun 的后台 goroutine，
// executeRun 本身是同步确定性逻辑——并发行为单独测试）。
func (f *weaveTestFixture) runWeaveSync(ctx context.Context) *domain.TopologyWeaveRun {
	run := &domain.TopologyWeaveRun{
		RunID: "run-test-1", TriggerType: domain.WeaveRunTriggerManual,
		Status: domain.WeaveRunStatusRunning, StartedAt: time.Now().UTC(),
	}
	if err := f.runs.Create(ctx, run); err != nil {
		panic(err)
	}
	f.service.executeRun(ctx, run)
	return run
}

func weaveEdgesJSON(edges string) string {
	return `{"edges":[` + edges + `]}`
}

// ---- 全链路场景 ----

func TestWeaveFullChainVerifiedAndHypothesis(t *testing.T) {
	// ecs-1 的 labels 精确引用 vpc-1（字段匹配验证器命中 → verified）；
	// ecs-1→rds-1 无任何证据（hypothesis）。
	model := &fakeWeaveModelPort{available: true, respond: func(_, _ string) (WeaveModelResult, error) {
		return WeaveModelResult{
			Content: weaveEdgesJSON(
				`{"source":"ecs-1","target":"vpc-1","type":"located_in","confidence":0.95,"reasoning":"vpc_id 精确引用"},` +
					`{"source":"ecs-1","target":"rds-1","type":"depends_on","confidence":0.4,"reasoning":"类型搭配常识"}`),
			Tokens: 500, ProviderID: "p-1", Model: "test-model",
		}, nil
	}}
	fx := newWeaveTestFixture(model, 40, 20)
	fx.resources.rows = []domain.Resource{
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "cloud-ecs-1", map[string]string{"vpc_id": "cloud-vpc-1"}),
		weaveTestCloudResource("vpc-1", "acc-1", "cn-north-4", "vpc", "cloud-vpc-1", nil),
		weaveTestCloudResource("rds-1", "acc-1", "cn-north-4", "rds", "cloud-rds-1", nil),
	}

	run := fx.runWeaveSync(context.Background())

	if run.Status != domain.WeaveRunStatusSuccess {
		t.Fatalf("run status = %q, want success (message %q)", run.Status, run.Message)
	}
	if run.EdgesVerified != 1 || run.EdgesHypothesis != 1 {
		t.Fatalf("verified/hypothesis = %d/%d, want 1/1", run.EdgesVerified, run.EdgesHypothesis)
	}
	if run.TokensUsed != 500 || run.ProviderID != "p-1" || run.Model != "test-model" {
		t.Fatalf("model identity/tokens not recorded: %+v", run)
	}
	// 边落库核对：origin/trust/confidence/reasoning/ai_run_id 全字段。
	var verified, hypothesis *domain.ResourceRelation
	for i := range fx.relations.rows {
		edge := &fx.relations.rows[i]
		if edge.TargetResourceID == "vpc-1" {
			verified = edge
		}
		if edge.TargetResourceID == "rds-1" {
			hypothesis = edge
		}
	}
	if verified == nil || hypothesis == nil {
		t.Fatalf("expected 2 edges persisted, got %+v", fx.relations.rows)
	}
	if verified.Origin != domain.RelationOriginAIWeave || verified.TrustLevel != domain.TrustT3 {
		t.Fatalf("verified edge origin/trust = %q/%q, want ai_weave/T3", verified.Origin, verified.TrustLevel)
	}
	if verified.AIRunID != "run-test-1" || verified.Confidence == nil || *verified.Confidence != 0.95 {
		t.Fatalf("verified edge weave fields wrong: %+v", verified)
	}
	if hypothesis.TrustLevel != domain.TrustT0 {
		t.Fatalf("hypothesis edge trust = %q, want T0", hypothesis.TrustLevel)
	}
	// 汇总审计：批次级一条。
	if len(fx.audit.records) != 1 {
		t.Fatalf("audit records = %d, want 1", len(fx.audit.records))
	}
	rec := fx.audit.records[0]
	if rec.Action != AuditWeaveTopologyRun || rec.ResourceID != "run-test-1" {
		t.Fatalf("audit action/resource = %q/%q", rec.Action, rec.ResourceID)
	}
	if rec.Payload["edges_verified"] != 1 || rec.Payload["tokens_used"] != 500 {
		t.Fatalf("audit payload missing tiered stats: %+v", rec.Payload)
	}
}

func TestWeaveBatchParseFailureAtomic(t *testing.T) {
	// 解析失败 = 批次失败：一条边都不入（ADR §3.5 不部分入库）。
	model := &fakeWeaveModelPort{available: true, respond: func(_, _ string) (WeaveModelResult, error) {
		return WeaveModelResult{Content: `{"edges":[{"source":"ecs-1","target":"vpc-1","type":"located_in"}]` + "\n截断的尾随文本", Tokens: 100}, nil
	}}
	fx := newWeaveTestFixture(model, 40, 20)
	fx.resources.rows = []domain.Resource{
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "c1", nil),
		weaveTestCloudResource("vpc-1", "acc-1", "cn-north-4", "vpc", "c2", nil),
	}

	run := fx.runWeaveSync(context.Background())
	if run.BatchesFailed != 1 || run.BatchesCompleted != 0 {
		t.Fatalf("batches failed/completed = %d/%d, want 1/0", run.BatchesFailed, run.BatchesCompleted)
	}
	if len(fx.relations.rows) != 0 {
		t.Fatalf("parse failure must persist nothing, got %d edges", len(fx.relations.rows))
	}
	// 批次失败不等于运行失败——run 仍 success 并如实计数。
	if run.Status != domain.WeaveRunStatusSuccess {
		t.Fatalf("run status = %q, want success", run.Status)
	}
}

func TestWeaveConflictYieldAndAlreadyPresent(t *testing.T) {
	model := &fakeWeaveModelPort{available: true, respond: func(_, _ string) (WeaveModelResult, error) {
		return WeaveModelResult{Content: weaveEdgesJSON(
			`{"source":"ecs-1","target":"rds-1","type":"depends_on","confidence":0.9,"reasoning":"x"},` +
				`{"source":"ecs-1","target":"vpc-1","type":"located_in","confidence":0.9,"reasoning":"y"}`)}, nil
	}}
	fx := newWeaveTestFixture(model, 40, 20)
	fx.resources.rows = []domain.Resource{
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "c1", nil),
		weaveTestCloudResource("rds-1", "acc-1", "cn-north-4", "rds", "c2", nil),
		weaveTestCloudResource("vpc-1", "acc-1", "cn-north-4", "vpc", "c3", nil),
	}
	// manual 边占据 (ecs-1,rds-1,depends_on) → AI 让步；
	// ai_weave 边占据 (ecs-1,vpc-1,located_in) → 重复提议不重写。
	fx.relations.rows = []domain.ResourceRelation{
		{ID: "rel-manual", SourceResourceID: "ecs-1", TargetResourceID: "rds-1", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual, TrustLevel: domain.TrustT4},
		{ID: "rel-weave", SourceResourceID: "ecs-1", TargetResourceID: "vpc-1", RelationType: domain.RelationLocatedIn, Origin: domain.RelationOriginAIWeave, TrustLevel: domain.TrustT1, AIRunID: "run-earlier"},
	}

	run := fx.runWeaveSync(context.Background())
	if run.EdgesConflictYield != 1 || run.EdgesAlreadyPresent != 1 {
		t.Fatalf("yield/already = %d/%d, want 1/1", run.EdgesConflictYield, run.EdgesAlreadyPresent)
	}
	if len(fx.relations.rows) != 2 {
		t.Fatalf("no new edges should persist, got %d", len(fx.relations.rows))
	}
	// 原 ai_weave 边的批次归属不变（不重写）。
	for _, row := range fx.relations.rows {
		if row.ID == "rel-weave" && row.AIRunID != "run-earlier" {
			t.Fatalf("existing weave edge ai_run_id rewritten to %q", row.AIRunID)
		}
	}
}

func TestWeaveInvalidEdgesDroppedCounted(t *testing.T) {
	model := &fakeWeaveModelPort{available: true, respond: func(_, _ string) (WeaveModelResult, error) {
		return WeaveModelResult{Content: weaveEdgesJSON(
			`{"source":"ecs-1","target":"ghost-1","type":"depends_on","confidence":0.5,"reasoning":"幻觉 id"},` +
				`{"source":"ecs-1","target":"ecs-1","type":"depends_on","confidence":0.5,"reasoning":"自环"},` +
				`{"source":"ecs-1","target":"rds-1","type":"teleports_to","confidence":0.5,"reasoning":"非法类型"},` +
				`{"source":"ecs-1","target":"rds-1","type":"depends_on","confidence":1.5,"reasoning":"置信度越界"},` +
				`{"source":"ecs-1","target":"rds-1","type":"depends_on","confidence":0.6,"reasoning":"合法"}`)}, nil
	}}
	fx := newWeaveTestFixture(model, 40, 20)
	fx.resources.rows = []domain.Resource{
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "c1", nil),
		weaveTestCloudResource("rds-1", "acc-1", "cn-north-4", "rds", "c2", nil),
	}

	run := fx.runWeaveSync(context.Background())
	if run.EdgesDroppedInvalid != 4 {
		t.Fatalf("dropped invalid = %d, want 4", run.EdgesDroppedInvalid)
	}
	if len(fx.relations.rows) != 1 {
		t.Fatalf("exactly 1 valid edge should persist, got %d", len(fx.relations.rows))
	}
}

func TestWeaveSessionEvidenceUpgradesTiers(t *testing.T) {
	// T3 会话证据（client_ip_exact_match）→ verified；
	// 仅名称级证据（postgres_session_name_match）→ inferred。
	model := &fakeWeaveModelPort{available: true, respond: func(_, _ string) (WeaveModelResult, error) {
		return WeaveModelResult{Content: weaveEdgesJSON(
			`{"source":"svc-1","target":"rds-1","type":"depends_on","confidence":0.9,"reasoning":"x"},` +
				`{"source":"svc-2","target":"rds-2","type":"depends_on","confidence":0.9,"reasoning":"y"}`)}, nil
	}}
	fx := newWeaveTestFixture(model, 40, 20)
	fx.resources.rows = []domain.Resource{
		weaveTestCloudResource("svc-1", "acc-1", "cn-north-4", "ecs", "c1", nil),
		weaveTestCloudResource("svc-2", "acc-1", "cn-north-4", "ecs", "c2", nil),
		weaveTestCloudResource("rds-1", "acc-1", "cn-north-4", "rds", "c3", nil),
		weaveTestCloudResource("rds-2", "acc-1", "cn-north-4", "rds", "c4", nil),
	}
	fx.candidates.rows = []domain.DependencyCandidate{
		{ID: "cand-1", SourceResourceID: "svc-1", TargetResourceID: "rds-1", RelationType: domain.RelationDependsOn,
			Status: domain.DependencyCandidateStatusProposed, SourceTypes: []string{domain.DependencySourceClientIPExactMatch}},
		{ID: "cand-2", SourceResourceID: "svc-2", TargetResourceID: "rds-2", RelationType: domain.RelationDependsOn,
			Status: domain.DependencyCandidateStatusProposed, SourceTypes: []string{"postgres_session_application_name"}},
	}

	run := fx.runWeaveSync(context.Background())
	if run.EdgesVerified != 1 || run.EdgesInferred != 1 {
		t.Fatalf("verified/inferred = %d/%d, want 1/1", run.EdgesVerified, run.EdgesInferred)
	}
}

func TestWeaveCostCapCappedBatches(t *testing.T) {
	// batch_size=2 + 5 资源 → 3 批；max_batches=2 → 1 批 capped。
	model := &fakeWeaveModelPort{available: true, respond: func(_, _ string) (WeaveModelResult, error) {
		return WeaveModelResult{Content: `{"edges":[]}`, Tokens: 10}, nil
	}}
	fx := newWeaveTestFixture(model, 2, 2)
	for i := 1; i <= 5; i++ {
		fx.resources.rows = append(fx.resources.rows,
			weaveTestCloudResource(fmt.Sprintf("res-%d", i), "acc-1", "cn-north-4", "ecs", fmt.Sprintf("c%d", i), nil))
	}

	run := fx.runWeaveSync(context.Background())
	// batch_count 是裁剪前计划总数（审计不变式 completed+failed+capped == batch_count）。
	if run.BatchCount != 3 || run.BatchesCapped != 1 {
		t.Fatalf("batch_count/capped = %d/%d, want 3/1", run.BatchCount, run.BatchesCapped)
	}
	if model.calls != 2 {
		t.Fatalf("model calls = %d, want 2 (capped batch must not invoke)", model.calls)
	}
	if run.BatchesCompleted != 2 {
		t.Fatalf("batches completed = %d, want 2", run.BatchesCompleted)
	}
	if run.BatchesCompleted+run.BatchesFailed+run.BatchesCapped != run.BatchCount {
		t.Fatalf("batch counter invariant broken: %d+%d+%d != %d",
			run.BatchesCompleted, run.BatchesFailed, run.BatchesCapped, run.BatchCount)
	}
}

func TestWeavePartitionExcludesStaleAndCrossRegion(t *testing.T) {
	// stale 资源与缺 Region 资源不参与；不同 Region 分不同批。
	var prompts []string
	model := &fakeWeaveModelPort{available: true, respond: func(_, userPrompt string) (WeaveModelResult, error) {
		prompts = append(prompts, userPrompt)
		return WeaveModelResult{Content: `{"edges":[]}`}, nil
	}}
	fx := newWeaveTestFixture(model, 40, 20)
	stale := weaveTestCloudResource("stale-1", "acc-1", "cn-north-4", "ecs", "cs", nil)
	stale.SyncStatus = domain.SyncStatusStale
	fx.resources.rows = []domain.Resource{
		weaveTestCloudResource("ecs-north", "acc-1", "cn-north-4", "ecs", "c1", nil),
		weaveTestCloudResource("ecs-east", "acc-1", "cn-east-3", "ecs", "c2", nil),
		stale,
		{ID: "manual-1", Name: "manual", ResourceType: "host", Source: domain.ResourceSourceManual},
		weaveTestCloudResource("no-region", "acc-1", "", "ecs", "c3", nil),
	}

	run := fx.runWeaveSync(context.Background())
	if run.BatchCount != 2 || run.ResourceCount != 2 {
		t.Fatalf("batch_count/resource_count = %d/%d, want 2/2 (stale/manual/no-region excluded)", run.BatchCount, run.ResourceCount)
	}
	for _, prompt := range prompts {
		if strings.Contains(prompt, "stale-1") || strings.Contains(prompt, "manual-1") || strings.Contains(prompt, "no-region") {
			t.Fatal("excluded resource leaked into prompt")
		}
	}
}

func TestWeaveTriggerConcurrencyGuard(t *testing.T) {
	block := make(chan struct{})
	model := &fakeWeaveModelPort{available: true, block: block, respond: func(_, _ string) (WeaveModelResult, error) {
		return WeaveModelResult{Content: `{"edges":[]}`}, nil
	}}
	fx := newWeaveTestFixture(model, 40, 20)
	fx.resources.rows = []domain.Resource{
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "c1", nil),
		weaveTestCloudResource("vpc-1", "acc-1", "cn-north-4", "vpc", "c2", nil),
	}

	actor := Actor{UserID: "u-1"}
	if _, err := fx.service.TriggerWeave(context.Background(), actor, TriggerWeaveInput{}); err != nil {
		t.Fatalf("first trigger: %v", err)
	}
	// 等模型被调用（第一批在跑）后二次触发必须拒绝。
	deadline := time.Now().Add(2 * time.Second)
	for model.calls == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := fx.service.TriggerWeave(context.Background(), actor, TriggerWeaveInput{}); err == nil {
		t.Fatal("second trigger while running must be rejected")
	}
	close(block)
}

func TestWeaveTriggerRequiresModel(t *testing.T) {
	fx := newWeaveTestFixture(&fakeWeaveModelPort{available: false}, 40, 20)
	if _, err := fx.service.TriggerWeave(context.Background(), Actor{UserID: "u-1"}, TriggerWeaveInput{}); err == nil {
		t.Fatal("trigger without available model must fail")
	}
}

// TestWeavePipelineAmbiguityGroundingW6ErrorCase2 管道级接线证明（W-fix-3）：
// 两条同名带宽分处不同批（错例 2 真实形态）——模型在每批收到的 prompt 必须
// 同时携带 ①每条带宽的 cloud_id 投影 ②shared-bandwidth 歧义警告。
// 若接线断裂（统计未传/过滤错层），模型退回到"按名称瞎猜"的修复前状态。
func TestWeavePipelineAmbiguityGroundingW6ErrorCase2(t *testing.T) {
	var captured []string
	var mu sync.Mutex
	model := &fakeWeaveModelPort{available: true, respond: func(_, userPrompt string) (WeaveModelResult, error) {
		mu.Lock()
		captured = append(captured, userPrompt)
		mu.Unlock()
		return WeaveModelResult{Content: `{"edges":[]}`, Tokens: 10, ProviderID: "p-1", Model: "m"}, nil
	}}
	fx := newWeaveTestFixture(model, 1, 20) // batchSize=1 强制两条同名带宽各居一批

	mkBandwidth := func(id, cloudID string) domain.Resource {
		res := weaveTestCloudResource(id, "acc-1", "cn-south-1", "bandwidth", cloudID, nil)
		res.Name = "shared-bandwidth"
		return res
	}
	fx.resources.rows = []domain.Resource{
		mkBandwidth("bw-a", "a335d97f-1111"),
		mkBandwidth("bw-b", "28b7fdf8-2222"),
	}

	run := fx.runWeaveSync(context.Background())
	if run.BatchesCompleted != 2 {
		t.Fatalf("expected 2 batches completed, got %+v", run)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(captured) != 2 {
		t.Fatalf("expected 2 captured prompts, got %d", len(captured))
	}
	for i, prompt := range captured {
		if !strings.Contains(prompt, `"ambiguous_names":["shared-bandwidth"]`) {
			t.Fatalf("prompt %d missing ambiguity warning for cross-batch duplicate name: %s", i, prompt)
		}
		if !strings.Contains(prompt, `"cloud_id":`) {
			t.Fatalf("prompt %d missing cloud_id projection: %s", i, prompt)
		}
	}
}

// TestWeaveAmbiguityCountsIncludeCappedBatches 钉扎歧义统计的"世界事实"语义：
// 同名资源落在被成本上限裁剪的批次中时，被执行批次的 prompt 仍必须携带歧义警告——
// 歧义是分区事实而非编织范围事实。若实现退化为裁剪后统计，本测试失败。
func TestWeaveAmbiguityCountsIncludeCappedBatches(t *testing.T) {
	var captured []string
	var mu sync.Mutex
	model := &fakeWeaveModelPort{available: true, respond: func(_, userPrompt string) (WeaveModelResult, error) {
		mu.Lock()
		captured = append(captured, userPrompt)
		mu.Unlock()
		return WeaveModelResult{Content: `{"edges":[]}`, Tokens: 10, ProviderID: "p-1", Model: "m"}, nil
	}}
	// batchSize=1 且 maxBatches=1：bw-a 被执行、bw-b 被裁剪——但歧义警告必须保留。
	fx := newWeaveTestFixture(model, 1, 1)

	mkBandwidth := func(id, cloudID string) domain.Resource {
		res := weaveTestCloudResource(id, "acc-1", "cn-south-1", "bandwidth", cloudID, nil)
		res.Name = "shared-bandwidth"
		return res
	}
	fx.resources.rows = []domain.Resource{
		mkBandwidth("bw-a", "cloud-bw-a"),
		mkBandwidth("bw-b", "cloud-bw-b"),
	}

	run := fx.runWeaveSync(context.Background())
	if run.BatchesCapped != 1 {
		t.Fatalf("expected 1 capped batch, got %+v", run)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(captured) != 1 {
		t.Fatalf("expected exactly 1 executed batch prompt, got %d", len(captured))
	}
	if !strings.Contains(captured[0], `"ambiguous_names":["shared-bandwidth"]`) {
		t.Fatalf("capped-batch duplicate must still trigger ambiguity warning: %s", captured[0])
	}
}
