package huawei

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/observability/domain"
)

type discoveringLTSClient struct {
	streams      []LTSStreamInfo
	listErr      error
	rowsByStream map[string][]LTSLogRow
	queries      []LTSLogQuery
	listCalls    int
}

func (m *discoveringLTSClient) SearchLogs(_ context.Context, _ AKSKCredential, _, _ string, query LTSLogQuery) ([]LTSLogRow, error) {
	m.queries = append(m.queries, query)
	return m.rowsByStream[query.LogStreamID], nil
}

func (m *discoveringLTSClient) ListStreams(_ context.Context, _ AKSKCredential, _, _ string) ([]LTSStreamInfo, error) {
	m.listCalls++
	return m.streams, m.listErr
}

func TestParseLTSConfigAutoDiscoverDefaultAndOptOut(t *testing.T) {
	if !ParseLTSConfig(nil).AutoDiscoveryEnabled() {
		t.Fatal("auto-discovery must default to enabled when unset")
	}
	if !ParseLTSConfig([]byte(`{"sync_mode":"native"}`)).AutoDiscoveryEnabled() {
		t.Fatal("auto-discovery must stay enabled without explicit false")
	}
	cfg := ParseLTSConfig([]byte(`{"lts_auto_discover":false}`))
	if cfg.AutoDiscoveryEnabled() {
		t.Fatal("lts_auto_discover=false must disable auto-discovery")
	}
	if cfg.Configured() {
		t.Fatal("opt-out config is not explicitly configured")
	}
}

func TestAdapterSearchLogsAutoDiscoverSelectsMatchingStreams(t *testing.T) {
	client := &discoveringLTSClient{
		streams: []LTSStreamInfo{
			{LogGroupID: "g-rds", LogGroupName: "prod-log", LogStreamID: "s-rds", LogStreamName: "rds-mysql-slowlog"},
			{LogGroupID: "g-order", LogGroupName: "prod", LogStreamID: "s-order", LogStreamName: "order-api"},
			{LogGroupID: "g-tag", LogGroupName: "prod", LogStreamID: "s-tag", LogStreamName: "payment-api", Tags: map[string]string{"app": "order-api"}},
			{LogGroupID: "g-pay", LogGroupName: "prod", LogStreamID: "s-pay", LogStreamName: "pay-api"},
		},
		rowsByStream: map[string][]LTSLogRow{
			"s-order": {{Content: "order-api failed", LineNum: "1775871365000000000"}},
			"s-tag":   {{Content: "tagged order-api failed", LineNum: "1775871366000000000"}},
		},
	}
	adapter := ltsTestAdapter(client)
	pctx := ltsAKSKContext(`{"sync_mode":"native"}`)
	entries, err := adapter.SearchLogs(context.Background(), pctx, domain.LogQuery{
		Service: "order-api", Keyword: "error", From: 1704200000, To: 1704207860, Limit: 10,
	})
	if err != nil {
		t.Fatalf("auto discovery search: %v", err)
	}
	if len(client.queries) != 2 {
		t.Fatalf("expected two matched streams, got %+v", client.queries)
	}
	if client.queries[0].LogStreamID != "s-order" || client.queries[1].LogStreamID != "s-tag" {
		t.Fatalf("exact name must rank ahead of tag match: %+v", client.queries)
	}
	for _, query := range client.queries {
		if query.Keyword != "error" || query.FromMS != 1704200000000 || query.ToMS != 1704207860000 || query.Limit != 10 {
			t.Fatalf("auto-discovered query fields wrong: %+v", query)
		}
	}
	if len(entries) != 2 || entries[0].Service != "order-api" || entries[1].Service != "order-api" {
		t.Fatalf("entries must be merged and service-tagged: %+v", entries)
	}
	if !strings.Contains(entries[0].Message, "tagged") {
		t.Fatalf("newest entry must sort first: %+v", entries)
	}
}

func TestAdapterSearchLogsAutoDiscoverEmptyAndNoMatchStayEmpty(t *testing.T) {
	client := &discoveringLTSClient{
		streams: []LTSStreamInfo{{LogGroupID: "g", LogGroupName: "prod", LogStreamID: "s", LogStreamName: "pay-api"}},
	}
	adapter := ltsTestAdapter(client)
	pctx := ltsAKSKContext(`{}`)
	entries, err := adapter.SearchLogs(context.Background(), pctx, domain.LogQuery{From: 1, To: 2, Limit: 10})
	if err != nil || len(entries) != 0 {
		t.Fatalf("empty service must return empty without scanning streams: entries=%+v err=%v", entries, err)
	}
	if len(client.queries) != 0 {
		t.Fatalf("empty service must not query any stream: %+v", client.queries)
	}
	entries, err = adapter.SearchLogs(context.Background(), pctx, domain.LogQuery{Service: "missing-api", From: 1, To: 2, Limit: 10})
	if err != nil || len(entries) != 0 {
		t.Fatalf("unmatched service must return empty: entries=%+v err=%v", entries, err)
	}
	if len(client.queries) != 0 {
		t.Fatalf("unmatched service must not query any stream: %+v", client.queries)
	}
}

func TestAdapterSearchLogsAutoDiscoverOptOutAndExplicitPrecedence(t *testing.T) {
	client := &discoveringLTSClient{
		streams: []LTSStreamInfo{{LogGroupID: "g", LogGroupName: "prod", LogStreamID: "s", LogStreamName: "order-api"}},
	}
	adapter := ltsTestAdapter(client)
	_, err := adapter.SearchLogs(context.Background(), ltsAKSKContext(`{"lts_auto_discover":false}`), domain.LogQuery{Service: "order-api", From: 1, To: 2})
	if err == nil || !strings.Contains(err.Error(), "lts_log_group_id") {
		t.Fatalf("opt-out without explicit stream must fail explicitly: %v", err)
	}
	explicit := ltsAKSKContext(`{"lts_log_group_id":"g1","lts_log_stream_id":"s1","lts_service_name":"order-api"}`)
	if _, err := adapter.SearchLogs(context.Background(), explicit, domain.LogQuery{Service: "order-api", From: 1, To: 2, Limit: 5}); err != nil {
		t.Fatalf("explicit stream search: %v", err)
	}
	if client.listCalls != 0 || len(client.queries) != 1 || client.queries[0].LogStreamID != "s1" {
		t.Fatalf("explicit streams must bypass auto-discovery: listCalls=%d queries=%+v", client.listCalls, client.queries)
	}
}

func TestSelectAutoLTSStreamsRequiresThreeCharSubstring(t *testing.T) {
	streams := []LTSStreamInfo{
		{LogGroupID: "g1", LogStreamName: "db-prod", LogStreamID: "s1"},
		{LogGroupID: "g2", LogStreamName: "order-api", LogStreamID: "s2"},
	}
	if got := selectAutoLTSStreams(streams, "db"); len(got) != 0 {
		t.Fatalf("short service substring must not match: %+v", got)
	}
	if got := selectAutoLTSStreams(streams, "order-api"); len(got) != 1 || got[0].LogStreamID != "s2" {
		t.Fatalf("exact service match expected: %+v", got)
	}
}

func TestLTSDiscoveryCacheKeyDoesNotExposeSecret(t *testing.T) {
	cred := AKSKCredential{AccessKey: "ak-secret-value", SecretKey: "sk-secret-value"}
	key := ltsCacheKey(cred, "proj-1", "cn-north-4")
	if strings.Contains(key, "ak-secret-value") || strings.Contains(key, "sk-secret-value") {
		t.Fatalf("cache key must not embed raw credentials: %q", key)
	}
	if key != ltsCacheKey(cred, "proj-1", "cn-north-4") {
		t.Fatal("cache key must be deterministic")
	}
	if key == ltsCacheKey(cred, "proj-2", "cn-north-4") || key == ltsCacheKey(cred, "proj-1", "cn-north-1") {
		t.Fatal("cache key must include project and region")
	}
}
