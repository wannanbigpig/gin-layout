package taskkit

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

var (
	// registryMu 保护启动注册和运行时读取。
	registryMu sync.RWMutex
	// asyncTasks 按任务编码保存异步声明。
	asyncTasks = map[string]AsyncSpec{}
	// dispatchTasks 按处理器名保存投递型定时声明。
	dispatchTasks = map[string]CronSpec{}
)

// RegisterAsync 在启动时注册业务任务，拒绝重复声明和缺少撤销钩子的策略。
func RegisterAsync(spec AsyncSpec) error {
	if spec.Definition.AllowManual == model.TaskManualAllowed {
		return errors.New("registered async tasks require business submission")
	}
	p := spec.Cancel
	if spec.Handle == nil || strings.TrimSpace(spec.Definition.Queue) == "" {
		return errors.New("async handler and queue are required")
	}
	if p.Mode != "" && (p.Mode != RevokeOnAccept || p.OnRequestTx == nil) {
		return errors.New("invalid cancellation mode or missing revocation hook")
	}
	for k, fn := range p.Subscribers {
		if strings.TrimSpace(k) == "" || k == "default" || fn == nil {
			return fmt.Errorf("invalid task subscriber %q", k)
		}
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if err := prepare(&spec.Definition, model.TaskKindAsync); err != nil {
		return err
	}
	spec.Cancel.Subscribers = maps.Clone(p.Subscribers)
	asyncTasks[spec.Definition.Code] = spec
	return nil
}

// RegisterDispatchCron 只注册由调度器或手工触发的投递入口。
func RegisterDispatchCron(spec CronSpec) error {
	if spec.Handle == nil || strings.TrimSpace(spec.Definition.CronSpec) == "" {
		return errors.New("cron handler and schedule are required")
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if err := prepare(&spec.Definition, model.TaskKindCron); err != nil {
		return err
	}
	dispatchTasks[spec.Definition.Handler] = spec
	return nil
}

// prepare 在持有写锁时校验编码和处理器归属，补齐同步所需字段。
func prepare(d *model.TaskDefinition, kind uint8) error {
	d.Code = strings.TrimSpace(d.Code)
	if d.Code == "" {
		return errors.New("task code is required")
	}
	if d.Handler == "" {
		d.Handler = d.Code
	}
	if d.Name == "" {
		d.Name = d.Code
	}
	d.Kind = kind
	if d.RecordSuccessMode == 0 {
		d.RecordSuccessMode = model.TaskRecordSuccessAll
	}
	if _, ok := asyncTasks[d.Code]; ok {
		return fmt.Errorf("duplicate task code: %s", d.Code)
	}
	for _, s := range dispatchTasks {
		if s.Definition.Code == d.Code || (kind == model.TaskKindCron && s.Definition.Handler == d.Handler) {
			return fmt.Errorf("duplicate cron code or handler: %s", d.Code)
		}
	}
	return nil
}

// Async 按编码查找任务，调用方不能修改已注册的订阅。
func Async(code string) (AsyncSpec, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	spec, ok := asyncTasks[code]
	spec.Cancel.Subscribers = maps.Clone(spec.Cancel.Subscribers)
	return spec, ok
}

// DispatchCron 按名称查找投递型定时处理器。
func DispatchCron(handler string) (CronSpec, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	spec, ok := dispatchTasks[handler]
	return spec, ok
}

// Definitions 按编码返回稳定的定义列表，供任务同步和 Worker 注册使用。
func Definitions() []model.TaskDefinition {
	registryMu.RLock()
	defer registryMu.RUnlock()
	defs := make([]model.TaskDefinition, 0, len(asyncTasks)+len(dispatchTasks))
	for _, s := range asyncTasks {
		defs = append(defs, s.Definition)
	}
	for _, s := range dispatchTasks {
		defs = append(defs, s.Definition)
	}
	slices.SortFunc(defs, func(a, b model.TaskDefinition) int { return strings.Compare(a.Code, b.Code) })
	return defs
}

// RegisterAsyncForTesting 临时注册测试任务，调用方在测试结束时恢复注册表。
func RegisterAsyncForTesting(spec AsyncSpec) (restore func(), err error) {
	if err := RegisterAsync(spec); err != nil {
		return nil, err
	}
	return func() {
		registryMu.Lock()
		defer registryMu.Unlock()
		delete(asyncTasks, strings.TrimSpace(spec.Definition.Code))
	}, nil
}

// IsDispatchCron 仅为声明了投递能力的定时任务创建提交上下文。
func IsDispatchCron(code string) bool {
	registryMu.RLock()
	defer registryMu.RUnlock()
	for _, spec := range dispatchTasks {
		if spec.Definition.Code == code {
			return true
		}
	}
	return false
}
