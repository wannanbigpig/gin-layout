package cronexpr

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/robfig/cron/v3"
)

// parser 解析带秒的六字段 Cron 表达式及 @daily 等预定义调度。
var parser = cron.NewParser(
	cron.Second |
		cron.Minute |
		cron.Hour |
		cron.Dom |
		cron.Month |
		cron.Dow |
		cron.Descriptor,
)

// Validate 校验带秒的六字段 cron 表达式或预定义调度名。
func Validate(spec string) error {
	_, err := Parse(spec)
	return err
}

// Parse 使用与 cron 进程一致的解析器生成调度计划。
func Parse(spec string) (cron.Schedule, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, fmt.Errorf("cron 表达式不能为空")
	}
	return parser.Parse(spec)
}

// Describe 将常见的 cron 表达式转换为简明中文说明。
func Describe(spec string) string {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return ""
	}
	if text := describeDescriptor(spec); text != "" {
		return text
	}
	fields := strings.Fields(spec)
	if len(fields) != 6 {
		return "自定义调度：" + spec
	}

	second, minute, hour, dom, month, dow := fields[0], fields[1], fields[2], fields[3], fields[4], fields[5]
	if dom == "*" && month == "*" && dow == "*" {
		if text := describeEverySeconds(second, minute, hour); text != "" {
			return text
		}
		if text := describeEveryMinutes(second, minute, hour); text != "" {
			return text
		}
		if text := describeHourly(second, minute, hour); text != "" {
			return text
		}
		if text := describeDaily(second, minute, hour); text != "" {
			return text
		}
	}
	if month == "*" && isFixedNumber(second) && isFixedNumber(minute) && isFixedNumber(hour) {
		if dom != "*" && dow == "*" {
			return fmt.Sprintf("每月 %s 日 %s 执行", dom, formatTime(hour, minute, second, true))
		}
		if dom == "*" && dow != "*" {
			return fmt.Sprintf("每周 %s %s 执行", describeWeekday(dow), formatTime(hour, minute, second, true))
		}
	}
	return "自定义调度：" + spec
}

// describeDescriptor 将受支持的 Cron 预定义调度别名转换为中文说明。
func describeDescriptor(spec string) string {
	switch strings.ToLower(spec) {
	case "@yearly", "@annually":
		return "每年 1 月 1 日 00:00 执行"
	case "@monthly":
		return "每月 1 日 00:00 执行"
	case "@weekly":
		return "每周日 00:00 执行"
	case "@daily", "@midnight":
		return "每天 00:00 执行"
	case "@hourly":
		return "每小时整点执行"
	}
	return ""
}

// describeEverySeconds 识别按固定秒数间隔执行的 Cron 配置并生成说明。
func describeEverySeconds(second, minute, hour string) string {
	if minute != "*" || hour != "*" {
		return ""
	}
	if step, ok := parseEveryStep(second); ok {
		if step == 1 {
			return "每秒执行一次"
		}
		return fmt.Sprintf("每 %d 秒执行一次", step)
	}
	return ""
}

// describeEveryMinutes 识别按固定分钟间隔执行的 Cron 配置并生成说明。
func describeEveryMinutes(second, minute, hour string) string {
	if second != "0" || hour != "*" {
		return ""
	}
	if step, ok := parseEveryStep(minute); ok {
		if step == 1 {
			return "每分钟执行一次"
		}
		return fmt.Sprintf("每 %d 分钟执行一次", step)
	}
	return ""
}

// describeHourly 描述每小时在指定分秒执行的调度。
func describeHourly(second, minute, hour string) string {
	if hour != "*" || !isFixedNumber(second) || !isFixedNumber(minute) {
		return ""
	}
	if second == "0" && minute == "0" {
		return "每小时整点执行"
	}
	return fmt.Sprintf("每小时第 %s 分 %s 秒执行", minute, second)
}

// describeDaily 描述每天在固定时刻执行的调度。
func describeDaily(second, minute, hour string) string {
	if !isFixedNumber(second) || !isFixedNumber(minute) || !isFixedNumber(hour) {
		return ""
	}
	return fmt.Sprintf("每天 %s 执行", formatTime(hour, minute, second, true))
}

// parseEveryStep 从通配符或步长表达式中提取正整数间隔。
func parseEveryStep(value string) (int, bool) {
	if value == "*" {
		return 1, true
	}
	parts := strings.Split(value, "/")
	if len(parts) != 2 || parts[0] != "*" && parts[0] != "0" {
		return 0, false
	}
	step, err := strconv.Atoi(parts[1])
	if err != nil || step <= 0 {
		return 0, false
	}
	return step, true
}

// isFixedNumber 判断 Cron 字段是否为单个整数字面值。
func isFixedNumber(value string) bool {
	if value == "" {
		return false
	}
	_, err := strconv.Atoi(value)
	return err == nil
}

// formatTime 将 Cron 时分秒补零后格式化为时刻，可省略为零的秒数。
func formatTime(hour, minute, second string, omitZeroSecond bool) string {
	if omitZeroSecond && atoi(second) == 0 {
		return fmt.Sprintf("%02d:%02d", atoi(hour), atoi(minute))
	}
	return fmt.Sprintf("%02d:%02d:%02d", atoi(hour), atoi(minute), atoi(second))
}

// describeWeekday 将支持的星期字段转换为中文星期说明。
func describeWeekday(value string) string {
	labels := map[string]string{
		"0":   "日",
		"1":   "一",
		"2":   "二",
		"3":   "三",
		"4":   "四",
		"5":   "五",
		"6":   "六",
		"7":   "日",
		"SUN": "日",
		"MON": "一",
		"TUE": "二",
		"WED": "三",
		"THU": "四",
		"FRI": "五",
		"SAT": "六",
	}
	upper := strings.ToUpper(value)
	if label, ok := labels[upper]; ok {
		return "周" + label
	}
	return value
}

// atoi 将 Cron 时间字段转换为整数供格式化使用。
func atoi(value string) int {
	number, _ := strconv.Atoi(value)
	return number
}
