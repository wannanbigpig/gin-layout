package model

import "gorm.io/gorm"

// ownerBinder 由嵌入 BaseModel 的模型实现，供构造函数绑定实际读写对象。
type ownerBinder interface {
	// bindOwner 将嵌入的通用模型关联到具体业务模型实例。
	bindOwner(any)
}

// SetDB 为当前模型绑定事务或指定数据库连接。
func (m *BaseModel) SetDB(tx *gorm.DB) *BaseModel {
	m.dbInstance = tx
	return m
}

// bindOwner 将通用模型绑定到实际业务模型，供通用读写方法访问。
func (m *BaseModel) bindOwner(owner any) {
	m.owner = owner
}

// BindModel 为嵌入 BaseModel 的模型绑定自身实例，供通用方法回写使用。
func BindModel[T any](m T) T {
	if binder, ok := any(m).(ownerBinder); ok {
		binder.bindOwner(m)
	}
	return m
}

// self 返回通用模型绑定的业务实例，未绑定时返回错误。
func (m *BaseModel) self() (any, error) {
	if m.owner == nil {
		return nil, ErrModelPtrNotImplemented
	}
	return m.owner, nil
}

// GetDB 返回当前模型可用的数据库实例，传入 model 时会附带 Model 上下文。
func (m *BaseModel) GetDB(model ...any) (*gorm.DB, error) {
	// 优先复用 SetDB 绑定的事务，使后续模型操作参与调用方的提交或回滚。
	if m.dbInstance != nil {
		if len(model) > 0 {
			if err := validateModelArg(model[0]); err != nil {
				return nil, err
			}
			return m.dbInstance.Model(model[0]), nil
		}
		return m.dbInstance, nil
	}
	return GetDB(model...)
}
