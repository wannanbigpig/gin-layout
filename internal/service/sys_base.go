package service

import "github.com/gin-gonic/gin"

// Base 为服务层提供上下文和当前管理员信息。
type Base struct {
	ctx         *gin.Context // 当前业务请求的上下文
	adminUserId uint         // 发起请求的管理员 ID
}

// SetAdminUserId 设置管理员ID
func (b *Base) SetAdminUserId(userId uint) {
	b.adminUserId = userId
}

// GetAdminUserId 获取管理员ID
func (b *Base) GetAdminUserId() uint {
	return b.adminUserId
}

// SetCtx 设置上下文
func (b *Base) SetCtx(c *gin.Context) {
	b.ctx = c
}

// GetCtx 获取上下文
func (b *Base) GetCtx() *gin.Context {
	return b.ctx
}
