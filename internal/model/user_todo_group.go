package model

// UserTodoGroup 是用户私有的待办分组。
type UserTodoGroup struct {
	BaseModel        // 记录主键、创建及更新时间
	UserID    uint   `json:"user_id" gorm:"column:user_id;not null"`            // 所属用户ID
	Name      string `json:"name" gorm:"column:name;type:varchar(40);not null"` // 分组名称
}

// NewUserTodoGroup 创建用户待办分组模型，并将通用模型方法绑定到该实例。
func NewUserTodoGroup() *UserTodoGroup {
	return BindModel(&UserTodoGroup{})
}

// TableName 指定用户待办分组对应的数据库表名。
func (m *UserTodoGroup) TableName() string {
	return "user_todo_groups"
}
