package auditdiff

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/sensitive"
)

// ChangeDiffItem 表示单个字段变更。
type ChangeDiffItem struct {
	Field         string `json:"field"`                    // 发生变化的业务字段名
	Label         string `json:"label,omitempty"`          // 审计界面展示的字段名
	Before        any    `json:"before,omitempty"`         // 变更前的值，敏感字段按规则脱敏
	After         any    `json:"after,omitempty"`          // 变更后的值，敏感字段按规则脱敏
	BeforeDisplay string `json:"before_display,omitempty"` // 变更前的展示文案，例如状态对应的名称
	AfterDisplay  string `json:"after_display,omitempty"`  // 变更后的展示文案
}

// FieldRule 描述字段 diff 规则。
type FieldRule struct {
	Field       string                 // 用于从前后快照中取值的字段名
	Label       string                 // 字段的展示名称，空值时使用 Field
	ValueLabels map[string]string      // 按字段值的字符串形式查找展示文案
	Formatter   func(value any) string // 自定义展示转换，优先于 ValueLabels
	StrictType  bool                   // 联合类型字段区分文本与数字，如字典值 "0" 和 0
}

// BuildFieldDiff 按字段规则构建 before/after 差异。
func BuildFieldDiff(before, after map[string]any, rules []FieldRule) []ChangeDiffItem {
	if len(rules) == 0 {
		return nil
	}
	result := make([]ChangeDiffItem, 0, len(rules))
	for _, rule := range rules {
		if strings.TrimSpace(rule.Field) == "" {
			continue
		}
		beforeValue, hasBefore := before[rule.Field]
		afterValue, hasAfter := after[rule.Field]
		if !hasBefore && !hasAfter {
			continue
		}
		if (!rule.StrictType || reflect.TypeOf(beforeValue) == reflect.TypeOf(afterValue)) && valuesEqual(beforeValue, afterValue) {
			continue
		}

		item := ChangeDiffItem{
			Field: rule.Field,
			Label: strings.TrimSpace(rule.Label),
		}
		if item.Label == "" {
			item.Label = rule.Field
		}
		isSensitive := sensitive.IsCommonSensitiveField(rule.Field)
		if hasBefore {
			if isSensitive && rule.Formatter == nil {
				item.Before = sensitive.MaskSensitiveValue(beforeValue)
			} else {
				item.Before = beforeValue
				item.BeforeDisplay = formatDisplayValue(rule, beforeValue)
			}
		}
		if hasAfter {
			if isSensitive && rule.Formatter == nil {
				item.After = sensitive.MaskSensitiveValue(afterValue)
			} else {
				item.After = afterValue
				item.AfterDisplay = formatDisplayValue(rule, afterValue)
			}
		}
		result = append(result, item)
	}
	return result
}

// Marshal 将 diff 项编码为 JSON 字符串；空 diff 返回 []。
func Marshal(items []ChangeDiffItem) string {
	if len(items) == 0 {
		return "[]"
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

// formatDisplayValue 使用字段格式化函数或值标签生成审计变更的展示文本。
func formatDisplayValue(rule FieldRule, value any) string {
	if rule.Formatter != nil {
		return strings.TrimSpace(rule.Formatter(value))
	}
	if len(rule.ValueLabels) == 0 {
		return ""
	}
	key := valueLabelKey(value)
	if key == "" {
		return ""
	}
	return strings.TrimSpace(rule.ValueLabels[key])
}

// valueLabelKey 将字段值转换为查询审计展示标签时使用的键。
func valueLabelKey(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(v)
	case bool:
		return strconv.FormatBool(v)
	case int:
		return strconv.Itoa(v)
	case int8:
		return strconv.FormatInt(int64(v), 10)
	case int16:
		return strconv.FormatInt(int64(v), 10)
	case int32:
		return strconv.FormatInt(int64(v), 10)
	case int64:
		return strconv.FormatInt(v, 10)
	case uint:
		return strconv.FormatUint(uint64(v), 10)
	case uint8:
		return strconv.FormatUint(uint64(v), 10)
	case uint16:
		return strconv.FormatUint(uint64(v), 10)
	case uint32:
		return strconv.FormatUint(uint64(v), 10)
	case uint64:
		return strconv.FormatUint(v, 10)
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return strings.TrimSpace(fmt.Sprintf("%v", value))
	}
}

// valuesEqual 比较变更前后的字段值，兼容不同表示形式的等价值。
func valuesEqual(before, after any) bool {
	if reflect.DeepEqual(before, after) {
		return true
	}
	beforeKey := valueLabelKey(before)
	afterKey := valueLabelKey(after)
	if beforeKey != "" || afterKey != "" {
		return beforeKey == afterKey
	}
	beforeRaw, beforeErr := json.Marshal(before)
	afterRaw, afterErr := json.Marshal(after)
	if beforeErr != nil || afterErr != nil {
		return false
	}
	return string(beforeRaw) == string(afterRaw)
}
