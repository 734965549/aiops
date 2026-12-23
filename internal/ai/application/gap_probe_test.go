package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/evidence"
)

type recordingProbeRepo struct {
	rows      []*domain.GapProbeResult
	upsertErr error
}

func (r *recordingProbeRepo) Upsert(ctx context.Context, result *domain.GapProbeResult) error {
	if r.upsertErr != nil {
		return r.upsertErr
	}
	cp := *result
	r.rows = append(r.rows, &cp)
	return nil
}

func (r *recordingProbeRepo) ListLatest(ctx context.Context) ([]domain.GapProbeResult, error) {
	out := make([]domain.GapProbeResult, 0, len(r.rows))
	for _, row := range r.rows {
		out = append(out, *row)
	}
	return out, nil
}

func (r *recordingProbeRepo) DeleteExcept(ctx context.Context, probeType string, keepTargetKeys []string) error {
	keep := map[string]bool{}
	for _, key := range keepTargetKeys {
		keep[key] = true
	}
	out := make([]*domain.GapProbeResult, 0, len(r.rows))
	for _, row := range r.rows {
		if row.ProbeType == probeType && !keep[row.TargetKey] {
			continue
		}
		out = append(out, row)
	}
	r.rows = out
	return nil
}

func (r *recordingProbeRepo) byType(probeType string) []*domain.GapProbeResult {
	out := []*domain.GapProbeResult{}
	for _, row := range r.rows {
		if row.ProbeType == probeType {
			out = append(out, row)
		}
	}
	return out
}

type sigNozProbeStub struct {
	scan GapProbeSigNozScan
	err  error
}

func (s *sigNozProbeStub) ProbeK8sAttributes(ctx context.Context, window time.Duration) (GapProbeSigNozScan, error) {
	return s.scan, s.err
}

type fakeCCEProbe struct {
	clusters  []GapProbeCCECluster
	listErr   error
	forbidden map[string]bool
	probeErr  map[string]error
}

func (f *fakeCCEProbe) ListClusters(ctx context.Context) ([]GapProbeCCECluster, error) {
	return f.clusters, f.listErr
}

func (f *fakeCCEProbe) ProbePodsReadonly(ctx context.Context, cluster GapProbeCCECluster) (bool, error) {
	return f.forbidden[cluster.ClusterResourceID], f.probeErr[cluster.ClusterResourceID]
}

type fakeLTSProbe struct {
	targets []GapProbeLTSTarget
	err     error
}

func (f *fakeLTSProbe) ListLTSConfigStates(ctx context.Context) ([]GapProbeLTSTarget, error) {
	return f.targets, f.err
}

type fakeRDSParamsPort struct {
	result *RDSParametersEvidenceResult
	err    error
	gotQ   RDSParametersQuery
}

func (f *fakeRDSParamsPort) Query(ctx context.Context, userID string, q RDSParametersQuery) (*RDSParametersEvidenceResult, error) {
	f.gotQ = q
	return f.result, f.err
}

type fakeRDSInstanceSource struct {
	instances []GapProbeRDSInstance
	err       error
}

func (f *fakeRDSInstanceSource) ListRDSInstances(ctx context.Context) ([]GapProbeRDSInstance, error) {
	return f.instances, f.err
}

func TestProbeSigNozStatuses(t *testing.T) {
	completeScan := func(observed, bindable int) GapProbeSigNozScan {
		return GapProbeSigNozScan{Observed: observed, Bindable: bindable, AccountsTotal: 2, AccountsResolved: 2, SourcesTotal: 4, SourcesFailed: 0}
	}
	cases := []struct {
		name     string
		scan     GapProbeSigNozScan
		err      error
		want     string
		wantCode string
	}{
		{"bindable observed means ok", completeScan(10, 3), nil, domain.GapProbeStatusOK, evidence.GapSigNozK8sAttributesAbsent},
		{"observed without bindable means gap when scan complete", completeScan(10, 0), nil, domain.GapProbeStatusGap, evidence.GapSigNozK8sAttributesAbsent},
		{"no observations means unknown not ok", completeScan(0, 0), nil, domain.GapProbeStatusUnknown, evidence.GapSigNozK8sAttributesAbsent},
		{"scan failure means error", GapProbeSigNozScan{}, errors.New("boom"), domain.GapProbeStatusError, evidence.GapCollectorFailed},
		// 批次 G6：扫描完整性细分——
		{"all accounts unresolved means error not unknown", GapProbeSigNozScan{AccountsTotal: 2, AccountsResolved: 0}, nil, domain.GapProbeStatusError, evidence.GapCollectorFailed},
		{"all sources failed means error not unknown", GapProbeSigNozScan{AccountsTotal: 2, AccountsResolved: 2, SourcesTotal: 4, SourcesFailed: 4}, nil, domain.GapProbeStatusError, evidence.GapCollectorFailed},
		{"partial scan must not overflow into gap", GapProbeSigNozScan{Observed: 10, Bindable: 0, AccountsTotal: 2, AccountsResolved: 1, SourcesTotal: 2, SourcesFailed: 0}, nil, domain.GapProbeStatusUnknown, evidence.GapSigNozK8sAttributesAbsent},
		{"partial scan with source failure must not overflow into gap", GapProbeSigNozScan{Observed: 10, Bindable: 0, AccountsTotal: 2, AccountsResolved: 2, SourcesTotal: 4, SourcesFailed: 1}, nil, domain.GapProbeStatusUnknown, evidence.GapSigNozK8sAttributesAbsent},
		{"partial scan with bindable still ok", GapProbeSigNozScan{Observed: 10, Bindable: 2, AccountsTotal: 2, AccountsResolved: 1, SourcesTotal: 2}, nil, domain.GapProbeStatusOK, evidence.GapSigNozK8sAttributesAbsent},
		{"no accounts configured means unknown not error", GapProbeSigNozScan{AccountsTotal: 0}, nil, domain.GapProbeStatusUnknown, evidence.GapSigNozK8sAttributesAbsent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &recordingProbeRepo{}
			svc := NewGapProbeService(repo)
			svc.SetSigNoz(&sigNozProbeStub{scan: tc.scan, err: tc.err})
			summary := svc.RunOnce(context.Background())
			rows := repo.byType(domain.GapProbeTypeSigNozK8sAttributes)
			if len(rows) != 1 {
				t.Fatalf("expected 1 row, got %d", len(rows))
			}
			if rows[0].Status != tc.want {
				t.Fatalf("status = %s, want %s", rows[0].Status, tc.want)
			}
			if rows[0].GapCode != tc.wantCode {
				t.Fatalf("gap code = %q, want %q", rows[0].GapCode, tc.wantCode)
			}
			if summary.Targets != 1 {
				t.Fatalf("summary targets wrong: %+v", summary)
			}
		})
	}
}

func TestProbeCCEForbiddenIsGapNotError(t *testing.T) {
	repo := &recordingProbeRepo{}
	svc := NewGapProbeService(repo)
	svc.SetCCE(&fakeCCEProbe{
		clusters: []GapProbeCCECluster{
			{AccountID: "acc1", ClusterResourceID: "cluster-a", Region: "cn-test"},
			{AccountID: "acc1", ClusterResourceID: "cluster-b", Region: "cn-test"},
			{AccountID: "acc1", ClusterResourceID: "cluster-c", Region: "cn-test"},
		},
		forbidden: map[string]bool{"cluster-a": true},
		probeErr: map[string]error{
			"cluster-a": errors.New("forbidden"),
			"cluster-b": errors.New("network timeout"),
		},
	})
	summary := svc.RunOnce(context.Background())
	rows := repo.byType(domain.GapProbeTypeCCERBACPods)
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rows))
	}
	byTarget := map[string]*domain.GapProbeResult{}
	for _, row := range rows {
		byTarget[row.TargetKey] = row
	}
	if byTarget["cce:acc1/cluster-a"].Status != domain.GapProbeStatusGap {
		t.Fatalf("forbidden should be gap: %+v", byTarget["cce:acc1/cluster-a"])
	}
	if byTarget["cce:acc1/cluster-b"].Status != domain.GapProbeStatusError {
		t.Fatalf("non-forbidden failure should be error not gap: %+v", byTarget["cce:acc1/cluster-b"])
	}
	if byTarget["cce:acc1/cluster-b"].GapCode != evidence.GapCollectorFailed {
		t.Fatalf("non-forbidden failure must use collector_failed, not cce_rbac_denied: %+v", byTarget["cce:acc1/cluster-b"])
	}
	if !strings.Contains(string(byTarget["cce:acc1/cluster-b"].Detail), "network timeout") {
		t.Fatalf("error detail must carry real failure: %s", byTarget["cce:acc1/cluster-b"].Detail)
	}
	if byTarget["cce:acc1/cluster-a"].GapCode != evidence.GapCCERBACDenied {
		t.Fatalf("forbidden gap keeps cce_rbac_denied: %+v", byTarget["cce:acc1/cluster-a"])
	}
	if byTarget["cce:acc1/cluster-c"].Status != domain.GapProbeStatusOK {
		t.Fatalf("successful probe should be ok: %+v", byTarget["cce:acc1/cluster-c"])
	}
	if summary.Gap != 1 || summary.Error != 1 || summary.OK != 1 {
		t.Fatalf("summary wrong: %+v", summary)
	}
}

func TestProbeCCEEnumerationFailure(t *testing.T) {
	repo := &recordingProbeRepo{}
	svc := NewGapProbeService(repo)
	svc.SetCCE(&fakeCCEProbe{listErr: errors.New("db down")})
	svc.RunOnce(context.Background())
	rows := repo.byType(domain.GapProbeTypeCCERBACPods)
	if len(rows) != 1 || rows[0].Status != domain.GapProbeStatusError {
		t.Fatalf("enumeration failure should produce one error row: %+v", rows)
	}
	if rows[0].GapCode != evidence.GapCollectorFailed {
		t.Fatalf("enumeration failure must use collector_failed: %+v", rows[0])
	}
}

func TestProbeLTS(t *testing.T) {
	repo := &recordingProbeRepo{}
	svc := NewGapProbeService(repo)
	svc.SetLTS(&fakeLTSProbe{targets: []GapProbeLTSTarget{
		{AccountID: "acc1", Configured: true},
		{AccountID: "acc2", Configured: false},
	}})
	svc.RunOnce(context.Background())
	rows := repo.byType(domain.GapProbeTypeLTSConfig)
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	byTarget := map[string]*domain.GapProbeResult{}
	for _, row := range rows {
		byTarget[row.TargetKey] = row
	}
	if byTarget["lts:acc1"].Status != domain.GapProbeStatusOK {
		t.Fatalf("configured account should be ok: %+v", byTarget["lts:acc1"])
	}
	if byTarget["lts:acc2"].Status != domain.GapProbeStatusGap {
		t.Fatalf("unconfigured account should be gap: %+v", byTarget["lts:acc2"])
	}
}

func rdsParamsResult(status string, params []RDSParameterValue, missing []string) *RDSParametersEvidenceResult {
	return &RDSParametersEvidenceResult{
		Status:       status,
		Parameters:   params,
		MissingNames: missing,
	}
}

func TestProbeRDSStatuses(t *testing.T) {
	cases := []struct {
		name   string
		result *RDSParametersEvidenceResult
		err    error
		want   string
	}{
		{
			"log_disconnections off is gap",
			rdsParamsResult(EvidenceStatusOK, []RDSParameterValue{{Name: "log_disconnections", Value: "off"}}, nil),
			nil, domain.GapProbeStatusGap,
		},
		{
			"log_disconnections on is ok",
			rdsParamsResult(EvidenceStatusOK, []RDSParameterValue{{Name: "log_disconnections", Value: "on"}}, nil),
			nil, domain.GapProbeStatusOK,
		},
		{
			"parameter absent is unknown",
			rdsParamsResult(EvidenceStatusOK, nil, []string{"log_disconnections"}),
			nil, domain.GapProbeStatusUnknown,
		},
		{
			"query degraded is error",
			rdsParamsResult(EvidenceStatusError, nil, nil),
			nil, domain.GapProbeStatusError,
		},
		{
			"transport error is error",
			nil, errors.New("boom"),
			domain.GapProbeStatusError,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &recordingProbeRepo{}
			svc := NewGapProbeService(repo)
			port := &fakeRDSParamsPort{result: tc.result, err: tc.err}
			svc.SetRDS(port, &fakeRDSInstanceSource{instances: []GapProbeRDSInstance{
				{AccountID: "acc1", Region: "cn-test", InstanceID: "inst-1"},
			}})
			svc.RunOnce(context.Background())
			rows := repo.byType(domain.GapProbeTypeRDSParameters)
			if len(rows) != 1 {
				t.Fatalf("expected 1 row, got %d", len(rows))
			}
			if rows[0].Status != tc.want {
				t.Fatalf("status = %s, want %s", rows[0].Status, tc.want)
			}
			if rows[0].TargetKey != "rds:acc1/inst-1" {
				t.Fatalf("target key wrong: %s", rows[0].TargetKey)
			}
			wantCode := evidence.GapRDSLogDisconnectionsOff
			if tc.want == domain.GapProbeStatusError {
				wantCode = evidence.GapCollectorFailed
			}
			if rows[0].GapCode != wantCode {
				t.Fatalf("gap code = %q, want %q", rows[0].GapCode, wantCode)
			}
			// 探测以系统上下文调用：userID 为空（采集器约定空 user 跳过用户态授权）。
			if port.gotQ.InstanceID != "inst-1" || len(port.gotQ.Names) != 1 || port.gotQ.Names[0] != "log_disconnections" {
				t.Fatalf("query wrong: %+v", port.gotQ)
			}
		})
	}
}

func TestProbePrunesStaleTargets(t *testing.T) {
	repo := &recordingProbeRepo{rows: []*domain.GapProbeResult{
		{ProbeType: domain.GapProbeTypeRDSParameters, TargetKey: "rds:acc1/stale-mysql", GapCode: evidence.GapRDSLogDisconnectionsOff, Status: domain.GapProbeStatusUnknown},
		{ProbeType: domain.GapProbeTypeCCERBACPods, TargetKey: "cce:acc1/cluster-keep", GapCode: evidence.GapCCERBACDenied, Status: domain.GapProbeStatusOK},
	}}
	svc := NewGapProbeService(repo)
	svc.SetRDS(&fakeRDSParamsPort{result: rdsParamsResult(EvidenceStatusOK, []RDSParameterValue{{Name: "log_disconnections", Value: "on"}}, nil)},
		&fakeRDSInstanceSource{instances: []GapProbeRDSInstance{{AccountID: "acc1", Region: "cn-test", InstanceID: "inst-1"}}})
	svc.RunOnce(context.Background())
	rows := repo.byType(domain.GapProbeTypeRDSParameters)
	if len(rows) != 1 || rows[0].TargetKey != "rds:acc1/inst-1" {
		t.Fatalf("stale rds target must be pruned: %+v", rows)
	}
	if len(repo.byType(domain.GapProbeTypeCCERBACPods)) != 1 {
		t.Fatalf("other probe types must not be pruned: %+v", repo.rows)
	}
}

func TestProbeNilPortsProduceNoRows(t *testing.T) {
	repo := &recordingProbeRepo{}
	svc := NewGapProbeService(repo)
	summary := svc.RunOnce(context.Background())
	if summary.Targets != 0 || len(repo.rows) != 0 {
		t.Fatalf("nil ports should produce no rows: %+v", summary)
	}
}

func TestProbeUpsertFailureCounted(t *testing.T) {
	repo := &recordingProbeRepo{upsertErr: errors.New("db down")}
	svc := NewGapProbeService(repo)
	svc.SetSigNoz(&sigNozProbeStub{scan: GapProbeSigNozScan{Observed: 5, Bindable: 1, AccountsTotal: 1, AccountsResolved: 1, SourcesTotal: 2}})
	summary := svc.RunOnce(context.Background())
	if summary.UpsertErr != 1 || summary.Upserted != 0 {
		t.Fatalf("upsert failure should be counted: %+v", summary)
	}
}
