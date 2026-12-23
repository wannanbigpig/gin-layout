package notification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/data"
	casbinx "github.com/wannanbigpig/gin-layout/internal/access/casbin"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/pkg/corsutil"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/redisutil"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
	"github.com/wannanbigpig/gin-layout/internal/service/auth"
)

const (
	// realtimeChannel 是实例之间传播站内消息事件的 Redis 频道。
	realtimeChannel = "sys_messages:realtime"
	// sessionControlChannel 是实例之间传播会话退出等控制事件的 Redis 频道。
	sessionControlChannel = "sys:session:control"
	// realtimePublishTTL 限定向 Redis 发布实时事件的等待时间。
	realtimePublishTTL = 3 * time.Second
	// realtimeWriteTimeout 限制向客户端 WebSocket 连接写入消息的耗时。
	realtimeWriteTimeout = 5 * time.Second
	// realtimePingPeriod 是维持 WebSocket 连接的心跳间隔。
	realtimePingPeriod = 30 * time.Second
	// realtimeRecheckEveryPings 心跳主动反查频率：每 N 次 ping（约 N×realtimePingPeriod）
	// 调用一次 auth.IsPrincipalValid，作为 Redis 强踢消息丢失与 token 过期的兜底层。
	realtimeRecheckEveryPings = 10

	// wsMaxConnsPerUser 每用户最大 WebSocket 连接数，超出时拒绝新连接。
	wsMaxConnsPerUser = 5
	// wsMaxConnsTotal 全局最大 WebSocket 连接数，超出时拒绝新连接。
	wsMaxConnsTotal = 5000
	// wsEventQueueSize 是每条连接允许暂存的普通事件数，超出时断开慢连接。
	wsEventQueueSize = 32
	// wsCloseTimeout 限制发送会话下线关闭帧的等待时间。
	wsCloseTimeout = 250 * time.Millisecond
	// wsReadLimit 客户端单条消息最大字节数（1KB），超出时服务端主动断开。
	wsReadLimit = 1024
	// wsPongWait 客户端 pong 响应超时时间，超过未收到 pong 则断开连接。
	wsPongWait = 60 * time.Second
)

// redisEventPayload 包装跨实例投递的实时通知，携带来源以免发布方重复广播。
type redisEventPayload struct {
	Source string `json:"source"` // 发布事件的实例标识，用于识别本机已经处理的广播
	Event  Event  `json:"event"`  // 需要转发至其他实例收件人的通知事件
}

// controlEnvelope 是会话强踢指令的跨实例传输信封，Source 用于跳过本实例自身发布的消息。
type controlEnvelope struct {
	Source  string              `json:"source"`  // 发布事件的实例标识，用于识别本机已经处理的广播
	Control auth.SessionControl `json:"control"` // 指定会话或账号的下线指令
}

// wsClient 管理单条 WebSocket 连接的用户会话、订阅及串行写入状态。
type wsClient struct {
	userID     uint                     // 此连接绑定的管理员 ID
	sessionID  string                   // 本连接关联的访问令牌 jti，供按会话下线使用
	claims     *token.AdminCustomClaims // 连接建立时验证过的访问令牌声明
	deadline   time.Time                // 下次复核会话的截止时间，由输出协程维护
	conn       *websocket.Conn          // 当前客户端的实际 WebSocket 连接
	closeOnce  sync.Once                // 确保连接只执行一次关闭操作
	outbound   chan any                 // 普通事件发送队列，按进入顺序写入连接
	done       chan struct{}            // 连接关闭信号，唤醒发送和保活循环
	subs       map[string]struct{}      // 订阅的频道集合
	subMu      sync.RWMutex             // 保护该连接订阅的频道集合
	snapshotMu sync.Mutex               // 串行化多个生产者对待发送监控快照的替换操作
	snapshot   chan channelSnapshot     // 最多保留一条待发送监控快照，由普通消息发送协程消费
}

// channelSnapshot 保存待发送的最新监控快照，以及发送前需要重新检查的频道。
type channelSnapshot struct {
	channel string         // 快照所属频道
	message GenericMessage // 当前最新的完整快照
}

// hub 按用户管理本机 WebSocket 连接，协调广播、连接数限制和停服。
type hub struct {
	mu              sync.RWMutex                    // 保护客户端集合、连接总数及停服状态
	clients         map[uint]map[*wsClient]struct{} // 按管理员 ID 分组的本机连接集合
	totalConns      int                             // 本实例当前登记的连接总数
	shuttingDown    bool                            // 是否正在停服并停止接纳新连接
	maxConnsPerUser int                             // 本实例每位用户可同时保留的连接上限
	maxConnsTotal   int                             // 本实例可同时保留的连接总数
}

// wsOriginChecker 可在测试中替换为始终允许的实现。
var wsOriginChecker = checkWebSocketOrigin

// loadChannelEnforcer 获取 Casbin 执行器，用于校验订阅监控频道所需的接口权限。
var loadChannelEnforcer = casbinx.GetEnforcer

var (
	// defaultHub 管理本实例按用户分组的 WebSocket 连接，负责连接限额和消息分发。
	defaultHub = &hub{
		clients:         make(map[uint]map[*wsClient]struct{}),
		maxConnsPerUser: wsMaxConnsPerUser,
		maxConnsTotal:   wsMaxConnsTotal,
	}
	// upgrader 按当前来源校验规则将通知请求升级为 WebSocket 连接。
	upgrader = websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return wsOriginChecker(r) },
	}
	// realtimeSourceID 标识本进程发布的实时通知和连接控制消息，用于跳过 Redis 回送的本机消息。
	realtimeSourceID = uuid.New().String()
	// realtimeRunner 运行实时订阅循环，每秒检查当前 Redis 客户端以跟进连接变更。
	realtimeRunner = func(ctx context.Context, _ *redis.Client) {
		runRealtimeSubscriberWithSource(ctx, data.RedisClient, time.Second)
	}
	// realtimeState 保存实时订阅协程的启动状态、取消函数和退出信号，避免重复订阅。
	realtimeState = struct {
		mu      sync.Mutex         // 保护跨实例订阅协程的启停状态
		started bool               // 跨实例订阅协程是否已启动
		cancel  context.CancelFunc // 通知订阅协程退出
		done    chan struct{}      // 订阅协程退出时关闭的信号
	}{}
)

// EnsureRealtimeDispatcherStarted 在 Redis 可用时按需启动本实例的实时通知订阅器。
func EnsureRealtimeDispatcherStarted() {
	cfg := config.GetConfig()
	if cfg == nil || !cfg.Redis.Enable {
		return
	}
	client := data.RedisClient()
	if client == nil {
		return
	}

	startRealtimeSubscriber(client)
}

// startRealtimeSubscriber 启动实时订阅协程，并防止同一进程重复启动。
func startRealtimeSubscriber(client *redis.Client) bool {
	if client == nil {
		return false
	}
	realtimeState.mu.Lock()
	if realtimeState.started {
		realtimeState.mu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	realtimeState.started = true
	realtimeState.cancel = cancel
	realtimeState.done = done
	realtimeState.mu.Unlock()

	go func() {
		defer close(done)
		defer func() {
			realtimeState.mu.Lock()
			if realtimeState.done == done {
				realtimeState.started = false
				realtimeState.cancel = nil
				realtimeState.done = nil
			}
			realtimeState.mu.Unlock()
		}()
		realtimeRunner(ctx, client)
	}()
	return true
}

// StopRealtimeSubscriber 停止本实例的实时订阅器并等待退出。
func StopRealtimeSubscriber(timeout time.Duration) {
	realtimeState.mu.Lock()
	cancel := realtimeState.cancel
	done := realtimeState.done
	realtimeState.mu.Unlock()

	if cancel == nil || done == nil {
		return
	}
	cancel()
	if timeout <= 0 {
		<-done
		return
	}
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

// ServeWebsocket 升级请求为 WebSocket 并注册到 hub。
// 调用方（控制器）需保证 claims 非 nil 且 UserID/jti 已校验。
func ServeWebsocket(w http.ResponseWriter, r *http.Request, claims *token.AdminCustomClaims) error {
	EnsureRealtimeDispatcherStarted()

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return err
	}

	// 限制客户端单条消息大小，超出时服务端主动断开连接。
	conn.SetReadLimit(wsReadLimit)

	client := &wsClient{
		userID:    claims.UserID,
		sessionID: claims.ID,
		claims:    claims,
		deadline:  auth.ConnectionDeadline(claims),
		conn:      conn,
		outbound:  make(chan any, wsEventQueueSize),
		done:      make(chan struct{}),
		snapshot:  make(chan channelSnapshot, 1),
	}
	if !client.deadline.After(time.Now()) {
		client.closeWithCode(auth.SessionControlCodeExpired, "session expired")
		return nil
	}
	if err := defaultHub.register(client); err != nil {
		closeMsg := websocket.FormatCloseMessage(websocket.ClosePolicyViolation, err.Error())
		_ = conn.WriteControl(websocket.CloseMessage, closeMsg, time.Now().Add(wsCloseTimeout))
		_ = conn.Close()
		return nil
	}

	// 设置 pong 超时：客户端必须在 wsPongWait 内回复 pong，否则连接将被 ReadMessage 错误触发关闭。
	conn.SetReadDeadline(time.Now().Add(wsPongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(wsPongWait))
	})

	go client.runOutput(defaultHub)

	for {
		_, message, err := conn.ReadMessage()
		if err != nil {
			defaultHub.unregister(client)
			return nil
		}
		// 处理客户端的订阅/退订消息
		handleClientMessage(client, message)
	}
}

// clientMessage 客户端发送的消息格式。
type clientMessage struct {
	Action  string `json:"action"`  // 客户端操作，ping=心跳，subscribe=订阅，unsubscribe=退订
	Channel string `json:"channel"` // 订阅目标，monitor=系统监控
}

// handleClientMessage 处理客户端的订阅/退订消息。
func handleClientMessage(client *wsClient, message []byte) {
	var msg clientMessage
	if err := json.Unmarshal(message, &msg); err != nil {
		return
	}
	switch msg.Action {
	case "ping":
		defaultHub.enqueue(client, GenericMessage{Type: "pong"})
	case "subscribe":
		client.SubscribeChannel(msg.Channel)
	case "unsubscribe":
		client.UnsubscribeChannel(msg.Channel)
	}
}

// BroadcastEvent 将通知推送到目标用户在本实例上的实时连接。
func BroadcastEvent(event Event) {
	defaultHub.broadcastToUser(event.UserID, event)
}

// PublishEvent 将通知发布到 Redis 频道，供其他实例分发给用户。
func PublishEvent(ctx context.Context, event Event) error {
	cfg := config.GetConfig()
	if cfg == nil || !cfg.Redis.Enable {
		return nil
	}
	client := data.RedisClient()
	if client == nil {
		return nil
	}
	payload, err := json.Marshal(redisEventPayload{
		Source: realtimeSourceID,
		Event:  event,
	})
	if err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	publishCtx, cancel := context.WithTimeout(ctx, realtimePublishTTL)
	defer cancel()
	return client.Publish(publishCtx, redisutil.Channel(realtimeChannel), payload).Err()
}

// PublishSessionControl 派发会话强踢指令：先在本实例立即执行，再按 Redis 开关跨实例广播。
// 由 auth.SessionControlPublisher 注入调用，是 auth → notification 的唯一反向入口。
func PublishSessionControl(ctx context.Context, ctrl auth.SessionControl) {
	if ctrl.UserID == 0 {
		return
	}
	defaultHub.kick(ctrl)

	cfg := config.GetConfig()
	if cfg == nil || !cfg.Redis.Enable {
		return
	}
	client := data.RedisClient()
	if client == nil {
		return
	}
	payload, err := json.Marshal(controlEnvelope{
		Source:  realtimeSourceID,
		Control: ctrl,
	})
	if err != nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	publishCtx, cancel := context.WithTimeout(ctx, realtimePublishTTL)
	defer cancel()
	if err := client.Publish(publishCtx, redisutil.Channel(sessionControlChannel), payload).Err(); err != nil && log.Logger != nil {
		log.Logger.Warn("发布会话强踢指令失败，跨实例强踢降级为心跳反查兜底",
			zap.Error(err), zap.Uint("user_id", ctrl.UserID), zap.String("session_id", ctrl.SessionID))
	}
}

// decodeRealtimePayload 解析从 Redis 实时通知频道收到的事件载荷。
func decodeRealtimePayload(raw string) (redisEventPayload, bool) {
	payload := redisEventPayload{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return payload, true
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return payload, false
	}
	return payload, true
}

// decodeControlEnvelope 解析会话控制频道的消息信封。
func decodeControlEnvelope(raw string) (controlEnvelope, bool) {
	envelope := controlEnvelope{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return envelope, false
	}
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		return envelope, false
	}
	return envelope, true
}

// runRealtimeSubscriber 用指定 Redis 客户端运行实时通知与会话控制订阅循环。
func runRealtimeSubscriber(ctx context.Context, client *redis.Client) {
	runRealtimeSubscriberWithSource(ctx, func() *redis.Client { return client }, time.Second)
}

// runRealtimeSubscriberWithSource 持续消费实时事件和会话控制消息，定期刷新订阅连接。
func runRealtimeSubscriberWithSource(ctx context.Context, clientSource func() *redis.Client, refreshEvery time.Duration) {
	if ctx == nil {
		ctx = context.Background()
	}
	var subscription redisutil.DynamicSubscription
	defer subscription.Close()
	refresh := func() <-chan *redis.Message {
		return subscription.Refresh(ctx, clientSource(), redisutil.Channel(realtimeChannel), redisutil.Channel(sessionControlChannel))
	}
	messages := refresh()
	ticker := time.NewTicker(refreshEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			messages = refresh()
		case message, ok := <-messages:
			if !ok {
				subscription.Reset()
				messages = nil
				continue
			}
			if message != nil {
				dispatchRealtimeMessage(message.Channel, message.Payload)
			}
		}
	}
}

// dispatchRealtimeMessage 按订阅频道分发消息：实时事件走广播，会话控制走本地强踢。
func dispatchRealtimeMessage(channel, raw string) {
	switch channel {
	case redisutil.Channel(sessionControlChannel):
		envelope, ok := decodeControlEnvelope(raw)
		if !ok || envelope.Source == realtimeSourceID {
			return
		}
		defaultHub.kick(envelope.Control)
	case redisutil.Channel(realtimeChannel):
		payload, ok := decodeRealtimePayload(raw)
		if !ok || payload.Source == realtimeSourceID {
			return
		}
		BroadcastEvent(payload.Event)
	}
}

// GenericMessage 通用 WS 消息格式，支持多种频道。
type GenericMessage struct {
	Type string      `json:"type"` // 消息类型，pong=心跳回应，monitor=系统监控快照
	Data interface{} `json:"data"` // 当前种类的实时消息携带的业务数据
}

// canAccessChannel 使用与 HTTP 监控接口相同的服务端权限，每次推送重新检查策略。
func (c *wsClient) canAccessChannel(channel string) bool {
	if channel != "monitor" || c.claims == nil || c.userID == 0 {
		return false
	}
	if c.claims.ExpiresAt != nil && !c.claims.ExpiresAt.Time.After(time.Now()) {
		return false
	}
	if c.claims.IsSuperAdmin == global.Yes || c.userID == global.SuperAdminId {
		return true
	}
	enforcer, err := loadChannelEnforcer()
	if err != nil || enforcer == nil {
		return false
	}
	userKey := fmt.Sprintf("%s%s%d", global.CasbinAdminUserPrefix, global.CasbinSeparator, c.userID)
	allowed, err := enforcer.Enforce(userKey, "/admin/v1/dashboard/monitor", http.MethodGet)
	return err == nil && allowed
}

// SubscribeChannel 客户端订阅指定频道。
func (c *wsClient) SubscribeChannel(channel string) {
	if !c.canAccessChannel(channel) {
		return
	}
	c.subMu.Lock()
	defer c.subMu.Unlock()
	if c.subs == nil {
		c.subs = make(map[string]struct{})
	}
	c.subs[channel] = struct{}{}
}

// UnsubscribeChannel 客户端退订指定频道。
func (c *wsClient) UnsubscribeChannel(channel string) {
	if channel == "" {
		return
	}
	c.subMu.Lock()
	defer c.subMu.Unlock()
	delete(c.subs, channel)
}

// IsSubscribed 检查客户端是否订阅了指定频道。
func (c *wsClient) IsSubscribed(channel string) bool {
	c.subMu.RLock()
	defer c.subMu.RUnlock()
	_, ok := c.subs[channel]
	return ok
}

// BroadcastToChannel 广播消息到指定频道的所有订阅者。
func BroadcastToChannel(channel string, msg GenericMessage) {
	defaultHub.broadcastToChannel(channel, msg)
}

// ChannelSubscriberCount 返回指定频道当前订阅连接数。
func ChannelSubscriberCount(channel string) int {
	return defaultHub.channelSubscriberCount(channel)
}

// broadcastToChannel 将频道快照放入本实例各订阅连接的待发送队列。
func (h *hub) broadcastToChannel(channel string, msg GenericMessage) {
	h.mu.RLock()
	var list []*wsClient
	for _, clients := range h.clients {
		for client := range clients {
			if client.IsSubscribed(channel) {
				list = append(list, client)
			}
		}
	}
	h.mu.RUnlock()

	for _, client := range list {
		client.enqueueSnapshot(channel, msg)
	}
}

// enqueueSnapshot 用最新的监控快照覆盖待发数据，供连接的发送协程消费。
func (c *wsClient) enqueueSnapshot(channel string, msg GenericMessage) {
	c.snapshotMu.Lock()
	defer c.snapshotMu.Unlock()
	select {
	case <-c.snapshot:
	default:
	}
	c.snapshot <- channelSnapshot{channel: channel, message: msg}
}

// writeSnapshot 重新检查权限后将监控快照写入连接，失败时由发送协程注销连接。
func (c *wsClient) writeSnapshot(snapshot channelSnapshot) error {
	if !c.IsSubscribed(snapshot.channel) {
		return nil
	}
	if !c.canAccessChannel(snapshot.channel) {
		c.UnsubscribeChannel(snapshot.channel)
		return nil
	}
	return c.writeJSON(snapshot.message)
}

// channelSubscriberCount 统计本实例订阅指定频道的实时连接数。
func (h *hub) channelSubscriberCount(channel string) int {
	if channel == "" {
		return 0
	}
	h.mu.RLock()
	defer h.mu.RUnlock()

	count := 0
	for _, clients := range h.clients {
		for client := range clients {
			if client.IsSubscribed(channel) {
				count++
			}
		}
	}
	return count
}

// BroadcastToAll 广播消息到所有连接的客户端。
func BroadcastToAll(msg GenericMessage) {
	defaultHub.broadcastToAll(msg)
}

// broadcastToAll 为本实例所有实时连接排队消息。
func (h *hub) broadcastToAll(msg GenericMessage) {
	h.mu.RLock()
	var list []*wsClient
	for _, clients := range h.clients {
		for client := range clients {
			list = append(list, client)
		}
	}
	h.mu.RUnlock()

	for _, client := range list {
		h.enqueue(client, msg)
	}
}

// register 在全局和单用户连接配额内登记新的实时连接。
func (h *hub) register(client *wsClient) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.shuttingDown {
		return errors.New("server shutting down")
	}

	// 全局连接数限制
	if h.totalConns >= h.maxConnsTotal {
		return errors.New("max total connections reached")
	}

	// 每用户连接数限制
	userConns := h.clients[client.userID]
	if len(userConns) >= h.maxConnsPerUser {
		return errors.New("max connections per user reached")
	}

	if h.clients[client.userID] == nil {
		h.clients[client.userID] = make(map[*wsClient]struct{})
	}
	h.clients[client.userID][client] = struct{}{}
	h.totalConns++
	return nil
}

// unregister 从用户连接集合移除客户端，并更新本实例的连接计数。
func (h *hub) unregister(client *wsClient) {
	h.mu.Lock()
	clients := h.clients[client.userID]
	if clients != nil {
		if _, ok := clients[client]; ok {
			delete(clients, client)
			h.totalConns--
			if len(clients) == 0 {
				delete(h.clients, client.userID)
			}
		}
	}
	h.mu.Unlock()
	client.close()
}

// OnlineCount 返回当前 WebSocket 在线连接数（只读，用于监控面板）。
func OnlineCount() int {
	return defaultHub.onlineCount()
}

// onlineCount 汇总当前实例各用户的实时连接数。
func (h *hub) onlineCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	count := 0
	for _, clients := range h.clients {
		count += len(clients)
	}
	return count
}

// broadcastToUser 为指定用户在本实例的所有实时连接排队事件。
func (h *hub) broadcastToUser(userID uint, event Event) {
	if userID == 0 {
		return
	}
	h.mu.RLock()
	clients := h.clients[userID]
	list := make([]*wsClient, 0, len(clients))
	for client := range clients {
		list = append(list, client)
	}
	h.mu.RUnlock()

	for _, client := range list {
		h.enqueue(client, event)
	}
}

// enqueue 将普通通知加入连接队列；积压满时让客户端重连并重新获取状态。
func (h *hub) enqueue(client *wsClient, message any) {
	select {
	case <-client.done:
		return
	default:
	}
	select {
	case client.outbound <- message:
	default:
		h.unregister(client)
	}
}

// kick 强制下线指定用户的连接。ctrl.SessionID 为空时踢掉该用户全部连接，
// 非空时仅踢匹配 sessionID 的连接（支持多端精准强踢）。
func (h *hub) kick(ctrl auth.SessionControl) {
	if ctrl.UserID == 0 {
		return
	}
	h.mu.RLock()
	clients := h.clients[ctrl.UserID]
	list := make([]*wsClient, 0, len(clients))
	for client := range clients {
		if ctrl.SessionID == "" || client.sessionID == ctrl.SessionID {
			list = append(list, client)
		}
	}
	h.mu.RUnlock()

	code := ctrl.Code
	if code == 0 {
		code = auth.SessionControlCodeKicked
	}
	closeRealtimeClientsWithin(list, 0, func(client *wsClient) {
		client.closeWithCode(code, ctrl.Reason)
		h.unregister(client)
	})
}

// writeJSON 为普通消息设置截止时间，只由该连接的发送协程调用。
func (c *wsClient) writeJSON(v any) error {
	_ = c.conn.SetWriteDeadline(time.Now().Add(realtimeWriteTimeout))
	return c.conn.WriteJSON(v)
}

// closeWithCode 向客户端发送带业务 code 的 Close 帧（如 4001 会话失效 / 4002 强制下线）。
func (c *wsClient) closeWithCode(code int, reason string) {
	closeMsg := websocket.FormatCloseMessage(code, reason)
	_ = c.conn.WriteControl(websocket.CloseMessage, closeMsg, time.Now().Add(wsCloseTimeout))
	c.close()
}

// close 通知发送循环退出并关闭底层连接，可由写入、读端或服务停机并发调用。
func (c *wsClient) close() {
	c.closeOnce.Do(func() {
		if c.done != nil {
			close(c.done)
		}
		if c.conn != nil {
			_ = c.conn.Close()
		}
	})
}

// runOutput 按序发送排队的消息，定期保活并复核连接会话。
func (c *wsClient) runOutput(h *hub) {
	ticker := time.NewTicker(realtimePingPeriod)
	defer ticker.Stop()
	defer h.unregister(c)
	// 刷新后的闲置截止可能早于新 JWT 到期，不能等到下一轮周期反查才断开。
	var deadlineC <-chan time.Time
	var deadlineTimer *time.Timer
	if !c.deadline.IsZero() {
		deadlineTimer = time.NewTimer(time.Until(c.deadline))
		defer deadlineTimer.Stop()
		deadlineC = deadlineTimer.C
	}
	pings := 0
	for {
		select {
		case <-c.done:
			return
		case msg := <-c.outbound:
			if err := c.writeJSON(msg); err != nil {
				return
			}
			continue
		case snapshot := <-c.snapshot:
			if err := c.writeSnapshot(snapshot); err != nil {
				return
			}
			continue
		case <-deadlineC:
			c.deadline = auth.ConnectionDeadline(c.claims)
			if !c.deadline.After(time.Now()) {
				c.closeWithCode(auth.SessionControlCodeExpired, "session expired")
				return
			}
			deadlineTimer.Reset(time.Until(c.deadline))
			continue
		case <-ticker.C:
		}
		if c.claims != nil && c.claims.ExpiresAt != nil && !c.claims.ExpiresAt.Time.After(time.Now()) {
			c.closeWithCode(auth.SessionControlCodeExpired, "session expired")
			return
		}
		// 周期性主动反查会话有效性：作为 Redis 强踢消息丢失与 token 过期的兜底层。
		pings++
		if pings >= realtimeRecheckEveryPings {
			pings = 0
			if !c.sessionStillValid() {
				c.closeWithCode(auth.SessionControlCodeExpired, "session expired")
				return
			}
		}

		if err := c.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(realtimeWriteTimeout)); err != nil {
			return
		}
	}
}

// sessionStillValid 反查当前连接对应的会话是否仍有效：先判 token 是否过期，再查黑名单/撤销状态。
func (c *wsClient) sessionStillValid() bool {
	if c.claims == nil {
		return false
	}
	if exp, err := c.claims.GetExpirationTime(); err != nil || exp == nil || !exp.Time.After(time.Now()) {
		return false
	}
	return auth.NewLoginService().IsPrincipalValid(c.claims)
}

// checkWebSocketOrigin 校验 WebSocket 请求的 Origin 是否在 CORS 白名单内。
// 无 Origin 头或白名单为空时拒绝，防止跨站 WebSocket 劫持（CSWSH）。
func checkWebSocketOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	cfg := config.GetConfig()
	if cfg == nil || len(cfg.CorsOrigins) == 0 {
		return false
	}
	// WebSocket 与 HTTP CORS 共用同一份 Origin 匹配实现，避免两套通配语义漂移；
	// allowWildcardAll=false：WS 握手必带身份，字面 "*" 不放行任意 Origin，杜绝 CSWSH。
	return corsutil.IsOriginAllowed(origin, cfg.CorsOrigins, false)
}

// ShutdownRealtimeDispatcher 主动关闭所有活跃的 WebSocket 连接，发送 Close 帧。
// 所有连接共享同一截止时间，避免停服耗时随连接数量线性增长。
func ShutdownRealtimeDispatcher(timeout ...time.Duration) bool {
	defaultHub.mu.Lock()
	if defaultHub.shuttingDown {
		defaultHub.mu.Unlock()
		return true
	}
	// 与 register 共用锁，覆盖 Upgrade 已 Hijack、尚未加入连接池的窗口。
	defaultHub.shuttingDown = true
	clients := defaultHub.clients
	defaultHub.clients = make(map[uint]map[*wsClient]struct{})
	defaultHub.totalConns = 0
	defaultHub.mu.Unlock()

	clientsList := make([]*wsClient, 0)
	for _, userClients := range clients {
		for client := range userClients {
			clientsList = append(clientsList, client)
		}
	}
	shutdownTimeout := realtimeWriteTimeout
	if len(timeout) > 0 && timeout[0] > 0 {
		shutdownTimeout = timeout[0]
	}
	closeMsg := websocket.FormatCloseMessage(websocket.CloseGoingAway, "server shutting down")
	deadline := time.Now().Add(shutdownTimeout)
	completed := closeRealtimeClientsWithin(clientsList, shutdownTimeout, func(client *wsClient) {
		// Gorilla 允许 WriteControl 与其他读写方法并发；无需等待普通写锁。
		_ = client.conn.WriteControl(websocket.CloseMessage, closeMsg, deadline)
		client.close()
	})
	if !completed {
		for _, client := range clientsList {
			client.close()
		}
	}
	return completed
}

// closeRealtimeClientsWithin 并行关闭一组实时连接，返回是否在限时内全部关闭。
func closeRealtimeClientsWithin(clients []*wsClient, timeout time.Duration, closeClient func(*wsClient)) bool {
	if len(clients) == 0 {
		return true
	}
	var wg sync.WaitGroup
	wg.Add(len(clients))
	for _, client := range clients {
		go func() {
			defer wg.Done()
			closeClient(client)
		}()
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	if timeout <= 0 {
		<-done
		return true
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}
