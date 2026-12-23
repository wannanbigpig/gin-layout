package notification

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// TestHubUnregisterIsIdempotentUnderConcurrentCalls 验证并发注销同一连接能完成清理并关闭对端。
func TestHubUnregisterIsIdempotentUnderConcurrentCalls(t *testing.T) {
	serverConn, clientConn, cleanup := newRealtimeTestPair(t)
	defer cleanup()

	h := &hub{clients: make(map[uint]map[*wsClient]struct{}), maxConnsPerUser: wsMaxConnsPerUser, maxConnsTotal: wsMaxConnsTotal}
	client := &wsClient{userID: 7, conn: serverConn}
	_ = h.register(client)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.unregister(client)
		}()
	}
	wg.Wait()

	h.mu.RLock()
	defer h.mu.RUnlock()
	if len(h.clients) != 0 {
		t.Fatalf("expected hub clients to be cleared, got %#v", h.clients)
	}
	_ = clientConn.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := clientConn.ReadMessage(); err == nil {
		t.Fatal("expected websocket peer to be closed after unregister")
	}
}

// TestShutdownRealtimeDispatcherSendsCloseFrame 验证实时服务关闭时客户端收到离开关闭帧，连接登记也被清理。
func TestShutdownRealtimeDispatcherSendsCloseFrame(t *testing.T) {
	serverConn, clientConn, cleanup := newRealtimeTestPair(t)
	defer cleanup()

	previousHub := defaultHub
	defaultHub = &hub{clients: make(map[uint]map[*wsClient]struct{}), maxConnsPerUser: wsMaxConnsPerUser, maxConnsTotal: wsMaxConnsTotal}
	defer func() { defaultHub = previousHub }()

	client := &wsClient{userID: 11, conn: serverConn}
	if err := defaultHub.register(client); err != nil {
		t.Fatal(err)
	}

	ShutdownRealtimeDispatcher()
	ShutdownRealtimeDispatcher()
	defaultHub.unregister(client)
	defaultHub.unregister(client)
	if defaultHub.totalConns != 0 || len(defaultHub.clients) != 0 {
		t.Fatalf("shutdown/unregister left invalid connection state: count=%d clients=%d", defaultHub.totalConns, len(defaultHub.clients))
	}

	_ = clientConn.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := clientConn.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseGoingAway) {
		t.Fatalf("expected close going away error, got %v", err)
	}
}

// TestCloseRealtimeClientsUsesOneGlobalDeadline 验证批量关闭连接共用一个超时期限，耗时不会随连接数量逐个累加。
func TestCloseRealtimeClientsUsesOneGlobalDeadline(t *testing.T) {
	clients := []*wsClient{{}, {}, {}}
	release := make(chan struct{})
	var workers sync.WaitGroup
	var started atomic.Int32
	workers.Add(len(clients))
	start := time.Now()
	completed := closeRealtimeClientsWithin(clients, 20*time.Millisecond, func(*wsClient) {
		defer workers.Done()
		started.Add(1)
		<-release
	})
	if completed {
		t.Fatal("expected global close timeout")
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("close duration grew with client count: %s", elapsed)
	}
	if got := started.Load(); got != int32(len(clients)) {
		t.Fatalf("expected all closes to run concurrently, started=%d", got)
	}
	close(release)
	workers.Wait()
}

// TestHubChannelSubscriberCountOnlyCountsMatchingSubscriptions 验证频道订阅数只统计订阅了该频道的连接。
func TestHubChannelSubscriberCountOnlyCountsMatchingSubscriptions(t *testing.T) {
	h := &hub{clients: make(map[uint]map[*wsClient]struct{}), maxConnsPerUser: wsMaxConnsPerUser, maxConnsTotal: wsMaxConnsTotal}
	monitorClient := &wsClient{userID: 1, claims: &token.AdminCustomClaims{UserID: 1}}
	otherClient := &wsClient{userID: 2}
	monitorClient.SubscribeChannel("monitor")
	otherClient.SubscribeChannel("other")
	_ = h.register(monitorClient)
	_ = h.register(otherClient)

	if got := h.channelSubscriberCount("monitor"); got != 1 {
		t.Fatalf("expected one monitor subscriber, got %d", got)
	}
	if got := h.channelSubscriberCount("missing"); got != 0 {
		t.Fatalf("expected zero missing-channel subscribers, got %d", got)
	}
}

// TestOutputClosesAtSessionDeadline 验证无法继续认证时按时断开连接，无需等待下一次心跳。
func TestOutputClosesAtSessionDeadline(t *testing.T) {
	serverConn, clientConn, cleanup := newRealtimeTestPair(t)
	defer cleanup()
	client := &wsClient{userID: 7, conn: serverConn, done: make(chan struct{}), deadline: time.Now().Add(10 * time.Millisecond)}
	h := &hub{clients: map[uint]map[*wsClient]struct{}{7: {client: {}}}, totalConns: 1}
	go client.runOutput(h)
	_ = clientConn.SetReadDeadline(time.Now().Add(time.Second))
	_, _, err := clientConn.ReadMessage()
	if !websocket.IsCloseError(err, 4001) {
		t.Fatalf("expected expired session close, got %v", err)
	}
}

// TestHandleClientMessageRepliesPongForApplicationPing 验证客户端发送应用层 ping 时收到 pong 消息。
func TestHandleClientMessageRepliesPongForApplicationPing(t *testing.T) {
	serverConn, clientConn, cleanup := newRealtimeTestPair(t)
	defer cleanup()

	client := &wsClient{userID: 7, conn: serverConn, outbound: make(chan any, wsEventQueueSize), done: make(chan struct{})}
	h := defaultHub
	defer h.unregister(client)
	go client.runOutput(h)
	handleClientMessage(client, []byte(`{"action":"ping"}`))

	_ = clientConn.SetReadDeadline(time.Now().Add(time.Second))
	_, raw, err := clientConn.ReadMessage()
	if err != nil {
		t.Fatalf("expected application pong message, got error: %v", err)
	}
	var msg GenericMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatalf("decode pong message failed: %v", err)
	}
	if msg.Type != "pong" {
		t.Fatalf("expected pong message type, got %q", msg.Type)
	}
}

// TestBroadcastDoesNotWaitForSlowConnection 验证慢连接的积压不会拖住同一用户的其他连接。
func TestBroadcastDoesNotWaitForSlowConnection(t *testing.T) {
	h := &hub{clients: make(map[uint]map[*wsClient]struct{}), maxConnsPerUser: wsMaxConnsPerUser, maxConnsTotal: wsMaxConnsTotal}
	serverConn, clientConn, cleanup := newRealtimeTestPair(t)
	defer cleanup()
	slow := &wsClient{userID: 7, outbound: make(chan any, 1), done: make(chan struct{})}
	fast := &wsClient{userID: 7, conn: serverConn, outbound: make(chan any, 2), done: make(chan struct{})}
	if err := h.register(slow); err != nil {
		t.Fatal(err)
	}
	if err := h.register(fast); err != nil {
		t.Fatal(err)
	}
	defer h.unregister(fast)
	go fast.runOutput(h)

	h.broadcastToUser(7, Event{Event: "message_created", UserID: 7, MessageID: 21})
	h.broadcastToUser(7, Event{Event: "message_created", UserID: 7, MessageID: 22})
	select {
	case <-slow.done:
	default:
		t.Fatal("expected overflow to disconnect the slow connection")
	}
	_ = clientConn.SetReadDeadline(time.Now().Add(time.Second))
	for _, want := range []uint{21, 22} {
		var event Event
		if err := clientConn.ReadJSON(&event); err != nil || event.MessageID != want {
			t.Fatalf("message ID = %d, want %d (err %v)", event.MessageID, want, err)
		}
	}
}

// TestHubRegisterEnforcesPerUserConnectionLimit 验证单个用户达到连接上限后，新连接被拒绝且不占用名额。
func TestHubRegisterEnforcesPerUserConnectionLimit(t *testing.T) {
	h := &hub{clients: make(map[uint]map[*wsClient]struct{}), maxConnsPerUser: 1, maxConnsTotal: 10}
	first := &wsClient{userID: 7}
	second := &wsClient{userID: 7}

	if err := h.register(first); err != nil {
		t.Fatalf("expected first connection to register, got %v", err)
	}
	if err := h.register(second); err == nil {
		t.Fatal("expected second same-user connection to be rejected")
	}
	if got := h.onlineCount(); got != 1 {
		t.Fatalf("expected one registered connection after reject, got %d", got)
	}
}

// TestHubRegisterEnforcesTotalConnectionLimit 验证全局连接数达到上限后，即使来自其他用户也拒绝注册。
func TestHubRegisterEnforcesTotalConnectionLimit(t *testing.T) {
	h := &hub{clients: make(map[uint]map[*wsClient]struct{}), maxConnsPerUser: 10, maxConnsTotal: 1}
	first := &wsClient{userID: 7}
	second := &wsClient{userID: 8}

	if err := h.register(first); err != nil {
		t.Fatalf("expected first connection to register, got %v", err)
	}
	if err := h.register(second); err == nil {
		t.Fatal("expected second global connection to be rejected")
	}
	if got := h.onlineCount(); got != 1 {
		t.Fatalf("expected one registered connection after reject, got %d", got)
	}
}

// TestStopRealtimeSubscriberCancelsRunner 验证停止实时订阅时运行中的订阅协程能收到取消并退出。
func TestStopRealtimeSubscriberCancelsRunner(t *testing.T) {
	started := make(chan struct{}, 1)
	stopped := make(chan struct{}, 1)
	previousRunner := realtimeRunner
	realtimeRunner = func(ctx context.Context, _ *redis.Client) {
		started <- struct{}{}
		<-ctx.Done()
		stopped <- struct{}{}
	}
	defer func() {
		realtimeRunner = previousRunner
		StopRealtimeSubscriber(time.Second)
	}()

	if !startRealtimeSubscriber(&redis.Client{}) {
		t.Fatal("expected realtime subscriber to start")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("expected realtime runner to start")
	}

	StopRealtimeSubscriber(time.Second)

	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("expected realtime runner to stop after cancel")
	}
}

// TestRunRealtimeSubscriberStopsBlockingReceiveWithoutWarn 验证停止订阅能及时打断阻塞接收，正常关闭不会记录警告。
func TestRunRealtimeSubscriberStopsBlockingReceiveWithoutWarn(t *testing.T) {
	server := newBlockingRealtimeRedisPubSubServer(t)
	client := redis.NewClient(&redis.Options{
		Addr:            server.addr,
		Protocol:        2,
		DisableIdentity: true,
		ReadTimeout:     -1,
		WriteTimeout:    time.Second,
	})
	defer client.Close()

	core, observed := observer.New(zap.WarnLevel)
	restoreLogger := log.ReplaceLoggerForTesting(zap.New(core))
	defer restoreLogger()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runRealtimeSubscriber(ctx, client)
	}()
	server.waitForSubscriptions(t)

	cancel()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("expected realtime subscriber to stop quickly after cancel")
	}
	for _, entry := range observed.All() {
		if strings.Contains(entry.Message, "系统消息实时订阅中断") ||
			strings.Contains(entry.Message, "订阅系统消息实时通道失败") {
			t.Fatalf("expected shutdown path not to warn, got %q", entry.Message)
		}
	}
}

// TestRealtimeSubscriberFollowsReplacedClientAndStops 验证更换 Redis 客户端后重新订阅，并能在取消时退出。
func TestRealtimeSubscriberFollowsReplacedClientAndStops(t *testing.T) {
	firstServer := newBlockingRealtimeRedisPubSubServer(t)
	secondServer := newBlockingRealtimeRedisPubSubServer(t)
	newClient := func(addr string) *redis.Client {
		return redis.NewClient(&redis.Options{Addr: addr, Protocol: 2, DisableIdentity: true, ReadTimeout: -1, WriteTimeout: time.Second})
	}
	first := newClient(firstServer.addr)
	second := newClient(secondServer.addr)
	defer first.Close()
	defer second.Close()
	var current atomic.Pointer[redis.Client]
	current.Store(first)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		runRealtimeSubscriberWithSource(ctx, current.Load, 5*time.Millisecond)
	}()
	firstServer.waitForSubscriptions(t)
	_ = first.Close()
	current.Store(second)
	secondServer.waitForSubscriptions(t)
	cancel()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("subscriber failed to stop after client replacement")
	}
}

func newRealtimeTestPair(t *testing.T) (*websocket.Conn, *websocket.Conn, func()) {
	t.Helper()

	// 测试环境中替换 origin checker，避免依赖全局 config
	previousChecker := wsOriginChecker
	wsOriginChecker = func(*http.Request) bool { return true }

	serverConnCh := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade failed: %v", err)
			return
		}
		serverConnCh <- conn
	}))

	wsURL := "ws" + server.URL[len("http"):]
	clientConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		server.Close()
		t.Fatalf("dial websocket failed: %v", err)
	}

	var serverConn *websocket.Conn
	select {
	case serverConn = <-serverConnCh:
	case <-time.After(time.Second):
		_ = clientConn.Close()
		server.Close()
		t.Fatal("wait server websocket conn timeout")
	}

	cleanup := func() {
		_ = clientConn.Close()
		_ = serverConn.Close()
		server.Close()
		wsOriginChecker = previousChecker
	}
	return serverConn, clientConn, cleanup
}

type blockingRealtimeRedisPubSubServer struct {
	addr       string
	subscribed chan struct{}
}

func newBlockingRealtimeRedisPubSubServer(t *testing.T) *blockingRealtimeRedisPubSubServer {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen fake redis failed: %v", err)
	}
	server := &blockingRealtimeRedisPubSubServer{
		addr:       listener.Addr().String(),
		subscribed: make(chan struct{}),
	}
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		reader := bufio.NewReader(conn)
		for {
			args, err := readRealtimeRedisArray(reader)
			if err != nil {
				return
			}
			if len(args) == 0 {
				continue
			}
			switch strings.ToLower(args[0]) {
			case "hello":
				_, _ = conn.Write([]byte("-ERR unknown command 'HELLO'\r\n"))
			case "subscribe":
				for i, channel := range args[1:] {
					_, _ = fmt.Fprintf(conn, "*3\r\n$9\r\nsubscribe\r\n$%d\r\n%s\r\n:%d\r\n", len(channel), channel, i+1)
				}
				close(server.subscribed)
			default:
				_, _ = conn.Write([]byte("+OK\r\n"))
			}
		}
	}()

	return server
}

func (s *blockingRealtimeRedisPubSubServer) waitForSubscriptions(t *testing.T) {
	t.Helper()
	select {
	case <-s.subscribed:
	case <-time.After(time.Second):
		t.Fatal("wait fake redis subscription timeout")
	}
}

func readRealtimeRedisArray(reader *bufio.Reader) ([]string, error) {
	header, err := reader.ReadString('\n')
	if err != nil {
		return nil, err
	}
	var count int
	if _, err := fmt.Sscanf(strings.TrimSpace(header), "*%d", &count); err != nil {
		return nil, err
	}
	args := make([]string, 0, count)
	for i := 0; i < count; i++ {
		bulkHeader, err := reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		var size int
		if _, err := fmt.Sscanf(strings.TrimSpace(bulkHeader), "$%d", &size); err != nil {
			return nil, err
		}
		buf := make([]byte, size+2)
		if _, err := io.ReadFull(reader, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:size]))
	}
	return args, nil
}

// TestShutdownRealtimeDispatcherRejectsLateRegistration 验证服务关闭后拒绝新连接并维持原有连接计数。
func TestShutdownRealtimeDispatcherRejectsLateRegistration(t *testing.T) {
	previousHub := defaultHub
	defaultHub = &hub{clients: make(map[uint]map[*wsClient]struct{}), maxConnsPerUser: wsMaxConnsPerUser, maxConnsTotal: wsMaxConnsTotal}
	defer func() { defaultHub = previousHub }()

	// 模拟请求已升级，但 register 的执行晚于停服快照。
	registerAllowed := make(chan struct{})
	registered := make(chan error, 1)
	h := defaultHub
	go func() {
		<-registerAllowed
		registered <- h.register(&wsClient{userID: 11})
	}()
	ShutdownRealtimeDispatcher()
	close(registerAllowed)
	if err := <-registered; err == nil {
		t.Fatal("late registration must be rejected after shutdown")
	}
	if h.totalConns != 0 || len(h.clients) != 0 {
		t.Fatalf("rejected registration modified connection state: count=%d clients=%d", h.totalConns, len(h.clients))
	}
}
