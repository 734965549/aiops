package middleware

import (
	"strings"

	"github.com/734965549/aiops/pkg/requestmeta"
	"github.com/gin-gonic/gin"
)

// RequestMeta 把客户端 IP 与 User-Agent 注入请求 context（W4b），
// 供审计等跨层消费者读取。紧随 Trace 之后注册，覆盖全部请求。
// ClientIP 已受 TrustedProxies 配置约束（真实客户端 IP 语义）。
func RequestMeta() gin.HandlerFunc {
	return func(c *gin.Context) {
		meta := requestmeta.Meta{
			ClientIP:  strings.TrimSpace(c.ClientIP()),
			UserAgent: strings.TrimSpace(c.GetHeader("User-Agent")),
		}
		if meta.ClientIP != "" || meta.UserAgent != "" {
			c.Request = c.Request.WithContext(requestmeta.WithMeta(c.Request.Context(), meta))
		}
		c.Next()
	}
}
