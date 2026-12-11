package model

import "github.com/wannanbigpig/gin-layout/internal/global"

// MenuApiMap 记录一个菜单节点与一个可授权接口之间的关联。
type MenuApiMap struct {
	BaseModel      // 记录主键、创建及更新时间
	MenuId    uint `json:"menu_id"` // 菜单ID
	ApiId     uint `json:"api_id"`  // 此菜单节点关联的接口 ID
}

// NewMenuApiMap 创建菜单与接口关联模型，并将通用模型方法绑定到该实例。
func NewMenuApiMap() *MenuApiMap {
	return BindModel(&MenuApiMap{})
}

// TableName 获取表名
func (m *MenuApiMap) TableName() string {
	return "menu_api_map"
}

// CreateBatch 批量保存菜单与接口的授权关联。
func (m *MenuApiMap) CreateBatch(mappings []*MenuApiMap) error {
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	return db.Create(&mappings).Error
}

// ApiIdsByMenuId 根据菜单 ID 查询关联的 API ID 列表。
func (m *MenuApiMap) ApiIdsByMenuId(menuId uint) ([]uint, error) {
	db, err := m.GetDB(m)
	if err != nil {
		return nil, err
	}
	var ids []uint
	if err := db.Where("menu_id = ?", menuId).Pluck("api_id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

// MenuIdsByApiIds 根据 API ID 列表查询关联的菜单 ID 列表。
func (m *MenuApiMap) MenuIdsByApiIds(apiIds []uint) ([]uint, error) {
	if len(apiIds) == 0 {
		return nil, nil
	}
	db, err := m.GetDB(m)
	if err != nil {
		return nil, err
	}
	var ids []uint
	if err := db.Where("api_id IN ?", apiIds).Pluck("menu_id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

// ApiPermission 接口权限信息（路由+方法）。
type ApiPermission struct {
	Route  string // 接口路由
	Method string // 接口请求方法
}

// ApiPermissionsByMenuIds 根据菜单 ID 列表查询去重后的接口权限（JOIN api 表）。
func (m *MenuApiMap) ApiPermissionsByMenuIds(menuIds []uint) ([]ApiPermission, error) {
	if len(menuIds) == 0 {
		return nil, nil
	}
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	// 只把仍有效且要求接口授权的路由写入权限集合，同一路由和方法按组合去重。
	var permissions []ApiPermission
	err = db.Table(m.TableName()+" m").
		Select("DISTINCT a.route, a.method").
		Joins("JOIN api a ON a.id = m.api_id").
		Where("m.menu_id IN ? AND a.deleted_at = 0 AND a.is_auth = ? AND a.is_effective = 1", menuIds, global.ApiAuthModeAuth).
		Find(&permissions).Error
	if err != nil {
		return nil, err
	}
	return permissions, nil
}

// MenuApiPermission 按菜单分组的接口权限信息。
type MenuApiPermission struct {
	MenuId uint   // 授予该接口权限的菜单 ID
	Route  string // 接口路由
	Method string // 接口请求方法
}

// MenuApiPermissionsByMenuIds 根据菜单 ID 列表查询按菜单分组的接口权限（JOIN api 表）。
func (m *MenuApiMap) MenuApiPermissionsByMenuIds(menuIds []uint) ([]MenuApiPermission, error) {
	if len(menuIds) == 0 {
		return nil, nil
	}
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	var rows []MenuApiPermission
	err = db.Table(m.TableName()+" m").
		Select("m.menu_id, a.route, a.method").
		Joins("JOIN api a ON a.id = m.api_id").
		Where("m.menu_id IN ? AND a.deleted_at = 0 AND a.is_auth = ? AND a.is_effective = 1", menuIds, global.ApiAuthModeAuth).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}
