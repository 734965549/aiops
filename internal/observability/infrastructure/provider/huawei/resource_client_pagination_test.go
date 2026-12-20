package huawei

// 逐类型原生客户端的分页/截断/重试 fixture 测试（native-first N1d）。
// 通过 resourceEndpointBuilder 缝注入 httptest 服务器，验证：
//   - offset/marker 分页正确推进到底；
//   - budget+1 截断探测：云端多于 budget 判定 Truncated 并裁剪，恰好等于 budget 不截断；
//   - 429 退避重试后成功，重试耗尽返回错误；
//   - OBS 区域过滤 + XML IsTruncated 分页；DMS 子服务部分失败的 Partial 语义。
//
// 覆盖各分页风格的代表类型：ecs（offset）、vpc（marker）、obs（XML）、dms（双子服务）。
// 其余类型共用同一循环骨架，由这些代表类型背书。

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// withResourceEndpointOverride 把原生资源客户端的 endpoint 构造缝指向 httptest 服务器。
// 本包测试不使用 t.Parallel()，包级变量覆盖无竞态。
func withResourceEndpointOverride(t *testing.T, server *httptest.Server) {
	t.Helper()
	orig := resourceEndpointBuilder
	resourceEndpointBuilder = func(service, region string) (string, error) {
		return server.URL, nil
	}
	t.Cleanup(func() { resourceEndpointBuilder = orig })
}

func testCredential() AKSKCredential {
	return AKSKCredential{AccessKey: "test-ak", SecretKey: "test-sk"}
}

// pagedOffsetJSON 通用 offset/limit 分页 JSON fixture：按 query 中 offset/limit
// 从 count 条程序化条目切片返回一页。itemFn 生成单条 JSON。
func pagedOffsetJSON(rQuery map[string][]string, count int, itemFn func(i int) string, listKey string) string {
	offset, _ := strconv.Atoi(firstQueryValue(rQuery, "offset"))
	limit, _ := strconv.Atoi(firstQueryValue(rQuery, "limit"))
	if limit <= 0 {
		limit = 10
	}
	if offset >= count {
		return fmt.Sprintf(`{"%s":[]}`, listKey)
	}
	end := offset + limit
	if end > count {
		end = count
	}
	items := make([]string, 0, end-offset)
	for i := offset; i < end; i++ {
		items = append(items, itemFn(i))
	}
	return fmt.Sprintf(`{"%s":[%s]}`, listKey, strings.Join(items, ","))
}

func firstQueryValue(q map[string][]string, key string) string {
	if vs, ok := q[key]; ok && len(vs) > 0 {
		return vs[0]
	}
	return ""
}

func ecsFixtureServer(t *testing.T, count int, seen *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r.URL.Query().Encode())
		w.Header().Set("Content-Type", "application/json")
		body := pagedOffsetJSON(r.URL.Query(), count, func(i int) string {
			return fmt.Sprintf(`{"id":"srv-%d","name":"vm-%d","status":"ACTIVE"}`, i, i)
		}, "servers")
		_, _ = w.Write([]byte(body))
	}))
}

func TestListECSFixtureMultiPagePagination(t *testing.T) {
	var seen []string
	// 云端 1500 台，budget=1000：pageLimit=min(1001,1000)=1000。
	// 第 1 页 offset=0 满页 1000，第 2 页 offset=1000 返回 500（短页），合计 1500 > budget 截断。
	server := ecsFixtureServer(t, 1500, &seen)
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "ecs", 1000, "")
	if err != nil {
		t.Fatalf("list ecs: %v", err)
	}
	if !result.Truncated {
		t.Fatalf("expected Truncated (cloud 1500 > budget 1000)")
	}
	if len(result.Resources) != 1000 {
		t.Fatalf("resources = %d, want 1000 (trimmed to budget)", len(result.Resources))
	}
	// 验证 offset 分页推进：必须出现 offset=0 与 offset=1000 两个请求。
	var sawOffset0, sawOffset1000 bool
	for _, q := range seen {
		if strings.Contains(q, "offset=0") && !strings.Contains(q, "offset=1000") {
			sawOffset0 = true
		}
		if strings.Contains(q, "offset=1000") {
			sawOffset1000 = true
		}
	}
	if !sawOffset0 || !sawOffset1000 {
		t.Fatalf("expected offsets 0 and 1000 in requests, seen: %v", seen)
	}
}

func TestListECSFixtureExactBudgetNotTruncated(t *testing.T) {
	var seen []string
	// 云端恰好 1000 台 == budget：第 1 页满 1000，loop 继续到第 2 页空页终止。不截断。
	server := ecsFixtureServer(t, 1000, &seen)
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "ecs", 1000, "")
	if err != nil {
		t.Fatalf("list ecs: %v", err)
	}
	if result.Truncated {
		t.Fatalf("exact budget fill must not be truncated")
	}
	if len(result.Resources) != 1000 {
		t.Fatalf("resources = %d, want 1000", len(result.Resources))
	}
}

func TestListECSFixtureSmallBudgetSinglePageProbe(t *testing.T) {
	var seen []string
	// budget=2 → pageLimit=3：单页返回 3 条即超出 budget，一页内完成截断探测，无需翻页。
	server := ecsFixtureServer(t, 5, &seen)
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "ecs", 2, "")
	if err != nil {
		t.Fatalf("list ecs: %v", err)
	}
	if !result.Truncated {
		t.Fatalf("expected Truncated (cloud 5 > budget 2)")
	}
	if len(result.Resources) != 2 {
		t.Fatalf("resources = %d, want 2 (trimmed to budget)", len(result.Resources))
	}
	if len(seen) != 1 {
		t.Fatalf("expected exactly 1 request (single-page probe), got %d: %v", len(seen), seen)
	}
	if !strings.Contains(seen[0], "limit=3") {
		t.Fatalf("expected probe limit=budget+1=3, query: %s", seen[0])
	}
}

func TestListECSRetryOn429ThenSuccess(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error_code":"ECS.0999","error_msg":"throttled"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"servers":[{"id":"srv-0","name":"vm-0","status":"ACTIVE"}]}`))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "ecs", 10, "")
	if err != nil {
		t.Fatalf("expected retry success, got: %v", err)
	}
	if len(result.Resources) != 1 {
		t.Fatalf("resources = %d, want 1", len(result.Resources))
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (1 throttled + 1 retry)", calls)
	}
}

func TestListECSRetryExhausted(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error_code":"ECS.0999","error_msg":"throttled"}`))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	_, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "ecs", 10, "")
	if err == nil {
		t.Fatalf("expected error after retry exhaustion")
	}
	// 退避序列 len=2 → 首次 + 2 次重试 = 3 次调用。
	if calls != 3 {
		t.Fatalf("calls = %d, want 3 (initial + 2 retries)", calls)
	}
}

// vpcFixtureServer 按 marker 分页提供 count 个 VPC：marker=上一页末条 id，
// 服务器返回该 id 之后的 limit 条。
func vpcFixtureServer(t *testing.T, count int, seen *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r.URL.Query().Encode())
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 {
			limit = 10
		}
		start := 0
		if marker := q.Get("marker"); marker != "" {
			var idx int
			if _, err := fmt.Sscanf(marker, "vpc-%d", &idx); err == nil {
				start = idx + 1
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if start >= count {
			_, _ = w.Write([]byte(`{"vpcs":[]}`))
			return
		}
		end := start + limit
		if end > count {
			end = count
		}
		items := make([]string, 0, end-start)
		for i := start; i < end; i++ {
			items = append(items, fmt.Sprintf(`{"id":"vpc-%d","name":"net-%d","cidr":"10.0.0.0/16","status":"OK"}`, i, i))
		}
		_, _ = w.Write([]byte(fmt.Sprintf(`{"vpcs":[%s]}`, strings.Join(items, ","))))
	}))
}

func TestListVPCFixtureMarkerPagination(t *testing.T) {
	var seen []string
	// 云端 2500 个 VPC，budget=2000 → pageLimit=min(2001,2000)=2000。
	// 第 1 页无 marker 满 2000，第 2 页 marker=vpc-1999 返回 500，合计 2500 > budget 截断。
	server := vpcFixtureServer(t, 2500, &seen)
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "vpc", 2000, "")
	if err != nil {
		t.Fatalf("list vpc: %v", err)
	}
	if !result.Truncated {
		t.Fatalf("expected Truncated (cloud 2500 > budget 2000)")
	}
	if len(result.Resources) != 2000 {
		t.Fatalf("resources = %d, want 2000 (trimmed to budget)", len(result.Resources))
	}
	// 验证 marker 推进：第 1 个请求无 marker，第 2 个请求 marker=vpc-1999。
	if len(seen) < 2 {
		t.Fatalf("expected at least 2 page requests, seen: %v", seen)
	}
	if strings.Contains(seen[0], "marker=") {
		t.Fatalf("first request must not carry marker, query: %s", seen[0])
	}
	if !strings.Contains(seen[1], "marker=vpc-1999") {
		t.Fatalf("second request must carry marker=vpc-1999 (last id of page 1), query: %s", seen[1])
	}
}

// dmsFixtureServer 按 engine query 参数区分 kafka/rocketmq 子服务行为。
// failEngine 指定的子服务恒返回 500，另一子服务返回 1 条实例。
func dmsFixtureServer(t *testing.T, failEngine string, seen *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		engine := r.URL.Query().Get("engine")
		*seen = append(*seen, engine+"?"+r.URL.Query().Encode())
		if engine == failEngine {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error_code":"DMS.5000","error_msg":"internal"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(fmt.Sprintf(`{"instances":[{"instance_id":"%s-inst-1","name":"%s-one","engine":"%s","status":"RUNNING"}],"instance_num":1}`, engine, engine, engine)))
	}))
}

func TestListDMSFixturePartialFailure(t *testing.T) {
	var seen []string
	// kafka 子服务失败、rocketmq 成功：结果含 rocketmq 实例，标 Partial + dms.kafka warning。
	server := dmsFixtureServer(t, "kafka", &seen)
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "dms", 10, "")
	if err != nil {
		t.Fatalf("partial failure must not return error, got: %v", err)
	}
	if !result.Partial {
		t.Fatalf("expected Partial=true when kafka sub-service fails")
	}
	if len(result.Warnings) != 1 || result.Warnings[0] != "dms.kafka" {
		t.Fatalf("warnings = %v, want [dms.kafka]", result.Warnings)
	}
	if len(result.Resources) != 1 {
		t.Fatalf("resources = %d, want 1 (rocketmq instance survives)", len(result.Resources))
	}
	if result.Resources[0].Type != "dms" {
		t.Fatalf("unexpected resource: %+v", result.Resources[0])
	}
	// 两个子服务都必须被查询（完整性语义要求独立探测）。
	var sawKafka, sawRocket bool
	for _, q := range seen {
		if strings.HasPrefix(q, "kafka") {
			sawKafka = true
		}
		if strings.HasPrefix(q, "rocketmq") {
			sawRocket = true
		}
	}
	if !sawKafka || !sawRocket {
		t.Fatalf("both sub-services must be queried, seen: %v", seen)
	}
}

func TestListDMSFixtureBothSubservicesFail(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error_code":"DMS.5000","error_msg":"internal"}`))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	// 两子服务都失败才返回错误——500 不可重试，直接失败。
	_, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "dms", 10, "")
	if err == nil {
		t.Fatalf("expected error when both kafka and rocketmq fail")
	}
}

// obsFixtureServer 提供 XML 格式 OBS ListBuckets 分页 fixture。
// buckets 为 (name, location) 对；按 marker/max-keys query 分页（SDK 约定）。
// 真机修复后客户端不得发送 max-keys；fixture 仍以 100 条为协议页大小，
// 专门覆盖 IsTruncated/NextMarker 防御性分页路径。
func obsFixtureServer(t *testing.T, buckets [][2]string, seen *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		*seen = append(*seen, q.Encode()+"|x-amz-location="+r.Header.Get("X-Amz-Location"))
		maxKeys, _ := strconv.Atoi(q.Get("max-keys"))
		if maxKeys <= 0 {
			maxKeys = 100
		}
		start := 0
		if marker := q.Get("marker"); marker != "" {
			for i, b := range buckets {
				if b[0] == marker {
					start = i + 1
					break
				}
			}
		}
		end := start + maxKeys
		truncated := false
		if end < len(buckets) {
			truncated = true
		} else {
			end = len(buckets)
		}
		var sb strings.Builder
		sb.WriteString(`<?xml version="1.0" encoding="UTF-8"?><ListAllMyBucketsResult><Owner><ID>owner-1</ID></Owner><Buckets>`)
		for i := start; i < end; i++ {
			sb.WriteString(fmt.Sprintf(`<Bucket><Name>%s</Name><CreationDate>2026-01-02T03:04:05.000Z</CreationDate><Location>%s</Location></Bucket>`, buckets[i][0], buckets[i][1]))
		}
		sb.WriteString(`</Buckets>`)
		sb.WriteString(fmt.Sprintf(`<IsTruncated>%t</IsTruncated>`, truncated))
		if truncated && end > start {
			sb.WriteString(fmt.Sprintf(`<NextMarker>%s</NextMarker>`, buckets[end-1][0]))
		}
		sb.WriteString(`</ListAllMyBucketsResult>`)
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(sb.String()))
	}))
}

// assertOBSListRequestShape 固化真机回归：不得发送 max-keys（华为侧 500），
// 必须发送 x-amz-location:true（否则 Location 为空，区域过滤误杀全部桶）。
func assertOBSListRequestShape(t *testing.T, seen []string) {
	t.Helper()
	if len(seen) == 0 {
		t.Fatalf("expected obs list requests")
	}
	for _, req := range seen {
		if strings.Contains(req, "max-keys") {
			t.Fatalf("obs ListBuckets must not send max-keys (real huawei returns 500): %s", req)
		}
		if !strings.Contains(req, "x-amz-location=true") {
			t.Fatalf("obs ListBuckets must send x-amz-location:true: %s", req)
		}
	}
}

func TestListOBSFixtureRegionFilterAndPagination(t *testing.T) {
	var seen []string
	// 6 个桶跨两区域混合分布；maxkeys=100>总数单页拉完。cn-south-1 归属 3 个。
	buckets := [][2]string{
		{"bkt-a", "cn-south-1"}, {"bkt-x", "cn-north-4"}, {"bkt-b", "cn-south-1"},
		{"bkt-y", "cn-north-4"}, {"bkt-c", "cn-south-1"}, {"bkt-z", "cn-east-3"},
	}
	server := obsFixtureServer(t, buckets, &seen)
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "obs", 10, "")
	if err != nil {
		t.Fatalf("list obs: %v", err)
	}
	// 只归属 cn-south-1 的 3 个桶入库；其他区域过滤掉（避免多区域轮询重复发现）。
	if len(result.Resources) != 3 {
		t.Fatalf("resources = %d, want 3 (region-filtered), got %+v", len(result.Resources), result.Resources)
	}
	for _, res := range result.Resources {
		if res.Region != "cn-south-1" {
			t.Fatalf("wrong region leaked: %+v", res)
		}
	}
	if result.Truncated {
		t.Fatalf("3 filtered buckets under budget 10 must not truncate")
	}
	assertOBSListRequestShape(t, seen)
}

func TestListOBSFixtureMultiPageIsTruncated(t *testing.T) {
	var seen []string
	// 150 个本区域桶：obsListPageSize=100 → 第 1 页 IsTruncated=true + NextMarker 翻页，
	// 第 2 页 50 条 IsTruncated=false 到底。budget=200 不截断。
	buckets := make([][2]string, 0, 150)
	for i := 0; i < 150; i++ {
		buckets = append(buckets, [2]string{fmt.Sprintf("bkt-%03d", i), "cn-south-1"})
	}
	server := obsFixtureServer(t, buckets, &seen)
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "obs", 200, "")
	if err != nil {
		t.Fatalf("list obs: %v", err)
	}
	if len(result.Resources) != 150 {
		t.Fatalf("resources = %d, want 150 (both pages)", len(result.Resources))
	}
	if result.Truncated {
		t.Fatalf("150 under budget 200 must not truncate")
	}
	// 验证翻页：第 2 个请求必须携带 marker=第 1 页末条 bkt-099。
	if len(seen) < 2 {
		t.Fatalf("expected at least 2 page requests, seen: %v", seen)
	}
	if !strings.Contains(seen[1], "marker=bkt-099") {
		t.Fatalf("second request must carry marker=bkt-099, query: %s", seen[1])
	}
	assertOBSListRequestShape(t, seen)
}

func TestListOBSFixtureMissingLocationFallback(t *testing.T) {
	var locationCalls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		q := r.URL.Query()
		if _, ok := q["location"]; ok && strings.TrimPrefix(r.URL.Path, "/") == "bkt-missing" {
			locationCalls = append(locationCalls, r.URL.Path)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><CreateBucketConfiguration><LocationConstraint>cn-south-1</LocationConstraint></CreateBucketConfiguration>`))
			return
		}
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><ListAllMyBucketsResult><Owner><ID>owner-1</ID></Owner><Buckets><Bucket><Name>bkt-missing</Name><CreationDate>2026-01-02T03:04:05.000Z</CreationDate><Location></Location></Bucket></Buckets><IsTruncated>false</IsTruncated></ListAllMyBucketsResult>`))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "obs", 10, "")
	if err != nil {
		t.Fatalf("list obs: %v", err)
	}
	if len(locationCalls) != 1 {
		t.Fatalf("expected one GetBucketLocation fallback call, got %v", locationCalls)
	}
	if len(result.Resources) != 1 || result.Resources[0].ProviderRef != "bkt-missing" {
		t.Fatalf("missing-location bucket must be retained after fallback: %+v", result.Resources)
	}
}

func TestListECSContextCancelStopsRetry(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error_code":"ECS.0999","error_msg":"unavailable"}`))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 立即取消：重试循环必须在退避等待中尊重 ctx。
	_, err := NewResourceClient().ListTypeResources(ctx, testCredential(), "p1", "cn-south-1", "ecs", 10, "")
	if err == nil {
		t.Fatalf("expected error on cancelled context")
	}
}

// TestListELBFixtureTwoPhaseMemberBudget 验证两阶段结构（N1 重写核心动机）：
// 被 budget 裁剪的 LB 不消耗 member API 调用——member 请求只对保留的 LB 发生。
func TestListELBFixtureTwoPhaseMemberBudget(t *testing.T) {
	var memberCalls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/members") {
			// pool-p1/pool-p2 各有 1 个 member；记录 pool 路径以识别归属。
			memberCalls = append(memberCalls, r.URL.Path)
			_, _ = w.Write([]byte(`{"members":[{"id":"m-1","instance_id":"ecs-member-1"}]}`))
			return
		}
		// ListLoadBalancers：单页返回 3 个 LB（超过 budget=2），PageInfo 无 next_marker。
		_, _ = w.Write([]byte(`{"loadbalancers":[
			{"id":"lb-1","name":"pay-1","pools":[{"id":"pool-p1"}]},
			{"id":"lb-2","name":"pay-2","pools":[{"id":"pool-p2"}]},
			{"id":"lb-3","name":"pay-3","pools":[{"id":"pool-p3"}]}
		],"page_info":{"current_count":3}}`))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "elb", 2, "")
	if err != nil {
		t.Fatalf("list elb: %v", err)
	}
	if !result.Truncated {
		t.Fatalf("expected Truncated (3 LBs > budget 2)")
	}
	if len(result.Resources) != 2 {
		t.Fatalf("resources = %d, want 2 (trimmed)", len(result.Resources))
	}
	// 关键断言：member API 只对保留的 lb-1/lb-2 的 pool 调用，pool-p3 不得出现。
	if len(memberCalls) != 2 {
		t.Fatalf("member calls = %d, want 2 (only retained LBs), paths: %v", len(memberCalls), memberCalls)
	}
	for _, p := range memberCalls {
		if strings.Contains(p, "pool-p3") {
			t.Fatalf("trimmed lb-3 must not consume member API budget: %v", memberCalls)
		}
	}
	// 保留的 LB 带有 member 标签（两阶段采集生效）。
	if result.Resources[0].Labels["member_instance_ids"] != "ecs-member-1" {
		t.Fatalf("member label missing on retained lb: %+v", result.Resources[0].Labels)
	}
}
