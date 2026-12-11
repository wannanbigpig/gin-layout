package notification

import (
	"errors"
	"testing"
	"time"

	"github.com/casbin/casbin/v3"
	casbinmodel "github.com/casbin/casbin/v3/model"

	casbinx "github.com/wannanbigpig/gin-layout/internal/access/casbin"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
)

// TestMonitorChannelUsesServerPermissionsAndRechecksBeforePush 验证监控频道订阅和推送均检查服务端权限，撤权或权限查询失败时阻止推送。
func TestMonitorChannelUsesServerPermissionsAndRechecksBeforePush(t *testing.T) {
	m, err := casbinmodel.NewModelFromString(`[request_definition]
r = sub, obj, act
[policy_definition]
p = sub, obj, act
[policy_effect]
e = some(where (p.eft == allow))
[matchers]
m = r.sub == p.sub && r.obj == p.obj && r.act == p.act`)
	if err != nil {
		t.Fatal(err)
	}
	enforcer, err := casbin.NewEnforcer(m)
	if err != nil {
		t.Fatal(err)
	}
	previous := loadChannelEnforcer
	loadChannelEnforcer = func() (*casbinx.CasbinEnforcer, error) { return &casbinx.CasbinEnforcer{Enforcer: enforcer}, nil }
	t.Cleanup(func() { loadChannelEnforcer = previous })
	client := &wsClient{userID: 20, claims: &token.AdminCustomClaims{UserID: 20}, snapshot: make(chan channelSnapshot, 1), done: make(chan struct{})}
	handleClientMessage(client, []byte(`{"action":"subscribe","channel":"monitor"}`))
	if client.IsSubscribed("monitor") {
		t.Fatal("ordinary authenticated user subscribed without API permission")
	}
	subject := global.CasbinAdminUserPrefix + global.CasbinSeparator + "20"
	if _, err := enforcer.AddPolicy(subject, "/admin/v1/dashboard/monitor", "GET"); err != nil {
		t.Fatal(err)
	}
	handleClientMessage(client, []byte(`{"action":"subscribe","channel":"monitor"}`))
	if !client.IsSubscribed("monitor") {
		t.Fatal("authorized user could not subscribe")
	}
	serverConn, peerConn, cleanup := newRealtimeTestPair(t)
	defer cleanup()
	client.conn = serverConn
	h := &hub{clients: map[uint]map[*wsClient]struct{}{20: {client: {}}}, totalConns: 1}
	defer h.unregister(client)
	go client.runOutput(h)
	h.broadcastToChannel("monitor", GenericMessage{Type: "monitor"})
	_ = peerConn.SetReadDeadline(time.Now().Add(time.Second))
	var delivered GenericMessage
	if err := peerConn.ReadJSON(&delivered); err != nil || delivered.Type != "monitor" {
		t.Fatalf("authorized monitor delivery failed: %#v, %v", delivered, err)
	}

	if _, err := enforcer.RemovePolicy(subject, "/admin/v1/dashboard/monitor", "GET"); err != nil {
		t.Fatal(err)
	}
	// 发送工作协程也要重新鉴权并撤回订阅。
	h.broadcastToChannel("monitor", GenericMessage{Type: "monitor"})
	deadline := time.Now().Add(time.Second)
	for client.IsSubscribed("monitor") && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if client.IsSubscribed("monitor") {
		t.Fatal("revoked permission retained subscription")
	}
	loadChannelEnforcer = func() (*casbinx.CasbinEnforcer, error) { return nil, errors.New("unavailable") }
	client.SubscribeChannel("monitor")
	if client.IsSubscribed("monitor") {
		t.Fatal("permission lookup failure must deny")
	}
	client.claims.IsSuperAdmin = global.Yes
	client.SubscribeChannel("monitor")
	if !client.IsSubscribed("monitor") {
		t.Fatal("super admin should retain HTTP-equivalent access")
	}
	client.SubscribeChannel("unknown")
	if client.IsSubscribed("unknown") {
		t.Fatal("unknown channel should be denied")
	}
}

// TestSlowMonitorConnectionCoalescesWithoutBlockingPeers 验证慢连接只保留最新监控快照，其他连接仍能接收广播。
func TestSlowMonitorConnectionCoalescesWithoutBlockingPeers(t *testing.T) {
	slowConn, slowPeer, closeSlow := newRealtimeTestPair(t)
	defer closeSlow()
	fastConn, fastPeer, closeFast := newRealtimeTestPair(t)
	defer closeFast()
	client := func(id uint) *wsClient {
		c := &wsClient{userID: id, claims: &token.AdminCustomClaims{IsSuperAdmin: global.Yes}, snapshot: make(chan channelSnapshot, 1), done: make(chan struct{})}
		c.SubscribeChannel("monitor")
		return c
	}
	slow, fast := client(10), client(11)
	slow.conn, fast.conn = slowConn, fastConn
	h := &hub{clients: map[uint]map[*wsClient]struct{}{10: {slow: {}}, 11: {fast: {}}}, totalConns: 2}
	defer h.unregister(slow)
	defer h.unregister(fast)
	go fast.runOutput(h)
	done := make(chan struct{})
	go func() {
		for _, label := range []string{"first", "middle", "latest"} {
			h.broadcastToChannel("monitor", GenericMessage{Type: label})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("slow writer blocked broadcasting")
	}
	_ = fastPeer.SetReadDeadline(time.Now().Add(time.Second))
	for {
		var msg GenericMessage
		if err := fastPeer.ReadJSON(&msg); err != nil {
			t.Fatal(err)
		}
		if msg.Type == "latest" {
			break
		}
	}
	go slow.runOutput(h)
	_ = slowPeer.SetReadDeadline(time.Now().Add(time.Second))
	var msg GenericMessage
	if err := slowPeer.ReadJSON(&msg); err != nil || msg.Type != "latest" {
		t.Fatalf("slow peer got %q, want latest (err %v)", msg.Type, err)
	}
}
