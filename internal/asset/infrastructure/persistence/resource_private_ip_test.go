package persistence

import (
	"testing"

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
