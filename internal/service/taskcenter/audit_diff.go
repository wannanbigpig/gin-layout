package taskcenter

import (
	"fmt"
	"sort"
	"strings"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/auditdiff"
	"github.com/wannanbigpig/gin-layout/internal/pkg/cronexpr"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// taskRunStatusLabels 将运行状态编号转为操作审计文案，1=待执行，2=执行中，3=成功，4=失败，5=已取消，6=重试中，7=超时，8=中断。
var taskRunStatusLabels = map[string]string{
	fmt.Sprint(model.TaskRunStatusPending):     "待执行",
	fmt.Sprint(model.TaskRunStatusRunning):     "执行中",
	fmt.Sprint(model.TaskRunStatusSuccess):     "成功",
	fmt.Sprint(model.TaskRunStatusFailed):      "失败",
	fmt.Sprint(model.TaskRunStatusCanceled):    "已取消",
	fmt.Sprint(model.TaskRunStatusRetrying):    "重试中",
	fmt.Sprint(model.TaskRunStatusTimeout):     "超时",
	fmt.Sprint(model.TaskRunStatusInterrupted): "已中断",
	fmt.Sprint(model.TaskRunStatusCanceling):   "取消中",
}

// taskActionDiffRules 指定手动触发、重试和取消的审计字段，包括执行记录、队列任务和操作原因。
var taskActionDiffRules = []auditdiff.FieldRule{
	{Field: "action", Label: "操作类型"},
	{Field: "task_code", Label: "任务编码"},
	{Field: "run_id", Label: "执行记录ID"},
	{Field: "status", Label: "执行状态", ValueLabels: taskRunStatusLabels},
	{Field: "queue", Label: "队列"},
	{Field: "task_id", Label: "任务ID"},
	{Field: "retry_from_run", Label: "重试来源执行记录ID"},
	{Field: "retry_root_run", Label: "重试根执行记录ID"},
	{Field: "retry_seq", Label: "重试序号"},
	{Field: "payload_keys", Label: "Payload字段"},
	{Field: "confirm", Label: "确认信息"},
	{Field: "reason", Label: "操作原因"},
	{Field: "canceled_by", Label: "取消人ID"},
	{Field: "canceled_by_account", Label: "取消人账号"},
	{Field: "cancel_reason", Label: "取消原因"},
}

// taskRecordPolicyDiffRules 指定任务明细记录策略审计比较的采样方式、比例、间隔及强制记录开关。
var taskRecordPolicyDiffRules = []auditdiff.FieldRule{
	{Field: "action", Label: "操作类型"},
	{Field: "task_code", Label: "任务编码"},
	{Field: "record_success_mode", Label: "成功明细策略"},
	{Field: "record_success_rate", Label: "成功采样比例"},
	{Field: "record_success_interval_seconds", Label: "成功记录间隔秒"},
	{Field: "record_detail_on_manual", Label: "手动触发强制明细"},
	{Field: "record_detail_on_failure", Label: "失败强制明细"},
}

// yesNoLabels 将任务审计中的开关值转换为文案，0=否，1=是。
var yesNoLabels = map[string]string{
	"0": "否",
	"1": "是",
}

// taskDefinitionStatusLabels 将任务定义状态转换为审计文案，0=禁用，1=启用。
var taskDefinitionStatusLabels = map[string]string{
	"0": "禁用",
	"1": "启用",
}

// taskOperationConfigDiffRules 指定任务运行配置审计比较的启用状态、手动触发和重试开关及调度表达式。
var taskOperationConfigDiffRules = []auditdiff.FieldRule{
	{Field: "action", Label: "操作类型"},
	{Field: "task_code", Label: "任务编码"},
	{Field: "status", Label: "任务状态", ValueLabels: taskDefinitionStatusLabels},
	{Field: "allow_manual", Label: "允许手动触发", ValueLabels: yesNoLabels},
	{Field: "allow_retry", Label: "允许重试", ValueLabels: yesNoLabels},
	{Field: "cron_spec", Label: "Cron 表达式"},
	{Field: "cron_spec_description", Label: "Cron 表达式说明"},
}

// TaskRunAuditSnapshot 描述任务执行记录审计快照。
type TaskRunAuditSnapshot struct {
	RunID     uint   // 该次任务执行的记录 ID
	TaskCode  string // 本次执行对应的任务定义编码
	Status    uint8  // 执行状态，1=待执行，2=执行中，3=成功，4=失败，5=已取消，6=重试中，7=超时，8=中断，9=取消中
	Queue     string // 承载异步任务的队列名称
	SourceID  string // 原任务的来源标识，队列任务为任务 ID，定时调度为任务名
	Kind      uint8  // 任务种类，1=队列异步任务，2=定时任务
	MaxRetry  int    // 自动重试次数上限
	Attempt   int    // 本次执行尝试的序号
	HasRecord bool   // 是否找到了可供审计的实际执行记录
}

// BuildTriggerAuditDiff 为手动触发任务生成包含任务、队列及运行标识的审计差异。
func BuildTriggerAuditDiff(params *form.TaskTriggerForm, result map[string]any) string {
	after := map[string]any{
		"action":       "trigger",
		"task_code":    strings.TrimSpace(params.TaskCode),
		"run_id":       result["run_id"],
		"queue":        result["queue"],
		"task_id":      result["task_id"],
		"payload_keys": payloadKeys(params.Payload),
	}
	if strings.TrimSpace(params.Confirm) != "" {
		after["confirm"] = strings.TrimSpace(params.Confirm)
	}
	if strings.TrimSpace(params.Reason) != "" {
		after["reason"] = strings.TrimSpace(params.Reason)
	}
	items := auditdiff.BuildFieldDiff(nil, after, taskActionDiffRules)
	return auditdiff.Marshal(items)
}

// BuildRetryAuditDiff 关联原执行记录与重试结果，生成任务重试审计差异。
func BuildRetryAuditDiff(before *TaskRunAuditSnapshot, result map[string]any) string {
	beforeState := map[string]any{}
	if before != nil && before.HasRecord {
		beforeState["action"] = "retry"
		beforeState["task_code"] = before.TaskCode
		beforeState["run_id"] = before.RunID
		beforeState["status"] = before.Status
		beforeState["queue"] = before.Queue
	}

	after := map[string]any{
		"action":         "retry",
		"task_code":      beforeState["task_code"],
		"run_id":         result["run_id"],
		"status":         model.TaskRunStatusPending,
		"queue":          result["queue"],
		"task_id":        result["task_id"],
		"retry_from_run": result["retry_from_run"],
		"retry_root_run": result["retry_root_run"],
		"retry_seq":      result["retry_seq"],
	}
	items := auditdiff.BuildFieldDiff(beforeState, after, taskActionDiffRules)
	return auditdiff.Marshal(items)
}

// BuildCancelAuditDiff 对比取消操作前后的执行状态，生成任务取消审计差异。
func BuildCancelAuditDiff(before *TaskRunAuditSnapshot, result map[string]any) string {
	beforeState := map[string]any{}
	if before != nil && before.HasRecord {
		beforeState["action"] = "cancel"
		beforeState["task_code"] = before.TaskCode
		beforeState["run_id"] = before.RunID
		beforeState["status"] = before.Status
		beforeState["queue"] = before.Queue
		beforeState["task_id"] = before.SourceID
	}

	after := map[string]any{
		"action":    "cancel",
		"task_code": beforeState["task_code"],
		"run_id":    result["run_id"],
		"status":    result["status"],
		"queue":     beforeState["queue"],
		"task_id":   result["task_id"],
	}
	if result["canceled_by"] != nil {
		after["canceled_by"] = result["canceled_by"]
	}
	if result["canceled_by_account"] != nil {
		after["canceled_by_account"] = result["canceled_by_account"]
	}
	if result["cancel_reason"] != nil {
		after["cancel_reason"] = result["cancel_reason"]
	}
	items := auditdiff.BuildFieldDiff(beforeState, after, taskActionDiffRules)
	return auditdiff.Marshal(items)
}

// BuildRecordPolicyAuditDiff 记录任务成功明细的保留、采样等策略配置，供审计使用。
func BuildRecordPolicyAuditDiff(params *form.TaskRecordPolicyForm) string {
	after := map[string]any{
		"action":                          "record_policy",
		"task_code":                       strings.TrimSpace(params.TaskCode),
		"record_success_mode":             params.RecordSuccessMode,
		"record_success_rate":             params.RecordSuccessRate,
		"record_success_interval_seconds": params.RecordSuccessIntervalSeconds,
		"record_detail_on_manual":         params.RecordDetailOnManual,
		"record_detail_on_failure":        params.RecordDetailOnFailure,
	}
	items := auditdiff.BuildFieldDiff(nil, after, taskRecordPolicyDiffRules)
	return auditdiff.Marshal(items)
}

// BuildOperationConfigAuditDiff 汇总任务启用、手动触发及重试等操作配置，供审计使用。
func BuildOperationConfigAuditDiff(params *form.TaskOperationConfigForm) string {
	after := map[string]any{
		"action":       "operation_config",
		"task_code":    strings.TrimSpace(params.TaskCode),
		"status":       params.Status,
		"allow_manual": params.AllowManual,
		"allow_retry":  params.AllowRetry,
	}
	cronSpec := strings.TrimSpace(params.CronSpec)
	if cronSpec != "" {
		after["cron_spec"] = cronSpec
		after["cron_spec_description"] = cronexpr.Describe(cronSpec)
	}
	items := auditdiff.BuildFieldDiff(nil, after, taskOperationConfigDiffRules)
	return auditdiff.Marshal(items)
}

// payloadKeys 提取并排序任务载荷中的非空字段名，供审计记录使用。
func payloadKeys(payload map[string]any) []string {
	if len(payload) == 0 {
		return []string{}
	}
	keys := make([]string, 0, len(payload))
	for key := range payload {
		trimmed := strings.TrimSpace(key)
		if trimmed == "" {
			continue
		}
		keys = append(keys, trimmed)
	}
	sort.Strings(keys)
	return keys
}
