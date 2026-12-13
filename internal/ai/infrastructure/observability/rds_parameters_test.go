package observability

import (
	"context"
	"testing"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	huawei "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

type fakeRDSParametersClient struct {
	params   []rdsmodel.ConfigurationParameter
	err      error
	instance string
	calls    int
}

func (f *fakeRDSParametersClient) ShowInstanceConfiguration(_ context.Context, _ huawei.AKSKCredential, _, _, instanceID string) ([]rdsmodel.ConfigurationParameter, error) {
	f.calls++
	f.instance = instanceID
	return f.params, f.err
}

func rdsParametersCollectorForTest(client huawei.RDSParametersClient, snapshot *obsdomain.AccountSnapshot, access *fakeAccountAccess) *RDSParametersCollector {
	collector := NewRDSParametersCollector(
		&fakeAccountResolver{snapshot: snapshot},
		&fakeAKSKResolver{cred: huawei.AKSKCredential{}},
		client, access, time.Second,
	)
	return collector
}

func testRDSSnapshot() *obsdomain.AccountSnapshot {
	return &obsdomain.AccountSnapshot{
		AccountID: "acc-1", AuthType: "ak_sk", OwnerTeam: "sre",
		Regions: []string{"cn-north-4"}, ProjectID: "p-1", Provider: "huawei",
	}
}

func TestRDSParametersCollectorFiltersWhitelistAndMissing(t *testing.T) {
	client := &fakeRDSParametersClient{params: []rdsmodel.ConfigurationParameter{
		{Name: "log_disconnections", Value: "on", RestartRequired: false, Readonly: false},
		{Name: "statement_timeout", Value: "0", Type: rdsmodel.GetConfigurationParameterTypeEnum().INTEGER},
		{Name: "shared_buffers", Value: "128MB"}, // 非白名单实例参数不得进入证据
	}}
	collector := rdsParametersCollectorForTest(client, testRDSSnapshot(), &fakeAccountAccess{})
	result, err := collector.Query(context.Background(), "u-1", aiapp.RDSParametersQuery{
		AccountID: "acc-1", Region: "cn-north-4", InstanceID: "inst-1",
		Names: []string{"log_disconnections", "statement_timeout", "idle_session_timeout"},
	})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("status: %+v", result)
	}
	if len(result.Parameters) != 2 {
		t.Fatalf("parameters filtered to whitelist+returned only: %+v", result.Parameters)
	}
	for _, p := range result.Parameters {
		if p.Name == "shared_buffers" {
			t.Fatalf("non-whitelisted instance parameter leaked into evidence")
		}
	}
	if len(result.MissingNames) != 1 || result.MissingNames[0] != "idle_session_timeout" {
		t.Fatalf("missing names: %+v", result.MissingNames)
	}
	if client.instance != "inst-1" || client.calls != 1 {
		t.Fatalf("client invocation: %+v", client)
	}
}

func TestRDSParametersCollectorDefaultsToFullWhitelist(t *testing.T) {
	client := &fakeRDSParametersClient{params: []rdsmodel.ConfigurationParameter{
		{Name: "max_connections", Value: "2000"},
	}}
	collector := rdsParametersCollectorForTest(client, testRDSSnapshot(), &fakeAccountAccess{})
	result, err := collector.Query(context.Background(), "u-1", aiapp.RDSParametersQuery{
		AccountID: "acc-1", Region: "cn-north-4", InstanceID: "inst-1",
	})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(result.RequestedNames) != len(rdsParametersWhitelistExpected()) {
		t.Fatalf("empty names must expand to full whitelist: %+v", result.RequestedNames)
	}
	if len(result.Parameters) != 1 || result.Parameters[0].Name != "max_connections" {
		t.Fatalf("parameters: %+v", result.Parameters)
	}
}

func rdsParametersWhitelistExpected() []string {
	out := make([]string, 0)
	for _, name := range []string{
		"log_connections", "log_disconnections", "log_min_messages", "log_min_duration_statement",
		"log_line_prefix", "idle_in_transaction_session_timeout", "idle_session_timeout",
		"statement_timeout", "lock_timeout", "max_connections",
	} {
		out = append(out, name)
	}
	return out
}

func TestRDSParametersCollectorDegradesWithoutAccount(t *testing.T) {
	collector := rdsParametersCollectorForTest(&fakeRDSParametersClient{}, nil, &fakeAccountAccess{})
	result, err := collector.Query(context.Background(), "u-1", aiapp.RDSParametersQuery{
		AccountID: "missing", Region: "cn-north-4", InstanceID: "inst-1",
	})
	if err != nil {
		t.Fatalf("degradation must not error: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusError {
		t.Fatalf("missing account must degrade: %+v", result)
	}
	// 无坐标：skipped。
	result, _ = collector.Query(context.Background(), "u-1", aiapp.RDSParametersQuery{})
	if result.Status != aiapp.EvidenceStatusSkipped {
		t.Fatalf("no coordinates must skip: %+v", result)
	}
}

func TestRDSParametersWhitelistEnforcement(t *testing.T) {
	for _, name := range []string{"log_disconnections", "STATEMENT_TIMEOUT", " max_connections "} {
		if !aiapp.RDSParametersWhitelisted(name) {
			t.Errorf("%q must be whitelisted", name)
		}
	}
	for _, name := range []string{"shared_buffers", "work_mem", "", "log_statement"} {
		if aiapp.RDSParametersWhitelisted(name) {
			t.Errorf("%q must not be whitelisted", name)
		}
	}
}
