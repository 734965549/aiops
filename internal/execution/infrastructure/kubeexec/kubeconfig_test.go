package kubeexec

import (
	"encoding/base64"
	"strings"
	"testing"
)

func mkKubeconfig(userBlock string) string {
	ca := base64.StdEncoding.EncodeToString([]byte("bad-pem"))
	_ = ca
	return `
apiVersion: v1
kind: Config
current-context: ctx-1
contexts:
- name: ctx-1
  context:
    cluster: cluster-1
    user: user-1
    namespace: ops
clusters:
- name: cluster-1
  cluster:
    server: https://k8s.example.com:6443
    insecure-skip-tls-verify: true
users:
- name: user-1
  user:
` + userBlock + "\n"
}

func TestParseKubeconfigTokenAuth(t *testing.T) {
	creds, err := ParseKubeconfig(mkKubeconfig("    token: abc123\n"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if creds.Server != "https://k8s.example.com:6443" {
		t.Fatalf("server mismatch: %s", creds.Server)
	}
	if creds.BearerToken != "abc123" {
		t.Fatalf("token mismatch: %q", creds.BearerToken)
	}
	if creds.DefaultNamespace != "ops" {
		t.Fatalf("default namespace mismatch: %q", creds.DefaultNamespace)
	}
	if creds.TLSConfig == nil || !creds.TLSConfig.InsecureSkipVerify {
		t.Fatal("insecure-skip-tls-verify must propagate")
	}
}

func TestParseKubeconfigBasicAuth(t *testing.T) {
	creds, err := ParseKubeconfig(mkKubeconfig("    username: admin\n    password: s3cret\n"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if creds.Username != "admin" || creds.Password != "s3cret" {
		t.Fatal("basic auth material missing")
	}
}

func TestParseKubeconfigRejectsDynamicForms(t *testing.T) {
	execForm := "    token: abc\n    exec:\n      command: aws-iam-authenticator\n"
	if _, err := ParseKubeconfig(mkKubeconfig(execForm)); err == nil {
		t.Fatal("exec-plugin must be rejected fail-closed")
	}
	authProviderForm := "    token: abc\n    auth-provider:\n      name: gcp\n"
	if _, err := ParseKubeconfig(mkKubeconfig(authProviderForm)); err == nil {
		t.Fatal("auth-provider must be rejected fail-closed")
	}
}

func TestParseKubeconfigFailClosed(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"no current-context", "apiVersion: v1\ncontexts: []\n"},
		{"dangling context", mkKubeconfig("    token: abc\n") + ""},
		{"no credentials", mkKubeconfig("")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "dangling context" {
				// 引用不存在的 cluster/user
				raw := strings.Replace(mkKubeconfig("    token: abc\n"), "cluster: cluster-1", "cluster: ghost", 1)
				if _, err := ParseKubeconfig(raw); err == nil {
					t.Fatal("dangling cluster reference must fail")
				}
				return
			}
			if _, err := ParseKubeconfig(tc.raw); err == nil {
				t.Fatal("expected fail-closed error")
			}
		})
	}
}
