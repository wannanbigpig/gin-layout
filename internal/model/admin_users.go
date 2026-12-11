package model

import (
	"fmt"

	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model/modelDict"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// 管理员状态常量
const (
	AdminUserStatusEnabled  uint8 = 1 // 启用
	AdminUserStatusDisabled uint8 = 0 // 禁用（数据库定义：1启用 0禁用）
)

// 管理员状态字典
var AdminUserStatusDict modelDict.Dict = map[uint8]string{
	AdminUserStatusEnabled:  "启用",
	AdminUserStatusDisabled: "禁用",
}

// adminUserUniqueFieldAllowList 限制管理员唯一性查询中可直接组成 SQL 条件的列名。
var adminUserUniqueFieldAllowList = map[string]struct{}{
	"username":          {},
	"full_phone_number": {},
	"email":             {},
}

// AdminUser 保存后台管理员账号、登录状态及其直接关联的部门和角色。
type AdminUser struct {
	ContainsDeleteBaseModel                    // 记录主键、时间戳和软删除标记
	IsSuperAdmin            uint8              `json:"is_super_admin"`                                                                                                             // 超级管理员标志，0=普通管理员，1=超级管理员
	Nickname                string             `json:"nickname"`                                                                                                                   // 用户昵称
	Username                string             `json:"username"`                                                                                                                   // 用户名
	Password                string             `json:"password"`                                                                                                                   // 管理员登录密码哈希
	PhoneNumber             string             `json:"phone_number"`                                                                                                               // 手机号
	FullPhoneNumber         string             `json:"full_phone_number"`                                                                                                          // 完整手机号
	CountryCode             string             `json:"country_code"`                                                                                                               // 国际区号
	Email                   string             `json:"email"`                                                                                                                      // 邮箱
	Avatar                  string             `json:"avatar"`                                                                                                                     // 头像
	Status                  uint8              `json:"status"`                                                                                                                     // 状态，0=禁用，1=启用
	LastLogin               utils.FormatDate   `json:"last_login"`                                                                                                                 // 最后登录时间
	LastIp                  string             `json:"last_ip"`                                                                                                                    // 最后登录IP
	Department              []Department       `json:"department" gorm:"many2many:admin_user_department_map;foreignKey:ID;joinForeignKey:Uid;References:ID;joinReferences:DeptId"` // 管理员直接加入的部门
	RoleList                []AdminUserRoleMap `json:"role_list" gorm:"foreignKey:uid;references:id"`                                                                              // 管理员直接绑定的角色关系
}

// NewAdminUsers 创建管理员账号模型，并将通用模型方法绑定到该实例。
func NewAdminUsers() *AdminUser {
	return BindModel(&AdminUser{})
}

// TableName 获取表名
func (m *AdminUser) TableName() string {
	return "admin_user"
}

// GetUserInfo 根据名称获取用户信息
func (m *AdminUser) GetUserInfo(username string) error {
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	if err := db.Where("username", username).First(m).Error; err != nil {
		return err
	}
	return nil
}

// IsSuperAdminMap 是否为超级管理员映射
func (m *AdminUser) IsSuperAdminMap() string {
	return modelDict.IsMap.Map(m.IsSuperAdmin)
}

// StatusMap 状态映射
func (m *AdminUser) StatusMap() string {
	return AdminUserStatusDict.Map(m.Status)
}

// SyncUserRow 权限同步时需要的用户简要信息。
type SyncUserRow struct {
	ID           uint  // 参与权限同步的管理员 ID
	Status       uint8 // 状态，0=禁用，1=启用
	IsSuperAdmin uint8 // 超级管理员标志，0=普通管理员，1=超级管理员
}

// SyncUserRows 根据用户 ID 列表查询未删除用户的同步信息（id, status, is_super_admin）。
func (m *AdminUser) SyncUserRows(userIDs []uint) ([]SyncUserRow, error) {
	if len(userIDs) == 0 {
		return nil, nil
	}
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	var rows []SyncUserRow
	if err := db.Model(m).
		Select("id,status,is_super_admin").
		Where("id IN ? AND deleted_at = 0", userIDs).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// AllIds 查询所有未删除用户的 ID 列表。
func (m *AdminUser) AllIds() ([]uint, error) {
	db, err := m.GetDB(m)
	if err != nil {
		return nil, err
	}
	var ids []uint
	if err := db.Where("deleted_at = 0").Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

// ExistsExcludeId 检查指定字段值是否被其他未删除的账号占用。
func (m *AdminUser) ExistsExcludeId(field string, value string, excludeId uint) (bool, error) {
	if _, ok := adminUserUniqueFieldAllowList[field]; !ok {
		return false, fmt.Errorf("field is not allowed for unique check: %s", field)
	}

	db, err := m.GetDB()
	if err != nil {
		return false, err
	}
	var exists bool
	if err := db.Model(m).
		Select("1").
		Where(clause.Eq{Column: clause.Column{Name: field}, Value: value}).
		Where("id != ? AND deleted_at = 0", excludeId).
		Limit(1).
		Scan(&exists).Error; err != nil {
		return false, err
	}
	return exists, nil
}

// GetByIdWithPreload 根据 ID 获取用户并预加载指定关联。
func (m *AdminUser) GetByIdWithPreload(id uint, relations ...string) error {
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	for _, relation := range relations {
		db = db.Preload(relation)
	}
	return db.First(m, id).Error
}
