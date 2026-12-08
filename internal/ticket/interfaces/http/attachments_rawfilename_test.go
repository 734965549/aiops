package http

import (
	"mime/multipart"
	"net/textproto"
	"testing"
)

// TestRawMultipartFilename 钉住原始文件名提取语义（批次 X9 回归）：
// Go multipart 的 Filename 已被 filepath.Base 清洗且 quoted-string 反转义会吃掉反斜杠——
// 校验必须基于未反转义的原始扫描，否则 ../../ 与 ..\..\ 全部漏检（活体验收发现）。
func TestRawMultipartFilename(t *testing.T) {
	cases := []struct {
		name       string
		disposition string
		want       string
	}{
		{"forward slash traversal", `form-data; name="file"; filename="../../x.log"`, "../../x.log"},
		{"backslash traversal raw", `form-data; name="file"; filename="..\..\x.log"`, `..\..\x.log`},
		{"windows path raw", `form-data; name="file"; filename="C:\tmp\x.log"`, `C:\tmp\x.log`},
		{"plain name", `form-data; name="file"; filename="app.log"`, "app.log"},
		{"name with spaces", `form-data; name="file"; filename="my app log.log"`, "my app log.log"},
		{"unquoted name", `form-data; name="file"; filename=app.log`, "app.log"},
		{"subpath", `form-data; name="file"; filename="a/b.log"`, "a/b.log"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fh := &multipart.FileHeader{
				Filename: "cleaned.log", // multipart 库清洗后的值——提取必须绕开它
				Header:   textproto.MIMEHeader{"Content-Disposition": []string{tc.disposition}},
			}
			if got := rawMultipartFilename(fh); got != tc.want {
				t.Fatalf("rawMultipartFilename = %q, want %q", got, tc.want)
			}
		})
	}
	// 无 Content-Disposition 时退回 fileHeader.Filename
	fh := &multipart.FileHeader{Filename: "fallback.log", Header: textproto.MIMEHeader{}}
	if got := rawMultipartFilename(fh); got != "fallback.log" {
		t.Fatalf("fallback = %q, want fallback.log", got)
	}
}
