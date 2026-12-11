package resources

import (
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// MenuBaseResources 表示菜单响应的公共字段。
type MenuBaseResources struct {
	ID              uint             `json:"id"`                    // 菜单 ID
	Icon            string           `json:"icon"`                  // 图标
	Title           string           `json:"title,omitempty"`       // 当前请求语言标题
	Name            string           `json:"name"`                  // 路由名称
	Code            string           `json:"code"`                  // 前端权限标识
	Path            string           `json:"path"`                  // 前端路由地址
	IsExternalLinks uint8            `json:"is_external_links"`     // 链接类型，0=站内路由，1=外链
	IsAuth          uint8            `json:"is_auth"`               // 菜单授权，0=登录可见，1=需角色授权
	Status          uint8            `json:"status"`                // 状态，0=禁用，1=启用
	StatusName      string           `json:"status_name,omitempty"` // 状态名称
	IsShow          uint8            `json:"is_show"`               // 菜单显示，0=隐藏，1=显示
	IsNewWindow     uint8            `json:"is_new_window"`         // 打开方式，0=当前窗口，1=新窗口
	Sort            uint             `json:"sort"`                  // 同级菜单的展示顺序，数值越大越靠前
	Type            uint8            `json:"type"`                  // 节点类型，1=目录，2=菜单，3=按钮
	TypeName        string           `json:"type_name,omitempty"`   // 菜单节点类型的显示名称
	Pid             uint             `json:"pid"`                   // 上级菜单id
	ChildrenNum     uint             `json:"children_num"`          // 子集数量
	Description     string           `json:"description"`           // 描述
	ComponentKey    string           `json:"component_key"`         // 前端组件标识
	Redirect        string           `json:"redirect"`              // 重定向地址
	FullPath        string           `json:"full_path"`             // 菜单的完整路径
	CreatedAt       utils.FormatDate `json:"created_at"`            // 记录创建时间
	UpdatedAt       utils.FormatDate `json:"updated_at"`            // 记录最近更新时间
}

// MenuResources 表示菜单详情响应。
type MenuResources struct {
	MenuBaseResources                     // 菜单的路由、展示及授权属性
	TitleI18n           map[string]string `json:"title_i18n,omitempty"`             // 多语言标题（仅详情返回）
	IsExternalLinksName string            `json:"is_external_links_name,omitempty"` // 外部链接标记的展示文案
	IsAuthName          string            `json:"is_auth_name,omitempty"`           // 权限标记的展示文案
	IsShowName          string            `json:"is_show_name,omitempty"`           // 显示状态的展示文案
	ISNewWindowName     string            `json:"is_new_window_name,omitempty"`     // 新窗口打开标记的展示文案
	Level               uint8             `json:"level"`                            // 层级
	AnimateEnter        string            `json:"animate_enter"`                    // 进入动画
	AnimateLeave        string            `json:"animate_leave"`                    // 离开动画
	AnimateDuration     float32           `json:"animate_duration"`                 // 动画时长
	Children            []*MenuResources  `json:"children,omitempty"`               // 当前节点的直接子菜单
	ApiList             []uint            `json:"api_list"`                         // 按菜单节点绑定的接口 ID 列表
}

// MenuTransformer 负责菜单详情资源转换。
type MenuTransformer struct {
	BaseResources[*model.Menu, *MenuResources] // 提供单条记录转换和分页集合转换
}

// NewMenuTransformer 创建菜单资源转换器。
func NewMenuTransformer() MenuTransformer {
	return MenuTransformer{
		BaseResources: BaseResources[*model.Menu, *MenuResources]{
			NewResource: func() *MenuResources {
				return &MenuResources{}
			},
		},
	}
}

// ToStruct 将菜单模型转换为详情响应。
func (m MenuTransformer) ToStruct(data *model.Menu) *MenuResources {
	return m.ToStructWithTitles(data, "", nil)
}

// ToStructWithTitles 将菜单模型转换为详情响应，并显式注入标题信息。
func (m MenuTransformer) ToStructWithTitles(data *model.Menu, title string, titleI18n map[string]string) *MenuResources {
	return buildMenuResource(data, title, titleI18n)
}

// ToCollection 将菜单模型集合转换为分页响应。
func (m MenuTransformer) ToCollection(page, perPage int, total int64, data []*model.Menu) *Collection {
	return m.ToCollectionWithTitles(page, perPage, total, data, nil)
}

// ToCollectionWithTitles 将菜单模型集合转换为分页响应，并显式注入标题信息。
func (m MenuTransformer) ToCollectionWithTitles(page, perPage int, total int64, data []*model.Menu, titleByMenuID map[uint]string) *Collection {
	response := make([]any, 0, len(data))
	for _, v := range data {
		response = append(response, buildListMenuResource(v, resolveTitleByMenuID(v.ID, titleByMenuID)))
	}
	return NewCollection().SetPaginate(page, perPage, total).ToCollection(response)
}

// buildMenuBaseResources 提取菜单响应的公共字段。
func buildMenuBaseResources(v *model.Menu, title string) MenuBaseResources {
	return MenuBaseResources{
		ID:              v.ID,
		Icon:            v.Icon,
		Title:           title,
		Name:            v.Name,
		ComponentKey:    v.ComponentKey,
		Code:            v.Code,
		Path:            v.Path,
		FullPath:        v.FullPath,
		Redirect:        v.Redirect,
		IsExternalLinks: v.IsExternalLinks,
		IsAuth:          v.IsAuth,
		Status:          v.Status,
		StatusName:      v.StatusMap(),
		IsShow:          v.IsShow,
		IsNewWindow:     v.IsNewWindow,
		Sort:            v.Sort,
		Type:            v.Type,
		TypeName:        v.MenuTypeMap(),
		Pid:             v.Pid,
		Description:     v.Description,
		ChildrenNum:     v.ChildrenNum,
		CreatedAt:       v.CreatedAt,
		UpdatedAt:       v.UpdatedAt,
	}
}

// buildMenuResource 构建菜单详情响应。
func buildMenuResource(v *model.Menu, title string, titleI18n map[string]string) *MenuResources {
	base := buildMenuBaseResources(v, title)
	return &MenuResources{
		MenuBaseResources:   base,
		TitleI18n:           titleI18n,
		IsExternalLinksName: v.IsExternalLinksMap(),
		IsAuthName:          v.IsAuthMap(),
		IsShowName:          v.IsShowMap(),
		ISNewWindowName:     v.IsNewWindowMap(),
		Level:               v.Level,
		AnimateEnter:        v.AnimateEnter,
		AnimateLeave:        v.AnimateLeave,
		AnimateDuration:     v.AnimateDuration,
		ApiList:             v.GetApiIds(),
	}
}

// MenuCollectionResources 表示菜单树节点响应。
type MenuCollectionResources struct {
	MenuBaseResources                            // 菜单的路由、展示及授权属性
	AnimateEnter      string                     `json:"animate_enter,omitempty"`    // 路由进入动画类名，空值使用管理端默认动画
	AnimateLeave      string                     `json:"animate_leave,omitempty"`    // 路由退出动画类名，空值使用管理端默认动画
	AnimateDuration   float32                    `json:"animate_duration,omitempty"` // 路由动画时长，单位秒，0 使用管理端默认时长
	Children          []*MenuCollectionResources `json:"children,omitempty"`         // 当前节点的直接子菜单
}

// SetChildren 设置菜单树节点的子节点。
func (r *MenuCollectionResources) SetChildren(children []*MenuCollectionResources) {
	r.Children = children
}

// GetID 返回当前菜单节点 ID。
func (r *MenuCollectionResources) GetID() uint {
	return r.ID
}

// GetPID 返回当前菜单节点父级 ID。
func (r *MenuCollectionResources) GetPID() uint {
	return r.Pid
}

// SetCustomFields 填充菜单树节点的扩展字段。
func (r *MenuCollectionResources) SetCustomFields(data *model.Menu) {
	if data == nil {
		return
	}
	r.TypeName = data.MenuTypeMap()
}

// buildListMenuResource 构建菜单树节点响应。
func buildListMenuResource(v *model.Menu, title string) *MenuCollectionResources {
	base := buildMenuBaseResources(v, title)
	return &MenuCollectionResources{
		MenuBaseResources: base,
		Children:          []*MenuCollectionResources{},
	}
}

// BuildMenuTree 构建菜单树，并显式注入本地化标题。
func BuildMenuTree(data []*model.Menu, rootID uint, titleByMenuID map[uint]string) []*MenuCollectionResources {
	if len(data) == 0 {
		return []*MenuCollectionResources{}
	}

	present := make(map[uint]struct{}, len(data))
	for _, item := range data {
		if item != nil {
			present[item.ID] = struct{}{}
		}
	}

	parentMap := make(map[uint][]*model.Menu)
	for _, item := range data {
		if item == nil {
			continue
		}
		pid := item.Pid
		// 父节点不在结果集中（如父级被状态筛选过滤掉）时上提为根，
		// 避免「父禁用、子启用」的菜单因父链断裂而从树中消失。
		if pid != rootID {
			if _, ok := present[pid]; !ok {
				pid = rootID
			}
		}
		parentMap[pid] = append(parentMap[pid], item)
	}

	var build func(parentID uint) []*MenuCollectionResources
	build = func(parentID uint) []*MenuCollectionResources {
		children := parentMap[parentID]
		tree := make([]*MenuCollectionResources, 0, len(children))
		for _, menu := range children {
			node := buildListMenuResource(menu, resolveTitleByMenuID(menu.ID, titleByMenuID))
			node.TypeName = menu.MenuTypeMap()
			node.AnimateEnter = menu.AnimateEnter
			node.AnimateLeave = menu.AnimateLeave
			node.AnimateDuration = menu.AnimateDuration
			node.Children = build(menu.ID)
			tree = append(tree, node)
		}
		return tree
	}

	return build(rootID)
}

// resolveTitleByMenuID 在已解析的标题映射中读取指定菜单的展示名称。
func resolveTitleByMenuID(menuID uint, titleByMenuID map[uint]string) string {
	if len(titleByMenuID) == 0 {
		return ""
	}
	return titleByMenuID[menuID]
}
