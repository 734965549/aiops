package evidence

import "testing"

func TestSplitServerAddress(t *testing.T) {
	cases := []struct {
		in       string
		wantHost string
		wantPort string
	}{
		{"", "", ""},
		{"  ", "", ""},
		{"192.168.1.10:5432", "192.168.1.10", "5432"},
		{"192.168.1.10", "192.168.1.10", ""},
		{"rds-instance-01.cn-north-4.rds.huaweicloud.com", "rds-instance-01.cn-north-4.rds.huaweicloud.com", ""},
		{"rds.example.com:5432", "rds.example.com", "5432"},
		{"[::1]:5432", "::1", "5432"},
		{"[fe80::1]", "fe80::1", ""},
		{"::1", "::1", ""},         // 裸 IPv6 不拆端口
		{"fe80::a", "fe80::a", ""}, // 裸 IPv6 多冒号不拆
		{"host:", "host", ""},      // 空端口按无端口
	}
	for _, c := range cases {
		host, port := SplitServerAddress(c.in)
		if host != c.wantHost || port != c.wantPort {
			t.Errorf("SplitServerAddress(%q) = (%q, %q), want (%q, %q)", c.in, host, port, c.wantHost, c.wantPort)
		}
	}
}

func TestIsIPLiteral(t *testing.T) {
	for _, in := range []string{"192.168.1.10", "10.0.0.1", "::1", "fe80::a", " 10.0.0.1 "} {
		if !IsIPLiteral(in) {
			t.Errorf("IsIPLiteral(%q) = false, want true", in)
		}
	}
	for _, in := range []string{"", "rds.example.com", "rds-instance-01.cn-north-4.rds.huaweicloud.com", "999.999.1.1"} {
		if IsIPLiteral(in) {
			t.Errorf("IsIPLiteral(%q) = true, want false", in)
		}
	}
}
