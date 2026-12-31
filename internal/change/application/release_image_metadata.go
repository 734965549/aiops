package application

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/change/domain"
)

// 发版镜像 tag 元数据解析与查询编排（优先级 3）：
// 从镜像引用解析 SWR registry/区域/命名空间/仓库/tag，查询 tag 元数据（构建时间/digest/大小），
// 用于识别 tag 被覆盖（Updated 明显晚于 Created）与镜像构建时间。

var swrHostPattern = regexp.MustCompile(`^swr\.([a-z0-9-]+)\.myhuaweicloud\.com(?::\d+)?$`)

// ImageReference 是从容器镜像引用解析出的定位信息。
type ImageReference struct {
	Raw        string
	Registry   string
	Region     string
	Namespace  string
	Repository string
	Tag        string
	Digest     string
	IsSWR      bool
}

// ParseImageReference 解析镜像引用；支持 [registry/]namespace/repository[:tag][@digest]。
// IsSWR 仅在 registry 为 swr.<region>.myhuaweicloud.com 时为 true。
func ParseImageReference(image string) ImageReference {
	ref := ImageReference{Raw: strings.TrimSpace(image)}
	work := ref.Raw
	if idx := strings.Index(work, "@"); idx >= 0 {
		ref.Digest = strings.TrimSpace(work[idx+1:])
		work = work[:idx]
	}
	slash := strings.LastIndex(work, "/")
	colon := strings.LastIndex(work, ":")
	if colon > slash {
		ref.Tag = strings.TrimSpace(work[colon+1:])
		work = work[:colon]
	}
	path := work
	if idx := strings.Index(work, "/"); idx >= 0 {
		ref.Registry = strings.ToLower(strings.TrimSpace(work[:idx]))
		path = work[idx+1:]
	}
	if match := swrHostPattern.FindStringSubmatch(ref.Registry); len(match) == 2 {
		ref.IsSWR = true
		ref.Region = match[1]
	}
	if path == "" {
		return ref
	}
	if idx := strings.Index(path, "/"); idx >= 0 {
		ref.Namespace = strings.TrimSpace(path[:idx])
		ref.Repository = strings.TrimSpace(path[idx+1:])
	} else {
		ref.Repository = strings.TrimSpace(path)
	}
	return ref
}

// SWRTagInfo 是 SWR tag 元数据查询结果（由基础设施层适配）。
type SWRTagInfo struct {
	Found     bool
	Digest    string
	SizeBytes int64
	CreatedAt *time.Time
	UpdatedAt *time.Time
	Reason    string
}

// SWRTagLookup 按镜像引用查询 SWR tag 元数据。
type SWRTagLookup interface {
	LookupSWRTag(ctx context.Context, ref ImageReference) (*SWRTagInfo, error)
}

// tagOverwrittenThreshold：Updated 比 Created 晚超过该阈值视为 tag 被重新指向新镜像（启发式）。
const tagOverwrittenThreshold = 10 * time.Minute

// LookupReleaseImageMetadata 为一组镜像查询 SWR tag 元数据；单镜像失败不阻断其它镜像。
func LookupReleaseImageMetadata(ctx context.Context, lookup SWRTagLookup, images []string, now time.Time) []domain.ReleaseImageMetadata {
	out := make([]domain.ReleaseImageMetadata, 0, len(images))
	seen := map[string]bool{}
	for _, image := range images {
		image = strings.TrimSpace(image)
		if image == "" || seen[image] {
			continue
		}
		seen[image] = true
		ref := ParseImageReference(image)
		meta := domain.ReleaseImageMetadata{
			Image: image, Registry: ref.Registry, Namespace: ref.Namespace,
			Repository: ref.Repository, Tag: ref.Tag, Digest: ref.Digest, CheckedAt: now,
		}
		if !ref.IsSWR {
			meta.Reason = "registry_unsupported"
			out = append(out, meta)
			continue
		}
		if ref.Namespace == "" || ref.Repository == "" || ref.Tag == "" {
			meta.Reason = "image_reference_incomplete"
			out = append(out, meta)
			continue
		}
		if lookup == nil {
			meta.Reason = "lookup_unavailable"
			out = append(out, meta)
			continue
		}
		info, err := lookup.LookupSWRTag(ctx, ref)
		if err != nil {
			meta.Reason = "lookup_failed"
			out = append(out, meta)
			continue
		}
		if info == nil || !info.Found {
			meta.Reason = "not_found"
			if info != nil && info.Reason != "" {
				meta.Reason = info.Reason
			}
			out = append(out, meta)
			continue
		}
		meta.Found = true
		meta.Digest = strings.TrimSpace(info.Digest)
		if meta.Digest == "" {
			meta.Digest = ref.Digest
		}
		meta.SizeBytes = info.SizeBytes
		meta.TagCreatedAt = info.CreatedAt
		meta.TagUpdatedAt = info.UpdatedAt
		meta.ImageCreated = info.CreatedAt
		meta.TagOverwritten = tagOverwritten(info.CreatedAt, info.UpdatedAt)
		out = append(out, meta)
	}
	return out
}

func tagOverwritten(created, updated *time.Time) bool {
	if created == nil || updated == nil {
		return false
	}
	return updated.Sub(*created) > tagOverwrittenThreshold
}
