package application

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestParseImageReference(t *testing.T) {
	ref := ParseImageReference("swr.cn-south-1.myhuaweicloud.com/codearts_test/signoz:1.0.37")
	if !ref.IsSWR || ref.Region != "cn-south-1" || ref.Namespace != "codearts_test" ||
		ref.Repository != "signoz" || ref.Tag != "1.0.37" {
		t.Fatalf("ref = %+v", ref)
	}
	withDigest := ParseImageReference("swr.cn-south-1.myhuaweicloud.com/ns/repo:tag@sha256:abc")
	if !withDigest.IsSWR || withDigest.Tag != "tag" || withDigest.Digest != "sha256:abc" {
		t.Fatalf("digest ref = %+v", withDigest)
	}
	other := ParseImageReference("nginx:1.25")
	if other.IsSWR || other.Tag != "1.25" {
		t.Fatalf("non-swr ref = %+v", other)
	}
}

type fakeSWRLookup struct {
	info map[string]*SWRTagInfo
	err  error
}

func (f fakeSWRLookup) LookupSWRTag(_ context.Context, ref ImageReference) (*SWRTagInfo, error) {
	if f.err != nil {
		return nil, f.err
	}
	if info, ok := f.info[ref.Raw]; ok {
		return info, nil
	}
	return &SWRTagInfo{Found: false, Reason: "not_found"}, nil
}

func TestLookupReleaseImageMetadata(t *testing.T) {
	created := time.Date(2026, 1, 10, 8, 0, 0, 0, time.UTC)
	updated := time.Date(2026, 12, 31, 10, 16, 8, 0, time.UTC)
	now := time.Date(2026, 12, 31, 10, 20, 0, 0, time.UTC)
	image := "swr.cn-south-1.myhuaweicloud.com/codearts_test/signoz:1.0.37"
	lookup := fakeSWRLookup{info: map[string]*SWRTagInfo{
		image: {Found: true, Digest: "sha256:aaa", SizeBytes: 12345, CreatedAt: &created, UpdatedAt: &updated},
	}}
	got := LookupReleaseImageMetadata(context.Background(), lookup, []string{
		image, image, "nginx:1.25", "swr.cn-south-1.myhuaweicloud.com/codearts_test/missing:9.9",
	}, now)
	if len(got) != 3 {
		t.Fatalf("metadata count = %d, want 3 (dedup)", len(got))
	}
	first := got[0]
	if !first.Found || first.Digest != "sha256:aaa" || first.SizeBytes != 12345 ||
		first.TagUpdatedAt == nil || !first.TagUpdatedAt.Equal(updated) || !first.TagOverwritten {
		t.Fatalf("first metadata = %+v", first)
	}
	if got[1].Found || got[1].Reason != "registry_unsupported" {
		t.Fatalf("non-swr metadata = %+v", got[1])
	}
	if got[2].Found || got[2].Reason != "not_found" {
		t.Fatalf("missing metadata = %+v", got[2])
	}

	failed := LookupReleaseImageMetadata(context.Background(), fakeSWRLookup{err: errors.New("boom")}, []string{image}, now)
	if len(failed) != 1 || failed[0].Found || failed[0].Reason != "lookup_failed" {
		t.Fatalf("lookup failed metadata = %+v", failed)
	}
}
