package huawei

import (
	"context"
	"strconv"
	"strings"
	"testing"

	cesv1model "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/ces/v1/model"
	cesv2model "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/ces/v2/model"
)

// fixture：官方文档钉住的响应形状——proc_<md5>_cpu/mem/file 指标名、
// dimensions 中 value=32hex 与 origin_value 原样呈现。

type fakeProcessAPI struct {
	metricsPages [][]string
	dimensions   map[string]string // hash -> origin_value
	listErr      error
	dimErr       error
	starts       []string
}

func (f *fakeProcessAPI) ListMetrics(request *cesv1model.ListMetricsRequest) (*cesv1model.ListMetricsResponse, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	page := 0
	start := ""
	if request.Start != nil {
		start = strings.TrimSpace(*request.Start)
	}
	f.starts = append(f.starts, start)
	if start != "" {
		if !strings.HasPrefix(start, "marker-") {
			empty := []cesv1model.MetricInfoList{}
			return &cesv1model.ListMetricsResponse{Metrics: &empty}, nil
		}
		markerPage, err := strconv.Atoi(strings.TrimPrefix(start, "marker-"))
		if err != nil {
			empty := []cesv1model.MetricInfoList{}
			return &cesv1model.ListMetricsResponse{Metrics: &empty}, nil
		}
		page = markerPage + 1
	}
	if page >= len(f.metricsPages) {
		empty := []cesv1model.MetricInfoList{}
		return &cesv1model.ListMetricsResponse{Metrics: &empty}, nil
	}
	names := f.metricsPages[page]
	items := make([]cesv1model.MetricInfoList, 0, len(names))
	for _, name := range names {
		items = append(items, cesv1model.MetricInfoList{MetricName: name, Namespace: "AGT.ECS"})
	}
	total := 0
	for _, pageItems := range f.metricsPages {
		total += len(pageItems)
	}
	marker := ""
	if page+1 < len(f.metricsPages) {
		marker = "marker-" + strconv.Itoa(page)
	}
	return &cesv1model.ListMetricsResponse{
		Metrics:  &items,
		MetaData: &cesv1model.MetaData{Count: int32(len(items)), Total: int32(total), Marker: marker},
	}, nil
}

func (f *fakeProcessAPI) ListAgentDimensionInfo(request *cesv2model.ListAgentDimensionInfoRequest) (*cesv2model.ListAgentDimensionInfoResponse, error) {
	if f.dimErr != nil {
		return nil, f.dimErr
	}
	items := []cesv2model.AgentDimension{}
	if request.DimValue != nil {
		if origin, ok := f.dimensions[*request.DimValue]; ok {
			value := *request.DimValue
			items = append(items, cesv2model.AgentDimension{Value: &value, OriginValue: &origin})
		}
	}
	return &cesv2model.ListAgentDimensionInfoResponse{Dimensions: &items}, nil
}

func newTestProcessClient(api processMetricsAPI) *CESProcessMetricsClient {
	return &CESProcessMetricsClient{
		newAPI: func(cred AKSKCredential, projectID, region string) (processMetricsAPI, error) {
			return api, nil
		},
	}
}

func TestParseProcMetricName(t *testing.T) {
	cases := []struct {
		name       string
		metric     string
		wantHash   string
		wantAspect string
	}{
		{"cpu 指标", "proc_2e84018fc8b4484b94e89aae212fe615_cpu", "2e84018fc8b4484b94e89aae212fe615", "cpu"},
		{"mem 指标", "proc_a1b2c3d4e5f607182930a1b2c3d4e5f6_mem", "a1b2c3d4e5f607182930a1b2c3d4e5f6", "mem"},
		{"file 指标", "proc_a1b2c3d4e5f607182930a1b2c3d4e5f6_file", "a1b2c3d4e5f607182930a1b2c3d4e5f6", "file"},
		{"大写 hex 归一小写", "proc_2E84018FC8B4484B94E89AAE212FE615_cpu", "2e84018fc8b4484b94e89aae212fe615", "cpu"},
		{"实例级进程统计不匹配", "proc_running_count", "", ""},
		{"非 proc 前缀", "cpu_util", "", ""},
		{"hash 长度不足", "proc_abc123_cpu", "", ""},
		{"非 hex 字符", "proc_zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz_cpu", "", ""},
		{"未知方面", "proc_a1b2c3d4e5f607182930a1b2c3d4e5f6_io", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hash, aspect := ParseProcMetricName(tc.metric)
			if hash != tc.wantHash || aspect != tc.wantAspect {
				t.Fatalf("ParseProcMetricName(%q) = (%q,%q), want (%q,%q)", tc.metric, hash, aspect, tc.wantHash, tc.wantAspect)
			}
		})
	}
}

func TestDiscoverProcessMetricsAggregatesByHash(t *testing.T) {
	api := &fakeProcessAPI{
		metricsPages: [][]string{{
			"proc_a1b2c3d4e5f607182930a1b2c3d4e5f6_cpu",
			"proc_2e84018fc8b4484b94e89aae212fe615_mem",
			"proc_2e84018fc8b4484b94e89aae212fe615_cpu",
			"cpu_util",           // 实例级指标，排除
			"proc_running_count", // 实例级进程统计，排除
		}},
	}
	client := newTestProcessClient(api)
	got, err := client.DiscoverProcessMetrics(context.Background(), AKSKCredential{AccessKey: "ak", SecretKey: "sk"}, "proj", "region", "inst-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 hashes, got %d: %+v", len(got), got)
	}
	if got[0].Hash != "2e84018fc8b4484b94e89aae212fe615" || got[1].Hash != "a1b2c3d4e5f607182930a1b2c3d4e5f6" {
		t.Fatalf("discovery order must be deterministic hash order: %+v", got)
	}
	if len(got[0].Aspects) != 2 || got[0].Aspects[0] != "cpu" || got[0].Aspects[1] != "mem" {
		t.Fatalf("aspect order must use canonical cpu/mem/file order: %+v", got[0].Aspects)
	}
	byHash := map[string][]string{}
	for _, d := range got {
		byHash[d.Hash] = d.Aspects
	}
	if len(byHash["2e84018fc8b4484b94e89aae212fe615"]) != 2 {
		t.Fatalf("expected cpu+mem for first hash, got %v", byHash["2e84018fc8b4484b94e89aae212fe615"])
	}
	if len(byHash["a1b2c3d4e5f607182930a1b2c3d4e5f6"]) != 1 {
		t.Fatalf("expected cpu only for second hash, got %v", byHash["a1b2c3d4e5f607182930a1b2c3d4e5f6"])
	}
}

func TestDiscoverProcessMetricsFollowsMarkerPagination(t *testing.T) {
	api := &fakeProcessAPI{metricsPages: [][]string{
		{"proc_ffffffffffffffffffffffffffffffff_cpu"},
		{"proc_00000000000000000000000000000000_mem", "proc_ffffffffffffffffffffffffffffffff_mem"},
	}}
	client := newTestProcessClient(api)
	got, err := client.DiscoverProcessMetrics(context.Background(), AKSKCredential{AccessKey: "ak", SecretKey: "sk"}, "proj", "region", "inst-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected hashes across pages, got %+v", got)
	}
	if len(api.starts) != 2 || api.starts[0] != "" || api.starts[1] != "marker-0" {
		t.Fatalf("ListMetrics must follow opaque marker pagination, starts=%+v", api.starts)
	}
	byHash := map[string][]string{}
	for _, item := range got {
		byHash[item.Hash] = item.Aspects
	}
	if len(byHash["ffffffffffffffffffffffffffffffff"]) != 2 || byHash["ffffffffffffffffffffffffffffffff"][0] != "cpu" || byHash["ffffffffffffffffffffffffffffffff"][1] != "mem" {
		t.Fatalf("aspects across pages must merge deterministically: %+v", byHash)
	}
}

func TestDiscoverProcessMetricsEmptyWhenNoAgent(t *testing.T) {
	api := &fakeProcessAPI{metricsPages: [][]string{{"cpu_util", "mem_util"}}}
	client := newTestProcessClient(api)
	got, err := client.DiscoverProcessMetrics(context.Background(), AKSKCredential{AccessKey: "ak", SecretKey: "sk"}, "proj", "region", "inst-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty discovery, got %+v", got)
	}
}

func TestResolveProcessIdentitiesMapsOriginVerbatim(t *testing.T) {
	api := &fakeProcessAPI{
		dimensions: map[string]string{
			"2e84018fc8b4484b94e89aae212fe615": "/usr/bin/mysqld 1234",
		},
	}
	client := newTestProcessClient(api)
	got, err := client.ResolveProcessIdentities(context.Background(), AKSKCredential{AccessKey: "ak", SecretKey: "sk"}, "proj", "region", "inst-1",
		[]string{"2e84018fc8b4484b94e89aae212fe615", "ffffffffffffffffffffffffffffffff"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	identity, ok := got["2e84018fc8b4484b94e89aae212fe615"]
	if !ok || identity.OriginValue != "/usr/bin/mysqld 1234" {
		t.Fatalf("expected verbatim origin_value, got %+v ok=%v", identity, ok)
	}
	// 未命中 hash 缺席不视为错误（agent 维度索引时滞）。
	if _, ok := got["ffffffffffffffffffffffffffffffff"]; ok {
		t.Fatal("unresolved hash must be absent, not an error")
	}
}
