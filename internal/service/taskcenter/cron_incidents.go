package taskcenter

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

const (
	// CronIncidentStart 表示开始登记失败，业务已跳过。
	CronIncidentStart = "start"
	// CronIncidentFinish 表示结束记账失败，需核对落库结果。
	CronIncidentFinish = "finish"
	// cronIncidentKey 是当前部署共享的定时任务异常集合。
	cronIncidentKey = "taskcenter:cron:record-incidents:v1"
	// cronIncidentRetention 限制异常记录保留时长。
	cronIncidentRetention = 7 * 24 * time.Hour
	// cronIncidentLimit 限制存储和单次按时间查询最多处理的记录数。
	cronIncidentLimit = 2000
	// cronIncidentWriteTimeout 限制定时任务结束后上报异常的 Redis 等待时间。
	cronIncidentWriteTimeout = 200 * time.Millisecond
	// cronIncidentReadTimeout 限制查询异常时等待 Redis 的时间。
	cronIncidentReadTimeout = 500 * time.Millisecond
)

// ReportCronRecordIncident 尝试保存一条脱敏异常，返回可关联 cron 日志的 ID。
func ReportCronRecordIncident(ctx context.Context, phase, taskCode string, runID uint, attempts int, cause error) (string, error) {
	id := uuid.NewString()
	client := data.RedisInitializedClient()
	if client == nil {
		return id, errors.New("cron record incident Redis is unavailable")
	}
	reason, mysqlCode := cronIncidentReason(cause)
	incident := resources.CronRecordIncident{
		ID: id, TaskCode: taskCode, Phase: phase, RunID: runID, Attempts: attempts,
		OccurredAt: time.Now(), Reason: reason, MySQLCode: mysqlCode,
	}
	raw, err := json.Marshal(incident)
	if err != nil {
		return id, err
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cronIncidentWriteTimeout)
	defer cancel()
	_, err = client.WithTimeout(cronIncidentWriteTimeout).TxPipelined(writeCtx, func(pipe redis.Pipeliner) error {
		// 原子写入并裁剪，避免高频故障让查询扫描无界增长。
		pipe.ZAdd(writeCtx, cronIncidentKey, redis.Z{Score: float64(incident.OccurredAt.UnixMilli()), Member: string(raw)})
		pipe.ZRemRangeByScore(writeCtx, cronIncidentKey, "-inf", strconv.FormatInt(incident.OccurredAt.Add(-cronIncidentRetention).UnixMilli(), 10))
		pipe.ZRemRangeByRank(writeCtx, cronIncidentKey, 0, -cronIncidentLimit-1)
		pipe.Expire(writeCtx, cronIncidentKey, cronIncidentRetention)
		return nil
	})
	return id, err
}

// cronIncidentReason 提取可公开的错误分类和 MySQL 错误号，原始错误留在进程日志。
func cronIncidentReason(err error) (string, uint16) {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		switch mysqlErr.Number {
		case 1213:
			return "deadlock", mysqlErr.Number
		case 1205:
			return "lockTimeout", mysqlErr.Number
		case 1040, 1053, 2006, 2013:
			return "connection", mysqlErr.Number
		case 1044, 1045, 1142:
			return "permission", mysqlErr.Number
		case 1054, 1146:
			return "schema", mysqlErr.Number
		default:
			return "writeFailed", mysqlErr.Number
		}
	}
	var netErr net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "timeout", 0
	case errors.Is(err, context.Canceled):
		return "canceled", 0
	case errors.Is(err, ErrTaskRunStatusChanged):
		return "stateChanged", 0
	case errors.Is(err, driver.ErrBadConn), errors.Is(err, mysql.ErrInvalidConn), netErr != nil:
		return "connection", 0
	default:
		return "writeFailed", 0
	}
}

// ListCronRecordIncidents 以故障发生时间查询异常，Redis 不可用时返回无计数的状态。
func (s *TaskCenterService) ListCronRecordIncidents(ctx context.Context, params *form.CronRecordIncidentQuery) (*resources.CronRecordIncidentResult, error) {
	now := time.Now()
	start, end, err := normalizeTaskRunStatsRange(&form.TaskRunStatsQuery{StartTime: params.StartTime, EndTime: params.EndTime}, now)
	if err != nil {
		return nil, err
	}
	entries, partial, err := readCronRecordIncidents(ctx, start, end, now)
	if err != nil {
		return &resources.CronRecordIncidentResult{}, nil
	}
	page, perPage := max(params.Page, 1), params.PerPage
	if perPage == 0 {
		perPage = 10
	}
	result := &resources.CronRecordIncidentPage{Page: page, PerPage: perPage, Items: []resources.CronRecordIncident{}}
	taskCode := strings.ToLower(strings.TrimSpace(params.TaskCode))
	for _, entry := range entries {
		if !strings.Contains(strings.ToLower(entry.TaskCode), taskCode) {
			continue
		}
		if entry.Phase == CronIncidentStart {
			result.StartCount++
		} else {
			result.FinishCount++
		}
		if params.Phase != "" && params.Phase != entry.Phase {
			continue
		}
		index := result.Total
		result.Total++
		if index/perPage+1 == page {
			result.Items = append(result.Items, entry)
		}
	}
	return &resources.CronRecordIncidentResult{Available: true, Partial: partial, Incidents: result}, nil
}

// readCronRecordIncidents 读取一致的有界快照，并识别时间或数量保留上限导致的缺口。
func readCronRecordIncidents(ctx context.Context, start, end, now time.Time) ([]resources.CronRecordIncident, bool, error) {
	client := data.RedisInitializedClient()
	if client == nil {
		return nil, false, errors.New("cron record incident Redis is unavailable")
	}
	readCtx, cancel := context.WithTimeout(ctx, cronIncidentReadTimeout)
	defer cancel()
	var rows *redis.StringSliceCmd
	var oldest *redis.ZSliceCmd
	var count *redis.IntCmd
	retentionStart := now.Add(-cronIncidentRetention)
	_, err := client.WithTimeout(cronIncidentReadTimeout).TxPipelined(readCtx, func(pipe redis.Pipeliner) error {
		rows = pipe.ZRevRangeByScore(readCtx, cronIncidentKey, &redis.ZRangeBy{
			Min: strconv.FormatInt(max(start.UnixMilli(), retentionStart.UnixMilli()), 10),
			Max: strconv.FormatInt(end.UnixMilli(), 10), Count: cronIncidentLimit,
		})
		oldest = pipe.ZRangeWithScores(readCtx, cronIncidentKey, 0, 0)
		count = pipe.ZCard(readCtx, cronIncidentKey)
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	partial := start.Before(retentionStart)
	if first := oldest.Val(); count.Val() >= cronIncidentLimit && len(first) > 0 && start.UnixMilli() <= int64(first[0].Score) {
		partial = true
	}
	entries := make([]resources.CronRecordIncident, 0, len(rows.Val()))
	for _, raw := range rows.Val() {
		var entry resources.CronRecordIncident
		if json.Unmarshal([]byte(raw), &entry) != nil || (entry.Phase != CronIncidentStart && entry.Phase != CronIncidentFinish) {
			partial = true
			continue
		}
		entries = append(entries, entry)
	}
	return entries, partial, nil
}

// findCronFinishIncident 查找执行详情对应的最近一条结束记账异常。
func findCronFinishIncident(ctx context.Context, runID uint, startedAt time.Time) *resources.CronRecordIncident {
	now := time.Now()
	// MySQL 的 DATETIME(0) 可能将开始时间舍入到下一秒，结束异常仍按毫秒记录在 Redis。
	entries, _, err := readCronRecordIncidents(ctx, startedAt.Add(-time.Second), now, now)
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		if entry.RunID == runID && entry.Phase == CronIncidentFinish {
			return &entry
		}
	}
	return nil
}
