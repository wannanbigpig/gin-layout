package model

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model/modelDict"
)

// Api 权限路由表
type Api struct {
	ContainsDeleteBaseModel        // 记录主键、时间戳和软删除标记
	Code                    string `json:"code"`         // 权限唯一code
	GroupCode               string `json:"group_code"`   // 分组code
	Name                    string `json:"name"`         // 权限名称
	NameI18n                string `json:"-"`            // 内置权限名称多语言快照
	Description             string `json:"description"`  // 描述
	DescriptionI18n         string `json:"-"`            // 内置权限描述多语言快照
	Method                  string `json:"method"`       // 声明的 HTTP 方法，ANY 表示多种方法共用此接口权限
	Route                   string `json:"route"`        // 接口路由
	Func                    string `json:"func"`         // 接口方法
	FuncPath                string `json:"func_path"`    // 接口方法路径
	IsAuth                  uint8  `json:"is_auth"`      // 路由凭证策略的兼容值，0=不校验访问令牌（可另需刷新 Cookie 或 WebSocket 票据），1=访问令牌，2=访问令牌及接口授权
	IsEffective             uint8  `json:"is_effective"` // 接口有效标志，0=无效，1=有效
	Sort                    int    `json:"sort"`         // 接口权限列表默认按权重降序展示，数值越大越靠前
}

// NewApi 创建接口权限模型，并将通用模型方法绑定到该实例。
func NewApi() *Api {
	return BindModel(&Api{})
}

// apiRegisterConflictUpdateColumns 列出路由同步时允许覆盖的元数据，保留既有记录的排序。
var apiRegisterConflictUpdateColumns = []string{"name", "name_i18n", "description", "description_i18n", "method", "route", "func", "group_code", "func_path", "is_auth", "is_effective", "updated_at"}

// TableName 获取表名
func (m *Api) TableName() string {
	return "api"
}

// InitRegisters 按编码更新路由元数据，并在同一事务内停用本轮未同步的接口。
func (m *Api) InitRegisters(data []map[string]any, date string) error {
	self, err := m.self()
	if err != nil {
		return err
	}
	db, err := m.GetDB(self)
	if err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "code"}},
			DoUpdates: clause.AssignmentColumns(apiRegisterConflictUpdateColumns),
		}).Create(data).Error
		if err != nil {
			return err
		}
		// 同一秒内可能从具体方法切换为 ANY，只有本轮清单内的编码仍有效。
		codes := make([]any, len(data))
		for i, row := range data {
			codes[i] = row["code"]
		}
		return tx.Model(self).Where("is_effective = 1 AND code NOT IN ?", codes).
			Updates(map[string]any{"is_effective": 0, "updated_at": date}).Error
	})
}

// IsAuthMap 接口鉴权模式映射
func (m *Api) IsAuthMap() string {
	return global.ApiAuthMode(m.IsAuth).Label()
}

// IsEffectiveMap 是否有效映射
func (m *Api) IsEffectiveMap() string {
	return modelDict.IsMap.Map(m.IsEffective)
}

// FindIdsByRouteAndMethod 根据路由和方法列表查询未删除接口的 ID 列表。
func (m *Api) FindIdsByRouteAndMethod(routes []string, methods []string) ([]Api, error) {
	if len(routes) == 0 || len(methods) == 0 {
		return nil, nil
	}
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	var apis []Api
	if err := db.Select("id", "route", "method").Where("route IN ? AND method IN ? AND deleted_at = 0", routes, methods).Find(&apis).Error; err != nil {
		return nil, err
	}
	return apis, nil
}

// FindByIds 根据 ID 列表查询未删除的接口。
func (m *Api) FindByIds(ids []uint) ([]Api, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	var apis []Api
	if err := db.Where("id IN ?", ids).Find(&apis).Error; err != nil {
		return nil, err
	}
	return apis, nil
}
