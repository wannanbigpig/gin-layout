package middleware

import (
	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/global"
)

// NamedFor 绑定当前引擎的路由排除查询，返回可直接传给 engine.Use 的具名中间件包装器。
func NamedFor(excludes func(method, fullPath, name string) bool) func(name string, handler gin.HandlerFunc) gin.HandlerFunc {
	return func(name string, handler gin.HandlerFunc) gin.HandlerFunc {
		mounted := AtMount("engine:"+name, handler)
		return func(c *gin.Context) {
			// Gin 此时已完成路由匹配，先检查排除可避免被跳过的规则消耗额度。
			if excludes(c.Request.Method, c.FullPath(), name) {
				c.Next()
				return
			}
			mounted(c)
		}
	}
}

// AtMount 在执行中间件时提供稳定的挂载标识，处理结束后恢复外层挂载。
func AtMount(scope string, handler gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		previous, ok := c.Get(global.ContextKeyMiddlewareMount)
		c.Set(global.ContextKeyMiddlewareMount, scope)
		defer func() {
			if ok {
				c.Set(global.ContextKeyMiddlewareMount, previous)
			} else {
				c.Delete(global.ContextKeyMiddlewareMount)
			}
		}()
		handler(c)
	}
}
