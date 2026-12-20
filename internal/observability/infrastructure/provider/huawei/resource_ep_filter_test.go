package huawei

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// N4b 逐类型 EP 过滤测试矩阵：helper 纯函数/服务端参数注入/客户端过滤行为。
// 能力矩阵与实施路径见 docs/adr-huawei-native-first-sync.md N4b 侦查存档。

func TestEPFilterHelpers(t *testing.T) {
	if epFilterPtr("") != nil || epFilterPtr("  ") != nil {
		t.Fatal("empty EP must yield nil pointer (param omitted)")
	}
	if got := epFilterPtr("ep-x"); got == nil || *got != "ep-x" {
		t.Fatal("specific EP must pass through verbatim")
	}
	if got := epFilterPtr("all_granted_eps"); got == nil || *got != "all_granted_eps" {
		t.Fatal("all_granted_eps must pass through verbatim")
	}
	if epFilterListPtr("") != nil {
		t.Fatal("empty EP must yield nil list pointer")
	}
	if got := epFilterListPtr("ep-x"); got == nil || len(*got) != 1 || (*got)[0] != "ep-x" {
		t.Fatal("list form must wrap single EP value")
	}
	// 客户端匹配：空/all_granted_eps 不过滤；具体 EP 精确匹配。
	cases := []struct {
		itemEP, filter string
		want           bool
	}{
		{"ep-1", "", true},
		{"ep-1", "all_granted_eps", true},
		{"ep-1", "ep-1", true},
		{"ep-2", "ep-1", false},
		{"", "ep-1", false}, // 无 EP 资源在过滤口径下不可见
		{"0", "0", true},    // 默认 EP（id=0）是合法过滤值
	}
	for _, c := range cases {
		if got := epClientSideMatch(c.itemEP, c.filter); got != c.want {
			t.Fatalf("epClientSideMatch(%q,%q) = %v, want %v", c.itemEP, c.filter, got, c.want)
		}
	}
}

// TestECSFixtureEPParamInjected 服务端过滤钉扎：EP 配置时请求必须携带
// enterprise_project_id 查询参数；空 EP 不得携带（向后兼容）。
func TestECSFixtureEPParamInjected(t *testing.T) {
	var seen []string
	server := ecsFixtureServer(t, 3, &seen)
	defer server.Close()
	withResourceEndpointOverride(t, server)

	if _, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "ecs", 100, "ep-prod"); err != nil {
		t.Fatalf("list ecs: %v", err)
	}
	if len(seen) == 0 || !strings.Contains(seen[0], "enterprise_project_id=ep-prod") {
		t.Fatalf("EP param must be injected, seen: %v", seen)
	}

	seen = nil
	if _, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "ecs", 100, ""); err != nil {
		t.Fatalf("list ecs: %v", err)
	}
	if len(seen) == 0 || strings.Contains(seen[0], "enterprise_project_id") {
		t.Fatalf("empty EP must not emit param, seen: %v", seen)
	}
}

// TestELBFixtureEPParamArray ELB v3 数组形态 EP 参数注入钉扎。
func TestELBFixtureEPParamArray(t *testing.T) {
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Query().Encode())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"loadbalancers":[]}`))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	if _, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "elb", 100, "ep-prod"); err != nil {
		t.Fatalf("list elb: %v", err)
	}
	if len(seen) == 0 || !strings.Contains(seen[0], "enterprise_project_id") {
		t.Fatalf("ELB EP param must be injected (array form), seen: %v", seen)
	}
}

// rdsEPFixtureServer 返回混合 EP 归属的实例页，验证客户端过滤。
func rdsEPFixtureServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		offset := 0
		fmt.Sscanf(firstQueryValue(r.URL.Query(), "offset"), "%d", &offset)
		// 5 实例混合 EP：偶数 ep-prod，奇数 ep-dev；单页全返回（limit 足够大时）。
		all := []string{}
		for i := 0; i < 5; i++ {
			ep := "ep-prod"
			if i%2 == 1 {
				ep = "ep-dev"
			}
			all = append(all, fmt.Sprintf(`{"id":"rds-%d","name":"db-%d","status":"ACTIVE","enterprise_project_id":"%s"}`, i, i, ep))
		}
		if offset >= len(all) {
			_, _ = w.Write([]byte(`{"instances":[]}`))
			return
		}
		_, _ = w.Write([]byte(fmt.Sprintf(`{"instances":[%s],"total_count":5}`, strings.Join(all[offset:], ","))))
	}))
}

func TestRDSClientSideEPFilter(t *testing.T) {
	server := rdsEPFixtureServer(t)
	defer server.Close()
	withResourceEndpointOverride(t, server)

	// EP 过滤 ep-prod：只命中偶数号 3 条。
	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "rds", 100, "ep-prod")
	if err != nil {
		t.Fatalf("list rds: %v", err)
	}
	if len(result.Resources) != 3 {
		t.Fatalf("filtered count = %d, want 3 (ep-prod only)", len(result.Resources))
	}
	for _, r := range result.Resources {
		if strings.HasSuffix(r.ProviderRef, "1") || strings.HasSuffix(r.ProviderRef, "3") {
			t.Fatalf("ep-dev instance leaked through filter: %v", r.ProviderRef)
		}
	}

	// 空 EP 不过滤：5 条全返回。
	result, err = NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "rds", 100, "")
	if err != nil {
		t.Fatalf("list rds: %v", err)
	}
	if len(result.Resources) != 5 {
		t.Fatalf("unfiltered count = %d, want 5", len(result.Resources))
	}

	// all_granted_eps 不过滤（verbatim 语义对齐服务端口径）。
	result, err = NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "rds", 100, "all_granted_eps")
	if err != nil {
		t.Fatalf("list rds: %v", err)
	}
	if len(result.Resources) != 5 {
		t.Fatalf("all_granted_eps count = %d, want 5 (no filtering)", len(result.Resources))
	}
}

// TestExpandedClientSideEPFilterTypes 覆盖新增客户端过滤类型：请求无 EP 参数，
// 必须按响应 EP 字段精确过滤；空配置不过滤。
func TestExpandedClientSideEPFilterTypes(t *testing.T) {
	cases := []struct {
		resourceType string
		body         string
		wantRef      string
	}{
		{"sfsturbo", `{"shares":[{"id":"res-1","name":"res-1","enterprise_project_id":"ep-prod"},{"id":"res-2","name":"res-2","enterprise_project_id":"ep-dev"}],"count":2}`, "res-1"},
		{"gaussdb_mysql", `{"instances":[{"id":"res-1","name":"res-1","enterprise_project_id":"ep-prod"},{"id":"res-2","name":"res-2","enterprise_project_id":"ep-dev"}]}`, "res-1"},
		{"gaussdb_nosql", `{"instances":[{"id":"res-1","name":"res-1","enterprise_project_id":"ep-prod"},{"id":"res-2","name":"res-2","enterprise_project_id":"ep-dev"}]}`, "res-1"},
		{"gaussdb_opengauss", `{"instances":[{"id":"res-1","name":"res-1","enterprise_project_id":"ep-prod"},{"id":"res-2","name":"res-2","enterprise_project_id":"ep-dev"}]}`, "res-1"},
		{"dds", `{"instances":[{"id":"res-1","name":"res-1","enterprise_project_id":"ep-prod"},{"id":"res-2","name":"res-2","enterprise_project_id":"ep-dev"}]}`, "res-1"},
		{"css", `{"clusters":[{"id":"res-1","name":"res-1","enterpriseProjectId":"ep-prod"},{"id":"res-2","name":"res-2","enterpriseProjectId":"ep-dev"}]}`, "res-1"},
		{"ddm", `{"instances":[{"id":"res-1","name":"res-1","enterprise_project_id":"ep-prod"},{"id":"res-2","name":"res-2","enterprise_project_id":"ep-dev"}]}`, "res-1"},
		{"cloudtable", `{"clusters":[{"cluster_id":"res-1","cluster_name":"res-1","eps_id":"ep-prod"},{"cluster_id":"res-2","cluster_name":"res-2","eps_id":"ep-dev"}]}`, "res-1"},
	}
	for _, tc := range cases {
		t.Run(tc.resourceType, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			withResourceEndpointOverride(t, server)

			filtered, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", tc.resourceType, 10, "ep-prod")
			if err != nil {
				t.Fatalf("list %s: %v", tc.resourceType, err)
			}
			if len(filtered.Resources) != 1 || filtered.Resources[0].ProviderRef != tc.wantRef {
				t.Fatalf("filtered resources = %+v, want only %s", filtered.Resources, tc.wantRef)
			}

			unfiltered, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", tc.resourceType, 10, "")
			if err != nil {
				t.Fatalf("list %s unfiltered: %v", tc.resourceType, err)
			}
			if len(unfiltered.Resources) != 2 {
				t.Fatalf("unfiltered count = %d, want 2", len(unfiltered.Resources))
			}
		})
	}
}

// TestExpandedServerSideEPParamTypes 覆盖新增服务端过滤类型：EP 配置必须注入查询参数。
func TestExpandedServerSideEPParamTypes(t *testing.T) {
	cases := []struct {
		resourceType string
		bodyForPath  func(path string) string
		wantRequests int
	}{
		{"mrs", func(path string) string { return `{"clusters":[]}` }, 1},
		{"er", func(path string) string { return `{"instances":[]}` }, 1},
		{"smn", func(path string) string { return `{"topics":[]}` }, 1},
		{"vpn", func(path string) string {
			if strings.Contains(path, "vpn-connection") {
				return `{"vpn_connections":[]}`
			}
			return `{"vpn_gateways":[]}`
		}, 2},
		{"dns", func(path string) string { return `{"zones":[]}` }, 2},
	}
	for _, tc := range cases {
		t.Run(tc.resourceType, func(t *testing.T) {
			var queries []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				queries = append(queries, r.URL.Query().Encode())
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.bodyForPath(r.URL.Path)))
			}))
			defer server.Close()
			withResourceEndpointOverride(t, server)

			if _, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", tc.resourceType, 10, "ep-prod"); err != nil {
				t.Fatalf("list %s: %v", tc.resourceType, err)
			}
			if len(queries) != tc.wantRequests {
				t.Fatalf("requests = %d, want %d: %v", len(queries), tc.wantRequests, queries)
			}
			for _, q := range queries {
				if !strings.Contains(q, "enterprise_project_id=ep-prod") && !strings.Contains(q, "enterpriseProjectId=ep-prod") {
					t.Fatalf("%s request missing EP param: %s", tc.resourceType, q)
				}
			}
		})
	}
}
