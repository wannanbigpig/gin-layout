package model

import "github.com/wannanbigpig/gin-layout/internal/pkg/utils"

// TaskOutbox 保存任务提交或结果通知在业务事务提交后仍需投递的内容及去重凭据。
type TaskOutbox struct {
	BaseModel                       // 投递记录主键、创建及更新时间
	RunID         uint              `json:"run_id"`                                                   // 关联的任务运行 ID
	Kind          string            `json:"kind" gorm:"size:16;uniqueIndex:task_outbox_dedupe"`       // 投递类型，publish=任务入队，resolved=取消结果通知
	DedupeKey     string            `json:"dedupe_key" gorm:"size:64;uniqueIndex:task_outbox_dedupe"` // 同一类型内的幂等键，最长 64 字节
	Payload       string            `json:"-"`                                                        // 执行投递所需的最小快照，不对外暴露
	Status        string            `json:"status"`                                                   // 投递状态，pending=待投递或已认领，sent=已确认，failed=重试耗尽，stopped=已停止
	Attempts      int               `json:"attempts"`                                                 // 已认领次数，0 表示尚未尝试
	NextAttemptAt *utils.FormatDate `json:"next_attempt_at"`                                          // 下次允许投递时间，空表示无退避限制
	LeaseUntil    *utils.FormatDate `json:"lease_until"`                                              // 认领截止时间，空表示未被认领
	LastError     string            `json:"last_error"`                                               // 最近一次失败的脱敏原因
}

// NewTaskOutbox 创建绑定通用模型方法的任务投递记录。
func NewTaskOutbox() *TaskOutbox {
	return BindModel(&TaskOutbox{})
}

// TableName 指定任务投递记录对应的数据库表名。
func (m *TaskOutbox) TableName() string {
	return "task_outbox"
}
