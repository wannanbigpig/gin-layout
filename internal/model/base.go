package model

import (
	"errors"
	"fmt"
	"reflect"

	"gorm.io/gorm"
	"gorm.io/plugin/soft_delete"

	"github.com/wannanbigpig/gin-layout/data"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// BaseModel 提供模型通用字段与基础 CRUD 能力。
type BaseModel struct {
	dbInstance *gorm.DB         // 当前模型绑定的连接或事务，未绑定时使用全局连接
	owner      any              // 嵌入 BaseModel 的具体模型实例，通用读写使用它确定表和回写目标
	ID         uint             `gorm:"column:id;type:int(11) unsigned AUTO_INCREMENT;not null;primarykey" json:"id"` // 记录主键
	CreatedAt  utils.FormatDate `gorm:"column:created_at;type:datetime;<-:create" json:"created_at"`                  // 记录创建时间
	UpdatedAt  utils.FormatDate `gorm:"column:updated_at;type:datetime" json:"updated_at"`                            // 最近更新时间
}

// ErrDBUninitialized 表示数据库连接尚未初始化。
var ErrDBUninitialized = errors.New("database connection is not initialized")

// ErrModelPtrNotImplemented 表示模型尚未完成 owner 绑定。
var ErrModelPtrNotImplemented = errors.New("model owner binding is not initialized")

// ErrInvalidModelArg 表示传入 GetDB 的模型参数无效（如 typed nil 指针）。
var ErrInvalidModelArg = errors.New("invalid model argument")

// ContainsDeleteBaseModel 在 BaseModel 基础上增加软删除字段。
type ContainsDeleteBaseModel struct {
	BaseModel                       // 记录主键、创建及更新时间
	DeletedAt soft_delete.DeletedAt `gorm:"column:deleted_at;type:int(11) unsigned;not null;default:0;index;" json:"-"` // 软删除时间的 Unix 秒时间戳，0=未删除
}

// GetDB 返回全局数据库实例，传入 model 时会附带 Model 上下文。
func GetDB(model ...any) (*gorm.DB, error) {
	if len(model) > 0 {
		if err := validateModelArg(model[0]); err != nil {
			return nil, err
		}
	}

	db := data.MysqlDB()
	if db == nil {
		if initErr := data.MysqlInitError(); initErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrDBUninitialized, initErr)
		}
		return nil, ErrDBUninitialized
	}
	if len(model) > 0 && model[0] != nil {
		return db.Model(model[0]), nil
	}
	return db, nil
}

// validateModelArg 校验通用模型参数，允许传入 nil，但拒绝装入接口的带类型 nil 值。
func validateModelArg(model any) error {
	if model == nil {
		return nil
	}
	value := reflect.ValueOf(model)
	switch value.Kind() {
	case reflect.Ptr, reflect.Map, reflect.Slice, reflect.Interface, reflect.Func, reflect.Chan:
		if value.IsNil() {
			return ErrInvalidModelArg
		}
	}
	return nil
}
