package persistence

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

// 批次 W9c-1：持久化边界提取语义——显式值优先，labels 兜底，列是权威查询入口。
func TestToResourceModelPrivateIPExtraction(t *testing.T) {
	cases := []struct {
		name     string
		res      *domain.Resource
		expected string
	}{
		{
			name:     "labels 提取——hybrid 增强写入 labels 的既有路径自动获益",
			res:      &domain.Resource{ID: "r1", Name: "ecs-a", Labels: map[string]string{"private_ip": "10.0.1.5"}},
			expected: "10.0.1.5",
		},
		{
			name:     "显式值优先于 labels",
			res:      &domain.Resource{ID: "r2", Name: "ecs-b", PrivateIP: "10.0.2.8", Labels: map[string]string{"private_ip": "10.0.1.5"}},
			expected: "10.0.2.8",
		},
		{
			name:     "显式值去空白",
			res:      &domain.Resource{ID: "r3", Name: "ecs-c", PrivateIP: "  10.0.3.9  "},
			expected: "10.0.3.9",
		},
		{
			name:     "无 IP 时为空串——ces 模式边界（不视为错误）",
			res:      &domain.Resource{ID: "r4", Name: "ecs-d", Labels: map[string]string{"flavor": "s6"}},
			expected: "",
		},
		{
			name:     "nil labels 不 panic",
			res:      &domain.Resource{ID: "r5", Name: "ecs-e"},
			expected: "",
		},
		{
			name: "逗号分隔多 IP 投影第一个——DCS 集群实例实测形态（2026-12-20 现网 79/314/411 字符超长）",
			res: &domain.Resource{ID: "r7", Name: "dcs-cluster", Labels: map[string]string{
				"private_ip": "192.168.0.10,192.168.0.11,192.168.0.12,192.168.0.13,192.168.0.14,192.168.0.15,192.168.0.16,192.168.0.17,192.168.0.18,192.168.0.19,192.168.0.20,192.168.0.21,192.168.0.22,192.168.0.23,192.168.0.24,192.168.0.25,192.168.0.26,192.168.0.27,192.168.0.28,192.168.0.29,192.168.0.30,192.168.0.31,192.168.0.32,192.168.0.33,192.168.0.34,192.168.0.35,192.168.0.36,192.168.0.37,192.168.0.38",
			}},
			expected: "192.168.0.10",
		},
		{
			name:     "多 IP 含空白 token 去空白",
			res:      &domain.Resource{ID: "r8", Name: "dcs-b", Labels: map[string]string{"private_ip": " 10.0.0.1 , 10.0.0.2 "}},
			expected: "10.0.0.1",
		},
		{
			name:     "显式多 IP 同样投影第一个",
			res:      &domain.Resource{ID: "r9", Name: "dcs-c", PrivateIP: "10.0.0.1,10.0.0.2"},
			expected: "10.0.0.1",
		},
		{
			name:     "单 token 超列宽投影为空而非截断——截断是错误数据",
			res:      &domain.Resource{ID: "r10", Name: "weird", Labels: map[string]string{"private_ip": "this-is-not-an-ip-address-and-exceeds-forty-five-chars"}},
			expected: "",
		},
		{
			name:     "IPv6 单地址 39 字符内保留",
			res:      &domain.Resource{ID: "r11", Name: "ecs-v6", Labels: map[string]string{"private_ip": "fd00::1234:5678:90ab:cdef"}},
			expected: "fd00::1234:5678:90ab:cdef",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := toResourceModel(tc.res)
			if m.PrivateIP != tc.expected {
				t.Fatalf("private_ip = %q, want %q", m.PrivateIP, tc.expected)
			}
		})
	}
}

// 反向映射：列值回到 domain（labels 中的原始值独立保留）。
func TestToResourceDomainPrivateIPRoundtrip(t *testing.T) {
	res := &domain.Resource{ID: "r6", Name: "ecs-f", Labels: map[string]string{"private_ip": "192.168.1.10"}}
	m := toResourceModel(res)
	back := toResourceDomain(&m)
	if back.PrivateIP != "192.168.1.10" {
		t.Fatalf("roundtrip private_ip = %q", back.PrivateIP)
	}
	if back.Labels["private_ip"] != "192.168.1.10" {
		t.Fatalf("labels 原始值应保留, got %q", back.Labels["private_ip"])
	}
}

// TestResourceRepository_CloudSyncPrivateIPProjection 现网回归（2026-12-20 批次 sync-1230da44）：
// DCS 集群实例 labels.private_ip 为逗号分隔多 IP（实测 79/314/411 字符），整串写入
// varchar(45) 导致 3 条资源持久化失败；同时批量 upsert / update / hybrid patch 三条
// 路径均不刷新 private_ip 列。本测试钉扎修复后的列投影与刷新语义。需要 Postgres，不可用时跳过。
func TestResourceRepository_CloudSyncPrivateIPProjection(t *testing.T) {
	db := openAssetTestPostgres(t)
	appRepo := NewApplicationRepository(db)
	resRepo := NewResourceRepository(db)
	ctx := context.Background()

	appID := uniqueAssetAppID(t)
	accountID := "acc-privip-" + appID[:8]
	batchID := "batch-privip-" + appID[4:12]
	fencingToken := "fence-privip-" + appID[4:12]
	t.Cleanup(func() { deleteTestApplications(t, db, appID) })

	if err := appRepo.Create(ctx, &domain.Application{ID: appID, Name: "privip-app", Environment: "prod"}); err != nil {
		t.Fatalf("create app: %v", err)
	}
	createTestSyncBatch(t, db, accountID, batchID, fencingToken)
	now := time.Now().UTC()

	// 411 字符多 IP 串，模拟现网 DCS 集群实例。
	multiIP := "192.168.0.10"
	for i := 11; i <= 38; i++ {
		multiIP += ",192.168.0." + strconv.Itoa(i)
	}
	if len(multiIP) <= 45 {
		t.Fatalf("fixture must exceed varchar(45), got %d chars", len(multiIP))
	}

	key := domain.CloudResourceKey{IntegrationAccountID: accountID, CloudResourceType: "dcs", CloudResourceID: "dcs-cluster-1", Region: "cn-south-1"}
	res := &domain.Resource{
		ID: uniqueAssetResourceID(t), ApplicationID: appID, IntegrationAccountID: accountID,
		CloudResourceType: "dcs", CloudResourceID: "dcs-cluster-1", Region: "cn-south-1",
		Source: domain.ResourceSourceCloudSync, SyncStatus: domain.SyncStatusActive, LastSyncedAt: &now,
		Name: "dcs-cluster-1", ResourceType: "middleware",
		Labels: map[string]string{"private_ip": multiIP, "engine": "redis"},
	}

	// 1) 批量插入：超长多 IP 不再持久化失败，列投影首 IP，labels 保留完整串。
	created, _, err := resRepo.UpsertCloudSyncBatchWithLease(ctx, []*domain.Resource{res}, batchID, fencingToken)
	if err != nil {
		t.Fatalf("batch insert with 300+ char multi-IP must not fail: %v", err)
	}
	if created != 1 {
		t.Fatalf("expected created=1, got %d", created)
	}
	got, err := resRepo.FindByCloudKey(ctx, key)
	if err != nil {
		t.Fatalf("find after batch insert: %v", err)
	}
	if got.PrivateIP != "192.168.0.10" {
		t.Fatalf("column must project first IP, got %q", got.PrivateIP)
	}
	if got.Labels["private_ip"] != multiIP {
		t.Fatalf("labels must retain full multi-IP string, got %q", got.Labels["private_ip"])
	}

	// 2) 批量更新：首 IP 变化时列同步刷新。
	multiIP2 := "10.1.0.5,10.1.0.6"
	upd := *res
	upd.ID = uniqueAssetResourceID(t)
	upd.Labels = map[string]string{"private_ip": multiIP2, "engine": "redis"}
	if _, _, err := resRepo.UpsertCloudSyncBatchWithLease(ctx, []*domain.Resource{&upd}, batchID, fencingToken); err != nil {
		t.Fatalf("batch update: %v", err)
	}
	got, err = resRepo.FindByCloudKey(ctx, key)
	if err != nil {
		t.Fatalf("find after batch update: %v", err)
	}
	if got.PrivateIP != "10.1.0.5" {
		t.Fatalf("batch update must refresh column, got %q", got.PrivateIP)
	}

	// 3) 逐条更新路径（批量失败回退路径）：列同步刷新且 labels 无 IP 时列清空。
	single := *res
	single.ID = got.ID
	single.Labels = map[string]string{"engine": "redis"}
	if _, err := resRepo.UpsertCloudSyncWithLease(ctx, &single, batchID, fencingToken); err != nil {
		t.Fatalf("single upsert update: %v", err)
	}
	got, err = resRepo.FindByCloudKey(ctx, key)
	if err != nil {
		t.Fatalf("find after single update: %v", err)
	}
	if got.PrivateIP != "" {
		t.Fatalf("update must clear column when labels lose private_ip, got %q", got.PrivateIP)
	}

	// 4) hybrid 第二阶段 patch：列随 labels 重投影（修复前 hybrid 账号列永久为空）。
	n, err := resRepo.PatchCloudSyncLabelsBatchWithLease(ctx, []domain.CloudSyncLabelPatch{
		{CloudResourceKey: key, Labels: map[string]string{"engine": "redis", "private_ip": "172.16.0.7,172.16.0.8"}},
	}, batchID, fencingToken)
	if err != nil {
		t.Fatalf("patch labels: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 patched row, got %d", n)
	}
	got, err = resRepo.FindByCloudKey(ctx, key)
	if err != nil {
		t.Fatalf("find after patch: %v", err)
	}
	if got.PrivateIP != "172.16.0.7" {
		t.Fatalf("patch must re-project column, got %q", got.PrivateIP)
	}

	// 5) ListByPrivateIP 等值通道对投影首 IP 命中。
	hits, err := resRepo.ListByPrivateIP(ctx, accountID, "cn-south-1", "172.16.0.7")
	if err != nil {
		t.Fatalf("list by private ip: %v", err)
	}
	if len(hits) != 1 || hits[0].CloudResourceID != "dcs-cluster-1" {
		t.Fatalf("first-IP exact match must hit, got %+v", hits)
	}
}
