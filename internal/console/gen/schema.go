package gen

import (
	"fmt"
	"strings"
)

// TableSchema 描述一张表的完整结构。
type TableSchema struct {
	// 对应的物理表名。
	TableName string `yaml:"table_name"`
	// 用作代码标识和包名的业务模块名。
	Module string `yaml:"module"`
	// 数据库表的业务用途说明。
	Comment string `yaml:"comment"`
	// 生成菜单挂载的父节点 ID。
	MenuPID uint `yaml:"menu_pid"`
	// 生成菜单使用的展示名称。
	MenuTitle string `yaml:"menu_title"`
	// 生成菜单的多语言标题配置。
	MenuTitleI18n string `yaml:"menu_title_i18n"`
	// 按生成顺序排列的列定义。
	Fields []FieldSchema `yaml:"fields"`
}

// FieldSchema 描述一个字段的结构。
type FieldSchema struct {
	// 生成的 Go 字段名。
	Name string `yaml:"name"`
	// 实际数据库列名。
	ColumnName string `yaml:"column_name"`
	// SQL 列类型，包含长度或精度。
	ColumnType string `yaml:"column_type"`
	// 映射到模型的 Go 类型。
	GoType string `yaml:"go_type"`
	// 生成的模型字段使用的 GORM 标签内容。
	GoTag string `yaml:"go_tag"`
	// 数据库列的业务说明，可包含枚举值含义。
	Comment string `yaml:"comment"`
	// 该列是否允许 SQL NULL。
	IsNullable bool `yaml:"is_nullable"`
	// 该列是否属于主键。
	IsPrimary bool `yaml:"is_primary"`
	// 逆向表的主键是否由数据库自动生成。
	AutoIncrement bool `yaml:"-"`
	// 字段长度限制，供校验或表单生成使用。
	MaxLength int `yaml:"max_length"`
	// 用于生成表单 oneof 校验的取值集合。
	EnumValues string `yaml:"enum_values"`
	// 建表时使用的默认值。
	DefaultVal string `yaml:"default_val"`
	// 是否为该列生成普通索引。
	IsIndex bool `yaml:"is_index"`
}

// TemplateData 传递给模板的完整数据结构。
type TemplateData struct {
	// 命名
	TableName      string // 数据库表名，如 product
	ModuleSnake    string // 模块蛇形名，如 product
	ModelName      string // Go 模型名，如 Product
	ServiceName    string // 服务名，如 ProductService
	ControllerName string // 控制器名，如 ProductController
	ResourceName   string // 资源名，如 ProductResources
	VarName        string // 局部变量名，如 product
	ComponentKey   string // 组件 key，对应 views 下的模块目录
	MenuTitle      string // 菜单标题
	MenuTitleI18n  string // 菜单标题 i18n JSON
	MenuPID        uint   // 父菜单 ID

	// 字段
	Fields      []FieldData
	ListFields  []FieldData // 可搜索字段
	FormFields  []FieldData // 表单字段（排除 id/created_at/updated_at/deleted_at）
	OptionField FieldData   // 选择器展示字段
	// 是否生成供选择器使用的选项接口。
	HasOptions bool
	// 是否含状态列，用于生成状态映射及筛选。
	HasStatus bool
	// 是否含用于部门数据范围的 dept_id 列。
	HasDeptID bool
	// 是否含用于数据归属的 created_by 列。
	HasCreatedBy bool
	// 是否为该模块生成行级数据范围控制。
	HasDataScope bool
	// 是否存在需要引入 JSON 类型的列。
	HasJSON bool
	// PhysicalDelete 表示现有表没有 deleted_at，删除直接移除数据行。
	PhysicalDelete bool
	// 是否存在需要引入日期时间类型的列。
	HasDateTime bool

	// 包路径
	GoModule string // Go 模块名，如 github.com/wannanbigpig/gin-layout
}

// FieldData 传递给模板的字段数据。
type FieldData struct {
	Name         string // Go 字段名，如 Name
	ColumnName   string // 数据库列名，如 name
	ColumnType   string // 数据库列类型，如 varchar(255)
	GoType       string // Go 类型，如 string
	IsJSON       bool   // 该字段保存任意 JSON 值
	JsonTag      string // json tag，如 name
	GormTag      string // 生成模型字段时使用的 GORM 标签。
	BindingTag   string // 生成请求表单字段时使用的校验标签。
	Required     bool   // 写入表单是否要求显式提交此字段
	Comment      string // 注释
	IsSearchable bool   // 是否可搜索
	IsForm       bool   // 是否表单字段
	FormType     string // 前端控件类型，如 el-input
	EnumValues   string // 枚举值，如 "0 1"
	MaxLength    int    // 最大长度
	IsNullable   bool   // 是否允许 NULL
	DefaultVal   string // 默认值
	IsIndex      bool   // 是否生成普通索引
}

// buildTemplateData 从 TableSchema 构建 TemplateData。
func buildTemplateData(schema *TableSchema, goModule string) *TemplateData {
	data := &TemplateData{
		TableName:      schema.TableName,
		ModuleSnake:    schema.Module,
		ModelName:      toPascalCase(schema.Module),
		ServiceName:    toPascalCase(schema.Module) + "Service",
		ControllerName: toPascalCase(schema.Module) + "Controller",
		ResourceName:   toPascalCase(schema.Module) + "Resources",
		VarName:        toCamelCase(schema.Module),
		ComponentKey:   schema.Module,
		MenuTitle:      schema.MenuTitle,
		MenuTitleI18n:  schema.MenuTitleI18n,
		MenuPID:        schema.MenuPID,
		GoModule:       goModule,
	}

	for _, f := range schema.Fields {
		if isBaseColumn(f.ColumnName) {
			continue
		}
		fd := buildFieldData(f)
		data.Fields = append(data.Fields, fd)

		if fd.IsSearchable {
			data.ListFields = append(data.ListFields, fd)
		}
		if fd.IsForm {
			data.FormFields = append(data.FormFields, fd)
		}
		if f.ColumnName == "status" {
			data.HasStatus = true
		}
		if f.ColumnName == "dept_id" {
			data.HasDeptID = true
		}
		if f.ColumnName == "created_by" {
			data.HasCreatedBy = true
		}
		if fd.IsJSON {
			data.HasJSON = true
		}
		if f.GoType == "utils.FormatDate" {
			data.HasDateTime = true
		}
	}
	data.HasDataScope = data.HasDeptID && data.HasCreatedBy
	for _, preferred := range []string{"name", "title", "code"} {
		for _, field := range data.Fields {
			if field.ColumnName == preferred && field.GoType == "string" {
				data.OptionField = field
				data.HasOptions = true
				return data
			}
		}
	}

	return data
}

// isBaseColumn 判断列是否已由模型基类提供，以免生成重复字段。
func isBaseColumn(column string) bool {
	switch column {
	case "id", "created_at", "updated_at", "deleted_at":
		return true
	default:
		return false
	}
}

// buildFieldData 从 FieldSchema 构建 FieldData。
func buildFieldData(f FieldSchema) FieldData {
	fd := FieldData{
		Name:       f.Name,
		ColumnName: f.ColumnName,
		ColumnType: f.ColumnType,
		GoType:     f.GoType,
		JsonTag:    f.ColumnName,
		Comment:    f.Comment,
		MaxLength:  f.MaxLength,
		EnumValues: f.EnumValues,
		IsNullable: f.IsNullable,
		DefaultVal: f.DefaultVal,
		IsIndex:    f.IsIndex,
	}

	// 兼容曾在 YAML 中显式指定 GORM JSON 类型的定义。
	if fd.GoType == "datatypes.JSON" || fd.GoType == "utils.JSONValue" {
		fd.GoType = "utils.JSONValue"
		fd.IsJSON = true
	}

	// 判断是否可搜索
	searchableColumns := map[string]bool{
		"name":    true,
		"title":   true,
		"code":    true,
		"status":  true,
		"keyword": true,
	}
	fd.IsSearchable = searchableColumns[f.ColumnName] || strings.HasSuffix(f.ColumnName, "_name")

	// 判断是否表单字段
	excludedColumns := map[string]bool{
		"id":         true,
		"created_at": true,
		"updated_at": true,
		"deleted_at": true,
		"created_by": true,
		"dept_id":    true,
	}
	fd.IsForm = !excludedColumns[f.ColumnName]

	// 构建 gorm tag
	fd.GormTag = f.GoTag

	// 构建 binding tag
	fd.BindingTag = buildBindingTag(f)
	fd.Required = strings.HasPrefix(fd.BindingTag, "required")

	// 前端控件类型
	fd.FormType = mapToFormControl(f)

	return fd
}

// buildBindingTag 根据字段类型构建 binding tag。
func buildBindingTag(f FieldSchema) string {
	if !isFormExcluded(f.ColumnName) {
		return ""
	}

	parts := []string{}
	if !f.IsNullable && f.DefaultVal == "" {
		parts = append(parts, "required")
	}

	goType := strings.ToLower(f.GoType)
	switch {
	case goType == "string" && f.MaxLength > 0:
		parts = append(parts, fmt.Sprintf("max=%d", f.MaxLength))
	case strings.Contains(goType, "uint") || strings.Contains(goType, "int"):
		parts = append(parts, "gte=0")
	}
	if f.EnumValues != "" {
		parts = append(parts, "oneof="+f.EnumValues)
	}

	return strings.Join(parts, ",")
}

// isFormExcluded 判断字段是否排除出表单。
func isFormExcluded(col string) bool {
	excluded := map[string]bool{
		"id":         true,
		"created_at": true,
		"updated_at": true,
		"deleted_at": true,
	}
	return !excluded[col]
}

// mapToFormControl 映射到前端控件类型。
func mapToFormControl(f FieldSchema) string {
	colType := strings.ToLower(f.ColumnType)
	switch {
	case strings.Contains(colType, "text") || strings.Contains(colType, "longtext"):
		return "el-input type=textarea"
	case strings.Contains(colType, "datetime") || strings.Contains(colType, "timestamp"):
		return "el-date-picker"
	case strings.Contains(colType, "json"):
		return "el-input type=textarea"
	case strings.Contains(colType, "decimal"):
		return "el-input-number"
	case strings.Contains(colType, "tinyint") && f.EnumValues != "":
		return "el-select"
	case strings.Contains(colType, "int") || strings.Contains(colType, "bigint"):
		return "el-input-number"
	default:
		return "el-input"
	}
}

// toPascalCase 将蛇形名转为 PascalCase。
func toPascalCase(s string) string {
	parts := strings.Split(s, "_")
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, "")
}

// toCamelCase 将蛇形名转为 camelCase。
func toCamelCase(s string) string {
	pascal := toPascalCase(s)
	if len(pascal) == 0 {
		return pascal
	}
	return strings.ToLower(pascal[:1]) + pascal[1:]
}
