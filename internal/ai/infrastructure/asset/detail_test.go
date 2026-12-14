package asset

import (
	"context"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeDetailReader struct {
	items []assetapp.AgentAssetDetail
	err   error
	gotQ  assetapp.AgentAssetDetailQuery
}

func (f *fakeDetailReader) GetAssetDetailsForAgent(_ context.Context, _ string, q assetapp.AgentAssetDetailQuery) ([]assetapp.AgentAssetDetail, error) {
	f.gotQ = q
	return f.items, f.err
}

func TestDetailAdapterOKMapping(t *testing.T) {
	reader := &fakeDetailReader{items: []assetapp.AgentAssetDetail{
		{AssetType: "resource", AssetID: "res-1", Name: "db", CloudID: "rds-1", Verified: true},
	}}
	adapter := NewDetailAdapter(reader, 0)
	out, err := adapter.Get(context.Background(), "u-1", aiapp.AssetDetailQuery{Keyword: "db", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != aiapp.EvidenceStatusOK || len(out.Assets) != 1 || out.Assets[0].AssetID != "res-1" {
		t.Fatalf("out = %+v", out)
	}
	if reader.gotQ.Keyword != "db" || reader.gotQ.Limit != 5 {
		t.Fatalf("query passthrough broken: %+v", reader.gotQ)
	}
}

func TestDetailAdapterNotFoundMapping(t *testing.T) {
	adapter := NewDetailAdapter(&fakeDetailReader{}, 0)
	out, err := adapter.Get(context.Background(), "u-1", aiapp.AssetDetailQuery{AssetID: "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != aiapp.EvidenceStatusSkipped || out.Reason != "asset_not_found" {
		t.Fatalf("out = %+v", out)
	}
	// keyword 模式空结果是 ok 而非 skipped。
	out, _ = adapter.Get(context.Background(), "u-1", aiapp.AssetDetailQuery{Keyword: "nothing"})
	if out.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("keyword empty must be ok, got %+v", out)
	}
}

func TestDetailAdapterScopeDeniedMapping(t *testing.T) {
	reader := &fakeDetailReader{err: apperr.New(apperr.CodePermissionDenied, "no access")}
	adapter := NewDetailAdapter(reader, 0)
	out, err := adapter.Get(context.Background(), "u-1", aiapp.AssetDetailQuery{AssetID: "res-1"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != aiapp.EvidenceStatusPermissionDenied || out.Reason != "data_scope_denied" {
		t.Fatalf("out = %+v", out)
	}
}

func TestDetailAdapterUnavailable(t *testing.T) {
	adapter := NewDetailAdapter(nil, 0)
	if _, err := adapter.Get(context.Background(), "u-1", aiapp.AssetDetailQuery{AssetID: "x"}); err == nil {
		t.Fatal("nil reader must be unavailable error")
	}
}
