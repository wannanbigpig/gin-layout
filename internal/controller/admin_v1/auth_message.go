package admin_v1

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"uuid"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/controller"
	"github.com/wannanbigpig/gin-layout/internal/middleware"
	"github.com/wannanbigpig/gin-layout/internal/pkg/auditdiff"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/service/auth"
	"github.com/wannanbigpig/gin-layout/internal/service/notification"
	"github.com/wannanbigpig/gin-layout/internal/validator"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// SysMessageController 提供最小可用消息接口。
type SysMessageController struct {
	controller.Api // 复用管理接口的响应和身份读取方法。
}

// NewSysMessageController 创建处理站内通知和实时连接的控制器。
func NewSysMessageController() *SysMessageController {
	return &SysMessageController{}
}

// List 分页返回当前用户的站内消息。
func (api SysMessageController) List(c *gin.Context) {
	params := form.NewSysMessageListQuery()
	if err := validator.CheckQueryParams(c, &params); err != nil {
		return
	}
	result, err := notification.NewService().List(c.Request.Context(), api.GetCurrentUserID(c), params)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, result)
}

// UnreadCount 返回当前用户的未读消息数。
func (api SysMessageController) UnreadCount(c *gin.Context) {
	count, err := notification.NewService().UnreadCount(c.Request.Context(), api.GetCurrentUserID(c))
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, map[string]any{"count": count})
}

// Read 将当前用户的一条消息标为已读并返回剩余未读数。
func (api SysMessageController) Read(c *gin.Context) {
	params := form.NewSysMessageReadForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	updated, unreadCount, err := notification.NewService().MarkRead(c.Request.Context(), api.GetCurrentUserID(c), params.ID)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, map[string]any{"updated": updated, "unread_count": unreadCount})
}

// Delete 删除当前用户的一条消息并返回剩余未读数。
func (api SysMessageController) Delete(c *gin.Context) {
	params := form.NewSysMessageDeleteForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	deleted, unreadCount, err := notification.NewService().Delete(c.Request.Context(), api.GetCurrentUserID(c), params.ID)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, map[string]any{"deleted": deleted, "unread_count": unreadCount})
}

// Send 管理员手动发送系统通知
func (api SysMessageController) Send(c *gin.Context) {
	params := form.NewSysMessageSendForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	result, err := notification.NewService().Send(c.Request.Context(), notification.SendInput{
		Title:        params.Title,
		Content:      params.Content,
		Category:     params.Category,
		ActionURL:    params.ActionURL,
		ActionLabel:  params.ActionLabel,
		AudienceType: params.AudienceType,
		UserIDs:      params.UserIDs,
		SenderID:     api.GetCurrentUserID(c),
	})
	if err != nil {
		api.Err(c, err)
		return
	}
	middleware.SetAuditChangeDiffRaw(c, auditdiff.Marshal(auditdiff.BuildFieldDiff(nil, map[string]any{
		"batch_id":      result.BatchID,
		"title":         params.Title,
		"audience_type": params.AudienceType,
		"sent_count":    result.Success,
	}, []auditdiff.FieldRule{
		{Field: "batch_id", Label: "通知批次"}, {Field: "title", Label: "通知标题"},
		{Field: "audience_type", Label: "接收范围"}, {Field: "sent_count", Label: "发送数量"},
	})))
	api.Success(c, result)
}

// ReadAll 将当前用户符合条件的消息标为已读并返回处理数量。
func (api SysMessageController) ReadAll(c *gin.Context) {
	params := form.NewSysMessageReadAllForm()
	if err := validator.CheckPostParams(c, &params); err != nil {
		return
	}
	affected, unreadCount, err := notification.NewService().MarkAllRead(c.Request.Context(), api.GetCurrentUserID(c), params.Category)
	if err != nil {
		api.Err(c, err)
		return
	}
	api.Success(c, map[string]any{"affected": affected, "unread_count": unreadCount})
}

// GetWsTicket 生成 WebSocket 建立连接的临时票据
func (api SysMessageController) GetWsTicket(c *gin.Context) {
	principal := auth.GetAuthPrincipal(c)
	if principal == nil || principal.UserID == 0 {
		api.FailCode(c, e.NotLogin)
		return
	}

	ticket := uuid.New().String()
	redisKey := fmt.Sprintf("ws:ticket:%s", ticket)

	rdb := data.RedisClient()
	if rdb == nil {
		api.FailCode(c, e.ServiceDependencyNotReady)
		return
	}
	principalJSON, err := json.Marshal(principal)
	if err != nil {
		if log.Logger != nil {
			log.Logger.Error("websocket ticket: marshal principal failed",
				zap.Uint("user_id", principal.UserID),
				zap.Error(err),
			)
		}
		api.FailCode(c, e.ServerErr)
		return
	}
	if err := rdb.Set(c.Request.Context(), redisKey, principalJSON, 30*time.Second).Err(); err != nil {
		api.FailCode(c, e.ServerErr)
		return
	}

	api.Success(c, map[string]any{"ticket": ticket})
}

// WS 建立通用实时推送连接，仅支持 ticket 校验方式。
// 鉴权失败时直接返回 HTTP 401，避免 WebSocket 客户端拿到 200+JSON 后无法判断错误来源。
func (api SysMessageController) WS(c *gin.Context) {
	finishAudit := middleware.BeginWebSocketAudit()
	defer finishAudit()
	var principal *auth.AuthPrincipal
	var ok bool

	ticket := strings.TrimSpace(c.Query("ticket"))
	queryTokenPresent := hasDeprecatedWSTokenQuery(c)
	if ticket != "" {
		redisKey := fmt.Sprintf("ws:ticket:%s", ticket)
		rdb := data.RedisClient()

		if rdb != nil {
			// GETDEL 原子消费，避免并发握手读取同一张票据。
			value, err := rdb.GetDel(c.Request.Context(), redisKey).Result()

			if err == nil {
				var cachedPrincipal auth.AuthPrincipal
				if err := json.Unmarshal([]byte(value), &cachedPrincipal); err == nil && cachedPrincipal.UserID != 0 {
					// 在 Redis 消费 Ticket 时，反查一次主登录 Session 的存活状态（黑名单与撤销检测）
					if auth.NewLoginService().IsPrincipalValid(cachedPrincipal.Claims) {
						principal = &cachedPrincipal
						ok = true
					}
				}
			}
		} else if log.Logger != nil {
			log.Logger.Warn("websocket ws: redis unavailable while consuming ticket",
				zap.String("remote_addr", c.ClientIP()),
				zap.String("ticket", maskWSSecret(ticket)),
			)
		}
	}

	if !ok || principal == nil || principal.UserID == 0 {
		if log.Logger != nil {
			log.Logger.Warn("websocket ws: authentication failed",
				zap.String("remote_addr", c.ClientIP()),
				zap.String("ticket", maskWSSecret(ticket)),
				zap.Bool("query_token_present", queryTokenPresent),
			)
		}
		api.FailCode(c, e.NotLogin)
		return
	}

	// ServeWebsocket 阻塞至连接断开才返回：err == nil 表示成功建连并正常断开。
	// WS 经 Hijack 旁路了 CustomLogger，故在此主动补记一条审计日志，
	// 执行时长取请求开始至断开的连接全程时长（ExecutionTimeScopeConnection）。
	// 升级失败记录为业务失败；成功建连后正常断开记录为 101 成功连接。
	auth.StoreAuthPrincipal(c, principal)
	err := notification.ServeWebsocket(c.Writer, c.Request, principal.Claims)
	if err != nil {
		responseStatus := e.InferHTTPStatus(e.InvalidParameter)
		if c.Writer.Written() {
			responseStatus = c.Writer.Status()
		}
		middleware.LogWebSocketConnection(c, middleware.WebSocketAuditOptions{
			OperationStatus: e.InvalidParameter,
			ResponseStatus:  responseStatus,
			ResponseBody:    err.Error(),
		})
		if !c.Writer.Written() {
			api.Fail(c, e.InvalidParameter, err.Error())
		}
		return
	}
	middleware.LogWebSocketConnection(c)
}

// hasDeprecatedWSTokenQuery 检查 WebSocket 请求是否仍通过查询参数传递旧式访问令牌。
func hasDeprecatedWSTokenQuery(c *gin.Context) bool {
	if c == nil {
		return false
	}
	return strings.TrimSpace(c.Query("access_token")) != "" || strings.TrimSpace(c.Query("token")) != ""
}

// maskWSSecret 遮盖日志中的 WebSocket 凭证，短凭证全部隐藏。
func maskWSSecret(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if len(value) <= 8 {
		return "***"
	}
	return value[:4] + "..." + value[len(value)-4:]
}
