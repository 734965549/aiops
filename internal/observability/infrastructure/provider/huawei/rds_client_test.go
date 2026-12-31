package huawei

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 步骤 14.2 断点 7：RDS 原生发现保存内网域名（ListInstances 响应）与 MySQL 代理地址
// （ListRdSforMySqlProxy 只读补充；失败 best-effort 不影响基础入库）。
func TestListRDSAttachesPrivateDNSAndProxyLabels(t *testing.T) {
	proxyCalls := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/proxy-list") {
			proxyCalls = append(proxyCalls, r.URL.Path)
			_, _ = w.Write([]byte(`{"proxy_query_info_list":[{"proxy":{"pool_id":"p1","status":"open","address":"10.10.10.10","port":3306,"dns_name":"Proxy.Internal.Example.com"}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"instances":[
			{"id":"mysql-1","name":"mysql-main","status":"ACTIVE","type":"Ha","datastore":{"type":"MySQL"},
			 "private_ips":["192.168.1.11"],"private_dns_names":["Mysql.Internal.Example.com"],
			 "related_instance":[{"id":"mysql-2","type":"replica"}]},
			{"id":"pg-1","name":"pg-main","status":"ACTIVE","type":"Single","datastore":{"type":"PostgreSQL"},
			 "private_ips":["192.168.1.12"]}
		],"total_count":2}`))
	}))
	defer server.Close()
	withResourceEndpointOverride(t, server)

	result, err := NewResourceClient().ListTypeResources(context.Background(), testCredential(), "p1", "cn-south-1", "rds", 10, "")
	if err != nil {
		t.Fatalf("list rds: %v", err)
	}
	if len(result.Resources) != 2 {
		t.Fatalf("expected 2 resources: %+v", result.Resources)
	}
	byID := map[string]map[string]string{}
	for _, res := range result.Resources {
		byID[res.ProviderRef] = res.Labels
	}
	mysqlLabels := byID["mysql-1"]
	if mysqlLabels["private_dns_names"] != "mysql.internal.example.com" {
		t.Fatalf("private_dns_names = %q", mysqlLabels["private_dns_names"])
	}
	if mysqlLabels["proxy_addresses"] != "10.10.10.10" {
		t.Fatalf("proxy_addresses = %q", mysqlLabels["proxy_addresses"])
	}
	if mysqlLabels["proxy_dns_names"] != "proxy.internal.example.com" {
		t.Fatalf("proxy_dns_names = %q", mysqlLabels["proxy_dns_names"])
	}
	if mysqlLabels["rds_instance_role"] != "ha" {
		t.Fatalf("rds_instance_role = %q", mysqlLabels["rds_instance_role"])
	}
	if _, ok := byID["pg-1"]["proxy_addresses"]; ok {
		t.Fatalf("postgres instance must not get proxy labels: %+v", byID["pg-1"])
	}
	// 只对 MySQL 实例调用代理列表接口。
	if len(proxyCalls) != 1 || !strings.Contains(proxyCalls[0], "mysql-1") {
		t.Fatalf("expected one proxy call for mysql-1, got %v", proxyCalls)
	}
}
