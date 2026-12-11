package taskcenter

import (
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/resources"
)

// TestTaskRunDetailFindsIncidentBeforeRoundedStart 验证任务开始时间向上舍入跨秒后，详情仍可关联同次执行的结束异常。
func TestTaskRunDetailFindsIncidentBeforeRoundedStart(t *testing.T) {
	cache := miniredis.RunT(t)
	host, port, err := net.SplitHostPort(cache.Addr())
	require.NoError(t, err)
	require.NoError(t, data.ReloadRedis(&config.Conf{Redis: autoload.RedisConfig{
		Enable: true,
		Host:   host,
		Port:   port,
	}}))
	t.Cleanup(func() { require.NoError(t, data.CloseRedis()) })

	db := newTaskCenterTestDB(t)
	base := time.Now().Add(-time.Minute).Truncate(time.Second)
	// 模拟 DATETIME(0) 把该秒内 .650 的开始时间舍入到下一秒，Redis 则保留 .700 的异常时间。
	persistedStart := utils.FormatDate{Time: base.Add(time.Second)}
	run := &model.TaskRun{
		TaskCode:  "cron:rounded-start",
		Kind:      model.TaskKindCron,
		Source:    model.TaskSourceCron,
		Status:    model.TaskRunStatusRunning,
		StartedAt: &persistedStart,
	}
	require.NoError(t, db.Create(run).Error)
	incident := resources.CronRecordIncident{
		ID:         "matched-finish-incident",
		TaskCode:   run.TaskCode,
		Phase:      CronIncidentFinish,
		RunID:      run.ID,
		OccurredAt: base.Add(700 * time.Millisecond),
	}
	raw, err := json.Marshal(incident)
	require.NoError(t, err)
	_, err = cache.ZAdd(cronIncidentKey, float64(incident.OccurredAt.UnixMilli()), string(raw))
	require.NoError(t, err)

	detail, err := NewTaskCenterServiceWithDeps(TaskCenterServiceDeps{DB: db}).TaskRunDetail(run.ID)
	require.NoError(t, err)
	item, ok := detail.(*resources.TaskRunResources)
	require.True(t, ok, "unexpected detail type: %T", detail)
	require.NotNil(t, item.RecordIncident, "rounded started_at=%s, incident occurred_at=%s", persistedStart.Time, incident.OccurredAt)
	require.Equal(t, incident.ID, item.RecordIncident.ID)
}
