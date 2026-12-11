package gen

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// ReadTableSchemaFromDB 从 MySQL INFORMATION_SCHEMA 读取表结构。
func ReadTableSchemaFromDB(db *gorm.DB, tableName string) (*TableSchema, error) {
	var columns []struct {
		ColumnName    string  `gorm:"column:COLUMN_NAME"`    // 表中的列名。
		ColumnType    string  `gorm:"column:COLUMN_TYPE"`    // 含长度、精度或枚举取值的 MySQL 类型。
		ColumnComment string  `gorm:"column:COLUMN_COMMENT"` // 用于生成字段说明的列注释。
		IsNullable    string  `gorm:"column:IS_NULLABLE"`    // MySQL 可空标记，YES=允许 NULL，NO=不允许。
		ColumnKey     string  `gorm:"column:COLUMN_KEY"`     // MySQL 索引标记，PRI=主键，UNI=唯一索引，MUL=非唯一索引，空串=无标记。
		ColumnDefault *string `gorm:"column:COLUMN_DEFAULT"` // 数据库报告的默认值，未给出时为 nil。
		Extra         string  `gorm:"column:EXTRA"`          // 列附加属性，例如 auto_increment。
	}

	// 查询列信息
	err := db.Raw(`
		SELECT COLUMN_NAME, COLUMN_TYPE, COLUMN_COMMENT, IS_NULLABLE, 
		       COLUMN_KEY, COLUMN_DEFAULT, EXTRA
		FROM INFORMATION_SCHEMA.COLUMNS 
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?
		ORDER BY ORDINAL_POSITION
	`, tableName).Scan(&columns).Error
	if err != nil {
		return nil, fmt.Errorf("query columns: %w", err)
	}

	if len(columns) == 0 {
		return nil, fmt.Errorf("table %s not found or has no columns", tableName)
	}

	// 查询表注释
	var tableComment string
	err = db.Raw(`
		SELECT TABLE_COMMENT 
		FROM INFORMATION_SCHEMA.TABLES 
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?
	`, tableName).Scan(&tableComment).Error
	if err != nil {
		return nil, fmt.Errorf("query table comment: %w", err)
	}

	// 查询索引信息
	indexColumns := make(map[string]bool)
	var indexes []struct {
		ColumnName string `gorm:"column:COLUMN_NAME"` // 普通或唯一索引包含的列名。
	}
	err = db.Raw(`
		SELECT DISTINCT COLUMN_NAME
		FROM INFORMATION_SCHEMA.STATISTICS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?
		AND INDEX_NAME != 'PRIMARY'
	`, tableName).Scan(&indexes).Error
	if err != nil {
		return nil, fmt.Errorf("query indexes: %w", err)
	}
	for _, idx := range indexes {
		indexColumns[idx.ColumnName] = true
	}

	// 构建 schema
	schema := &TableSchema{
		TableName: tableName,
		Module:    tableName,
		Comment:   tableComment,
	}

	for _, col := range columns {
		field := FieldSchema{
			ColumnName:    col.ColumnName,
			Name:          toPascalCase(col.ColumnName),
			ColumnType:    col.ColumnType,
			Comment:       col.ColumnComment,
			IsNullable:    col.IsNullable == "YES",
			IsPrimary:     col.ColumnKey == "PRI",
			AutoIncrement: strings.Contains(col.Extra, "auto_increment"),
			MaxLength:     ExtractMaxLength(col.ColumnType),
			IsIndex:       indexColumns[col.ColumnName],
		}

		if col.ColumnDefault != nil {
			field.DefaultVal = *col.ColumnDefault
		}

		// 提取枚举值
		field.EnumValues = extractEnumValues(col.ColumnType)

		// 映射 Go 类型
		field.GoType = MapMySQLToGo(col.ColumnType, field.EnumValues)

		// 构建 gorm tag
		field.GoTag = buildGormTag(col.ColumnName, col.ColumnType, col.ColumnComment, col.IsNullable == "YES", field.DefaultVal)

		schema.Fields = append(schema.Fields, field)
	}

	return schema, nil
}

// extractEnumValues 从列类型中提取枚举值。
func extractEnumValues(colType string) string {
	ct := strings.ToLower(strings.TrimSpace(colType))
	// MySQL 常用 tinyint(1) 表示布尔值；普通 tinyint 不能假定只有 0/1。
	if strings.HasPrefix(ct, "tinyint(1)") {
		return "0 1"
	}
	return ""
}

// buildGormTag 构建 gorm tag。
func buildGormTag(colName, colType, comment string, isNullable bool, defaultVal string) string {
	parts := []string{
		fmt.Sprintf("column:%s", colName),
		fmt.Sprintf("type:%s", colType),
	}

	if !isNullable {
		parts = append(parts, "not null")
	}

	if defaultVal != "" {
		parts = append(parts, fmt.Sprintf("default:'%s'", defaultVal))
	}

	if comment != "" {
		parts = append(parts, fmt.Sprintf("comment:%s", comment))
	}

	return strings.Join(parts, ";")
}

// existingTableDeleteColumn 检查反向生成依赖的基础字段，并判断是否使用软删除。
func existingTableDeleteColumn(schema *TableSchema) (bool, error) {
	base := make(map[string]FieldSchema, 4)
	primaryCount := 0
	for _, field := range schema.Fields {
		if isBaseColumn(field.ColumnName) {
			base[field.ColumnName] = field
		}
		if field.IsPrimary {
			primaryCount++
		}
	}
	id, hasID := base["id"]
	if !hasID || !id.IsPrimary || !id.AutoIncrement || primaryCount != 1 || !isIntegerColumn(id.ColumnType) {
		return false, fmt.Errorf("table %s requires an auto-increment integer id as its only primary key", schema.TableName)
	}
	for _, name := range []string{"created_at", "updated_at"} {
		field, ok := base[name]
		if !ok || MapMySQLToGo(field.ColumnType, "") != "utils.FormatDate" {
			return false, fmt.Errorf("table %s requires a DATETIME or TIMESTAMP column named %s", schema.TableName, name)
		}
	}
	deletedAt, softDelete := base["deleted_at"]
	if softDelete && (deletedAt.IsNullable || !isIntegerColumn(deletedAt.ColumnType)) {
		return false, fmt.Errorf("table %s requires deleted_at to be a non-null integer with 0 representing an active record", schema.TableName)
	}
	return softDelete, nil
}

// isIntegerColumn 判断源表列是否为可以映射到模型整数的 MySQL 类型。
func isIntegerColumn(columnType string) bool {
	name := strings.FieldsFunc(strings.ToLower(columnType), func(r rune) bool { return r == '(' || r == ' ' })
	if len(name) == 0 {
		return false
	}
	switch name[0] {
	case "tinyint", "smallint", "mediumint", "int", "integer", "bigint":
		return true
	default:
		return false
	}
}
