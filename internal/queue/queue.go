package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/wannanbigpig/gin-layout/config"
)

var (
	// ErrPublisherUnavailable 表示当前没有可用于投递任务的队列发布器。
	ErrPublisherUnavailable = errors.New("queue publisher unavailable")
	// ErrInspectorUnavailable 表示当前没有可用于查询或管理队列的客户端。
	ErrInspectorUnavailable = errors.New("queue inspector unavailable")
	// ErrQueueNotFound 表示队列管理操作找不到指定队列。
	ErrQueueNotFound = errors.New("queue not found")
	// ErrTaskNotFound 表示队列管理操作找不到指定任务。
	ErrTaskNotFound = errors.New("queue task not found")
	// ErrSkipRetry 标记无需再次投递的任务错误，队列适配层据此终止重试。
	ErrSkipRetry = errors.New("queue skip retry")
)

// DefaultQueue 指定任务未显式选择队列时的逻辑队列名。
const DefaultQueue = "default"

// Job 表示一个可发布的异步任务。
type Job interface {
	// Type 返回消费者选择处理器时使用的任务类型。
	Type() string
	// Queue 返回任务要投递到的队列名称。
	Queue() string
	// Payload 将任务载荷编码为供消费者读取的字节。
	Payload() ([]byte, error)
	// Options 返回投递该任务时需要应用的选项。
	Options() []JobOption
}

// JobInfo 表示任务发布后的基础元信息。
type JobInfo struct {
	// 队列系统为本次投递确定的任务 ID。
	ID string
	// 接收任务的队列名称。
	Queue string
	// 用来匹配消费处理器的任务类型。
	Type string
}

// Publisher 负责发布任务。
type Publisher interface {
	// Enqueue 投递异步任务并返回任务标识和所属队列等信息。
	Enqueue(ctx context.Context, job Job) (JobInfo, error)
}

// QueueStats 表示单个队列的统计信息。
type QueueStats struct {
	// 去除应用命名空间前缀后的业务队列名。
	Queue string `json:"queue"`
	// 等待、执行中、定时、重试、聚合和归档的任务数之和；保留的已完成任务单独计入 Completed。
	Size int `json:"size"`
	// 等待 worker 领取的任务数。
	Pending int `json:"pending"`
	// worker 正在处理的任务数。
	Active int `json:"active"`
	// 等待预定执行时间的任务数。
	Scheduled int `json:"scheduled"`
	// 等待下次重试的任务数。
	Retry int `json:"retry"`
	// 已归档的任务数。
	Archived int `json:"archived"`
	// 成功完成且仍在保留期内的任务数。
	Completed int `json:"completed"`
	// 当日已处理次数，包含成功和失败。
	Processed int `json:"processed"`
	// 当日处理失败的次数。
	Failed int `json:"failed"`
	// 是否暂停从此队列领取新任务。
	Paused bool `json:"paused"`
}

// Inspector 负责对已入队任务执行控制操作和查询统计。
type Inspector interface {
	// DeleteTask 按业务队列名和任务 ID 删除指定任务。
	DeleteTask(ctx context.Context, queueName, taskID string) error
	// CancelProcessing 请求取消指定 ID 的运行中任务。
	CancelProcessing(ctx context.Context, taskID string) error
	// GetActiveTaskAttempt 确认指定队列、类型和 ID 的活跃任务，并返回从 1 开始的投递次数。未确认时返回 0。
	GetActiveTaskAttempt(ctx context.Context, queueName, taskID, taskType string) (int, error)
	// GetQueueStats 读取指定业务队列的任务统计。
	GetQueueStats(ctx context.Context, queueName string) (*QueueStats, error)
	// GetAllQueueStats 列出当前应用可见的所有队列及其统计信息。
	GetAllQueueStats(ctx context.Context) ([]*QueueStats, error)
}

// Handler 负责消费任务 payload。
type Handler func(ctx context.Context, payload []byte) error

// Registry 保存任务类型到 handler 的映射。
type Registry interface {
	// Register 为指定任务类型注册消费处理器。
	Register(taskType string, handler Handler)
	// Entries 列出已注册的任务类型及其处理器。
	Entries() []Registration
}

// Registration 描述一个已注册的任务处理器。
type Registration struct {
	// 与队列消息匹配的任务类型。
	TaskType string
	// 消费该任务类型时调用的处理函数。
	Handler Handler
}

// Validatable 表示 payload 支持自校验。
type Validatable interface {
	// Validate 在投递前检查任务数据，校验不通过时返回错误。
	Validate() error
}

// JobOptionType 表示任务选项类型。
type JobOptionType string

const (
	// max_retry 指定最大重试次数。
	JobOptionMaxRetry JobOptionType = "max_retry"
	// queue 指定目标队列名。
	JobOptionQueue JobOptionType = "queue"
	// timeout 限制一次任务的执行时间。
	JobOptionTimeout JobOptionType = "timeout"
	// retention 指定任务完成后保留结果的时间。
	JobOptionRetention JobOptionType = "retention"
	// task_id 指定投递任务使用的 ID。
	JobOptionTaskID JobOptionType = "task_id"
)

// JobOption 表示项目内统一的任务选项。
type JobOption struct {
	// 选项标识，max_retry=重试次数，queue=队列，timeout=执行超时，retention=结果保留期，task_id=任务 ID。
	Type JobOptionType
	// max_retry 对应的最大重试次数。
	IntValue int
	// 队列名称或任务 ID，取决于 Type。
	StringValue string
	// 执行超时或结果保留时长，取决于 Type。
	DurationValue time.Duration
}

// jsonJob 保存任务类型、目标队列及需要序列化为 JSON 的参数。
type jsonJob struct {
	// 用来选择消费函数的任务类型。
	taskType string
	// 目标逻辑队列，空值使用默认队列。
	queueName string
	// 投递前编码为 JSON 的业务参数。
	payload any
	// 投递时向驱动传递的任务选项。
	options []JobOption
}

// skipRetryError 保留原始错误，并向队列标记此次失败无需再次尝试。
type skipRetryError struct {
	// 标记无需重试的原始失败原因。
	err error
}

// WithMaxRetry 指定任务失败后允许的最大重试次数。
func WithMaxRetry(n int) JobOption {
	return JobOption{Type: JobOptionMaxRetry, IntValue: n}
}

// WithQueue 指定任务投递的逻辑队列名。
func WithQueue(name string) JobOption {
	return JobOption{Type: JobOptionQueue, StringValue: name}
}

// WithTimeout 设置单次任务执行的最长时间。
func WithTimeout(timeout time.Duration) JobOption {
	return JobOption{Type: JobOptionTimeout, DurationValue: timeout}
}

// WithRetention 设置任务完成后保留结果的时长。
func WithRetention(retention time.Duration) JobOption {
	return JobOption{Type: JobOptionRetention, DurationValue: retention}
}

// WithTaskID 为任务投递指定固定 ID。
func WithTaskID(taskID string) JobOption {
	return JobOption{Type: JobOptionTaskID, StringValue: taskID}
}

// NewJSONJob 创建一个基于 JSON payload 的通用任务。
func NewJSONJob(taskType, queueName string, payload any, opts ...JobOption) Job {
	if queueName == "" {
		queueName = DefaultQueue
	}
	return &jsonJob{
		taskType:  taskType,
		queueName: queueName,
		payload:   payload,
		options:   opts,
	}
}

// Publish 使用全局 publisher 发布任务。
func Publish(ctx context.Context, job Job) (JobInfo, error) {
	publisher := PublisherOrNil()
	if publisher == nil {
		retryPublisherInitIfNeeded()
		publisher = PublisherOrNil()
	}
	if publisher == nil {
		return JobInfo{}, ErrPublisherUnavailable
	}
	return publisher.Enqueue(ctx, job)
}

// PublishJSON 发布一个 JSON 任务。
func PublishJSON(ctx context.Context, taskType, queueName string, payload any, opts ...JobOption) (JobInfo, error) {
	return Publish(ctx, NewJSONJob(taskType, queueName, payload, opts...))
}

// RegisterJSON 注册一个基于 JSON payload 的处理器。
func RegisterJSON[T any](registry Registry, taskType string, handler func(ctx context.Context, payload T) error) {
	if registry == nil || taskType == "" || handler == nil {
		return
	}
	registry.Register(taskType, func(ctx context.Context, raw []byte) error {
		var payload T
		if err := json.Unmarshal(raw, &payload); err != nil {
			return SkipRetry(fmt.Errorf("decode %s payload failed: %w", taskType, err))
		}
		if err := validatePayload(payload); err != nil {
			return SkipRetry(fmt.Errorf("invalid %s payload: %w", taskType, err))
		}
		return handler(ctx, payload)
	})
}

// SkipRetry 标记任务错误为不再重试。
func SkipRetry(err error) error {
	return &skipRetryError{err: err}
}

// Type 返回注册处理器时使用的任务类型标识。
func (j *jsonJob) Type() string {
	return j.taskType
}

// Queue 返回任务的目标队列名，未指定时使用默认队列。
func (j *jsonJob) Queue() string {
	if j.queueName == "" {
		return DefaultQueue
	}
	return j.queueName
}

// Payload 将任务参数编码为入队所需的 JSON 字节。
func (j *jsonJob) Payload() ([]byte, error) {
	return json.Marshal(j.payload)
}

// Options 返回任务投递选项的副本。
func (j *jsonJob) Options() []JobOption {
	return append([]JobOption(nil), j.options...)
}

// Error 返回触发跳过重试的错误文案，没有底层错误时使用标记本身的文案。
func (e *skipRetryError) Error() string {
	if e == nil || e.err == nil {
		return ErrSkipRetry.Error()
	}
	return e.err.Error()
}

// Unwrap 取出触发跳过重试的底层错误，供错误链检查。
func (e *skipRetryError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

// Is 使 errors.Is 可以将此错误识别为跳过重试标记。
func (e *skipRetryError) Is(target error) bool {
	return target == ErrSkipRetry
}

// publisherFactory 根据运行配置创建队列发布器。
type publisherFactory func(cfg *config.Conf) (Publisher, error)

// inspectorFactory 根据运行配置创建队列管理与统计客户端。
type inspectorFactory func(cfg *config.Conf) (Inspector, error)

var (
	// publisherMu 保护共享发布器、其构造函数和初始化错误的读写。
	publisherMu sync.RWMutex
	// activePublisher 保存当前用于投递任务的共享发布器。
	activePublisher Publisher
	// activePublisherF 按运行配置构造发布器，供首次初始化和失败后重试使用。
	activePublisherF publisherFactory
	// activePublisherE 保存发布器初始化错误，供健康检查和按需重试判断。
	activePublisherE error

	// inspectorMu 保护队列管理客户端、其构造函数和初始化错误的读写。
	inspectorMu sync.RWMutex
	// activeInspector 保存当前用于查看队列统计和管理任务的共享客户端。
	activeInspector Inspector
	// activeInspectorF 按运行配置构造队列管理客户端，供初始化或重试时使用。
	activeInspectorF inspectorFactory
	// activeInspectorE 保存队列管理客户端的初始化错误，供状态查询和按需重试判断。
	activeInspectorE error
)

// RegisterPublisherFactory 注册默认的 publisher 构建器。
func RegisterPublisherFactory(factory func(cfg *config.Conf) (Publisher, error)) {
	publisherMu.Lock()
	defer publisherMu.Unlock()
	activePublisherF = factory
}

// InitPublisher 根据当前配置初始化全局 publisher。
func InitPublisher(cfg *config.Conf) error {
	publisherMu.Lock()
	defer publisherMu.Unlock()
	return initPublisherLocked(cfg)
}

// initPublisherLocked 替换全局发布器并释放旧客户端，由持有 publisherMu 写锁的调用方执行。
func initPublisherLocked(cfg *config.Conf) (err error) {
	previous := activePublisher
	activePublisher, activePublisherE = nil, nil
	defer func() {
		if closeErr := closeQueueClient(previous); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close queue publisher: %w", closeErr))
		}
	}()
	if cfg == nil || !cfg.Queue.Enable {
		return nil
	}
	if activePublisherF == nil {
		activePublisherE = errors.New("queue publisher factory not registered")
		return activePublisherE
	}

	publisher, err := activePublisherF(cfg)
	if err != nil {
		activePublisherE = err
		return err
	}
	activePublisher = publisher
	return nil
}

// RegisterInspectorFactory 注册默认的 inspector 构建器。
func RegisterInspectorFactory(factory func(cfg *config.Conf) (Inspector, error)) {
	inspectorMu.Lock()
	defer inspectorMu.Unlock()
	activeInspectorF = factory
}

// InitInspector 根据当前配置初始化全局 inspector。
func InitInspector(cfg *config.Conf) error {
	inspectorMu.Lock()
	defer inspectorMu.Unlock()
	return initInspectorLocked(cfg)
}

// initInspectorLocked 替换全局检查器并释放旧客户端，由持有 inspectorMu 写锁的调用方执行。
func initInspectorLocked(cfg *config.Conf) (err error) {
	previous := activeInspector
	activeInspector, activeInspectorE = nil, nil
	defer func() {
		if closeErr := closeQueueClient(previous); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close queue inspector: %w", closeErr))
		}
	}()
	if cfg == nil || !cfg.Queue.Enable {
		return nil
	}
	if activeInspectorF == nil {
		activeInspectorE = errors.New("queue inspector factory not registered")
		return activeInspectorE
	}

	inspector, err := activeInspectorF(cfg)
	if err != nil {
		activeInspectorE = err
		return err
	}
	activeInspector = inspector
	return nil
}

// Shutdown 在队列使用者排空后释放发布器与检查器，多次调用不会重复关闭同一连接池。
func Shutdown() error {
	return errors.Join(InitPublisher(nil), InitInspector(nil))
}

// closeQueueClient 关闭驱动拥有的客户端；没有池的实现可以省略 Close 方法。
func closeQueueClient(client any) error {
	if closer, ok := client.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}

// PublisherOrNil 返回当前全局 publisher；未启用时返回 nil。
func PublisherOrNil() Publisher {
	publisherMu.RLock()
	defer publisherMu.RUnlock()
	return activePublisher
}

// PublisherInitError 返回最近一次 publisher 初始化错误。
func PublisherInitError() error {
	publisherMu.RLock()
	defer publisherMu.RUnlock()
	return activePublisherE
}

// InspectorOrNil 返回当前全局 inspector；未启用时返回 nil。
func InspectorOrNil() Inspector {
	inspectorMu.RLock()
	defer inspectorMu.RUnlock()
	return activeInspector
}

// InspectorInitError 返回最近一次 inspector 初始化错误。
func InspectorInitError() error {
	inspectorMu.RLock()
	defer inspectorMu.RUnlock()
	return activeInspectorE
}

// retryPublisherInitIfNeeded 当队列已启用且上次发布器初始化失败时重新初始化。
func retryPublisherInitIfNeeded() {
	cfg := config.GetConfig()
	if cfg == nil || !cfg.Queue.Enable {
		return
	}

	publisherMu.Lock()
	defer publisherMu.Unlock()
	if activePublisher == nil && activePublisherE != nil {
		_ = initPublisherLocked(cfg)
	}
}

// retryInspectorInitIfNeeded 当队列已启用且上次检查器初始化失败时重新初始化。
func retryInspectorInitIfNeeded() {
	cfg := config.GetConfig()
	if cfg == nil || !cfg.Queue.Enable {
		return
	}

	inspectorMu.Lock()
	defer inspectorMu.Unlock()
	if activeInspector == nil && activeInspectorE != nil {
		_ = initInspectorLocked(cfg)
	}
}

// inspectorOrRetry 返回当前队列检查器，必要时先重试初始化。
func inspectorOrRetry() Inspector {
	inspector := InspectorOrNil()
	if inspector != nil {
		return inspector
	}
	retryInspectorInitIfNeeded()
	return InspectorOrNil()
}

// DeleteTask 删除队列中的任务（pending/scheduled/retry/archived）。
func DeleteTask(ctx context.Context, queueName, taskID string) error {
	inspector := inspectorOrRetry()
	if inspector == nil {
		return ErrInspectorUnavailable
	}
	return inspector.DeleteTask(ctx, queueName, taskID)
}

// CancelProcessing 发送取消正在执行任务的信号（best-effort）。
func CancelProcessing(ctx context.Context, taskID string) error {
	inspector := inspectorOrRetry()
	if inspector == nil {
		return ErrInspectorUnavailable
	}
	return inspector.CancelProcessing(ctx, taskID)
}

// GetActiveTaskAttempt 读取同队列、同任务类型的正在执行的投递次数。
func GetActiveTaskAttempt(ctx context.Context, queueName, taskID, taskType string) (int, error) {
	inspector := inspectorOrRetry()
	if inspector == nil {
		return 0, ErrInspectorUnavailable
	}
	return inspector.GetActiveTaskAttempt(ctx, queueName, taskID, taskType)
}

// GetQueueStats 获取单个队列的统计信息。
func GetQueueStats(ctx context.Context, queueName string) (*QueueStats, error) {
	inspector := inspectorOrRetry()
	if inspector == nil {
		return nil, ErrInspectorUnavailable
	}
	return inspector.GetQueueStats(ctx, queueName)
}

// GetAllQueueStats 获取所有队列的统计信息。
func GetAllQueueStats(ctx context.Context) ([]*QueueStats, error) {
	inspector := inspectorOrRetry()
	if inspector == nil {
		return nil, ErrInspectorUnavailable
	}
	return inspector.GetAllQueueStats(ctx)
}

// SetPublisherForTesting 仅用于测试时替换全局 publisher。
func SetPublisherForTesting(publisher Publisher) func() {
	publisherMu.Lock()
	previous := activePublisher
	previousErr := activePublisherE
	activePublisher = publisher
	activePublisherE = nil
	publisherMu.Unlock()

	return func() {
		publisherMu.Lock()
		activePublisher = previous
		activePublisherE = previousErr
		publisherMu.Unlock()
	}
}

// SetInspectorForTesting 仅用于测试时替换全局 inspector。
func SetInspectorForTesting(inspector Inspector) func() {
	inspectorMu.Lock()
	previous := activeInspector
	previousErr := activeInspectorE
	activeInspector = inspector
	activeInspectorE = nil
	inspectorMu.Unlock()

	return func() {
		inspectorMu.Lock()
		activeInspector = previous
		activeInspectorE = previousErr
		inspectorMu.Unlock()
	}
}

// validatePayload 在任务载荷实现 Validatable 时调用其校验方法并返回错误。
func validatePayload(payload any) error {
	if payload == nil {
		return nil
	}
	if validatable, ok := payload.(Validatable); ok {
		return validatable.Validate()
	}
	return nil
}

// memoryRegistry 在内存中维护任务类型到消费函数的映射。
type memoryRegistry struct {
	// 保护处理器映射的并发访问。
	mu sync.RWMutex
	// 按任务类型索引队列处理函数。
	entries map[string]Handler
}

// NewRegistry 创建一个内存 registry。
func NewRegistry() Registry {
	return &memoryRegistry{
		entries: make(map[string]Handler),
	}
}

// Register 将任务类型映射到处理函数，同类型再次注册时覆盖原处理器。
func (r *memoryRegistry) Register(taskType string, handler Handler) {
	if taskType == "" || handler == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries[taskType] = handler
}

// Entries 返回内存注册表中当前任务类型及其处理函数的快照。
func (r *memoryRegistry) Entries() []Registration {
	r.mu.RLock()
	defer r.mu.RUnlock()

	registrations := make([]Registration, 0, len(r.entries))
	for taskType, handler := range r.entries {
		registrations = append(registrations, Registration{
			TaskType: taskType,
			Handler:  handler,
		})
	}
	return registrations
}

// ExportJobOptions 统一首次导出及手动重试的执行期限和结果保留策略。
func ExportJobOptions(taskID string) []JobOption {
	return []JobOption{
		WithTaskID(taskID),
		WithMaxRetry(2),
		WithTimeout(5 * time.Minute),
		WithRetention(24 * time.Hour),
	}
}
