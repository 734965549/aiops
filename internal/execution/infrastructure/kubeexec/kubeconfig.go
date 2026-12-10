package kubeexec

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/execution/application"
	"gopkg.in/yaml.v3"
)

// kubeconfig.go 最小 kubeconfig 解析——静态形态only（包文档登记的边界）。

// kubeconfigFile yaml 映射结构（仅声明消费字段，未知字段忽略）。
type kubeconfigFile struct {
	CurrentContext string `yaml:"current-context"`
	Clusters       []struct {
		Name    string `yaml:"name"`
		Cluster struct {
			Server                   string `yaml:"server"`
			CertificateAuthorityData string `yaml:"certificate-authority-data"`
			InsecureSkipTLSVerify    bool   `yaml:"insecure-skip-tls-verify"`
		} `yaml:"cluster"`
	} `yaml:"clusters"`
	Users []struct {
		Name string `yaml:"name"`
		User struct {
			ClientCertificateData string `yaml:"client-certificate-data"`
			ClientKeyData         string `yaml:"client-key-data"`
			Token                 string `yaml:"token"`
			Username              string `yaml:"username"`
			Password              string `yaml:"password"`
			// exec/auth-provider 显式不解析——存在即报错（fail-closed 优于静默忽略凭据）。
			Exec         map[string]any `yaml:"exec"`
			AuthProvider map[string]any `yaml:"auth-provider"`
		} `yaml:"user"`
	} `yaml:"users"`
	Contexts []struct {
		Name    string `yaml:"name"`
		Context struct {
			Cluster   string `yaml:"cluster"`
			User      string `yaml:"user"`
			Namespace string `yaml:"namespace"`
		} `yaml:"context"`
	} `yaml:"contexts"`
}

// ErrUnsupportedKubeconfig exec-plugin/auth-provider 等动态凭据形态。
var ErrUnsupportedKubeconfig = errors.New("kubeconfig uses unsupported dynamic credential form (exec-plugin/auth-provider)")

// ParseKubeconfig 解析 kubeconfig YAML 全文为连接材料。
// fail-closed：current-context 缺失、cluster/user 引用悬空、server 为空、
// 无任何可用凭据形态，均视为配置错误而非运行时降级。
func ParseKubeconfig(raw string) (*application.KubeClusterCredentials, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("kubeconfig is empty")
	}
	var file kubeconfigFile
	if err := yaml.Unmarshal([]byte(raw), &file); err != nil {
		return nil, fmt.Errorf("parse kubeconfig yaml failed: %w", err)
	}
	if file.CurrentContext == "" {
		return nil, errors.New("kubeconfig missing current-context")
	}
	var ctxBinding *struct {
		Cluster   string `yaml:"cluster"`
		User      string `yaml:"user"`
		Namespace string `yaml:"namespace"`
	}
	for i := range file.Contexts {
		if file.Contexts[i].Name == file.CurrentContext {
			ctxBinding = &file.Contexts[i].Context
			break
		}
	}
	if ctxBinding == nil {
		return nil, fmt.Errorf("current-context %q not found in contexts", file.CurrentContext)
	}

	var cluster *struct {
		Server                   string `yaml:"server"`
		CertificateAuthorityData string `yaml:"certificate-authority-data"`
		InsecureSkipTLSVerify    bool   `yaml:"insecure-skip-tls-verify"`
	}
	for i := range file.Clusters {
		if file.Clusters[i].Name == ctxBinding.Cluster {
			cluster = &file.Clusters[i].Cluster
			break
		}
	}
	if cluster == nil {
		return nil, fmt.Errorf("cluster %q not found in clusters", ctxBinding.Cluster)
	}
	server := strings.TrimSpace(cluster.Server)
	if server == "" {
		return nil, errors.New("cluster server is empty")
	}

	var user *struct {
		ClientCertificateData string         `yaml:"client-certificate-data"`
		ClientKeyData         string         `yaml:"client-key-data"`
		Token                 string         `yaml:"token"`
		Username              string         `yaml:"username"`
		Password              string         `yaml:"password"`
		Exec                  map[string]any `yaml:"exec"`
		AuthProvider          map[string]any `yaml:"auth-provider"`
	}
	for i := range file.Users {
		if file.Users[i].Name == ctxBinding.User {
			user = &file.Users[i].User
			break
		}
	}
	if user == nil {
		return nil, fmt.Errorf("user %q not found in users", ctxBinding.User)
	}
	if len(user.Exec) > 0 || len(user.AuthProvider) > 0 {
		return nil, ErrUnsupportedKubeconfig
	}

	creds := &application.KubeClusterCredentials{
		Server:           server,
		BearerToken:      strings.TrimSpace(user.Token),
		Username:         user.Username,
		Password:         user.Password,
		DefaultNamespace: ctxBinding.Namespace,
	}

	tlsConfig, hasCert, err := buildTLSConfig(cluster, user)
	if err != nil {
		return nil, err
	}
	creds.TLSConfig = tlsConfig

	if !hasCert && creds.BearerToken == "" && user.Username == "" {
		return nil, errors.New("kubeconfig user has no usable static credential (cert/token/basic)")
	}
	return creds, nil
}

func buildTLSConfig(cluster *struct {
	Server                   string `yaml:"server"`
	CertificateAuthorityData string `yaml:"certificate-authority-data"`
	InsecureSkipTLSVerify    bool   `yaml:"insecure-skip-tls-verify"`
}, user *struct {
	ClientCertificateData string         `yaml:"client-certificate-data"`
	ClientKeyData         string         `yaml:"client-key-data"`
	Token                 string         `yaml:"token"`
	Username              string         `yaml:"username"`
	Password              string         `yaml:"password"`
	Exec                  map[string]any `yaml:"exec"`
	AuthProvider          map[string]any `yaml:"auth-provider"`
}) (*tls.Config, bool, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: cluster.InsecureSkipTLSVerify} //nolint:gosec // 字段语义即 kubeconfig 标准，用户显式声明
	if !cluster.InsecureSkipTLSVerify && cluster.CertificateAuthorityData != "" {
		caPEM, err := base64.StdEncoding.DecodeString(cluster.CertificateAuthorityData)
		if err != nil {
			return nil, false, fmt.Errorf("decode certificate-authority-data failed: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caPEM) {
			return nil, false, errors.New("certificate-authority-data contains no valid PEM")
		}
		cfg.RootCAs = pool
	}
	hasCert := false
	if user.ClientCertificateData != "" && user.ClientKeyData != "" {
		certPEM, err := base64.StdEncoding.DecodeString(user.ClientCertificateData)
		if err != nil {
			return nil, false, fmt.Errorf("decode client-certificate-data failed: %w", err)
		}
		keyPEM, err := base64.StdEncoding.DecodeString(user.ClientKeyData)
		if err != nil {
			return nil, false, fmt.Errorf("decode client-key-data failed: %w", err)
		}
		pair, err := tls.X509KeyPair(certPEM, keyPEM)
		if err != nil {
			return nil, false, fmt.Errorf("load client keypair failed: %w", err)
		}
		cfg.Certificates = []tls.Certificate{pair}
		hasCert = true
	}
	return cfg, hasCert, nil
}
