package application

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeRelationRepo struct {
	rows []domain.ResourceRelation
}

func (r *fakeRelationRepo) Create(_ context.Context, relation *domain.ResourceRelation) error {
	for _, row := range r.rows {
		if row.SourceResourceID == relation.SourceResourceID && row.TargetResourceID == relation.TargetResourceID && row.RelationType == relation.RelationType {
			return domain.ErrAlreadyExists
		}
	}
	if relation.CreatedAt.IsZero() {
		now := time.Now().UTC()
		relation.CreatedAt = now
		relation.UpdatedAt = now
	}
	r.rows = append(r.rows, *relation)
	return nil
}

func (r *fakeRelationRepo) GetByID(_ context.Context, id string) (*domain.ResourceRelation, error) {
	for _, row := range r.rows {
		if row.ID == id {
			cp := row
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *fakeRelationRepo) Delete(_ context.Context, id string) error {
	for i, row := range r.rows {
		if row.ID == id {
			r.rows = append(r.rows[:i], r.rows[i+1:]...)
			return nil
		}
	}
	return domain.ErrNotFound
}

func (r *fakeRelationRepo) ListByResourceIDs(_ context.Context, ids []string) ([]domain.ResourceRelation, error) {
	included := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		included[id] = struct{}{}
	}
	out := make([]domain.ResourceRelation, 0)
	for _, row := range r.rows {
		_, source := included[row.SourceResourceID]
		_, target := included[row.TargetResourceID]
		if source || target {
			out = append(out, row)
		}
	}
	return out, nil
}

func (r *fakeRelationRepo) ListByOrigin(_ context.Context, origin string, limit, offset int) ([]domain.ResourceRelation, error) {
	var out []domain.ResourceRelation
	for _, rel := range r.rows {
		if rel.Origin == origin {
			out = append(out, rel)
		}
	}
	return out, nil
}

func (r *fakeRelationRepo) UpdateTrustAndEvidence(_ context.Context, id, trustLevel string, evidenceRefs []string, verifiedAt *time.Time) error {
	for i := range r.rows {
		if r.rows[i].ID == id {
			r.rows[i].TrustLevel = trustLevel
			r.rows[i].EvidenceRefs = evidenceRefs
			r.rows[i].VerifiedAt = verifiedAt
			return nil
		}
	}
	return domain.ErrNotFound
}

func (r *fakeRelationRepo) DeleteByAIRunID(_ context.Context, aiRunID string) (int64, error) {
	var kept []domain.ResourceRelation
	var deleted int64
	for _, rel := range r.rows {
		if rel.AIRunID == aiRunID {
			deleted++
			continue
		}
		kept = append(kept, rel)
	}
	r.rows = kept
	return deleted, nil
}

func (r *fakeRelationRepo) CountByResourceID(_ context.Context, id string) (int64, error) {
	var count int64
	for _, row := range r.rows {
		if row.SourceResourceID == id || row.TargetResourceID == id {
			count++
		}
	}
	return count, nil
}

func topologyTestRepos() (*fakeAppRepo, *fakeResRepo, *fakeRelationRepo) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"payment": {ID: "app-1", Name: "payment", Environment: "prod"},
	}}
	resources := &fakeResRepo{rows: []domain.Resource{
		{ID: "res-1", ApplicationID: "app-1", Name: "gateway", ResourceType: "service", Region: "cn-north-4", SyncStatus: "active"},
		{ID: "res-2", ApplicationID: "app-1", Name: "database", ResourceType: "rds", CloudResourceType: "rds", Region: "cn-north-4", SyncStatus: "stale"},
	}}
	relations := &fakeRelationRepo{rows: []domain.ResourceRelation{{
		ID: "rel-1", SourceResourceID: "res-1", TargetResourceID: "res-2",
		RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual,
	}}}
	return apps, resources, relations
}

func TestTopologyService_GetTopologyUsesRegistryAndManualRelations(t *testing.T) {
	apps, resources, relations := topologyTestRepos()
	svc := NewTopologyService(apps, resources, relations, NoopAuditRecorder{})

	withoutStale, err := svc.GetTopology(context.Background(), TopologyQuery{ApplicationID: "app-1"})
	if err != nil {
		t.Fatalf("get topology: %v", err)
	}
	if len(withoutStale.Nodes) != 2 || len(withoutStale.Edges) != 1 {
		t.Fatalf("stale resource should be excluded: %+v", withoutStale)
	}

	topology, err := svc.GetTopology(context.Background(), TopologyQuery{ApplicationID: "app-1", IncludeStale: true})
	if err != nil {
		t.Fatalf("get topology with stale: %v", err)
	}
	if len(topology.Nodes) != 3 || len(topology.Edges) != 3 || topology.Meta.Truncated {
		t.Fatalf("unexpected topology: %+v", topology)
	}
	last := topology.Edges[len(topology.Edges)-1]
	if last.RelationType != domain.RelationDependsOn || last.Origin != domain.RelationOriginManual {
		t.Fatalf("manual relation missing: %+v", last)
	}

	filtered, err := svc.GetTopology(context.Background(), TopologyQuery{ApplicationID: "app-1", Keyword: "gateway"})
	if err != nil {
		t.Fatalf("filter topology: %v", err)
	}
	if len(filtered.Nodes) != 2 || filtered.Nodes[1].EntityID != "res-1" {
		t.Fatalf("unexpected filtered topology: %+v", filtered)
	}
}

func TestTopologyService_TruncatesLargeApplications(t *testing.T) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{"payment": {ID: "app-1", Name: "payment"}}}
	resources := &fakeResRepo{}
	for i := 0; i < maxTopologyResources+1; i++ {
		resources.rows = append(resources.rows, domain.Resource{ID: fmt.Sprintf("res-%d", i), ApplicationID: "app-1"})
	}
	svc := NewTopologyService(apps, resources, &fakeRelationRepo{}, NoopAuditRecorder{})
	topology, err := svc.GetTopology(context.Background(), TopologyQuery{ApplicationID: "app-1"})
	if err != nil {
		t.Fatalf("get topology: %v", err)
	}
	if !topology.Meta.Truncated || len(topology.Nodes) != maxTopologyResources+1 {
		t.Fatalf("expected explicit truncation: meta=%+v nodes=%d", topology.Meta, len(topology.Nodes))
	}
}

func TestTopologyService_CreateAndDeleteRelation(t *testing.T) {
	apps, resources, relations := topologyTestRepos()
	resources.rows[1].SyncStatus = "active"
	relations.rows = nil
	audit := &capturingAssetAudit{}
	svc := NewTopologyService(apps, resources, relations, audit)

	created, err := svc.CreateRelation(context.Background(), Actor{UserID: "user-1"}, CreateResourceRelationInput{
		SourceResourceID: "res-1", TargetResourceID: "res-2", RelationType: domain.RelationDependsOn,
	})
	if err != nil {
		t.Fatalf("create relation: %v", err)
	}
	if created.Origin != domain.RelationOriginManual || created.SourceName != "gateway" || created.TargetName != "database" {
		t.Fatalf("unexpected relation dto: %+v", created)
	}
	if len(audit.rows) != 1 || audit.rows[0].ResourceType != "resource_relation" {
		t.Fatalf("unexpected audit: %+v", audit.rows)
	}
	if _, err := svc.CreateRelation(context.Background(), Actor{}, CreateResourceRelationInput{
		SourceResourceID: "res-1", TargetResourceID: "res-2", RelationType: domain.RelationDependsOn,
	}); apperr.FromError(err).Code != apperr.CodeAlreadyExists {
		t.Fatalf("expected duplicate conflict, got %v", err)
	}
	if err := svc.DeleteRelation(context.Background(), created.ID, Actor{UserID: "user-1"}); err != nil {
		t.Fatalf("delete relation: %v", err)
	}
	if len(relations.rows) != 0 || len(audit.rows) != 2 {
		t.Fatalf("relation or delete audit missing: rows=%d audit=%d", len(relations.rows), len(audit.rows))
	}
}

func TestTopologyService_RejectsInvalidRelations(t *testing.T) {
	apps, resources, relations := topologyTestRepos()
	svc := NewTopologyService(apps, resources, relations, NoopAuditRecorder{})

	overConfidence := 1.5
	underConfidence := -0.1
	for name, input := range map[string]CreateResourceRelationInput{
		"self":             {SourceResourceID: "res-1", TargetResourceID: "res-1", RelationType: domain.RelationDependsOn},
		"type":             {SourceResourceID: "res-1", TargetResourceID: "res-2", RelationType: "calls"},
		"origin":           {SourceResourceID: "res-1", TargetResourceID: "res-2", RelationType: domain.RelationDependsOn, Origin: "guessed"},
		"confidence_over":  {SourceResourceID: "res-1", TargetResourceID: "res-2", RelationType: domain.RelationDependsOn, Confidence: &overConfidence},
		"confidence_under": {SourceResourceID: "res-1", TargetResourceID: "res-2", RelationType: domain.RelationDependsOn, Confidence: &underConfidence},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.CreateRelation(context.Background(), Actor{}, input)
			if apperr.FromError(err).Code != apperr.CodeInvalidArgument {
				t.Fatalf("expected invalid argument, got %v", err)
			}
		})
	}
}

// TestTopologyService_CreateWeaveRelation 覆盖编织通道写边（adr-huawei-native-first-sync §3.4，W1）：
// origin=ai_weave 合法、confidence/reasoning_summary/ai_run_id 随边持久化并透出到 DTO。
func TestTopologyService_CreateWeaveRelation(t *testing.T) {
	apps, resources, relations := topologyTestRepos()
	resources.rows[1].SyncStatus = "active"
	relations.rows = nil
	svc := NewTopologyService(apps, resources, relations, NoopAuditRecorder{})

	confidence := 0.65
	created, err := svc.CreateRelation(context.Background(), Actor{UserID: "weave-worker"}, CreateResourceRelationInput{
		SourceResourceID: "res-1", TargetResourceID: "res-2", RelationType: domain.RelationDependsOn,
		Origin:           domain.RelationOriginAIWeave,
		TrustLevel:       domain.TrustT1,
		Confidence:       &confidence,
		ReasoningSummary: "网段包含：双方处于同一 VPC",
		AIRunID:          "weave-run-test-1",
		EvidenceRefs:     []string{"ev-a"},
	})
	if err != nil {
		t.Fatalf("create weave relation: %v", err)
	}
	if created.Origin != domain.RelationOriginAIWeave || created.TrustLevel != domain.TrustT1 {
		t.Fatalf("unexpected weave dto provenance: %+v", created)
	}
	if created.Confidence == nil || *created.Confidence != confidence {
		t.Fatalf("confidence missing in dto: %+v", created.Confidence)
	}
	if created.ReasoningSummary == "" || created.AIRunID != "weave-run-test-1" {
		t.Fatalf("weave fields missing in dto: %+v", created)
	}
	// 编织通道不留人工操作者。
	if created.DecidedBy != "" {
		t.Fatalf("weave edge must not carry manual operator: %+v", created.DecidedBy)
	}

	// 空级别的编织边按 origin 默认推导为 T0（hypothesis 兜底）。
	relations.rows = nil
	hypothesis, err := svc.CreateRelation(context.Background(), Actor{}, CreateResourceRelationInput{
		SourceResourceID: "res-1", TargetResourceID: "res-2", RelationType: domain.RelationDependsOn,
		Origin: domain.RelationOriginAIWeave,
	})
	if err != nil {
		t.Fatalf("create hypothesis relation: %v", err)
	}
	if hypothesis.TrustLevel != domain.TrustT0 {
		t.Fatalf("empty trust on weave edge should default to T0, got %q", hypothesis.TrustLevel)
	}
}

func TestAssetService_DeleteResourceBlockedByRelation(t *testing.T) {
	apps, resources, relations := topologyTestRepos()
	svc := NewAssetService(apps, resources, nil, nil, nil, NoopAuditRecorder{}, relations)
	err := svc.DeleteResource(context.Background(), "res-1", Actor{UserID: "user-1"})
	if apperr.FromError(err).Code != apperr.CodeFailedPrecondition {
		t.Fatalf("expected failed precondition, got %v", err)
	}
	if len(resources.rows) != 2 {
		t.Fatal("related resource must not be deleted")
	}
}

// 显示层权威序去重（W5）：同三元组多边只渲染最高权威一条。

func topologyDedupCloudResources() []domain.Resource {
	return []domain.Resource{
		{ID: "ecs-1", ApplicationID: "app-1", Name: "ecs-a", ResourceType: "ecs",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1", Region: "cn-north-4",
			CloudResourceType: "ecs", CloudResourceID: "ecs-c1", SyncStatus: "active",
			Labels: map[string]string{"vpc_id": "vpc-c1"}},
		{ID: "vpc-1", ApplicationID: "app-1", Name: "vpc-a", ResourceType: "vpc",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1", Region: "cn-north-4",
			CloudResourceType: "vpc", CloudResourceID: "vpc-c1", SyncStatus: "active"},
	}
}

func countEdgesByTypeOrigin(edges []TopologyEdgeDTO, relType, origin string) int {
	n := 0
	for _, edge := range edges {
		if edge.RelationType == relType && edge.Origin == origin {
			n++
		}
	}
	return n
}

func TestTopologyDedupWeaveEdgeYieldsToDerivation(t *testing.T) {
	// verified 编织边与字段匹配派生同源同数据——同三元组在显示层只保留鲜活派生，
	// 编织边持久化留存（消费链路/审计）但不重复渲染。
	apps, resources, relations := topologyTestRepos()
	resources.rows = append(resources.rows, topologyDedupCloudResources()...)
	relations.rows = append(relations.rows, domain.ResourceRelation{
		ID: "rel-weave", SourceResourceID: "ecs-1", TargetResourceID: "vpc-1",
		RelationType: domain.RelationLocatedIn, Origin: domain.RelationOriginAIWeave, TrustLevel: domain.TrustT3,
	})
	svc := NewTopologyService(apps, resources, relations, NoopAuditRecorder{})

	topology, err := svc.GetTopology(context.Background(), TopologyQuery{ApplicationID: "app-1", IncludeStale: true})
	if err != nil {
		t.Fatalf("get topology: %v", err)
	}
	if got := countEdgesByTypeOrigin(topology.Edges, domain.RelationLocatedIn, domain.RelationOriginCloudSync); got != 1 {
		t.Fatalf("derived edge should render once, got %d", got)
	}
	if got := countEdgesByTypeOrigin(topology.Edges, domain.RelationLocatedIn, domain.RelationOriginAIWeave); got != 0 {
		t.Fatalf("redundant weave edge should yield display, got %d", got)
	}
}

func TestTopologyDedupManualEdgeBeatsDerivation(t *testing.T) {
	// manual 是最高权威——人工登记的同三元组边压制派生显示（权威序第 1 条）。
	apps, resources, relations := topologyTestRepos()
	resources.rows = append(resources.rows, topologyDedupCloudResources()...)
	relations.rows = append(relations.rows, domain.ResourceRelation{
		ID: "rel-manual-vpc", SourceResourceID: "ecs-1", TargetResourceID: "vpc-1",
		RelationType: domain.RelationLocatedIn, Origin: domain.RelationOriginManual, TrustLevel: domain.TrustT4,
	})
	svc := NewTopologyService(apps, resources, relations, NoopAuditRecorder{})

	topology, err := svc.GetTopology(context.Background(), TopologyQuery{ApplicationID: "app-1", IncludeStale: true})
	if err != nil {
		t.Fatalf("get topology: %v", err)
	}
	if got := countEdgesByTypeOrigin(topology.Edges, domain.RelationLocatedIn, domain.RelationOriginManual); got != 1 {
		t.Fatalf("manual edge should render, got %d", got)
	}
	if got := countEdgesByTypeOrigin(topology.Edges, domain.RelationLocatedIn, domain.RelationOriginCloudSync); got != 0 {
		t.Fatalf("derivation should yield to manual authority, got %d", got)
	}
}

func TestTopologyDedupNonOverlappingWeaveEdgeStillRenders(t *testing.T) {
	// 非派生覆盖的编织边（depends_on 推断）不受去重影响——编织的主价值通道。
	apps, resources, relations := topologyTestRepos()
	resources.rows = append(resources.rows, topologyDedupCloudResources()...)
	relations.rows = append(relations.rows, domain.ResourceRelation{
		ID: "rel-weave-dep", SourceResourceID: "ecs-1", TargetResourceID: "vpc-1",
		RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIWeave, TrustLevel: domain.TrustT1,
	})
	svc := NewTopologyService(apps, resources, relations, NoopAuditRecorder{})

	topology, err := svc.GetTopology(context.Background(), TopologyQuery{ApplicationID: "app-1", IncludeStale: true})
	if err != nil {
		t.Fatalf("get topology: %v", err)
	}
	if got := countEdgesByTypeOrigin(topology.Edges, domain.RelationDependsOn, domain.RelationOriginAIWeave); got != 1 {
		t.Fatalf("non-derivable weave edge should render, got %d", got)
	}
	// 派生 located_in 仍正常出现（不同三元组互不影响）。
	if got := countEdgesByTypeOrigin(topology.Edges, domain.RelationLocatedIn, domain.RelationOriginCloudSync); got != 1 {
		t.Fatalf("derived edge should render, got %d", got)
	}
}

// W-fix-1 结构前缀派生：EVS 复合 cloud_resource_id（<ecsUUID>-<device>）在查询期
// 派生 attached_to 边——与字段匹配验证器共享同一权威规则表（CloudIDPrefixRules）。
func TestTopologyDerivationEVSIDPrefixComposite(t *testing.T) {
	const ecsUUID = "3093ef14-1111-2222-3333-444455556666"
	apps, resources, relations := topologyTestRepos()
	resources.rows = append(resources.rows,
		domain.Resource{ID: "ecs-x", ApplicationID: "app-1", Name: "ecs-x", ResourceType: "ecs",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1", Region: "cn-south-1",
			CloudResourceType: "ecs", CloudResourceID: ecsUUID, SyncStatus: "active"},
		domain.Resource{ID: "evs-x", ApplicationID: "app-1", Name: "evs-x", ResourceType: "evs",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1", Region: "cn-south-1",
			CloudResourceType: "evs", CloudResourceID: ecsUUID + "-vda", SyncStatus: "active"},
		domain.Resource{ID: "evs-plain", ApplicationID: "app-1", Name: "evs-plain", ResourceType: "evs",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1", Region: "cn-south-1",
			CloudResourceType: "evs", CloudResourceID: "5eda3d75-5555-6666-7777-888899990000", SyncStatus: "active"},
	)
	svc := NewTopologyService(apps, resources, relations, NoopAuditRecorder{})

	topology, err := svc.GetTopology(context.Background(), TopologyQuery{ApplicationID: "app-1", IncludeStale: true})
	if err != nil {
		t.Fatalf("get topology: %v", err)
	}
	if got := countEdgesByTypeOrigin(topology.Edges, domain.RelationAttachedTo, domain.RelationOriginCloudSync); got != 1 {
		t.Fatalf("composite id should derive exactly one attached_to edge, got %d", got)
	}
	// 派生边方向：EVS→ECS（attached_to 语义方向）。
	for _, edge := range topology.Edges {
		if edge.RelationType == domain.RelationAttachedTo && edge.Origin == domain.RelationOriginCloudSync {
			if edge.SourceNodeID != "resource:evs-x" || edge.TargetNodeID != "resource:ecs-x" {
				t.Fatalf("derived edge direction wrong: %s -> %s", edge.SourceNodeID, edge.TargetNodeID)
			}
		}
	}
}

// 非复合形态（纯 UUID 卷 ID、服务器名风格卷名）不派生——多数 EVS 行如此，静默跳过。
func TestTopologyDerivationEVSIDPrefixNonCompositeSilent(t *testing.T) {
	apps, resources, relations := topologyTestRepos()
	resources.rows = append(resources.rows,
		domain.Resource{ID: "ecs-y", ApplicationID: "app-1", Name: "ecs-y", ResourceType: "ecs",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1", Region: "cn-south-1",
			CloudResourceType: "ecs", CloudResourceID: "3093ef14-1111-2222-3333-444455556666", SyncStatus: "active"},
		domain.Resource{ID: "evs-named", ApplicationID: "app-1", Name: "evs-named", ResourceType: "evs",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1", Region: "cn-south-1",
			CloudResourceType: "evs", CloudResourceID: "pvmom-ecs-prod-46d1k-volume-0000", SyncStatus: "active"},
	)
	svc := NewTopologyService(apps, resources, relations, NoopAuditRecorder{})

	topology, err := svc.GetTopology(context.Background(), TopologyQuery{ApplicationID: "app-1", IncludeStale: true})
	if err != nil {
		t.Fatalf("get topology: %v", err)
	}
	if got := countEdgesByTypeOrigin(topology.Edges, domain.RelationAttachedTo, domain.RelationOriginCloudSync); got != 0 {
		t.Fatalf("non-composite id must not derive, got %d", got)
	}
	if topology.Meta.UnresolvedRelationCount != 0 {
		t.Fatalf("non-composite id must not pollute unresolved count, got %d", topology.Meta.UnresolvedRelationCount)
	}
}
