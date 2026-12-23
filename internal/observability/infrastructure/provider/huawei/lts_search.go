package huawei

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// searchLogsLTS 走真实 LTS 日志查询。诚实边界（契约登记）：
//   - 账号 extra_config 配置了 lts_log_group_id/lts_log_stream_id（及可选 lts_streams 多流）时，只查询显式流，语义与既有版本一致；
//   - 未配置显式流且 lts_auto_discover 未关闭（默认启用）时，通过 IAM ListLogGroups/ListLogStreams 发现可见日志流，
//     按 service 匹配流名/别名/组名/标签；空 service 或无匹配返回空结果（不臆造全流查询）；
//   - 平台 LogQuery 无 region 字段，取账号首个 region 解析 project_id/endpoint；
//   - lts_service_name 配置后，查询 service 只匹配对应流，不匹配显式报错（防静默查错流）；
//   - 多流查询合并后按时间倒序截断到 Limit；任一目标流查询失败显式报错，不静默丢流；
//   - trace_id 无服务端索引，按返回 content 本地子串过滤；
//   - 服务端 keywords 精确搜索映射 keyword；level 无来源不臆造。
func (a *Adapter) searchLogsLTS(ctx context.Context, pctx domain.ProviderContext, q domain.LogQuery) ([]domain.LogEntry, error) {
	if a == nil || a.credentials == nil || a.lts == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei lts adapter is not configured")
	}
	ltsCfg := ParseLTSConfig(pctx.Account.ExtraConfig)
	streams := ltsCfg.StreamList()
	autoDiscover := len(streams) == 0 && ltsCfg.AutoDiscoveryEnabled()
	if len(streams) == 0 && !autoDiscover {
		return nil, apperr.New(apperr.CodeFailedPrecondition,
			"huawei lts logs require lts_log_group_id and lts_log_stream_id in account extra_config")
	}
	cred, region, projectID, err := a.resolveAKSKRegionProject(ctx, pctx)
	if err != nil {
		return nil, err
	}
	var targets []LTSStream
	if autoDiscover {
		discovered, err := a.discoverLTSStreams(ctx, cred, projectID, region)
		if err != nil {
			return nil, err
		}
		targets = selectAutoLTSStreams(discovered, q.Service)
		if len(targets) == 0 {
			return []domain.LogEntry{}, nil
		}
	} else {
		targets, err = selectLTSStreams(streams, q.Service)
		if err != nil {
			return nil, err
		}
	}
	entries := make([]domain.LogEntry, 0, q.Limit)
	for _, stream := range targets {
		rows, err := a.lts.SearchLogs(ctx, cred, projectID, region, LTSLogQuery{
			LogGroupID:  stream.LogGroupID,
			LogStreamID: stream.LogStreamID,
			Keyword:     q.Keyword,
			FromMS:      q.From * 1000,
			ToMS:        q.To * 1000,
			Limit:       int32(q.Limit),
		})
		if err != nil {
			return nil, err
		}
		service := stream.ServiceName
		if service == "" {
			service = strings.TrimSpace(q.Service)
		}
		entries = append(entries, MapLTSLogRows(rows, service)...)
	}
	// 合并多流结果：时间倒序（同时间按 Ref），按 Limit 截断。
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Timestamp != entries[j].Timestamp {
			return entries[i].Timestamp > entries[j].Timestamp
		}
		return entries[i].Ref < entries[j].Ref
	})
	if q.Limit > 0 && len(entries) > q.Limit {
		entries = entries[:q.Limit]
	}
	// trace_id 本地子串过滤（LTS 无 trace 索引，契约如实登记）。
	if traceID := strings.TrimSpace(q.TraceID); traceID != "" {
		out := entries[:0]
		for _, entry := range entries {
			if strings.Contains(entry.Message, traceID) {
				out = append(out, entry)
			}
		}
		entries = out
	}
	return entries, nil
}

// selectLTSStreams 按查询 service 选择目标流：
//   - service 为空：查询全部已配置流；
//   - service 非空：优先返回服务名匹配的流；没有匹配但存在未命名服务名的单流时
//     保持既有单流兼容（把请求 service 作为该流服务语义）；否则显式报错。
func selectLTSStreams(streams []LTSStream, service string) ([]LTSStream, error) {
	service = strings.TrimSpace(service)
	if service == "" {
		return streams, nil
	}
	matched := make([]LTSStream, 0, len(streams))
	unnamed := make([]LTSStream, 0, 1)
	for _, stream := range streams {
		if stream.ServiceName == "" {
			unnamed = append(unnamed, stream)
			continue
		}
		if stream.ServiceName == service {
			matched = append(matched, stream)
		}
	}
	if len(matched) > 0 {
		return matched, nil
	}
	if len(unnamed) == 1 {
		return unnamed, nil
	}
	configured := make([]string, 0, len(streams))
	for _, stream := range streams {
		if stream.ServiceName != "" {
			configured = append(configured, stream.ServiceName)
		}
	}
	return nil, apperr.New(apperr.CodeFailedPrecondition,
		fmt.Sprintf("service %q does not match any configured lts stream service (%s)", service, strings.Join(configured, ", ")))
}

const ltsAutoSelectMaxStreams = 20

func (a *Adapter) discoverLTSStreams(ctx context.Context, cred AKSKCredential, projectID, region string) ([]LTSStreamInfo, error) {
	discovery, ok := a.lts.(LTSDiscoveryClient)
	if !ok {
		return nil, apperr.New(apperr.CodeFailedPrecondition,
			"huawei lts logs require lts_log_group_id and lts_log_stream_id in account extra_config (auto-discovery is unavailable)")
	}
	return discovery.ListStreams(ctx, cred, projectID, region)
}

// selectAutoLTSStreams 从 IAM 发现的日志流中按 service 匹配流名/别名/组名/标签。
// 空 service 返回空目标（自动发现不做全量流扫查）；无匹配同样返回空目标，由调用方返回空日志。
func selectAutoLTSStreams(streams []LTSStreamInfo, service string) []LTSStream {
	serviceName := strings.TrimSpace(service)
	svc := strings.ToLower(serviceName)
	if svc == "" {
		return nil
	}
	type scored struct {
		stream LTSStream
		score  int
	}
	matches := make([]scored, 0, 4)
	for _, info := range streams {
		score := ltsStreamServiceMatchScore(info, svc)
		if score <= 0 {
			continue
		}
		matches = append(matches, scored{
			stream: LTSStream{LogGroupID: info.LogGroupID, LogStreamID: info.LogStreamID, ServiceName: serviceName},
			score:  score,
		})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		if matches[i].stream.LogGroupID != matches[j].stream.LogGroupID {
			return matches[i].stream.LogGroupID < matches[j].stream.LogGroupID
		}
		return matches[i].stream.LogStreamID < matches[j].stream.LogStreamID
	})
	if len(matches) > ltsAutoSelectMaxStreams {
		matches = matches[:ltsAutoSelectMaxStreams]
	}
	out := make([]LTSStream, 0, len(matches))
	for _, match := range matches {
		out = append(out, match.stream)
	}
	return out
}

func ltsStreamServiceMatchScore(info LTSStreamInfo, svcLower string) int {
	best := 0
	consider := func(text string, exactScore, containsScore int) {
		text = strings.ToLower(strings.TrimSpace(text))
		if text == "" {
			return
		}
		if text == svcLower {
			if exactScore > best {
				best = exactScore
			}
			return
		}
		// 子串匹配要求 service 至少 3 字符，避免 "db"/"api" 命中大量无关流。
		if len(svcLower) >= 3 && strings.Contains(text, svcLower) && containsScore > best {
			best = containsScore
		}
	}
	consider(info.LogStreamName, 100, 60)
	consider(info.LogStreamAlias, 95, 55)
	consider(info.LogGroupName, 80, 45)
	for _, tags := range []map[string]string{info.Tags, info.GroupTags} {
		for _, value := range tags {
			consider(value, 90, 35)
		}
	}
	return best
}
