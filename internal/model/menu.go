package model

import (
	"fmt"

	"github.com/wannanbigpig/gin-layout/internal/model/modelDict"
)

// Menu 权限路由表
type Menu struct {
	ContainsDeleteBaseModel              // 记录主键、时间戳和软删除标记
	Icon                    string       `json:"icon"`                                             // 图标
	Code                    string       `json:"code"`                                             // 前端权限标识
	Path                    string       `json:"path"`                                             // 前端路由
	FullPath                string       `json:"full_path"`                                        // 完整前端路由
	IsShow                  uint8        `json:"is_show"`                                          // 导航可见性，0=隐藏，1=显示
	IsNewWindow             uint8        `json:"is_new_window"`                                    // 打开方式，0=当前窗口，1=新窗口
	Sort                    uint         `json:"sort"`                                             // 同级菜单的展示顺序，数值越大越靠前
	Type                    uint8        `json:"type"`                                             // 菜单节点类型，1=目录，2=菜单，3=按钮
	Pid                     uint         `json:"pid"`                                              // 父菜单 ID，0=顶级节点
	Level                   uint8        `json:"level"`                                            // 层级
	Pids                    string       `json:"pids"`                                             // 从根到父节点的 ID 路径，以逗号分隔，顶级菜单记为 0
	ChildrenNum             uint         `json:"children_num"`                                     // 直属子节点数量
	Description             string       `json:"description"`                                      // 描述
	IsAuth                  uint8        `json:"is_auth"`                                          // 授权要求，0=登录可见的基础节点，1=需授权节点
	IsExternalLinks         uint8        `json:"is_external_links"`                                // 链接类型，0=站内，1=外链
	Name                    string       `json:"name"`                                             // 路由名称
	ComponentKey            string       `json:"component_key"`                                    // 前端组件标识
	AnimateEnter            string       `json:"animate_enter"`                                    // 进入动画
	AnimateLeave            string       `json:"animate_leave"`                                    // 离开动画
	AnimateDuration         float32      `json:"animate_duration"`                                 // 路由切换动画时长
	ApiList                 []MenuApiMap `json:"api_list" gorm:"foreignkey:menu_id;references:id"` // 该菜单节点绑定的接口权限关系
	Status                  uint8        `json:"status"`                                           // 状态，0=禁用，1=启用
	Redirect                string       `json:"redirect"`                                         // 重定向路由名称
}

const CATALOGUE uint8 = 1 // 菜单目录节点
const MENU uint8 = 2      // 可导航的菜单节点
const BUTTON uint8 = 3    // 按钮权限节点

// MenuType 将菜单节点类型映射为中文名称。
var MenuType modelDict.Dict = map[uint8]string{
	CATALOGUE: "目录",
	MENU:      "菜单",
	BUTTON:    "按钮",
}

// MenuTypeMap 根据菜单类型值返回对应的显示文案。
func (m *Menu) MenuTypeMap() string {
	return MenuType.Map(m.Type)
}

// IsExternalLinksMap 返回菜单是否为外部链接的显示文案。
func (m *Menu) IsExternalLinksMap() string {
	return modelDict.IsMap.Map(m.IsExternalLinks)
}

// IsAuthMap 返回菜单是否需要授权的显示文案。
func (m *Menu) IsAuthMap() string {
	return modelDict.IsMap.Map(m.IsAuth)
}

// IsShowMap 返回菜单显示状态的文案。
func (m *Menu) IsShowMap() string {
	return modelDict.IsMap.Map(m.IsShow)
}

// IsNewWindowMap 返回菜单是否在新窗口打开的显示文案。
func (m *Menu) IsNewWindowMap() string {
	return modelDict.IsMap.Map(m.IsNewWindow)
}

// StatusMap 状态映射
func (m *Menu) StatusMap() string {
	return modelDict.IsMap.Map(m.Status)
}

// GetApiIds 按菜单的接口列表提取接口 ID，未绑定时返回空切片。
func (m *Menu) GetApiIds() []uint {
	// 如果 ApiList 为空，直接返回空切片
	if len(m.ApiList) == 0 {
		return []uint{}
	}

	// 预分配切片容量，避免多次内存分配
	apiIds := make([]uint, 0, len(m.ApiList))
	for _, v := range m.ApiList {
		apiIds = append(apiIds, v.ApiId)
	}
	return apiIds
}

// NewMenu 创建菜单模型，并将通用模型方法绑定到该实例。
func NewMenu() *Menu {
	return BindModel(&Menu{})
}

// TableName 获取表名
func (m *Menu) TableName() string {
	return "menu"
}

// AllIds 查询所有未删除菜单的 ID 列表。
func (m *Menu) AllIds() ([]uint, error) {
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

// EnabledIdsByIds 根据 ID 列表查询启用状态（status=1）且未删除的菜单 ID。
func (m *Menu) EnabledIdsByIds(ids []uint) ([]uint, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	db, err := m.GetDB(m)
	if err != nil {
		return nil, err
	}
	var result []uint
	if err := db.Where("id IN ? AND status = 1 AND deleted_at = 0", ids).Pluck("id", &result).Error; err != nil {
		return nil, err
	}
	return result, nil
}

// ExistsExcludeId 检查指定字段值的记录是否存在（排除指定 ID）。
func (m *Menu) ExistsExcludeId(field string, value string, excludeId uint) (bool, error) {
	if !isAllowedMenuUniqueField(field) {
		return false, fmt.Errorf("unsupported menu unique field: %s", field)
	}
	db, err := m.GetDB()
	if err != nil {
		return false, err
	}
	var exists bool
	if err := db.Model(m).
		Select("1").
		Where(field+" = ? AND id != ? AND deleted_at = 0", value, excludeId).
		Limit(1).
		Scan(&exists).Error; err != nil {
		return false, err
	}
	return exists, nil
}

// isAllowedMenuUniqueField 判断字段能否用于菜单唯一性检查。
func isAllowedMenuUniqueField(field string) bool {
	switch field {
	case "code", "name", "full_path":
		return true
	default:
		return false
	}
}

// MenuTreeNode 菜单树节点，用于展开父级。
type MenuTreeNode struct {
	ID   uint   // 菜单节点 ID
	Pids string // 从根到父节点的 ID 路径，以逗号分隔，顶级菜单记为 0
}

// RolePermissionMenuInfo 描述角色菜单规范化所需的最小信息。
type RolePermissionMenuInfo struct {
	ID     uint   // 菜单节点 ID
	Pids   string // 从根到父节点的 ID 路径，以逗号分隔，顶级菜单记为 0
	Type   uint8  // 菜单节点类型，1=目录，2=菜单，3=按钮
	IsAuth uint8  // 授权要求，0=登录可见的基础节点，1=需授权节点
	Status uint8  // 状态，0=禁用，1=启用
}

// FindPidsByIds 根据 ID 列表查询未删除菜单的 id 和 pids 信息。
func (m *Menu) FindPidsByIds(ids []uint) ([]MenuTreeNode, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	var rows []MenuTreeNode
	if err := db.Table(m.TableName()).Select("id,pids").Where("id IN ? AND deleted_at = 0", ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// AllRolePermissionInfos 查询角色菜单规范化所需的全部菜单信息。
func (m *Menu) AllRolePermissionInfos() ([]RolePermissionMenuInfo, error) {
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	var rows []RolePermissionMenuInfo
	if err := db.Table(m.TableName()).
		Select("id,pids,type,is_auth,status").
		Where("deleted_at = 0").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// FindIdsByCodes 根据代码列表查询未删除菜单的 ID 列表。
func (m *Menu) FindIdsByCodes(codes []string) ([]Menu, error) {
	if len(codes) == 0 {
		return nil, nil
	}
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	var menus []Menu
	if err := db.Select("id", "code").Where("code IN ? AND deleted_at = 0", codes).Find(&menus).Error; err != nil {
		return nil, err
	}
	return menus, nil
}

// FindDescendantsById 查询指定菜单 ID 的所有后代菜单（用于更新子菜单层级）。
func (m *Menu) FindDescendantsById(id uint) ([]Menu, error) {
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	var menus []Menu
	if err := db.Where("FIND_IN_SET(?,pids)", id).Order("level asc, id asc").Find(&menus).Error; err != nil {
		return nil, err
	}
	return menus, nil
}

// UpdateById 根据 ID 更新菜单字段。
func (m *Menu) UpdateById(id uint, data map[string]any) error {
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	return db.Model(m).Where("id = ?", id).Updates(data).Error
}
