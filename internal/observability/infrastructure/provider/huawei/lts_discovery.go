package huawei

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
	lts "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/lts/v2"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/services/lts/v2/model"
)

const (
	// ltsDiscoveryCacheTTL 控制自动发现列表的缓存时长，避免每次日志检索都列举
	// 账号下的全部日志组/流；新增日志流最多延迟一个 TTL 可见。
	ltsDiscoveryCacheTTL = 5 * time.Minute
	ltsDiscoveryMaxItems = 500
)

// LTSStreamInfo 是 IAM 全局发现得到的一条日志流元数据。
type LTSStreamInfo struct {
	LogGroupID     string
	LogGroupName   string
	LogStreamID    string
	LogStreamName  string
	LogStreamAlias string
	Tags           map[string]string
	GroupTags      map[string]string
}

// LTSDiscoveryClient 是 LTS 日志组/流发现能力；*LTSClient 实现，测试可注入 mock。
type LTSDiscoveryClient interface {
	ListStreams(ctx context.Context, cred AKSKCredential, projectID, region string) ([]LTSStreamInfo, error)
}

type ltsStreamCacheEntry struct {
	streams   []LTSStreamInfo
	expiresAt time.Time
}

// ListStreams 通过 LTS ListLogGroups + ListLogStreams 发现账号可见的全部日志流，
// 结果按凭证/项目/区域缓存 5 分钟。发现失败按 provider 错误语义显式返回。
func (c *LTSClient) ListStreams(ctx context.Context, cred AKSKCredential, projectID, region string) ([]LTSStreamInfo, error) {
	if c == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei lts client is not configured")
	}
	if strings.TrimSpace(cred.AccessKey) == "" || strings.TrimSpace(cred.SecretKey) == "" {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "huawei ak/sk credential is required")
	}
	projectID = strings.TrimSpace(projectID)
	region = strings.TrimSpace(region)
	if projectID == "" || region == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "project_id and region are required")
	}
	now := c.nowTime()
	cacheKey := ltsCacheKey(cred, projectID, region)
	c.cacheMu.Lock()
	if entry, ok := c.cache[cacheKey]; ok && now.Before(entry.expiresAt) {
		streams := cloneLTSStreamInfos(entry.streams)
		c.cacheMu.Unlock()
		return streams, nil
	}
	c.cacheMu.Unlock()

	streams, err := c.discoverStreams(ctx, cred, projectID, region)
	if err != nil {
		return nil, err
	}
	c.cacheMu.Lock()
	if c.cache == nil {
		c.cache = map[string]ltsStreamCacheEntry{}
	}
	c.cache[cacheKey] = ltsStreamCacheEntry{streams: cloneLTSStreamInfos(streams), expiresAt: now.Add(ltsDiscoveryCacheTTL)}
	c.cacheMu.Unlock()
	return streams, nil
}

func (c *LTSClient) nowTime() time.Time {
	if c != nil && c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *LTSClient) discoverStreams(ctx context.Context, cred AKSKCredential, projectID, region string) ([]LTSStreamInfo, error) {
	client, err := newLTSClient(cred, projectID, region)
	if err != nil {
		return nil, err
	}
	groupsResp, err := callWithContext(ctx, func() (*model.ListLogGroupsResponse, error) {
		return client.ListLogGroups(&model.ListLogGroupsRequest{})
	})
	if err != nil {
		return nil, mapCESError(err)
	}
	groups := []model.LogGroup{}
	if groupsResp != nil && groupsResp.LogGroups != nil {
		groups = *groupsResp.LogGroups
	}
	groupByID := make(map[string]model.LogGroup, len(groups))
	for _, group := range groups {
		if strings.TrimSpace(group.LogGroupId) != "" {
			groupByID[strings.TrimSpace(group.LogGroupId)] = group
		}
	}
	streamsResp, err := callWithContext(ctx, func() (*model.ListLogStreamsResponse, error) {
		return client.ListLogStreams(&model.ListLogStreamsRequest{})
	})
	if err != nil {
		// 某些区域/旧接口只支持按组查询：全局列表失败时回退逐组列举。
		return c.discoverStreamsByGroup(ctx, client, groups, groupByID)
	}
	if streamsResp == nil || streamsResp.LogStreams == nil {
		return []LTSStreamInfo{}, nil
	}
	out := make([]LTSStreamInfo, 0, len(*streamsResp.LogStreams))
	seen := map[string]bool{}
	for _, item := range *streamsResp.LogStreams {
		groupID := ""
		if item.LogGroupId != nil {
			groupID = strings.TrimSpace(*item.LogGroupId)
		}
		if groupID == "" || strings.TrimSpace(item.LogStreamId) == "" {
			continue
		}
		key := groupID + "|" + item.LogStreamId
		if seen[key] {
			continue
		}
		seen[key] = true
		group := groupByID[groupID]
		alias := ""
		if item.LogStreamNameAlias != nil {
			alias = strings.TrimSpace(*item.LogStreamNameAlias)
		}
		out = append(out, LTSStreamInfo{
			LogGroupID: groupID, LogGroupName: strings.TrimSpace(group.LogGroupName),
			LogStreamID: strings.TrimSpace(item.LogStreamId), LogStreamName: strings.TrimSpace(item.LogStreamName),
			LogStreamAlias: alias, Tags: cloneLTSStringMap(item.Tag), GroupTags: cloneLTSStringMap(group.Tag),
		})
		if len(out) >= ltsDiscoveryMaxItems {
			break
		}
	}
	sortLTSStreamInfos(out)
	return out, nil
}

func (c *LTSClient) discoverStreamsByGroup(ctx context.Context, client *lts.LtsClient, groups []model.LogGroup, groupByID map[string]model.LogGroup) ([]LTSStreamInfo, error) {
	out := make([]LTSStreamInfo, 0, 16)
	seen := map[string]bool{}
	for _, group := range groups {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		groupID := strings.TrimSpace(group.LogGroupId)
		if groupID == "" {
			continue
		}
		resp, err := callWithContext(ctx, func() (*model.ListLogStreamResponse, error) {
			return client.ListLogStream(&model.ListLogStreamRequest{LogGroupId: groupID})
		})
		if err != nil {
			return nil, mapCESError(err)
		}
		if resp == nil || resp.LogStreams == nil {
			continue
		}
		for _, item := range *resp.LogStreams {
			if item.LogStreamId == nil || strings.TrimSpace(*item.LogStreamId) == "" {
				continue
			}
			key := groupID + "|" + *item.LogStreamId
			if seen[key] {
				continue
			}
			seen[key] = true
			alias := ""
			if item.LogStreamNameAlias != nil {
				alias = strings.TrimSpace(*item.LogStreamNameAlias)
			}
			out = append(out, LTSStreamInfo{
				LogGroupID: groupID, LogGroupName: strings.TrimSpace(group.LogGroupName),
				LogStreamID: strings.TrimSpace(*item.LogStreamId), LogStreamName: strings.TrimSpace(ltsStringValue(item.LogStreamName)),
				LogStreamAlias: alias, Tags: cloneLTSStringMap(item.Tag), GroupTags: cloneLTSStringMap(groupByID[groupID].Tag),
			})
			if len(out) >= ltsDiscoveryMaxItems {
				sortLTSStreamInfos(out)
				return out, nil
			}
		}
	}
	sortLTSStreamInfos(out)
	return out, nil
}

func ltsStringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func ltsCacheKey(cred AKSKCredential, projectID, region string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(cred.AccessKey) + "\x00" + strings.TrimSpace(cred.SecretKey)))
	return hex.EncodeToString(sum[:8]) + "|" + projectID + "|" + region
}

func cloneLTSStringMap(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func cloneLTSStreamInfos(in []LTSStreamInfo) []LTSStreamInfo {
	if len(in) == 0 {
		return []LTSStreamInfo{}
	}
	out := make([]LTSStreamInfo, len(in))
	for i := range in {
		out[i] = in[i]
		out[i].Tags = cloneLTSStringMap(in[i].Tags)
		out[i].GroupTags = cloneLTSStringMap(in[i].GroupTags)
	}
	return out
}

func sortLTSStreamInfos(items []LTSStreamInfo) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].LogGroupName != items[j].LogGroupName {
			return items[i].LogGroupName < items[j].LogGroupName
		}
		if items[i].LogStreamName != items[j].LogStreamName {
			return items[i].LogStreamName < items[j].LogStreamName
		}
		if items[i].LogGroupID != items[j].LogGroupID {
			return items[i].LogGroupID < items[j].LogGroupID
		}
		return items[i].LogStreamID < items[j].LogStreamID
	})
}
