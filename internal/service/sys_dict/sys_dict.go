package sys_dict

import (
	"errors"
	"strconv"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// SysDictService 系统字典服务。
type SysDictService struct {
	service.Base // 当前请求上下文及操作管理员身份
}

// NewSysDictService 创建字典类型及字典项管理服务。
func NewSysDictService() *SysDictService {
	return &SysDictService{}
}

// TypeList 按筛选条件分页读取字典类型，并按请求语言填充名称。
func (s *SysDictService) TypeList(params *form.SysDictTypeList, locale string) (*resources.Collection, error) {
	query := query_builder.New().
		AddLike("type_code", params.TypeCode).
		AddEq("status", params.Status)
	if keyword := strings.TrimSpace(params.TypeName); keyword != "" {
		query.AddCondition("id IN (SELECT dict_type_id FROM sys_dict_type_i18n WHERE type_name like ?)", "%"+keyword+"%")
	}
	condition, args := query.Build()
	total, collection, err := model.ListPageE(model.NewSysDictType(), params.Page, params.PerPage, condition, args, model.ListOptionalParams{
		OrderBy: query_builder.ResolveListOrder(params.SortBy, params.SortOrder, "sort desc, id desc", "id", "type_code", "sort", "updated_at"),
	})
	if err != nil {
		return nil, err
	}
	s.fillLocalizedTypeNames(collection, locale)
	return resources.NewSysDictTypeTransformer().ToCollection(params.Page, params.PerPage, total, collection), nil
}

// TypeDetail 读取字典类型详情及其多语言名称。
func (s *SysDictService) TypeDetail(id uint, locale string) (any, error) {
	dictType := model.NewSysDictType()
	if err := dictType.GetById(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, err
	}
	if dictType.ID == 0 {
		return nil, e.NewBusinessError(e.NotFound)
	}
	translations, err := model.NewSysDictTypeI18n().LocaleNameMapByTypeID(dictType.ID)
	if err != nil {
		return nil, err
	}
	dictType.TypeNameI18n = translations
	dictType.TypeName = service.ResolveLocaleText(translations, locale)
	return resources.NewSysDictTypeTransformer().ToStruct(dictType), nil
}

// CreateType 新建字典类型及其多语言名称。
func (s *SysDictService) CreateType(params *form.CreateSysDictType) error {
	_, err := s.CreateTypeWithAuditDiff(params)
	return err
}

// UpdateType 更新字典类型属性及本次提交的多语言名称。
func (s *SysDictService) UpdateType(params *form.UpdateSysDictType) error {
	_, err := s.UpdateTypeWithAuditDiff(params)
	return err
}

// DeleteType 删除未受保护且没有字典项的字典类型。
func (s *SysDictService) DeleteType(id uint) error {
	_, err := s.DeleteTypeWithAuditDiff(id)
	return err
}

// ItemList 分页查询字典项，并按请求语言填充展示标签。
func (s *SysDictService) ItemList(params *form.SysDictItemList, locale string) (*resources.Collection, error) {
	query := query_builder.New().
		AddEq("type_code", params.TypeCode).
		AddEq("status", params.Status)
	if params.Value != "" {
		// 文本保留包含匹配。数字列只接受完整编号，避免把自定义编码 001 误认作数字 1。
		if code, err := strconv.ParseUint(params.Value, 10, 8); err == nil && strconv.FormatUint(code, 10) == params.Value {
			query.AddCondition("(value LIKE ? OR number_value = ?)", "%"+params.Value+"%", code)
		} else {
			query.AddLike("value", params.Value)
		}
	}
	if keyword := strings.TrimSpace(params.Label); keyword != "" {
		query.AddCondition("id IN (SELECT dict_item_id FROM sys_dict_item_i18n WHERE label like ?)", "%"+keyword+"%")
	}
	condition, args := query.Build()
	order := query_builder.ResolveListOrder(params.SortBy, params.SortOrder, "sort desc, id asc", "id", "sort", "updated_at")
	if direction := query_builder.SortDirection(params.SortOrder); params.SortBy == "value" && direction != "" {
		// 同类型只有一列有值，分别按数字或文本本身排序。
		order = "number_value " + direction + ", value " + direction + ", id DESC"
	}
	total, collection, err := model.ListPageE(model.NewSysDictItem(), params.Page, params.PerPage, condition, args, model.ListOptionalParams{
		OrderBy: order,
	})
	if err != nil {
		return nil, err
	}
	s.fillLocalizedItemLabels(collection, locale)
	return resources.NewSysDictItemTransformer().ToCollection(params.Page, params.PerPage, total, collection), nil
}

// CreateItem 创建字典项及其多语言标签。
func (s *SysDictService) CreateItem(params *form.CreateSysDictItem) error {
	_, err := s.CreateItemWithAuditDiff(params)
	return err
}

// UpdateItem 更新字典项及本次提交的多语言标签。
func (s *SysDictService) UpdateItem(params *form.UpdateSysDictItem) error {
	_, err := s.UpdateItemWithAuditDiff(params)
	return err
}

// DeleteItem 删除允许编辑的字典项及关联翻译。
func (s *SysDictService) DeleteItem(id uint) error {
	_, err := s.DeleteItemWithAuditDiff(id)
	return err
}

// Options 按启用的字典类型返回本地化的可选项列表。
func (s *SysDictService) Options(typeCode string, locale string) ([]resources.SysDictOptionResources, error) {
	typeCode = strings.TrimSpace(typeCode)
	if typeCode == "" {
		return nil, e.NewBusinessError(e.InvalidParameter)
	}
	if err := s.ensureEnabledType(typeCode); err != nil {
		return nil, err
	}
	items, err := model.NewSysDictItem().EnabledItemsByTypeCode(typeCode)
	if err != nil {
		return nil, err
	}
	s.fillLocalizedItemLabelsFromSlice(items, locale)
	return resources.ToSysDictOptions(items)
}

// applyTypeMutation 校验并持久化字典类型及其多语言名称变更。
func (s *SysDictService) applyTypeMutation(id uint, typeCode string, params *form.SysDictTypePayload) error {
	if params == nil {
		return e.NewBusinessError(e.InvalidParameter)
	}
	typeCode = strings.TrimSpace(typeCode)
	params.TypeNameI18n = service.NormalizeLocaleTextMap(params.TypeNameI18n)
	params.Remark = strings.TrimSpace(params.Remark)
	if id == 0 && typeCode == "" {
		return e.NewBusinessError(e.InvalidParameter)
	}
	if len(params.TypeNameI18n) == 0 {
		return e.NewBusinessError(e.InvalidParameter)
	}

	dictType := model.NewSysDictType()
	if id > 0 {
		if err := dictType.GetById(id); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return e.NewBusinessError(e.NotFound)
			}
			return err
		}
		if dictType.ID == 0 {
			return e.NewBusinessError(e.NotFound)
		}
		typeCode = dictType.TypeCode
	}
	if id == 0 {
		if exists, err := model.NewSysDictType().ExistsByTypeCodeExcludeID(typeCode, 0); err != nil {
			return err
		} else if exists {
			return e.NewBusinessError(e.InvalidParameter)
		}
	}

	if id == 0 {
		dictType.TypeCode = typeCode
	}
	dictType.Status = valueOrDefault(params.Status, defaultStatus(dictType.Status, id))
	dictType.Sort = params.Sort
	dictType.Remark = params.Remark
	db, err := dictType.GetDB()
	if err != nil {
		return err
	}
	return access.RunInTransaction(db, func(tx *gorm.DB) error {
		if id == 0 {
			if err := service.CreateWithExplicitFields(tx, dictType, map[string]any{"status": dictType.Status}); err != nil {
				return err
			}
		} else {
			// 先等同一行的其他写入结束，再由 GORM 生成本次写入的更新时间。
			if err := lockDictTypeMutationRow(tx, id); err != nil {
				return err
			}
			// 只更新仍活动的记录。Save 的更新未命中时会转为插入，可能覆盖已经软删除的记录。
			query := tx.Model(dictType).Where("id = ?", id).Select("*")
			if params.Status == nil {
				// 未提交启停状态时保留数据库当前值，避免覆盖等锁前另一请求的变更。
				query = query.Omit("status")
			}
			result := query.Updates(dictType)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				// 同一秒内重复提交相同的值也可能没有改动，此时仍允许更新译文。
				var current model.SysDictType
				if err := tx.Select("id").First(&current, id).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return e.NewBusinessError(e.NotFound)
					}
					return err
				}
			}
		}
		return model.NewSysDictTypeI18n().UpsertTypeNames(dictType.ID, params.TypeNameI18n, tx)
	})
}

// lockDictTypeMutationRow 按已知主键取得字典类型的写锁，不修改字段或建立读取快照。
func lockDictTypeMutationRow(tx *gorm.DB, id uint) error {
	return tx.Exec("UPDATE sys_dict_type SET id = id WHERE id = ?", id).Error
}

// applyItemMutation 校验并持久化字典项及其多语言标签变更。
func (s *SysDictService) applyItemMutation(id uint, params *form.SysDictItemPayload) (*model.SysDictItem, error) {
	typeCode := strings.TrimSpace(params.TypeCode)
	labels := service.NormalizeLocaleTextMap(params.LabelI18n)
	if typeCode == "" || len(labels) == 0 {
		return nil, e.NewBusinessError(e.InvalidParameter)
	}

	item := model.NewSysDictItem()
	db, err := item.GetDB()
	if err != nil {
		return nil, err
	}
	err = runDictItemMutation(db, id, typeCode, func(tx *gorm.DB, parent *model.SysDictType, sourceCode string) error {
		item.SetDB(tx)
		// 使用数据库中父类型的规范编码，使大小写等价的请求遵循相同的存储和校验规则。
		_, _, numeric := model.NumericDictRange(parent.TypeCode)
		text, number := params.Value.Columns(numeric)
		next := model.SysDictItem{TypeCode: parent.TypeCode, TextValue: text, NumberValue: number}
		value := next.ActualValue()
		if value == nil {
			return e.NewBusinessError(e.InvalidParameter)
		}
		if id > 0 {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(item, id).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return e.NewBusinessError(e.NotFound)
				}
				return err
			}
			if item.TypeCode != sourceCode {
				return errDictItemScopeChanged
			}
			if item.IsProtected() && (item.TypeCode != parent.TypeCode || item.ActualValue() != value) {
				return e.NewBusinessError(e.InvalidParameter)
			}
		}
		item.TypeCode, item.TextValue, item.NumberValue = parent.TypeCode, text, number
		if exists, err := item.ExistsByValueExcludeID(id); err != nil {
			return err
		} else if exists {
			return e.NewBusinessError(e.InvalidParameter)
		}
		item.Color = strings.TrimSpace(params.Color)
		item.TagType = strings.TrimSpace(params.TagType)
		item.IsDefault = valueOrDefault(params.IsDefault, item.IsDefault)
		item.Status = valueOrDefault(params.Status, defaultStatus(item.Status, id))
		item.Sort = params.Sort
		item.Remark = strings.TrimSpace(params.Remark)
		if item.IsDefault == 1 {
			if err := resetDictItemDefaults(tx, item.TypeCode, item.ID); err != nil {
				return err
			}
		}
		if id == 0 {
			if err := service.CreateWithExplicitFields(tx, item, map[string]any{"status": item.Status}); err != nil {
				return err
			}
		} else if err := item.Save(); err != nil {
			return err
		}
		return model.NewSysDictItemI18n().UpsertLabels(item.ID, labels, tx)
	})
	return item, err
}

// ensureEnabledType 校验指定编码的字典类型存在且已启用。
func (s *SysDictService) ensureEnabledType(typeCode string) error {
	dictType := model.NewSysDictType()
	if err := dictType.FindByTypeCode(typeCode); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return e.NewBusinessError(e.NotFound)
		}
		return err
	}
	if dictType.Status != 1 {
		return e.NewBusinessError(e.NotFound)
	}
	return nil
}

// fillLocalizedTypeNames 批量加载指定语言的类型名称，填入字典类型列表。
func (s *SysDictService) fillLocalizedTypeNames(items []*model.SysDictType, locale string) {
	ids := make([]uint, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		ids = append(ids, item.ID)
	}
	if len(ids) == 0 {
		return
	}
	nameMap, err := model.NewSysDictTypeI18n().LocalizedNameMapByTypeIDs(ids, service.LocalePriority(locale))
	if err != nil {
		return
	}
	for _, item := range items {
		if item == nil {
			continue
		}
		item.TypeName = nameMap[item.ID]
	}
}

// fillLocalizedItemLabels 为字典项列表填入本地化标签和各语言的标签值。
func (s *SysDictService) fillLocalizedItemLabels(items []*model.SysDictItem, locale string) {
	ids := make([]uint, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		ids = append(ids, item.ID)
	}
	if len(ids) == 0 {
		return
	}
	fullMap, err := model.NewSysDictItemI18n().LocaleLabelMapsByItemIDs(ids)
	if err != nil {
		return
	}
	// 同步带上全语言映射，供前端编辑回填，避免按当前语言的单一 label 重建 label_i18n 而覆盖其它语言翻译。
	for _, item := range items {
		if item == nil {
			continue
		}
		item.LabelI18n = fullMap[item.ID]
		item.Label = service.ResolveLocaleText(item.LabelI18n, locale)
	}
}

// fillLocalizedItemLabelsFromSlice 为值切片中的字典项批量填充指定语言的展示标签。
func (s *SysDictService) fillLocalizedItemLabelsFromSlice(items []model.SysDictItem, locale string) {
	ids := make([]uint, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	if len(ids) == 0 {
		return
	}
	labelMap, err := model.NewSysDictItemI18n().LocalizedLabelMapByItemIDs(ids, service.LocalePriority(locale))
	if err != nil {
		return
	}
	for i := range items {
		items[i].Label = labelMap[items[i].ID]
	}
}

// valueOrDefault 读取字典项的可选数值，未传时采用调用方的回退值。
func valueOrDefault(value *uint8, fallback uint8) uint8 {
	if value == nil {
		return fallback
	}
	return *value
}

// defaultStatus 为新建记录选择默认启用状态，已有记录沿用当前状态。
func defaultStatus(current uint8, id uint) uint8 {
	if id == 0 && current == 0 {
		return 1
	}
	return current
}
