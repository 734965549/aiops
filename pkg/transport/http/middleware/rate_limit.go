package middleware

import (
	"fmt"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// GatewayRateLimitConfig 是中间件视角的限流参数（与 config.RateLimitConfig 同构，
// 显式拷贝避免 pkg/transport 反向依赖 pkg/config）。
type GatewayRateLimitConfig struct {
	Enabled           bool
	RequestsPerWindow int
	WindowS           int
}

func (c GatewayRateLimitConfig) normalized() GatewayRateLimitConfig {
	out := c
	if out.RequestsPerWindow <= 0 {
		out.RequestsPerWindow = 300
	}
	if out.WindowS <= 0 {
		out.WindowS = 60
	}
	return out
}

// GatewayRateLimit 返回 /api 业务路由的 per-IP 入口限流中间件（批次 5）。
//
// 语义：
//   - 固定窗口计数（Incr+Expire，与登录限流同构），键 gw_rl:ip:<ip>；
//   - 超限返回 429 RESOURCE_EXHAUSTED 并写 Retry-After 头；
//   - Redis 错误 fail-open：降级放行 + Warn 日志——防护基础设施不得因自身故障拖垮业务面；
//   - Enabled=false 或 client=nil 时返回 nil，装配层应跳过注册。
//
// 注意：受信代理由 gin 引擎 SetTrustedProxies 统一控制，c.ClientIP() 在反代后取真实来源。
func GatewayRateLimit(cfg GatewayRateLimitConfig, client *redis.Client) gin.HandlerFunc {
	if !cfg.Enabled || client == nil {
		return nil
	}
	cfg = cfg.normalized()
	window := time.Duration(cfg.WindowS) * time.Second
	return func(c *gin.Context) {
		key := "gw_rl:ip:" + c.ClientIP()
		n, err := client.Incr(c.Request.Context(), key).Result()
		if err != nil {
			// fail-open：限流存储故障不阻断业务，但留 Warn 痕迹供排查。
			logger.From(c.Request.Context()).Warn("gateway rate limit degraded: redis error, allowing request",
				logger.String("path", c.Request.URL.Path),
				logger.Error(err),
			)
			c.Next()
			return
		}
		if n == 1 {
			_ = client.Expire(c.Request.Context(), key, window).Err()
		}
		if int(n) > cfg.RequestsPerWindow {
			c.Header("Retry-After", fmt.Sprintf("%d", cfg.WindowS))
			httpx.FailWith(c, apperr.CodeResourceExhausted, "too many requests from this IP, please retry later")
			c.Abort()
			return
		}
		c.Next()
	}
}
