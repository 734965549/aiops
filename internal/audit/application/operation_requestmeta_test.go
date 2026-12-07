package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/pkg/requestmeta"
)

// W4b：标准 recorder 链路不显式传 IP/UA——服务从请求 context 回填。
func TestRecordBackfillsIPAndUserAgentFromContext(t *testing.T) {
	repo := &mockAuditRepo{}
	svc := NewOperationAuditService(repo)
	ctx := requestmeta.WithMeta(context.Background(), requestmeta.Meta{
		ClientIP: "10.0.0.8", UserAgent: "Mozilla/5.0 test",
	})
	err := svc.Record(ctx, RecordInput{
		UserID: "u-1", ResourceType: "alert", ResourceID: "a-1", Action: "alert_ack",
	})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if len(repo.records) != 1 {
		t.Fatalf("records = %d", len(repo.records))
	}
	rec := repo.records[0]
	if rec.IP != "10.0.0.8" || rec.UserAgent != "Mozilla/5.0 test" {
		t.Fatalf("ip/ua not backfilled: %+v", rec)
	}
}

// 显式传入优先于 context 回填（worker 代填等特殊场景）。
func TestRecordExplicitIPOverridesContext(t *testing.T) {
	repo := &mockAuditRepo{}
	svc := NewOperationAuditService(repo)
	ctx := requestmeta.WithMeta(context.Background(), requestmeta.Meta{
		ClientIP: "10.0.0.8", UserAgent: "ctx-agent",
	})
	err := svc.Record(ctx, RecordInput{
		UserID: "u-1", ResourceType: "alert", ResourceID: "a-1", Action: "alert_ack",
		IP: "192.168.1.1", UserAgent: "explicit-agent",
	})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	rec := repo.records[0]
	if rec.IP != "192.168.1.1" || rec.UserAgent != "explicit-agent" {
		t.Fatalf("explicit must win: %+v", rec)
	}
}

// 无 context 元数据（后台 worker/非 HTTP 入口）：字段留空不报错。
func TestRecordWithoutMetaLeavesEmpty(t *testing.T) {
	repo := &mockAuditRepo{}
	svc := NewOperationAuditService(repo)
	err := svc.Record(context.Background(), RecordInput{
		UserID: "system", ResourceType: "execution", ResourceID: "t-1", Action: "execution_finish",
	})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	rec := repo.records[0]
	if rec.IP != "" || rec.UserAgent != "" {
		t.Fatalf("worker-origin audit must have empty ip/ua: %+v", rec)
	}
}
