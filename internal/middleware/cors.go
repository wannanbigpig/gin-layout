package middleware

import (
	"fmt"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/pkg/corsutil"
)

// builtInDefaultMethods 是 CORS 方法配置为空或含通配符时使用的 HTTP 方法列表。
var builtInDefaultMethods = [...]string{
	"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS",
}

// builtInDefaultHeaders 是 CORS 请求头配置为空或含通配符时使用的请求头列表。
var builtInDefaultHeaders = [...]string{
	"Authorization",
	"Content-Type",
	"Accept",
	"Origin",
	"X-Requested-With",
	"Accept-Language",
	"X-CSRF-Token",
	"X-Request-ID",
}

// rateLimitExposeHeaders 列出允许的跨域来源可读取的限流响应头。
var rateLimitExposeHeaders = [...]string{
	rateLimitLimitHeader, rateLimitRemainingHeader, rateLimitResetHeader, retryAfterHeader,
}

// CorsHandler 校验跨域请求来源，处理预检请求并设置相应的 CORS 响应头。
func CorsHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		cfg := config.GetConfig()
		origin := c.Request.Header.Get("Origin")
		// 无 Origin、不同 Origin 和被拒绝的响应也须在 HTTP 缓存中分开保存。
		c.Writer.Header().Add("Vary", "Origin")

		if c.Request.Method == "OPTIONS" {
			if origin != "" {
				if allowOrigin, ok := resolveAllowOrigin(origin, cfg); ok {
					c.Header("Access-Control-Allow-Origin", allowOrigin)
					c.Header("Access-Control-Allow-Methods", strings.Join(getAllowedMethods(cfg), ", "))
					c.Header("Access-Control-Allow-Headers", getAllowedHeaders(c, cfg))
					maxAge := cfg.CorsMaxAge
					if maxAge <= 0 {
						maxAge = 43200
					}
					c.Header("Access-Control-Max-Age", fmt.Sprintf("%d", maxAge))
					c.Header("Access-Control-Allow-Credentials", fmt.Sprintf("%t", cfg.CorsCredentials))
				} else {
					c.AbortWithStatus(403)
					return
				}
			}
			c.AbortWithStatus(204)
			return
		}

		if origin != "" {
			if allowOrigin, ok := resolveAllowOrigin(origin, cfg); ok {
				c.Header("Access-Control-Allow-Origin", allowOrigin)
				c.Header("Access-Control-Expose-Headers", getExposeHeaders(cfg))
				c.Header("Access-Control-Allow-Credentials", fmt.Sprintf("%t", cfg.CorsCredentials))
			} else {
				c.AbortWithStatus(403)
				return
			}
		}

		c.Next()
	}
}

// resolveAllowOrigin 判断来源是否获准跨域访问并确定允许返回的来源值。
func resolveAllowOrigin(origin string, cfg *config.Conf) (string, bool) {
	// HTTP CORS：无凭证时允许字面 "*"，沿用历史行为。
	if !corsutil.IsOriginAllowed(origin, cfg.CorsOrigins, !cfg.CorsCredentials) {
		return "", false
	}
	if hasWildcardOrigin(cfg) && !cfg.CorsCredentials {
		return "*", true
	}
	return origin, true
}

// getAllowedMethods 根据 CORS 配置返回预检请求允许的方法集合。
func getAllowedMethods(cfg *config.Conf) []string {
	if len(cfg.CorsMethods) > 0 {
		if hasWildcardValue(cfg.CorsMethods) {
			return defaultMethods()
		}
		return cfg.CorsMethods
	}
	return defaultMethods()
}

// defaultMethods 返回内置跨域请求方法列表的副本。
func defaultMethods() []string {
	methods := make([]string, len(builtInDefaultMethods))
	copy(methods, builtInDefaultMethods[:])
	return methods
}

// getAllowedHeaders 根据预检请求和配置生成允许的跨域请求头列表。
func getAllowedHeaders(c *gin.Context, cfg *config.Conf) string {
	if len(cfg.CorsHeaders) > 0 {
		if hasWildcardValue(cfg.CorsHeaders) {
			return strings.Join(defaultHeaders(), ", ")
		}
		return strings.Join(cfg.CorsHeaders, ", ")
	}
	return strings.Join(defaultHeaders(), ", ")
}

// defaultHeaders 返回内置跨域请求头列表的副本。
func defaultHeaders() []string {
	headers := make([]string, len(builtInDefaultHeaders))
	copy(headers, builtInDefaultHeaders[:])
	return headers
}

// getExposeHeaders 生成浏览器可读取的跨域响应头列表。
func getExposeHeaders(cfg *config.Conf) string {
	headers := cfg.CorsExposeHeaders
	if len(headers) == 0 || hasWildcardValue(headers) {
		if cfg.CorsCredentials {
			// 凭证模式下浏览器只读取明确列出的字段，非凭证请求仍可使用通配符。
			return "*, " + strings.Join(rateLimitExposeHeaders[:], ", ")
		}
		return "*"
	}
	exposed := slices.Clone(headers)
	for _, name := range rateLimitExposeHeaders {
		if !slices.ContainsFunc(headers, func(header string) bool {
			return strings.EqualFold(strings.TrimSpace(header), name)
		}) {
			exposed = append(exposed, name)
		}
	}
	return strings.Join(exposed, ", ")
}

// hasWildcardOrigin 判断允许的跨域来源中是否包含通配符。
func hasWildcardOrigin(cfg *config.Conf) bool {
	for _, allowedOrigin := range cfg.CorsOrigins {
		if allowedOrigin == "*" {
			return true
		}
	}
	return false
}

// hasWildcardValue 判断配置列表中是否显式包含星号通配符。
func hasWildcardValue(values []string) bool {
	for _, value := range values {
		if value == "*" {
			return true
		}
	}
	return false
}
