// Package taskkit 定义业务任务接入 API、Cron 与 Worker 共用的声明和执行参数。
package taskkit

import (
	"context"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/queue"
	"gorm.io/gorm"
)

// RevokeOnAccept 要求接受取消时在同一事务撤销业务提交资格。
const RevokeOnAccept = "revoke"

// CancelRequest 只使用服务端确认的运行信息和当前操作人。
type CancelRequest struct {
	RunID             uint   // 本次运行 ID
	TaskCode          string // 定义编码
	SourceID          string // 队列消息 ID
	Queue             string // 投递队列
	Attempt           int    // 当前尝试序号
	Status            uint8  // 申请前状态，1=待执行，2=执行中，6=等待重试
	CanceledBy        uint   // 申请人 ID
	CanceledByAccount string // 申请人账号
	Reason            string // 取消原因
	BusinessEntry     bool   // 是否由已鉴权的业务入口申请
}

// CancelResult 是取消申请对应的实际终态，订阅者按 EventID 幂等处理。
type CancelResult struct {
	CancelRequest             // 受理时的申请
	FinalStatus     uint8     // 3=成功，4=失败，5=已取消，7=超时，8=中断
	EventID         uint      // 终态事件 ID
	FinishedAt      time.Time // 真实结束时间
	SubscriberNames []string  // 受理时确定的订阅名称
}

// ResultHandler 在终态提交后执行，失败时可再次调用。
type ResultHandler = func(context.Context, CancelResult) error

// CancelPolicy 约定同库取消动作和独立投递的结果通知。
type CancelPolicy struct {
	Mode         string                                               // 空值=协作取消，revoke=受理即撤销业务提交资格
	BusinessOnly bool                                                 // 只允许业务入口请求取消
	OnRequestTx  func(context.Context, *gorm.DB, CancelRequest) error // 首次受理时调用，返回错误回滚申请
	OnResolved   ResultHandler                                        // 默认结果订阅
	Subscribers  map[string]ResultHandler                             // 其他具名结果订阅
}

// SubscriberNames 返回稳定的订阅快照，不保存进程中的函数。
func (p CancelPolicy) SubscriberNames() []string {
	var names []string
	if p.OnResolved != nil {
		names = append(names, "default")
	}
	for name := range p.Subscribers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// OnCanceled 将结果处理限制为已确认取消。
func OnCanceled(fn ResultHandler) ResultHandler {
	return func(ctx context.Context, r CancelResult) error {
		if r.FinalStatus != model.TaskRunStatusCanceled {
			return nil
		}
		return fn(ctx, r)
	}
}

// SubmitRequest 描述可由业务页面和定时扫描重复提交的一代业务。
type SubmitRequest struct {
	TaskCode    string // 注册的异步任务编码
	BusinessKey string // 含租户等数据范围的业务键
	Generation  string // 此次预约版本，重新预约需使用新版本
	Payload     any    // JSON 任务参数
}

// Binding 将业务记录与新运行绑定，人工重试需校验旧关联。
type Binding struct {
	SubmitRequest      // 当前业务和版本，Payload 统一为 json.RawMessage
	RunID         uint // 本次待执行记录
	RetryOfRunID  uint // 首次提交为零，人工重试为前一次运行
}

// Receipt 描述已提交的运行，待投递时也可以按运行 ID 取消。
type Receipt struct {
	RunID          uint   // 运行 ID
	TaskID         string // 唯一队列消息 ID
	DispatchStatus string // pending=待投递，sent=已投递，failed=投递失败，stopped=已停止
	Reused         bool   // 相同业务和版本已登记
}

// Submitter 供投递型定时任务登记子任务。
type Submitter interface {
	Submit(context.Context, SubmitRequest) (Receipt, error)
}

// AsyncSpec 是一类异步任务的唯一业务声明。
type AsyncSpec struct {
	Definition model.TaskDefinition                                   // 代码管理的任务定义及初始配置
	Handle     queue.Handler                                          // 异步执行入口
	BindTx     func(context.Context, *gorm.DB, Binding) error         // 与运行登记同事务绑定业务
	CanPublish func(context.Context, *gorm.DB, Binding) (bool, error) // 投递和消费前核对业务资格，false 阻止继续执行
	Cancel     CancelPolicy                                           // 取消和结果通知
}

// CronSpec 声明需要向队列投递的定时处理器。
type CronSpec struct {
	Definition model.TaskDefinition                                   // 包含调度表达式和处理器名称
	Handle     func(context.Context, map[string]any, Submitter) error // 扫描并提交业务
}

// NewTaskID 为一次受管投递生成全局唯一的消息 ID。
func NewTaskID() string { return "managed:" + uuid.New().String() }

// Managed 只识别完整的受管 ID，保留历史自定义消息名的处理方式。
func Managed(sourceID string) bool {
	id, ok := strings.CutPrefix(sourceID, "managed:")
	if !ok || len(id) != 36 {
		return false
	}
	_, err := uuid.Parse(id)
	return err == nil
}

// runKey 用于跨包传递已登记的本次运行 ID。
type runKey struct{}

// WithRunID 为任务处理器设置当前执行身份。
func WithRunID(ctx context.Context, id uint) context.Context {
	return context.WithValue(ctx, runKey{}, id)
}

// RunID 返回当前执行 ID，非任务上下文为零。
func RunID(ctx context.Context) uint { id, _ := ctx.Value(runKey{}).(uint); return id }
