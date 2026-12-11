package auth

import "context"

// 会话控制 Close code，与前端约定保持一致。
const (
	// SessionControlCodeExpired 凭证过期或失效，前端应重新申请 WebSocket ticket，由认证接口决定能否续期。
	SessionControlCodeExpired = 4001
	// SessionControlCodeKicked 被管理员强制下线或主动登出，前端应停止重连并跳登录。
	SessionControlCodeKicked = 4002
)

// SessionControl 描述一次会话强踢指令。
// SessionID 为空表示踢掉该用户全部在线连接；非空表示仅踢指定会话（JWT jti）。
type SessionControl struct {
	UserID    uint   // 要关闭连接的管理员 ID
	SessionID string // 目标访问令牌的 jti，空串表示该用户的全部连接
	Code      int    // WebSocket 关闭码，4001=凭证失效，4002=被强制下线或主动退出
	Reason    string // 通知客户端会话被终止的原因
}

// SessionControlPublisher 由 notification 包在启动时注入，用于把强踢指令派发到
// 本地 WebSocket 连接池及跨实例广播。auth 不直接依赖 notification，借此规避包循环依赖。
// 未注入（如纯 API 部署、单测）时为 nil，调用方需走 nil 安全封装。
var SessionControlPublisher func(context.Context, SessionControl)

// publishSessionControl 在 publisher 已注入时派发强踢指令，否则静默跳过。
func publishSessionControl(ctx context.Context, ctrl SessionControl) {
	publisher := SessionControlPublisher
	if publisher == nil || ctrl.UserID == 0 {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	publisher(ctx, ctrl)
}
