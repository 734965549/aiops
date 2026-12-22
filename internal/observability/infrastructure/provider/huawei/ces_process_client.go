package huawei

import (
	"context"
	"sort"
	"strings"

	apperr "github.com/734965549/aiops/pkg/errors"
	cesv1 "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/ces/v1"
	cesv1model "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/ces/v1/model"
	cesv2 "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/ces/v2"
	cesv2model "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/ces/v2/model"
)

// 进程级指标采集（批次 X6，W10b 攻关，ops/ai-contract.md §10.25.1）。
// 官方文档已确认的端点形状：
//   - v1 ListMetrics：namespace=AGT.ECS + dim.0=instance_id 过滤发现 proc_<md5>_* 指标族，start 使用上一页 meta_data.marker 不透明游标；
//   - v2 ListAgentDimensionInfo：dim_name=proc，hash(value 32hex) → origin_value 原始进程信息；
//   - 缓存按官方建议 instance_id+dim_value 为 key。
// 未经真实实例实测校准的行为（fixture 钉住文档形状，契约登记）：
//   - dim 过滤后 ListMetrics 是否逐实例返回有数据的 proc_* 指标；
//   - proc 维度 origin_value 的具体格式（文档仅约束 1-1024 字符）——
//     采集侧不解析格式，原样呈现为进程标识。

// ProcessMetricDiscovery 单实例发现的进程指标：hash 与已发现的指标方面。
type ProcessMetricDiscovery struct {
	Hash    string   // 32 位 md5 hex（proc_<hash>_cpu 内嵌）
	Aspects []string // cpu/mem/file 中已发现的方面
}

// ProcessIdentity hash 反解结果：OriginValue 原样呈现不解析（格式未文档化）。
type ProcessIdentity struct {
	Hash        string
	OriginValue string
}

// processMetricsAPI 抽象 SDK 调用面，便于 fixture 单测。
type processMetricsAPI interface {
	ListMetrics(request *cesv1model.ListMetricsRequest) (*cesv1model.ListMetricsResponse, error)
	ListAgentDimensionInfo(request *cesv2model.ListAgentDimensionInfoRequest) (*cesv2model.ListAgentDimensionInfoResponse, error)
}

// processAPIClient 聚合 v1/v2 两个 client 的调用面。
type processAPIClient struct {
	v1 *cesv1.CesClient
	v2 *cesv2.CesClient
}

func (c processAPIClient) ListMetrics(request *cesv1model.ListMetricsRequest) (*cesv1model.ListMetricsResponse, error) {
	return c.v1.ListMetrics(request)
}

func (c processAPIClient) ListAgentDimensionInfo(request *cesv2model.ListAgentDimensionInfoRequest) (*cesv2model.ListAgentDimensionInfoResponse, error) {
	return c.v2.ListAgentDimensionInfo(request)
}

// CESProcessMetricsClient 进程指标发现与 hash 反解客户端。
type CESProcessMetricsClient struct {
	newAPI func(cred AKSKCredential, projectID, region string) (processMetricsAPI, error)
}

func NewCESProcessMetricsClient() *CESProcessMetricsClient {
	return &CESProcessMetricsClient{
		newAPI: func(cred AKSKCredential, projectID, region string) (processMetricsAPI, error) {
			v1c, err := newCESClient(cred, projectID, region)
			if err != nil {
				return nil, err
			}
			v2c, err := newCESv2Client(cred, projectID, region)
			if err != nil {
				return nil, err
			}
			return processAPIClient{v1: v1c, v2: v2c}, nil
		},
	}
}

// procMetricPrefix/procMetricAspects 指标名内嵌 hash 的解析口径：
// proc_<32hex>_cpu|mem|file；proc_running_count 等实例级进程统计不属于逐进程族。
const procMetricPrefix = "proc_"

var procMetricAspects = []string{"cpu", "mem", "file"}

// ParseProcMetricName 解析 proc_<hash>_<aspect> 指标名；不匹配返回空 hash。
func ParseProcMetricName(metricName string) (hash, aspect string) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(metricName), procMetricPrefix)
	if !ok {
		return "", ""
	}
	idx := strings.LastIndex(rest, "_")
	if idx <= 0 {
		return "", ""
	}
	candidateHash, candidateAspect := rest[:idx], rest[idx+1:]
	validAspect := false
	for _, a := range procMetricAspects {
		if candidateAspect == a {
			validAspect = true
			break
		}
	}
	if !validAspect || len(candidateHash) != 32 {
		return "", ""
	}
	for _, r := range candidateHash {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return "", ""
		}
	}
	return strings.ToLower(candidateHash), candidateAspect
}

// DiscoverProcessMetrics 发现实例的进程指标族（namespace=AGT.ECS + instance_id 维度过滤）。
// 返回按 hash 聚合的发现结果；无 agent/未配置进程监控时为空清单（非错误——
// 证据阴性语义由编排层按 16 进程上限陷阱显式表达）。
func (c *CESProcessMetricsClient) DiscoverProcessMetrics(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string) ([]ProcessMetricDiscovery, error) {
	if c == nil || c.newAPI == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei process metrics client is not configured")
	}
	instanceID = strings.TrimSpace(instanceID)
	if instanceID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "instance_id is required")
	}
	api, err := c.newAPI(cred, projectID, region)
	if err != nil {
		return nil, err
	}
	namespace := "AGT.ECS"
	dim0 := "instance_id," + instanceID
	limit := int32(1000)
	discoveries := map[string]*ProcessMetricDiscovery{}
	// 分页：v1 ListMetrics 的 start 不是偏移量，而是上一页 meta_data.marker
	// 的不透明游标（官方文档示例 namespace.metric_name.key:value）。首页不传 start。
	marker := ""
	for page := 0; page < 10; page++ { // 上限 10 页防御死循环；单实例 proc 指标正常远低于此
		req := &cesv1model.ListMetricsRequest{
			Namespace: &namespace,
			Dim0:      &dim0,
			Limit:     &limit,
		}
		if marker != "" {
			req.Start = &marker
		}
		resp, err := callWithContext(ctx, func() (*cesv1model.ListMetricsResponse, error) {
			return api.ListMetrics(req)
		})
		if err != nil {
			return nil, mapCESError(err)
		}
		if resp == nil || resp.Metrics == nil || len(*resp.Metrics) == 0 {
			break
		}
		for _, metric := range *resp.Metrics {
			hash, aspect := ParseProcMetricName(metric.MetricName)
			if hash == "" {
				continue
			}
			entry, ok := discoveries[hash]
			if !ok {
				entry = &ProcessMetricDiscovery{Hash: hash, Aspects: []string{}}
				discoveries[hash] = entry
			}
			found := false
			for _, a := range entry.Aspects {
				if a == aspect {
					found = true
					break
				}
			}
			if !found {
				entry.Aspects = append(entry.Aspects, aspect)
			}
		}
		nextMarker := ""
		if resp.MetaData != nil {
			nextMarker = strings.TrimSpace(resp.MetaData.Marker)
		}
		if nextMarker == "" || nextMarker == marker {
			break
		}
		marker = nextMarker
	}
	out := make([]ProcessMetricDiscovery, 0, len(discoveries))
	for _, d := range discoveries {
		// 进程发现顺序会决定 top-N 截断与逐序列观测顺序；hash/方面都必须
		// 稳定排序，否则同一实例两次诊断可能采集不同进程子集，破坏回放确定性。
		sort.SliceStable(d.Aspects, func(i, j int) bool {
			return processAspectRank(d.Aspects[i]) < processAspectRank(d.Aspects[j])
		})
		out = append(out, *d)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Hash < out[j].Hash })
	return out, nil
}

func processAspectRank(aspect string) int {
	for index, candidate := range procMetricAspects {
		if aspect == candidate {
			return index
		}
	}
	return len(procMetricAspects)
}

// ResolveProcessIdentities hash → 原始进程信息反解（v2 ListAgentDimensionInfo）。
// 按官方建议调用方应按 instance_id+dim_value 缓存；首版编排未实现缓存，
// 重复诊断会重新反解（top-5 上限控制请求量）。本客户端无状态逐 hash 查询。
// 未命中的 hash 在返回 map 中缺席（不视为错误：
// agent 上报与维度索引存在时滞，文档未承诺一致性）。
func (c *CESProcessMetricsClient) ResolveProcessIdentities(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string, hashes []string) (map[string]ProcessIdentity, error) {
	if c == nil || c.newAPI == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei process metrics client is not configured")
	}
	api, err := c.newAPI(cred, projectID, region)
	if err != nil {
		return nil, err
	}
	out := make(map[string]ProcessIdentity, len(hashes))
	for _, hash := range hashes {
		hash = strings.TrimSpace(hash)
		if hash == "" {
			continue
		}
		dimValue := hash
		req := &cesv2model.ListAgentDimensionInfoRequest{
			InstanceId: strings.TrimSpace(instanceID),
			DimName:    cesv2model.GetListAgentDimensionInfoRequestDimNameEnum().PROC,
			DimValue:   &dimValue,
		}
		resp, err := callWithContext(ctx, func() (*cesv2model.ListAgentDimensionInfoResponse, error) {
			return api.ListAgentDimensionInfo(req)
		})
		if err != nil {
			return nil, mapCESError(err)
		}
		if resp == nil || resp.Dimensions == nil {
			continue
		}
		for _, dim := range *resp.Dimensions {
			if dim.Value == nil || dim.OriginValue == nil {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(*dim.Value), hash) {
				out[hash] = ProcessIdentity{Hash: hash, OriginValue: strings.TrimSpace(*dim.OriginValue)}
				break
			}
		}
	}
	return out, nil
}
