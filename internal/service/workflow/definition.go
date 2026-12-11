// Package workflow 管理可配置的顺序审批模板和不可变的发布版本。
package workflow

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// keyPattern 限制流程和字段键，避免空白、格式歧义和对象保留属性。
var keyPattern = regexp.MustCompile("^[a-z][a-z0-9_]*$")

// invalid 返回供配置者或申请人修正输入的业务错误。
func invalid(message string) error { return e.NewBusinessError(e.InvalidParameter, message) }

// validKey 验证可直接用于 JSON 对象及前端表单绑定的标识。
func validKey(key string) bool {
	return len(key) <= 60 && keyPattern.MatchString(key) && key != "constructor" && key != "prototype"
}

// validLabel 判断名称是否非空且满足字符长度限制。
func validLabel(value string, max int) bool {
	return strings.TrimSpace(value) != "" && utf8.RuneCountInString(value) <= max
}

// validateDefinition 验证可保存编辑稿的结构；未指定岗位或目标部门可在发布前补齐。
func validateDefinition(d model.WorkflowDefinition) error {
	if len(d.DepartmentIDs) > 500 || len(d.Fields) > 50 || len(d.Nodes) > 30 {
		return invalid("流程最多支持 500 个适用部门、50 个字段、30 个节点")
	}
	departments := map[uint]bool{}
	for _, id := range d.DepartmentIDs {
		if id == 0 || departments[id] {
			return invalid("适用部门无效或重复")
		}
		departments[id] = true
	}
	keys := map[string]bool{}
	for _, f := range d.Fields {
		if !validKey(f.Key) || keys[f.Key] || !validLabel(f.Label, 100) {
			return invalid("表单字段名称或编码无效，字段编码须唯一")
		}
		keys[f.Key] = true
		switch f.Type {
		case "select":
			if len(f.Options) == 0 || len(f.Options) > 100 {
				return invalid("单选字段须设置 1 至 100 个选项")
			}
			seen := map[string]bool{}
			for _, v := range f.Options {
				if !validLabel(v, 100) || seen[v] {
					return invalid("单选项不能为空或重复")
				}
				seen[v] = true
			}
		case "text", "textarea", "number", "money", "date", "datetime":
			if len(f.Options) > 0 {
				return invalid("只有单选字段可以设置选项")
			}
		default:
			return invalid("不支持的表单字段类型")
		}
	}
	for _, n := range d.Nodes {
		if !validLabel(n.Name, 100) || !slices.Contains([]string{"applicant", "fixed"}, n.DeptMode) || !slices.Contains([]string{"person", "position", "department"}, n.AssigneeMode) {
			return invalid("节点名称、处理部门模式或经办规则无效")
		}
		if n.DeptMode == "applicant" && n.DeptID != 0 || n.AssigneeMode != "person" && (n.UserID != 0 || n.BackupPositionID != 0) || n.AssigneeMode != "position" && n.PositionID != 0 {
			return invalid("节点同时指定了与当前模式不符的组织对象")
		}
	}
	return nil
}

// normalizeDefinition 保证空列表按 [] 保存和返回，便于相同结构直接在表单中编辑。
func normalizeDefinition(d *model.WorkflowDefinition) {
	if d.DepartmentIDs == nil {
		d.DepartmentIDs = []uint{}
	}
	if d.Fields == nil {
		d.Fields = []model.WorkflowField{}
	}
	if d.Nodes == nil {
		d.Nodes = []model.WorkflowNode{}
	}
}

// ValidateForm 按发布快照校验业务申请值，拒绝客户端私自添加未定义字段。
func ValidateForm(d model.WorkflowDefinition, values map[string]any) error {
	for _, f := range d.Fields {
		v, present := values[f.Key]
		empty := !present || v == nil
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			empty = true
		}
		if empty {
			if f.Required {
				return invalid("请填写“" + f.Label + "”")
			}
			continue
		}
		if !validValue(f, v) {
			return invalid("“" + f.Label + "”的值与流程字段格式不符")
		}
	}
	for key := range values {
		if !slices.ContainsFunc(d.Fields, func(f model.WorkflowField) bool { return f.Key == key }) {
			return invalid("表单包含流程未定义的字段")
		}
	}
	return nil
}

// validValue 按字段类型检查输入，金额限制为小数点后两位，日期按实际日历解析。
func validValue(f model.WorkflowField, v any) bool {
	s, isString := v.(string)
	switch f.Type {
	case "text":
		return isString && utf8.RuneCountInString(s) <= 500
	case "textarea":
		return isString && utf8.RuneCountInString(s) <= 10000
	case "select":
		return isString && slices.Contains(f.Options, s)
	case "date":
		_, err := time.Parse("2006-01-02", s)
		return isString && err == nil
	case "datetime":
		for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02T15:04"} {
			if _, err := time.Parse(layout, s); isString && err == nil {
				return true
			}
		}
	case "number", "money":
		// JSON 绑定的数字为 float64；金额也允许字符串表示以保留小数精度。
		if n, ok := v.(float64); ok {
			s = strconv.FormatFloat(n, 'f', -1, 64)
		} else if !isString {
			return false
		}
		n, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return false
		}
		if f.Type == "number" {
			return true
		}
		whole, fraction, _ := strings.Cut(s, ".")
		if len(whole) == 0 || len(whole) > 13 || len(fraction) > 2 {
			return false
		}
		for _, c := range whole + fraction {
			if c < '0' || c > '9' {
				return false
			}
		}
		return true
	}
	return false
}

// missingBinding 指出发布所需的组织绑定缺口，允许草稿显示具体待配置的节点。
func missingBinding(n model.WorkflowNode) string {
	switch {
	case n.DeptMode == "fixed" && n.DeptID == 0:
		return fmt.Sprintf("“%s”尚未配置处理部门", n.Name)
	case n.AssigneeMode == "position" && n.PositionID == 0:
		return fmt.Sprintf("“%s”尚未配置审批岗位", n.Name)
	case n.AssigneeMode == "person" && n.UserID == 0:
		return fmt.Sprintf("“%s”尚未配置审批人", n.Name)
	}
	return ""
}
