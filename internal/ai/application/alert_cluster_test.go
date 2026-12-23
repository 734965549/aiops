package application

import (
	"context"
	"errors"
	"testing"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeClusterAlerts struct {
	anchor     *AlertContext
	candidates []*AlertContext
	err        error
	lastQuery  AlertClusterReaderQuery
}

func (f *fakeClusterAlerts) GetForAnalysis(context.Context, string, string) (*AlertContext, error) {
	if f.anchor == nil {
		return nil, apperr.New(apperr.CodeNotFound, "alert not found")
	}
	return f.anchor, nil
}

func (f *fakeClusterAlerts) ListForCluster(_ context.Context, _ string, q AlertClusterReaderQuery) ([]*AlertContext, error) {
	f.lastQuery = q
	if f.err != nil {
		return nil, f.err
	}
	return f.candidates, nil
}

type fakeClusterTopology struct {
	result *CMDBTopologyResult
	err    error
	query  CMDBTopologyQuery
}

func (f *fakeClusterTopology) Get(_ context.Context, _ string, q CMDBTopologyQuery) (*CMDBTopologyResult, error) {
	f.query = q
	return f.result, f.err
}

func clusterAlert(id, name, appID, resourceID string, labels map[string]string) *AlertContext {
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC).Unix()
	return &AlertContext{
		ID: id, Name: name, Severity: "p1", Status: "firing",
		ApplicationID: appID, ApplicationName: appID,
		ResourceID: resourceID, ResourceName: resourceID, ResourceType: "ecs",
		OccurrenceCount: 1, FirstSeenAt: base, LastSeenAt: base + 60,
		Labels: labels,
	}
}

func TestAlertClusterGroupsRootCausesAndBlastRadius(t *testing.T) {
	anchor := clusterAlert("a1", "HighCPU", "app1", "r1", map[string]string{"cluster_id": "c1", "cloud_resource_id": "cloud-r1"})
	alerts := &fakeClusterAlerts{
		anchor: anchor,
		candidates: []*AlertContext{
			anchor,
			clusterAlert("a2", "HighCPU", "app1", "r2", map[string]string{"cluster_id": "c1", "cloud_resource_id": "cloud-r2"}),
			clusterAlert("a3", "DiskFull", "app1", "r1", nil),
			clusterAlert("a4", "HighCPU", "app1", "r3", map[string]string{"cluster_id": "c1"}),
		},
	}
	topo := &fakeClusterTopology{result: &CMDBTopologyResult{
		Status: EvidenceStatusOK, AnchorResourceID: "r1",
		Nodes: []CMDBTopologyNode{
			{ResourceID: "r1", Name: "ecs-api", ResourceType: "ecs", TrustLevel: "T1"},
			{ResourceID: "r2", Name: "rds-main", ResourceType: "rds", TrustLevel: "T1"},
			{ResourceID: "r3", Name: "elb-edge", ResourceType: "elb", TrustLevel: "T1"},
			{ResourceID: "r4", Name: "far-node", ResourceType: "ecs", TrustLevel: "T1"},
		},
		Edges: []CMDBTopologyEdge{
			{SourceResourceID: "r1", SourceName: "ecs-api", TargetResourceID: "r2", TargetName: "rds-main", RelationType: "depends_on", Origin: "ai_weave", TrustLevel: "T1"},
			{SourceResourceID: "r2", SourceName: "rds-main", TargetResourceID: "r3", TargetName: "elb-edge", RelationType: "depends_on", Origin: "cloud_sync", TrustLevel: "T1"},
			{SourceResourceID: "r3", SourceName: "elb-edge", TargetResourceID: "r4", TargetName: "far-node", RelationType: "depends_on", Origin: "cloud_sync", TrustLevel: "T1"},
		},
	}}
	svc := NewAlertClusterService(alerts, topo)
	svc.now = func() time.Time { return time.Date(2026, 1, 1, 12, 10, 0, 0, time.UTC) }
	out, err := svc.AnalyzeCluster(context.Background(), "u1", AlertClusterInput{AlertID: "a1", WindowMinutes: 60})
	if err != nil {
		t.Fatalf("analyze cluster: %v", err)
	}
	if len(out.Alerts) != 4 || !out.Alerts[0].IsAnchor || out.Alerts[0].AlertID != "a1" {
		t.Fatalf("unexpected alerts: %+v", out.Alerts)
	}
	if alerts.lastQuery.ApplicationID != "app1" || alerts.lastQuery.ResourceID != "r1" || alerts.lastQuery.Limit != AlertClusterDefaultMaxAlerts {
		t.Fatalf("unexpected cluster query: %+v", alerts.lastQuery)
	}
	hasGroup := map[string]bool{}
	for _, g := range out.Groups {
		hasGroup[g.GroupKey] = len(g.AlertIDs) >= 2
	}
	for _, key := range []string{"application:app1", "resource:r1", "alert_name:HighCPU", "label:cluster_id=c1"} {
		if !hasGroup[key] {
			t.Fatalf("expected group %s, got groups=%+v", key, out.Groups)
		}
	}
	codes := map[string]bool{}
	for _, c := range out.RootCauseCandidates {
		codes[c.Code] = true
	}
	for _, code := range []string{"shared_resource_scope", "shared_application_scope", "shared_rule_scope"} {
		if !codes[code] {
			t.Fatalf("expected candidate %s, got %+v", code, out.RootCauseCandidates)
		}
	}
	// 拓扑爆炸半径：r1(0)->r2(1)->r3(2)，r4 超出 2 跳不纳入。
	if out.BlastRadius.Status != EvidenceStatusOK || out.BlastRadius.AnchorResourceID != "r1" {
		t.Fatalf("unexpected blast radius meta: %+v", out.BlastRadius)
	}
	nodes := map[string]AlertClusterBlastNode{}
	for _, n := range out.BlastRadius.Nodes {
		nodes[n.ResourceID] = n
	}
	if len(nodes) != 3 || nodes["r1"].Depth != 0 || nodes["r2"].Depth != 1 || nodes["r3"].Depth != 2 {
		t.Fatalf("unexpected blast nodes: %+v", out.BlastRadius.Nodes)
	}
	if _, ok := nodes["r4"]; ok {
		t.Fatal("node beyond 2 hops must not be included in blast radius")
	}
	if len(nodes["r1"].AlertIDs) != 2 || len(nodes["r2"].AlertIDs) != 1 || len(nodes["r3"].AlertIDs) != 1 {
		t.Fatalf("alert mapping on blast nodes wrong: %+v", nodes)
	}
	if len(out.BlastRadius.Edges) != 2 {
		t.Fatalf("expected 2 blast edges, got %+v", out.BlastRadius.Edges)
	}
	if topo.query.ResourceID != "r1" || topo.query.ApplicationID != "app1" || topo.query.CloudResourceID != "cloud-r1" {
		t.Fatalf("unexpected topology query: %+v", topo.query)
	}
}

func TestAlertClusterSingleAlertWithoutTopology(t *testing.T) {
	anchor := clusterAlert("a1", "HighCPU", "app1", "r1", nil)
	alerts := &fakeClusterAlerts{anchor: anchor, candidates: []*AlertContext{anchor}}
	svc := NewAlertClusterService(alerts, nil)
	svc.now = func() time.Time { return time.Date(2026, 1, 1, 12, 10, 0, 0, time.UTC) }
	out, err := svc.AnalyzeCluster(context.Background(), "u1", AlertClusterInput{AlertID: "a1"})
	if err != nil {
		t.Fatalf("analyze cluster: %v", err)
	}
	if len(out.Alerts) != 1 || out.RootCauseCandidates[0].Code != "single_alert_scope" {
		t.Fatalf("expected single alert candidate: %+v", out.RootCauseCandidates)
	}
	if out.BlastRadius.Status != "skipped" || len(out.BlastRadius.Nodes) != 1 || out.BlastRadius.Nodes[0].Relation != "anchor" {
		t.Fatalf("unexpected skipped blast radius: %+v", out.BlastRadius)
	}
	if out.WindowMinutes != AlertClusterDefaultWindowMinutes {
		t.Fatalf("expected default window, got %d", out.WindowMinutes)
	}
}

func TestAlertClusterReaderFailureDegrades(t *testing.T) {
	anchor := clusterAlert("a1", "HighCPU", "app1", "r1", nil)
	alerts := &fakeClusterAlerts{anchor: anchor, err: errors.New("db down")}
	svc := NewAlertClusterService(alerts, &fakeClusterTopology{err: errors.New("topology down")})
	svc.now = func() time.Time { return time.Date(2026, 1, 1, 12, 10, 0, 0, time.UTC) }
	out, err := svc.AnalyzeCluster(context.Background(), "u1", AlertClusterInput{AlertID: "a1"})
	if err != nil {
		t.Fatalf("degraded analysis must still return anchor result: %v", err)
	}
	lims := map[string]bool{}
	for _, l := range out.Limitations {
		lims[l] = true
	}
	if !lims["related_alert_query_failed"] || !lims["topology_query_failed"] {
		t.Fatalf("expected degradation limitations, got %+v", out.Limitations)
	}
	if out.BlastRadius.Status != "error" || len(out.Alerts) != 1 {
		t.Fatalf("unexpected degraded result: %+v", out)
	}
}

func TestAlertClusterValidation(t *testing.T) {
	svc := NewAlertClusterService(&fakeClusterAlerts{}, nil)
	if _, err := svc.AnalyzeCluster(context.Background(), "u1", AlertClusterInput{AlertID: " "}); apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("expected invalid argument, got %v", err)
	}
	if _, err := svc.AnalyzeCluster(context.Background(), "u1", AlertClusterInput{AlertID: "a1", WindowMinutes: 2000}); apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("expected invalid argument for huge window, got %v", err)
	}
}
