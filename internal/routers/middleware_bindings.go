package routers

import (
	"fmt"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/middleware"
)

// mountedMiddleware 保存一次挂载的处理器及其可选名称。
type mountedMiddleware struct {
	name    string          // 非空时允许子组或路由按名称排除
	handler gin.HandlerFunc // 本次挂载执行的中间件
}

// middlewareBindings 描述路由或组对继承链的调整。
type middlewareBindings struct {
	mounts   []mountedMiddleware // 当前层追加的中间件，保留声明顺序
	excluded []string            // 编译时从继承链中移除的挂载名称
}

// add 返回追加中间件后的声明，保留原声明供其他路由复用。
func (b middlewareBindings) add(name string, handlers []gin.HandlerFunc) middlewareBindings {
	b.mounts = slices.Clone(b.mounts)
	for _, h := range handlers {
		b.mounts = append(b.mounts, mountedMiddleware{name: name, handler: h})
	}
	return b
}

// without 先移除本层已有的同名挂载，并记下编译时要排除的继承项。
func (b middlewareBindings) without(names []string) middlewareBindings {
	b.mounts = slices.DeleteFunc(slices.Clone(b.mounts), func(m mountedMiddleware) bool {
		return m.name != "" && slices.Contains(names, m.name)
	})
	b.excluded = slices.Concat(b.excluded, names)
	return b
}

// resolve 排除具名继承项并绑定本层中间件，返回独立的处理链。
func (b middlewareBindings) resolve(inherited []mountedMiddleware, inline []gin.HandlerFunc, scope string) []mountedMiddleware {
	chain := make([]mountedMiddleware, 0, len(inherited)+len(inline)+len(b.mounts))
	for _, m := range inherited {
		if m.name == "" || !slices.Contains(b.excluded, m.name) {
			chain = append(chain, m)
		}
	}
	for i, h := range inline {
		chain = append(chain, mountedMiddleware{handler: middleware.AtMount(fmt.Sprintf("%s/inline/%d", scope, i), h)})
	}
	for i, m := range b.mounts {
		m.handler = middleware.AtMount(fmt.Sprintf("%s/use/%d:%s", scope, i, m.name), m.handler)
		chain = append(chain, m)
	}
	return chain
}
