package huawei

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"regexp"
	"strings"

	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/signer"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/request"

	apperr "github.com/734965549/aiops/pkg/errors"
)

// CCE Pod 容器日志只读读取（发版失败自动排查扩容）。
//
// 安全边界：只发 GET；只允许读取 namespace/pod/container 的日志文本；
// 读取后先在 provider 侧做敏感字段脱敏（password/token/secret/apikey/Authorization 等），
// 再按字节上限保留尾部（崩溃前的日志在尾部）。不读取环境变量/Secret/ConfigMap。

// ErrPodLogsUnavailable 表示容器日志当前不可读（容器未启动/无 previous 容器/等待中）。
var ErrPodLogsUnavailable = errors.New("cce pod logs unavailable")

const (
	// PodLogDefaultTailLines 默认读取尾部行数。
	PodLogDefaultTailLines = 200
	// PodLogMaxTailLines 单次读取尾部行数上限。
	PodLogMaxTailLines = 1000
	// PodLogMaxBytes 单次采集保留的日志字节上限（脱敏后按尾部截断）。
	PodLogMaxBytes   = 16 * 1024
	podLogFetchLimit = 1 << 20
)

var (
	kubePodNamePattern       = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?$`)
	kubeContainerNamePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
	podLogSecretAssign       = regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|secret[_-]?key|credential|authorization)(\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,;]+)`)
	podLogBearer             = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._\-]+`)
	podLogURLCredentials     = regexp.MustCompile(`(?i)([a-z][a-z0-9+.\-]*://)[^/\s:@]+:[^/\s@]+@`)
)

// PodLogRequest 是一次容器日志读取请求。
type PodLogRequest struct {
	Namespace string
	Pod       string
	Container string
	Previous  bool
	TailLines int
}

// PodLogResult 是脱敏并截断后的日志结果。
type PodLogResult struct {
	Content   string
	Truncated bool
}

// ListPodLogs 读取一个 Pod 容器的日志（只读、脱敏、截断尾部）。
func (c *cceKubeClient) ListPodLogs(ctx context.Context, cred AKSKCredential, target CCEKubeTarget, in PodLogRequest) (*PodLogResult, error) {
	base, err := c.resolveBase(target)
	if err != nil {
		return nil, err
	}
	ns, err := kubeNamespacePath(in.Namespace)
	if err != nil {
		return nil, err
	}
	pod := strings.TrimSpace(in.Pod)
	if !kubePodNamePattern.MatchString(pod) {
		return nil, apperr.New(apperr.CodeInvalidArgument, "invalid kubernetes pod name")
	}
	container := strings.TrimSpace(in.Container)
	if container != "" && !kubeContainerNamePattern.MatchString(container) {
		return nil, apperr.New(apperr.CodeInvalidArgument, "invalid kubernetes container name")
	}
	tail := in.TailLines
	if tail <= 0 {
		tail = PodLogDefaultTailLines
	}
	if tail > PodLogMaxTailLines {
		tail = PodLogMaxTailLines
	}
	query := map[string]string{"tailLines": fmt.Sprintf("%d", tail)}
	if container != "" {
		query["container"] = container
	}
	if in.Previous {
		query["previous"] = "true"
	}
	raw, err := c.getPodLogRaw(ctx, cred, base, "/api/v1/namespaces/"+ns+"/pods/"+pod+"/log", query)
	if err != nil {
		return nil, err
	}
	content, truncated := SanitizeAndTrimPodLogs(string(raw), PodLogMaxBytes)
	return &PodLogResult{Content: content, Truncated: truncated}, nil
}

func (c *cceKubeClient) getPodLogRaw(ctx context.Context, cred AKSKCredential, base, path string, query map[string]string) ([]byte, error) {
	builder := request.NewHttpRequestBuilder().WithEndpoint(base).WithPath(path).WithMethod("GET")
	for key, value := range query {
		builder = builder.AddQueryParam(key, reflect.ValueOf(value))
	}
	req := builder.Build()
	headers, err := signer.Sign(req, cred.AccessKey, cred.SecretKey)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "sign cce kubernetes request failed")
	}
	httpReq, err := req.ConvertRequest()
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "build cce kubernetes request failed")
	}
	httpReq = httpReq.WithContext(ctx)
	for attempt := 1; attempt <= cceKubeMaxAttempts; attempt++ {
		attemptReq := httpReq.Clone(ctx)
		for key, value := range headers {
			attemptReq.Header.Set(key, value)
		}
		// CCE API 网关对 Accept: text/plain 直接返回 406；用通配 Accept，由响应体决定文本内容。
		attemptReq.Header.Set("Accept", "*/*")
		resp, doErr := c.httpClient.Do(attemptReq)
		if doErr != nil {
			return nil, apperr.Wrap(doErr, apperr.CodeUnavailable, "cce kubernetes api unreachable")
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt < cceKubeMaxAttempts {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if waitErr := waitCCEKubeRetry(ctx, c.rateLimitDelay(attempt)); waitErr != nil {
				return nil, waitErr
			}
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, podLogFetchLimit))
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, fmt.Errorf("%w: status %d", ErrCCEKubeForbidden, resp.StatusCode)
		}
		if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("%w: status %d", ErrPodLogsUnavailable, resp.StatusCode)
		}
		if resp.StatusCode != http.StatusOK {
			return nil, apperr.New(apperr.CodeUnavailable, fmt.Sprintf("cce kubernetes logs returned status %d", resp.StatusCode))
		}
		if readErr != nil {
			return nil, apperr.Wrap(readErr, apperr.CodeUnavailable, "read cce kubernetes logs failed")
		}
		return body, nil
	}
	return nil, apperr.New(apperr.CodeUnavailable, "cce kubernetes api rate limited after retries")
}

// SanitizePodLogs 脱敏日志中的凭据类字段值（保留键名与上下文，替换值为 ***）。
func SanitizePodLogs(content string) string {
	// Bearer 先整体替换，避免 Authorization: Bearer xxx 只把 Bearer 换掉而留下令牌。
	out := podLogBearer.ReplaceAllString(content, "Bearer ***")
	out = podLogSecretAssign.ReplaceAllString(out, "${1}${2}***")
	out = podLogURLCredentials.ReplaceAllString(out, "${1}***:***@")
	return out
}

// SanitizeAndTrimPodLogs 先脱敏再保留尾部 maxBytes 字节（按行边界尽量对齐）。
func SanitizeAndTrimPodLogs(content string, maxBytes int) (string, bool) {
	sanitized := SanitizePodLogs(content)
	if maxBytes <= 0 {
		maxBytes = PodLogMaxBytes
	}
	if len(sanitized) <= maxBytes {
		return sanitized, false
	}
	tail := sanitized[len(sanitized)-maxBytes:]
	if idx := strings.IndexByte(tail, '\n'); idx >= 0 && idx+1 < len(tail) {
		tail = tail[idx+1:]
	}
	return tail, true
}
