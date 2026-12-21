package huawei

// 新增 13 类资源客户端的分发、分页与双子查询语义 fixture 测试。
// EP 过滤矩阵在 resource_ep_filter_test.go；OBS 回归在 resource_client_pagination_test.go。

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestExpandedTypesRegisteredAndDispatched(t *testing.T) {
	types := []string{
		"sfsturbo", "gaussdb_mysql", "gaussdb_nosql", "gaussdb_opengauss",
		"dds", "css", "ddm", "mrs", "vpn", "dns", "cloudtable", "er", "smn",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	for _, resourceType := range types {
		t.Run(resourceType, func(t *testing.T) {
			if !isSupportedCloudResourceType(resourceType) {
				t.Fatalf("%s not registered in supportedCloudResourceTypes", resourceType)
			}
			result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", resourceType, 10, "")
			if err != nil {
				t.Fatalf("dispatch %s: %v", resourceType, err)
			}
			if len(result.Resources) != 0 || result.Truncated || result.Partial {
				t.Fatalf("empty fixture result = %+v, want empty complete", result)
			}
		})
	}
}

func TestListCSSFixtureOneBasedOffsetPagination(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		queries = append(queries, q.Encode())
		w.Header().Set("Content-Type", "application/json")
		if q.Get("offset") == "" {
			items := make([]string, 0, 100)
			for i := 0; i < 100; i++ {
				items = append(items, fmt.Sprintf(`{"id":"css-%03d","name":"css-%03d","status":"200"}`, i, i))
			}
			_, _ = w.Write([]byte(fmt.Sprintf(`{"clusters":[%s],"totalSize":100}`, strings.Join(items, ","))))
			return
		}
		_, _ = w.Write([]byte(`{"clusters":[],"totalSize":100}`))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "css", 100, "")
	if err != nil {
		t.Fatalf("list css: %v", err)
	}
	if result.Truncated || len(result.Resources) != 100 {
		t.Fatalf("exactly 100 clusters under budget 100 must complete, result=%+v count=%d", result, len(result.Resources))
	}
	if len(queries) != 2 {
		t.Fatalf("expected first full page + terminating second page, queries: %v", queries)
	}
	if strings.Contains(queries[0], "offset=") {
		t.Fatalf("first CSS request must omit offset (offset=0 is invalid), query: %s", queries[0])
	}
	if !strings.Contains(queries[1], "offset=101") {
		t.Fatalf("second CSS request must use one-based next position offset=101, query: %s", queries[1])
	}
}

func TestListMRSFixtureStringPagePagination(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		queries = append(queries, q.Encode())
		page, _ := strconv.Atoi(q.Get("currentPage"))
		pageSize, _ := strconv.Atoi(q.Get("pageSize"))
		if page <= 0 || pageSize <= 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		start := (page - 1) * pageSize
		items := make([]string, 0, pageSize)
		for i := start; i < start+pageSize && i < 101; i++ {
			items = append(items, fmt.Sprintf(`{"clusterId":"mrs-%03d","clusterName":"mrs-%03d","clusterState":"running"}`, i, i))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(fmt.Sprintf(`{"clusters":[%s],"clusterTotal":101}`, strings.Join(items, ","))))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "mrs", 100, "")
	if err != nil {
		t.Fatalf("list mrs: %v", err)
	}
	if !result.Truncated || len(result.Resources) != 100 {
		t.Fatalf("101 cloud clusters over budget 100 must truncate to 100, result=%+v count=%d", result, len(result.Resources))
	}
	if len(queries) != 2 {
		t.Fatalf("expected two page requests, queries: %v", queries)
	}
	if !strings.Contains(queries[0], "currentPage=1") || !strings.Contains(queries[1], "currentPage=2") {
		t.Fatalf("MRS string page progression missing: %v", queries)
	}
	if !strings.Contains(queries[0], "clusterState=existing") {
		t.Fatalf("MRS asset inventory must exclude deleted/history clusters: %v", queries)
	}
	if result.Resources[0].ProviderRef != "mrs-000" {
		t.Fatalf("unexpected MRS provider ref: %+v", result.Resources[0])
	}
}

// TestListSFSTurboFixtureNoLimitCountPagination 钉扎 2026-12-20 真实账号实证：
// 网关对显式 limit=1000 稳定返回 APIGW.0106 too large，故请求不得携带 limit；
// 首页也不携带 offset（与已验证探针形状一致）；翻页由响应 count 总数驱动。
// fixture 对任何带 limit 的请求直接 400，模拟真实网关行为。
func TestListSFSTurboFixtureNoLimitCountPagination(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		queries = append(queries, q.Encode())
		w.Header().Set("Content-Type", "application/json")
		if q.Get("limit") != "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error_code":"APIGW.0106","error_msg":"Invalid query parameter: limit, too large"}`))
			return
		}
		offset, _ := strconv.Atoi(q.Get("offset"))
		// 模拟服务端缺省页大小 2（limit 缺省时），总数 3。
		items := make([]string, 0, 2)
		for i := offset; i < offset+2 && i < 3; i++ {
			items = append(items, fmt.Sprintf(`{"id":"sfs-%d","name":"sfs-%d","status":"available"}`, i, i))
		}
		_, _ = w.Write([]byte(fmt.Sprintf(`{"shares":[%s],"count":3}`, strings.Join(items, ","))))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "sfsturbo", 100, "")
	if err != nil {
		t.Fatalf("list sfsturbo: %v", err)
	}
	if result.Truncated || len(result.Resources) != 3 {
		t.Fatalf("3 shares under budget 100 must complete across 2 pages, result=%+v count=%d", result, len(result.Resources))
	}
	if len(queries) != 2 {
		t.Fatalf("expected 2 page requests (count-driven), queries: %v", queries)
	}
	if strings.Contains(queries[0], "offset=") {
		t.Fatalf("first sfsturbo request must omit offset (probe-verified shape), query: %s", queries[0])
	}
	if !strings.Contains(queries[1], "offset=2") {
		t.Fatalf("second sfsturbo request must advance offset by raw page size, query: %s", queries[1])
	}
	for _, query := range queries {
		if strings.Contains(query, "limit=") {
			t.Fatalf("sfsturbo request must never carry limit (gateway rejects it): %s", query)
		}
	}
	if result.Resources[0].ProviderRef != "sfs-0" {
		t.Fatalf("unexpected sfsturbo provider ref: %+v", result.Resources[0])
	}
}

func TestListSMNFixtureOffsetPagination(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		queries = append(queries, q.Encode())
		offset, _ := strconv.Atoi(q.Get("offset"))
		limit, _ := strconv.Atoi(q.Get("limit"))
		items := make([]string, 0, limit)
		for i := offset; i < offset+limit && i < 101; i++ {
			items = append(items, fmt.Sprintf(`{"topic_id":"topic-%03d","topic_urn":"urn:smn:cn-south-1:p1:topic-%03d","name":"topic-%03d"}`, i, i, i))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(fmt.Sprintf(`{"topics":[%s],"topic_count":101}`, strings.Join(items, ","))))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "smn", 100, "")
	if err != nil {
		t.Fatalf("list smn: %v", err)
	}
	if !result.Truncated || len(result.Resources) != 100 {
		t.Fatalf("101 cloud topics over budget 100 must truncate to 100, result=%+v count=%d", result, len(result.Resources))
	}
	if len(queries) != 2 || !strings.Contains(queries[0], "offset=0") || !strings.Contains(queries[1], "offset=100") {
		t.Fatalf("SMN offset progression missing: %v", queries)
	}
	if result.Resources[0].ProviderRef != "topic-000" || result.Resources[0].Labels["topic_urn"] == "" {
		t.Fatalf("unexpected SMN mapping: %+v", result.Resources[0])
	}
}

func TestListERFixtureMarkerPagination(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		queries = append(queries, q.Encode())
		w.Header().Set("Content-Type", "application/json")
		if q.Get("marker") == "" {
			items := make([]string, 0, 2000)
			for i := 0; i < 2000; i++ {
				items = append(items, fmt.Sprintf(`{"id":"er-%04d","name":"er-%04d","state":"available","asn":64512}`, i, i))
			}
			_, _ = w.Write([]byte(fmt.Sprintf(`{"instances":[%s],"page_info":{"next_marker":"er-1999","current_count":2000}}`, strings.Join(items, ","))))
			return
		}
		_, _ = w.Write([]byte(`{"instances":[{"id":"er-2000","name":"er-2000","state":"available","asn":64512}],"page_info":{"current_count":1}}`))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "er", 2000, "")
	if err != nil {
		t.Fatalf("list er: %v", err)
	}
	if !result.Truncated || len(result.Resources) != 2000 {
		t.Fatalf("2001 routers over budget 2000 must truncate, result=%+v count=%d", result, len(result.Resources))
	}
	if len(queries) != 2 || strings.Contains(queries[0], "marker=") || !strings.Contains(queries[1], "marker=er-1999") {
		t.Fatalf("ER marker progression missing: %v", queries)
	}
	if result.Resources[0].Labels["asn"] != "64512" {
		t.Fatalf("unexpected ER mapping: %+v", result.Resources[0])
	}
}

func TestListVPNFixtureGatewayConnectionMapping(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "vpn-connection") {
			_, _ = w.Write([]byte(`{"vpn_connections":[{"id":"conn-1","name":"conn-1","status":"ACTIVE","vgw_id":"vgw-1","cgw_id":"cgw-1","peer_subnets":["10.0.0.0/16"]}],"page_info":{"current_count":1}}`))
			return
		}
		_, _ = w.Write([]byte(`{"vpn_gateways":[{"id":"vgw-1","name":"gf-vpn","status":"ACTIVE","vpc_id":"vpc-1","access_vpc_id":"vpc-1","access_subnet_id":"subnet-1","er_id":"er-1","eip1":{"id":"eip-1","ip_address":"1.2.3.4"}}]}`))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "vpn", 10, "")
	if err != nil {
		t.Fatalf("list vpn: %v", err)
	}
	if len(result.Resources) != 2 || result.Partial || result.Truncated {
		t.Fatalf("vpn result = %+v, want gateway+connection complete", result)
	}
	if result.Resources[0].Labels["kind"] != "vpn_gateway" || result.Resources[0].Labels["eip1_address"] != "1.2.3.4" || result.Resources[0].Labels["er_id"] != "er-1" {
		t.Fatalf("gateway topology labels missing: %+v", result.Resources[0])
	}
	if result.Resources[1].Labels["kind"] != "vpn_connection" || result.Resources[1].Labels["vgw_id"] != "vgw-1" {
		t.Fatalf("connection labels missing: %+v", result.Resources[1])
	}
}

func TestListVPNFixtureGatewayFailurePartial(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "vpn-connection") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"vpn_connections":[{"id":"conn-1","name":"conn-1","status":"ACTIVE"}],"page_info":{"current_count":1}}`))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error_code":"VPN.0001","error_msg":"failed"}`))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "vpn", 10, "")
	if err != nil {
		t.Fatalf("gateway failure must not fail connection subquery: %v", err)
	}
	if !result.Partial || len(result.Warnings) != 1 || result.Warnings[0] != "vpn.gateway" {
		t.Fatalf("partial warning missing: %+v", result)
	}
	if len(result.Resources) != 1 || result.Resources[0].Labels["kind"] != "vpn_connection" {
		t.Fatalf("connection resource must survive gateway failure: %+v", result.Resources)
	}
}

func TestListDNSFixturePrivateFailurePartialAndTypeParam(t *testing.T) {
	var zoneTypes []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		zoneType := r.URL.Query().Get("type")
		zoneTypes = append(zoneTypes, zoneType)
		if zoneType == "private" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error_code":"DNS.0001","error_msg":"failed"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"zones":[{"id":"zone-public-1","name":"example.com.","zone_type":"public","status":"ACTIVE","record_num":3}]}`))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "dns", 10, "")
	if err != nil {
		t.Fatalf("private failure must not fail public subquery: %v", err)
	}
	if !result.Partial || len(result.Warnings) != 1 || result.Warnings[0] != "dns.private" {
		t.Fatalf("partial warning missing: %+v", result)
	}
	if len(result.Resources) != 1 || result.Resources[0].Labels["kind"] != "public_zone" || result.Resources[0].Labels["record_num"] != "3" {
		t.Fatalf("public zone mapping missing: %+v", result.Resources)
	}
	var sawPublic, sawPrivate bool
	for _, zoneType := range zoneTypes {
		sawPublic = sawPublic || zoneType == "public"
		sawPrivate = sawPrivate || zoneType == "private"
	}
	if !sawPublic || !sawPrivate {
		t.Fatalf("DNS must explicitly query public and private types, got: %v", zoneTypes)
	}
}

func TestListDNSNonCanonicalRegionSkipsPublicZones(t *testing.T) {
	var zoneTypes []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		zoneType := r.URL.Query().Get("type")
		zoneTypes = append(zoneTypes, zoneType)
		w.Header().Set("Content-Type", "application/json")
		if zoneType == "private" {
			_, _ = w.Write([]byte(`{"zones":[{"id":"zone-private-1","name":"internal.example.","zone_type":"private","status":"ACTIVE","record_num":2}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"zones":[{"id":"zone-public-1","name":"example.com.","zone_type":"public","status":"ACTIVE","record_num":3}]}`))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	// 扫描 cn-north-4，规范区域为 cn-south-1：公网子查询必须整体跳过。
	hints := NativeScanHints{CanonicalGlobalRegion: "cn-south-1"}
	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-north-4", "dns", 10, "", hints)
	if err != nil {
		t.Fatalf("list dns: %v", err)
	}
	for _, zoneType := range zoneTypes {
		if zoneType == "public" {
			t.Fatalf("public zone subquery must be skipped in non-canonical region, queries: %v", zoneTypes)
		}
	}
	if len(result.Resources) != 1 || result.Resources[0].Labels["kind"] != "private_zone" {
		t.Fatalf("only private zones must be scanned, got %+v", result.Resources)
	}
	// 公网子查询未执行不算部分失败：类型 complete 语义不被污染（stale 门控权威）。
	if result.Partial {
		t.Fatalf("skipped public subquery must not mark partial: %+v", result)
	}
}

func TestListDNSCanonicalRegionScansPublicZones(t *testing.T) {
	var sawPublic bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("type") == "public" {
			sawPublic = true
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"zones":[{"id":"zone-1","name":"example.com.","zone_type":"public","status":"ACTIVE","record_num":3}]}`))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	hints := NativeScanHints{CanonicalGlobalRegion: "cn-south-1"}
	if _, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "dns", 10, "", hints); err != nil {
		t.Fatalf("list dns: %v", err)
	}
	if !sawPublic {
		t.Fatal("canonical region must scan public zones")
	}
}
