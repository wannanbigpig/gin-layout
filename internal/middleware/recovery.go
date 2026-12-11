package middleware

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/jobs"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/response"
)

// panicRecoveredMsg 写入异常恢复日志时使用的固定消息。
const panicRecoveredMsg = "panic recovered"

// CustomRecovery 自定义错误 (panic) 拦截中间件
// 对可能发生的 panic 进行拦截、统一记录并返回友好的错误响应
func CustomRecovery() gin.HandlerFunc {
	// Gin 的 debug dump 包含原始查询串和请求头，由应用记录结构化上下文和堆栈。
	return gin.CustomRecoveryWithWriter(nil, handlePanic)
}

// handlePanic 处理 panic 恢复逻辑
func handlePanic(c *gin.Context, err interface{}) {
	errStr := "服务器内部错误"
	cfg := config.GetConfig()
	if cfg != nil && cfg.Debug && gin.Mode() != gin.ReleaseMode {
		errStr = fmt.Sprintf("%v", err)
	}

	// 记录错误日志
	cost := time.Since(c.GetTime(global.ContextKeyRequestStartTime))
	requestID := c.GetString(global.ContextKeyRequestID)
	logFields := []zap.Field{
		zap.String("requestId", requestID),
		zap.Int("status", c.Writer.Status()),
		zap.String("method", c.Request.Method),
		zap.String("path", c.Request.URL.Path),
		zap.Stack("stack"),
		zap.String("ip", c.ClientIP()),
		zap.String("user-agent", c.Request.UserAgent()),
		zap.String("errors", errStr),
		zap.Duration("cost", cost),
	}
	logger.Error(panicRecoveredMsg, logFields...)

	// 为 panic 请求补充异步审计日志，避免绕过 CustomLogger 的落库流程。
	snapshot := buildPanicAuditLogSnapshot(c, errStr)
	if snapshot != nil {
		snapshot.ResponseStatus = http.StatusInternalServerError
	}
	recordRequestStat(jobs.AuditLogKindPanic, snapshot)
	enqueueAuditLog(c, jobs.AuditLogKindPanic, snapshot)

	// 返回错误响应
	response.Resp().
		SetHttpCode(http.StatusInternalServerError).
		FailCode(c, e.ServerErr, errStr)
}
