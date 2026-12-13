package toolgateway

import (
	"context"
	"testing"
)

func TestValidateOutboundURL_BlocksMetadataIP(t *testing.T) {
	err := ValidateOutboundURL(context.Background(), "http://169.254.169.254/latest/meta-data/", DefaultOutboundPolicy())
	if err == nil {
		t.Fatal("expected metadata IP to be blocked")
	}
}

func TestValidateOutboundURL_BlocksPrivateWithoutLoopback(t *testing.T) {
	err := ValidateOutboundURL(context.Background(), "http://10.0.0.1/", DefaultOutboundPolicy())
	if err == nil {
		t.Fatal("expected private IP to be blocked")
	}
}

func TestValidateOutboundURL_AllowsPublicHost(t *testing.T) {
	if err := ValidateOutboundURL(context.Background(), "http://example.com/", DefaultOutboundPolicy()); err != nil {
		t.Fatalf("expected public host allowed: %v", err)
	}
}

func TestValidateOutboundURL_Allowlist(t *testing.T) {
	policy := OutboundPolicy{AllowedHosts: []string{"example.com"}}
	if err := ValidateOutboundURL(context.Background(), "https://example.com/v1", policy); err != nil {
		t.Fatalf("expected allowlisted host: %v", err)
	}
	if err := ValidateOutboundURL(context.Background(), "https://evil.example.com/v1", policy); err == nil {
		t.Fatal("expected non-allowlisted host rejected")
	}
}

func TestValidateOutboundURL_RejectsRedirectScheme(t *testing.T) {
	if err := ValidateOutboundURL(context.Background(), "file:///etc/passwd", DefaultOutboundPolicy()); err == nil {
		t.Fatal("expected non-http scheme rejected")
	}
}

func TestValidateOutboundURL_AllowPrivateEscapesOnlyWhenConfigured(t *testing.T) {
	// 批次 G8：compose 化 E2E 需要 API 容器访问同网络 mock provider（私有网段）。
	// 私有地址放行必须显式配置，默认仍拦截；link-local/metadata 永不放行。
	policy := OutboundPolicy{AllowPrivate: true}
	if err := ValidateOutboundURL(context.Background(), "http://172.18.0.5:18081/v1", policy); err != nil {
		t.Fatalf("private IP should pass with AllowPrivate: %v", err)
	}
	if err := ValidateOutboundURL(context.Background(), "http://169.254.169.254/latest/meta-data/", policy); err == nil {
		t.Fatal("metadata IP must stay blocked even with AllowPrivate")
	}
	if err := ValidateOutboundURL(context.Background(), "http://10.0.0.1/", DefaultOutboundPolicy()); err == nil {
		t.Fatal("default policy must keep blocking private IPs")
	}
}

func TestValidateOutboundURL_AllowPrivateDoesNotImplyLoopback(t *testing.T) {
	policy := OutboundPolicy{AllowPrivate: true}
	if err := ValidateOutboundURL(context.Background(), "http://127.0.0.1:18081/v1", policy); err == nil {
		t.Fatal("loopback must stay blocked unless AllowLoopback is also set")
	}
}
