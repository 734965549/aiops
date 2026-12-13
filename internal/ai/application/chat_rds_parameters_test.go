package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
)

// buildRDSParametersQuery 参数解析：白名单强制 + 坐标回退（P1-6 design §7.2）。
func TestBuildRDSParametersQueryWhitelist(t *testing.T) {
	alert := &AlertContext{Labels: map[string]string{
		"account_id": "acc-1", "region": "cn-test", "rds_instance_id": "inst-1",
	}}
	// 白名单内参数名通过。
	query, status, _ := buildRDSParametersQuery(alert, nil, map[string]any{
		"names": []any{"log_disconnections", "statement_timeout"},
	}, "Asia/Shanghai")
	if status != "" {
		t.Fatalf("whitelisted names rejected: %s", status)
	}
	if len(query.Names) != 2 || query.InstanceID != "inst-1" || query.AccountID != "acc-1" {
		t.Fatalf("unexpected query: %+v", query)
	}
	// 非白名单名整体拒绝。
	_, status, reason := buildRDSParametersQuery(alert, nil, map[string]any{
		"names": []any{"log_disconnections", "shared_buffers"},
	}, "Asia/Shanghai")
	if status != chatObservationStatusInvalidArgument || !strings.Contains(reason, "shared_buffers") {
		t.Fatalf("non-whitelisted name must be rejected: %s %s", status, reason)
	}
	// 空 names 合法（取白名单全集，由端口展开）。
	_, status, _ = buildRDSParametersQuery(alert, nil, map[string]any{}, "Asia/Shanghai")
	if status != "" {
		t.Fatalf("empty names must be valid: %s", status)
	}
}

func TestFinalizeRDSParametersEvidenceFailClosed(t *testing.T) {
	ctx := context.Background()
	query := PostgresEvidenceQuery{AccountID: "acc-1", Region: "cn-test", InstanceID: "inst-1", ResourceID: "res-1"}
	in := &RDSParametersEvidenceResult{
		Status: EvidenceStatusOK, InstanceID: "inst-1",
		Parameters: []RDSParameterValue{{Name: "log_disconnections", Value: "on"}},
	}
	// store 为 nil：fail-closed，不进模型。
	out := finalizeRDSParametersEvidence(ctx, nil, query, in, 0)
	if out.Status != EvidenceStatusError || out.EvidenceID != "" {
		t.Fatalf("nil store must fail closed: %+v", out)
	}
	// 正常落库：签发 evidence_id 并保留参数。
	store := &fakePostgresEvidenceStore{}
	out = finalizeRDSParametersEvidence(ctx, store, query, in, 0)
	if out.Status != EvidenceStatusOK || out.EvidenceID == "" || store.rdsParamsCalls != 1 {
		t.Fatalf("persisted evidence: %+v calls=%d", out, store.rdsParamsCalls)
	}
	if store.savedRDSParams == nil || len(store.savedRDSParams.Parameters) != 1 {
		t.Fatalf("snapshot payload missing parameters: %+v", store.savedRDSParams)
	}
	// 非 ok 输入不落库、不签发。
	inErr := &RDSParametersEvidenceResult{Status: EvidenceStatusError, Reason: "boom"}
	out = finalizeRDSParametersEvidence(ctx, store, query, inErr, 0)
	if out.EvidenceID != "" || out.Status != EvidenceStatusError {
		t.Fatalf("error input must not persist: %+v", out)
	}
}

type fakeRDSParametersPort struct {
	result *RDSParametersEvidenceResult
	err    error
	query  RDSParametersQuery
}

func (f *fakeRDSParametersPort) Query(_ context.Context, _ string, q RDSParametersQuery) (*RDSParametersEvidenceResult, error) {
	f.query = q
	return f.result, f.err
}

func TestRefreshRDSParametersObservation(t *testing.T) {
	svc := &ChatService{}
	svc.tools = &fakeChatToolGateway{}
	store := &fakePostgresEvidenceStore{}
	svc.postgresStore = store
	port := &fakeRDSParametersPort{result: &RDSParametersEvidenceResult{
		Status: EvidenceStatusOK, InstanceID: "inst-1",
		Parameters:   []RDSParameterValue{{Name: "log_disconnections", Value: "off"}},
		MissingNames: []string{"idle_session_timeout"},
	}}
	svc.SetRDSParameters(port)
	session := &domain.Session{SessionID: "s-1"}
	data := &chatContextData{
		Alert: &AlertContext{Labels: map[string]string{
			"account_id": "acc-1", "region": "cn-test", "rds_instance_id": "inst-1",
		}},
	}
	ok := svc.refreshRDSParametersObservation(context.Background(), "u-1", session, data, map[string]any{
		"names": []any{"log_disconnections", "idle_session_timeout"},
	})
	if !ok {
		t.Fatalf("executor must succeed with ok evidence")
	}
	if port.query.InstanceID != "inst-1" || len(port.query.Names) != 2 {
		t.Fatalf("port query not derived: %+v", port.query)
	}
	// 信封已进入上下文，覆盖度可检测。
	found := false
	for _, env := range data.EvidenceItems {
		if env.Type == "rds_parameters" && env.EvidenceID != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("rds_parameters envelope missing from context")
	}
	// 观测携带缺失项与提示。
	if len(data.Observations) == 0 {
		t.Fatalf("tool result observation missing")
	}
}

func TestRefreshRDSParametersObservationRejectsNonWhitelist(t *testing.T) {
	svc := &ChatService{}
	svc.tools = &fakeChatToolGateway{}
	svc.SetRDSParameters(&fakeRDSParametersPort{result: &RDSParametersEvidenceResult{Status: EvidenceStatusOK}})
	session := &domain.Session{SessionID: "s-1"}
	data := &chatContextData{
		Alert: &AlertContext{Labels: map[string]string{
			"account_id": "acc-1", "region": "cn-test", "rds_instance_id": "inst-1",
		}},
	}
	ok := svc.refreshRDSParametersObservation(context.Background(), "u-1", session, data, map[string]any{
		"names": []any{"shared_buffers"},
	})
	if ok {
		t.Fatalf("non-whitelisted parameter must not execute")
	}
}

// 覆盖度：rds_parameters 条目按信封检测（P1-6）。
func TestCoverageV2RDSParametersItem(t *testing.T) {
	coverage := evaluatePostgresLongTransactionProfile(gapTestData(&PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1"}))
	item := gapItems(coverage)["rds_parameters"]
	if item.Status != EvidenceCoverageOptional || item.GapTool != "rds.parameters.query" {
		t.Fatalf("rds_parameters without envelope: %+v", item)
	}
	data := gapTestData(&PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1"})
	appendEvidenceEnvelope(data, EvidenceEnvelope{
		EvidenceID: "ev-rp", Type: "rds_parameters", Status: EvidenceStatusOK,
		Payload: &RDSParametersEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-rp"},
	})
	coverage = evaluatePostgresLongTransactionProfile(data)
	item = gapItems(coverage)["rds_parameters"]
	if item.Status != EvidenceCoverageOK || item.GapTool != "" || item.EvidenceID != "ev-rp" {
		t.Fatalf("rds_parameters with ok envelope: %+v", item)
	}
}
