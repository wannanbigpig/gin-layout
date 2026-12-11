package notification

import (
	"context"
	"encoding/json"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/redisutil"
	"github.com/wannanbigpig/gin-layout/internal/testutil/redistest"
)

func TestSendCommitsBeforeWaitingForRealtimeDelivery(t *testing.T) {
	db := newMessageTestDB(t)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() {
		require.True(t, StopManualNotificationDelivery(time.Second))
		state := &manualNotificationDelivery
		state.mu.Lock()
		defer state.mu.Unlock()
		state.stopped = false
		state.pending, state.cancel, state.done = nil, nil, nil
	})
	require.NoError(t, db.Exec("INSERT INTO admin_user (id, username, status, deleted_at) VALUES (7, 'enabled', 1, 0)").Error)
	entered := make(chan Event, 1)
	wait := make(chan struct{})
	release := sync.OnceFunc(func() { close(wait) })
	defer release()
	svc := NewService()
	svc.db = db
	svc.broadcastFn = func(event Event) {
		entered <- event
		<-wait
	}
	type sendOutcome struct {
		result *SendResult
		err    error
	}
	sent := make(chan sendOutcome, 1)
	go func() {
		result, err := svc.Send(context.Background(), SendInput{Title: "manual", Content: "body", AudienceType: model.MessageRecipientTypeAll})
		sent <- sendOutcome{result: result, err: err}
	}()
	select {
	case outcome := <-sent:
		require.NoError(t, outcome.err)
		require.Equal(t, 1, outcome.result.Success)
		var persisted model.SysMessage
		require.NoError(t, db.Where("batch_id = ?", outcome.result.BatchID).First(&persisted).Error)
		require.EqualValues(t, 7, persisted.UserID)
	case <-time.After(2 * time.Second):
		t.Fatal("send waited for the realtime writer")
	}
	select {
	case event := <-entered:
		require.True(t, event.RefreshRequired)
	case <-time.After(2 * time.Second):
		t.Fatal("queued notification did not reach the realtime writer")
	}
}

func TestManualNotificationUsesCurrentRows(t *testing.T) {
	db := newMessageTestDB(t)
	messages := []*model.SysMessage{
		{UserID: 7, Category: "system", Title: "read during delivery delay"},
		{UserID: 8, Category: "system", Title: "removed during delivery delay"},
	}
	require.NoError(t, db.Create(&messages).Error)
	require.NoError(t, db.Model(&model.SysMessage{}).Where("id = ?", messages[0].ID).Update("is_read", model.MessageRead).Error)
	require.NoError(t, db.Delete(&model.SysMessage{}, messages[1].ID).Error)
	var received []Event
	svc := NewServiceWithDeps(ServiceDeps{DB: db, BroadcastFn: func(event Event) { received = append(received, event) }})
	svc.asyncManual = true
	manualNotificationBatch{service: svc, db: db, messageIDs: []uint{messages[0].ID, messages[1].ID}}.deliver(context.Background())
	require.Len(t, received, 1)
	require.Equal(t, messages[0].ID, received[0].MessageID)
	require.True(t, received[0].RefreshRequired)
	require.True(t, received[0].Message.IsRead)
	require.Zero(t, *received[0].UnreadCount)
}

func TestManualNotificationPublishesOnSubscriberNamespace(t *testing.T) {
	server, cleanup, err := redistest.StartMiniredis()
	require.NoError(t, err)
	t.Cleanup(cleanup)
	host, portText, err := net.SplitHostPort(server.Addr())
	require.NoError(t, err)
	cfg := &config.Conf{Redis: autoload.RedisConfig{Enable: true, Host: host, Port: portText, Database: 2}}
	t.Cleanup(config.ReplaceConfigForTesting(cfg))
	require.NoError(t, data.ReloadRedis(cfg))
	t.Cleanup(func() { require.NoError(t, data.CloseRedis()) })
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	subscriber := data.RedisClient().Subscribe(ctx, redisutil.Channel(realtimeChannel))
	defer subscriber.Close()
	_, err = subscriber.Receive(ctx)
	require.NoError(t, err)
	require.NoError(t, publishManualNotifications(ctx, []Event{{Event: "message_created", UserID: 7, MessageID: 42, RefreshRequired: true}}))
	message, err := subscriber.ReceiveMessage(ctx)
	require.NoError(t, err)
	var payload redisEventPayload
	require.NoError(t, json.Unmarshal([]byte(message.Payload), &payload))
	require.EqualValues(t, 42, payload.Event.MessageID)
	require.True(t, payload.Event.RefreshRequired)
}
