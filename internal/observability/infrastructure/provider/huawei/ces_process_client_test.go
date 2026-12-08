package huawei

import (
	"context"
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
}

func (f *fakeProcessAPI) ListMetrics(request *cesv1model.ListMetricsRequest) (*cesv1model.ListMetricsResponse, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	start := int32(0)
	if request.Start != nil {
		if v, err := parseStart(*request.Start); err == nil {
			start = v
		}
	}
	// 简化 fixture：单页返回全部指标（页内条数 < limit 时客户端终止分页）。
	if start > 0 {
		empty := []cesv1model.MetricInfoList{}
		return &cesv1model.ListMetricsResponse{Metrics: &empty}, nil
	}
	names := []string{}
	for _, page := range f.metricsPages {
		names = append(names, page...)
	}
	items := make([]cesv1model.MetricInfoList, 0, len(names))
	for _, name := range names {
		items = append(items, cesv1model.MetricInfoList{MetricName: name, Namespace: "AGT.ECS"})
	}
	return &cesv1model.ListMetricsResponse{Metrics: &items}, nil
}

func parseStart(s string) (int32, error) {
	var v int32
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, nil
		}
		v = v*10 + (r - '0')
	}
	return v, nil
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
		name        string
		metric      string
		wantHash    string
		wantAspect  string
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
			"proc_2e84018fc8b4484b94e89aae212fe615_cpu",
			"proc_2e84018fc8b4484b94e89aae212fe615_mem",
			"proc_a1b2c3d4e5f607182930a1b2c3d4e5f6_cpu",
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
