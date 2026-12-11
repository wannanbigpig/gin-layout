package taskcenter

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/wannanbigpig/gin-layout/internal/pkg/redisutil"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/data"
)

const (
	// TaskDefinitionChangeChannel 是跨进程通知调度器重读任务定义的 Redis 频道。
	TaskDefinitionChangeChannel = "task_definition:changed"
	// taskDefinitionChangeTimeout 限制发布任务定义变更通知的耗时。
	taskDefinitionChangeTimeout = 3 * time.Second
)

// TaskDefinitionChangePayload 标记发生变更的任务定义及发布通知的来源。
type TaskDefinitionChangePayload struct {
	Source    string `json:"source"`    // 发布变更的实例标识，由主机名和进程号组成
	TaskCode  string `json:"task_code"` // 需要清除定义缓存的任务编码
	Timestamp int64  `json:"timestamp"` // 发布变更的 Unix 秒时间戳
}

// taskDefinitionChangeSourceID 用主机名和进程号标识发布任务定义变更通知的实例。
var taskDefinitionChangeSourceID = buildTaskDefinitionChangeSourceID()

// NotifyTaskDefinitionChanged 通过 Redis 发布任务定义变更通知，供调度实例刷新。
func NotifyTaskDefinitionChanged(taskCode string) error {
	cfg := config.GetConfig()
	if cfg == nil || !cfg.Redis.Enable {
		return nil
	}
	client := data.RedisClient()
	if client == nil {
		return nil
	}

	payload, err := json.Marshal(TaskDefinitionChangePayload{
		Source:    taskDefinitionChangeSourceID,
		TaskCode:  strings.TrimSpace(taskCode),
		Timestamp: time.Now().Unix(),
	})
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), taskDefinitionChangeTimeout)
	defer cancel()
	return client.Publish(ctx, redisutil.Channel(TaskDefinitionChangeChannel), payload).Err()
}

// DecodeTaskDefinitionChangePayload 解析任务定义变更通知的任务编码和来源信息。
func DecodeTaskDefinitionChangePayload(raw string) (TaskDefinitionChangePayload, bool) {
	payload := TaskDefinitionChangePayload{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return payload, true
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return payload, false
	}
	return payload, true
}

// buildTaskDefinitionChangeSourceID 用主机名和进程号标识发布任务变更通知的实例。
func buildTaskDefinitionChangeSourceID() string {
	host, err := os.Hostname()
	if err != nil {
		host = "unknown"
	}
	return host + ":" + strconv.Itoa(os.Getpid())
}
