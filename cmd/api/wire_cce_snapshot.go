package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	huaweiobs "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
)

// CCE 集群快照共享读取缓存（步骤 12.2）：
// Pod IP 清单 worker 每 60s 强制刷新；发版事件采集每 120s 读取同一缓存（TTL 90s 内直接复用）。
// 并发调用（含 worker 与按需刷新）经 per-cluster 单飞合并为一次 CCE 读取，避免重复请求触发 429。
const cceSnapshotCacheTTL = 90 * time.Second

type cceSnapshotEntry struct {
	snapshot  *huaweiobs.CCEClusterSnapshot
	fetchedAt time.Time
	loading   bool
	wait      chan struct{}
}

type cceClusterSnapshotCache struct {
	pods             huaweiobs.CCEKubeClient
	snapshot         huaweiobs.CCEKubeSnapshotClient
	ttl              time.Duration
	includeWorkloads bool
	mu               sync.Mutex
	entries          map[string]*cceSnapshotEntry
}

func newCCEClusterSnapshotCache(pods huaweiobs.CCEKubeClient, snapshot huaweiobs.CCEKubeSnapshotClient, ttl time.Duration, includeWorkloads bool) *cceClusterSnapshotCache {
	if ttl <= 0 {
		ttl = cceSnapshotCacheTTL
	}
	return &cceClusterSnapshotCache{
		pods: pods, snapshot: snapshot, ttl: ttl, includeWorkloads: includeWorkloads,
		entries: map[string]*cceSnapshotEntry{},
	}
}

// Get 返回集群快照。force=true 表示消费者必须拿到本轮新读取（Pod IP 清单周期刷新）；
// force=false 时 TTL 内复用缓存（发版事件采集与 Pod 清单共享同一轮 CCE 读取）。
func (c *cceClusterSnapshotCache) Get(ctx context.Context, cred huaweiobs.AKSKCredential, target huaweiobs.CCEKubeTarget, force bool) (*huaweiobs.CCEClusterSnapshot, error) {
	if c == nil || (c.pods == nil && c.snapshot == nil) {
		return nil, errors.New("cce snapshot cache is not configured")
	}
	key := strings.Join([]string{target.EndpointTemplate, target.Region, target.ClusterID}, "|")
	for {
		c.mu.Lock()
		entry := c.entries[key]
		now := time.Now()
		if entry != nil && !entry.loading && entry.snapshot != nil && !force && now.Sub(entry.fetchedAt) < c.ttl {
			snapshot := entry.snapshot
			c.mu.Unlock()
			return snapshot, nil
		}
		if entry != nil && entry.loading {
			wait := entry.wait
			c.mu.Unlock()
			select {
			case <-wait:
				// 等待期间已有其他调用完成一轮读取；本轮不再强制重复请求。
				force = false
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if entry == nil {
			entry = &cceSnapshotEntry{}
			c.entries[key] = entry
		}
		entry.loading = true
		wait := make(chan struct{})
		entry.wait = wait
		c.mu.Unlock()

		snapshot, err := c.fetch(ctx, cred, target)

		c.mu.Lock()
		entry.loading = false
		if err == nil {
			entry.snapshot = snapshot
			entry.fetchedAt = time.Now()
		}
		close(wait)
		c.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return snapshot, nil
	}
}

func (c *cceClusterSnapshotCache) fetch(ctx context.Context, cred huaweiobs.AKSKCredential, target huaweiobs.CCEKubeTarget) (*huaweiobs.CCEClusterSnapshot, error) {
	if c.includeWorkloads && c.snapshot != nil {
		return c.snapshot.ListClusterSnapshot(ctx, cred, target)
	}
	if c.pods != nil {
		pods, err := c.pods.ListPods(ctx, cred, target)
		if err != nil {
			return nil, err
		}
		return &huaweiobs.CCEClusterSnapshot{Pods: pods}, nil
	}
	full, err := c.snapshot.ListClusterSnapshot(ctx, cred, target)
	if err != nil {
		return nil, err
	}
	return &huaweiobs.CCEClusterSnapshot{Pods: full.Pods}, nil
}
