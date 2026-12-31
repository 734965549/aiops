package huawei

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSWRListRepositoryTagsParsesTagMetadata(t *testing.T) {
	var gotPath, gotTag string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		gotPath = r.URL.Path
		gotTag = r.URL.Query().Get("tag")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":1,"repo_id":2,"Tag":"1.0.37","digest":"sha256:abcdef","size":123456,"created":"2026-01-10T08:00:00Z","updated":"2026-12-31T10:16:08Z","path":"swr.cn-south-1.myhuaweicloud.com/codearts_test/signoz:1.0.37"}]`))
	}))
	defer server.Close()

	client := &swrClient{endpointOverride: server.URL}
	tags, err := client.ListRepositoryTags(context.Background(), AKSKCredential{AccessKey: "ak", SecretKey: "sk"}, "project-1", "cn-south-1", "codearts_test", "signoz", "1.0.37")
	if err != nil {
		t.Fatalf("list tags: %v", err)
	}
	if gotPath != "/v2/manage/namespaces/codearts_test/repos/signoz/tags" || gotTag != "1.0.37" {
		t.Fatalf("path=%q tag=%q", gotPath, gotTag)
	}
	if len(tags) != 1 {
		t.Fatalf("tags = %+v", tags)
	}
	tag := tags[0]
	if tag.Tag != "1.0.37" || tag.Digest != "sha256:abcdef" || tag.SizeBytes != 123456 ||
		tag.CreatedAt == nil || tag.UpdatedAt == nil || tag.UpdatedAt.Before(*tag.CreatedAt) {
		t.Fatalf("tag = %+v", tag)
	}
}
