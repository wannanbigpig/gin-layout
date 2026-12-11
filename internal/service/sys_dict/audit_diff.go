package sys_dict

import (
	"errors"
	"strings"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/auditdiff"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// sysDictTypeDiffRules 指定字典类型审计比较的编码、多语言名称、状态、排序和备注。
var sysDictTypeDiffRules = []auditdiff.FieldRule{
	{Field: "type_code", Label: "字典类型编码"},
	{Field: "type_name_i18n", Label: "字典类型名称"},
	{
		Field: "status",
		Label: "状态",
		ValueLabels: map[string]string{
			"0": "禁用",
			"1": "启用",
		},
	},
	{Field: "sort", Label: "排序"},
	{Field: "remark", Label: "备注"},
}

// sysDictItemDiffRules 指定字典项审计比较的字段，字典值按实际类型区分数字和文本。
var sysDictItemDiffRules = []auditdiff.FieldRule{
	{Field: "type_code", Label: "字典类型编码"},
	{Field: "label_i18n", Label: "字典标签"},
	{Field: "value", Label: "字典值", StrictType: true},
	{Field: "color", Label: "颜色"},
	{Field: "tag_type", Label: "标签类型"},
	{
		Field: "is_default",
		Label: "默认项",
		ValueLabels: map[string]string{
			"0": "否",
			"1": "是",
		},
	},
	{
		Field: "status",
		Label: "状态",
		ValueLabels: map[string]string{
			"0": "禁用",
			"1": "启用",
		},
	},
	{Field: "sort", Label: "排序"},
	{Field: "remark", Label: "备注"},
}

// CreateTypeWithAuditDiff 创建字典类型并返回字段级 change_diff JSON。
func (s *SysDictService) CreateTypeWithAuditDiff(params *form.CreateSysDictType) (string, error) {
	if params == nil {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	typeCode := strings.TrimSpace(params.TypeCode)
	params.TypeCode = typeCode
	if err := s.applyTypeMutation(0, typeCode, &params.SysDictTypePayload); err != nil {
		return "", err
	}
	after, err := s.snapshotTypeByTypeCode(typeCode)
	if err != nil {
		return "", nil
	}
	return buildSysDictTypeDiffJSON(nil, after), nil
}

// UpdateTypeWithAuditDiff 更新字典类型并返回字段级 change_diff JSON。
func (s *SysDictService) UpdateTypeWithAuditDiff(params *form.UpdateSysDictType) (string, error) {
	if params == nil {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	if params.TypeCode != nil {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	before, err := s.snapshotTypeByID(params.Id)
	if err != nil {
		return "", err
	}
	if err := s.applyTypeMutation(params.Id, "", &params.SysDictTypePayload); err != nil {
		return "", err
	}
	after, err := s.snapshotTypeByID(params.Id)
	if err != nil {
		return "", nil
	}
	return buildSysDictTypeDiffJSON(before, after), nil
}

// DeleteTypeWithAuditDiff 删除字典类型并返回字段级 change_diff JSON。
func (s *SysDictService) DeleteTypeWithAuditDiff(id uint) (string, error) {
	before, err := s.snapshotTypeByID(id)
	if err != nil {
		return "", err
	}
	if err := s.deleteType(id); err != nil {
		return "", err
	}
	return buildSysDictTypeDiffJSON(before, nil), nil
}

// CreateItemWithAuditDiff 创建字典项并返回字段级 change_diff JSON。
func (s *SysDictService) CreateItemWithAuditDiff(params *form.CreateSysDictItem) (string, error) {
	if params == nil {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	item, err := s.applyItemMutation(0, &params.SysDictItemPayload)
	if err != nil {
		return "", err
	}
	after, err := s.snapshotItemByID(item.ID)
	if err != nil {
		return "", nil
	}
	return buildSysDictItemDiffJSON(nil, after), nil
}

// UpdateItemWithAuditDiff 更新字典项并返回字段级 change_diff JSON。
func (s *SysDictService) UpdateItemWithAuditDiff(params *form.UpdateSysDictItem) (string, error) {
	if params == nil {
		return "", e.NewBusinessError(e.InvalidParameter)
	}
	before, err := s.snapshotItemByID(params.Id)
	if err != nil {
		return "", err
	}
	if _, err := s.applyItemMutation(params.Id, &params.SysDictItemPayload); err != nil {
		return "", err
	}
	after, err := s.snapshotItemByID(params.Id)
	if err != nil {
		return "", nil
	}
	return buildSysDictItemDiffJSON(before, after), nil
}

// DeleteItemWithAuditDiff 删除字典项并返回字段级 change_diff JSON。
func (s *SysDictService) DeleteItemWithAuditDiff(id uint) (string, error) {
	before, err := s.snapshotItemByID(id)
	if err != nil {
		return "", err
	}
	if err := s.deleteItem(id); err != nil {
		return "", err
	}
	return buildSysDictItemDiffJSON(before, nil), nil
}

// deleteType 在事务内确认字典类型未受保护且没有字典项后删除。
func (s *SysDictService) deleteType(id uint) error {
	dictType := model.NewSysDictType()
	if err := dictType.GetById(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return e.NewBusinessError(e.NotFound)
		}
		return err
	}
	if dictType.ID == 0 {
		return e.NewBusinessError(e.NotFound)
	}
	if dictType.IsProtected() {
		return e.NewBusinessError(e.InvalidParameter)
	}
	db, err := dictType.GetDB()
	if err != nil {
		return err
	}
	return access.RunInTransaction(db, func(tx *gorm.DB) error {
		dictType.SetDB(tx)
		// 按已知主键取得行锁，再首次读取当前状态和字典项；并发新增字典项也以这条类型记录串行。
		if err := lockDictTypeMutationRow(tx, id); err != nil {
			return err
		}
		if err := tx.First(dictType, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return e.NewBusinessError(e.NotFound)
			}
			return err
		}
		if dictType.IsProtected() {
			return e.NewBusinessError(e.InvalidParameter)
		}
		item := model.NewSysDictItem()
		item.SetDB(tx)
		count, err := item.CountByTypeCode(dictType.TypeCode)
		if err != nil {
			return err
		}
		if count > 0 {
			return e.NewBusinessError(e.InvalidParameter)
		}
		if _, deleteErr := dictType.DeleteByID(id); deleteErr != nil {
			return deleteErr
		}
		return model.NewSysDictTypeI18n().DeleteByTypeIDs([]uint{id}, tx)
	})
}

// deleteItem 在事务内删除未受保护的字典项及关联翻译。
func (s *SysDictService) deleteItem(id uint) error {
	item := model.NewSysDictItem()
	if err := item.GetById(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return e.NewBusinessError(e.NotFound)
		}
		return err
	}
	if item.ID == 0 {
		return e.NewBusinessError(e.NotFound)
	}
	if item.IsProtected() {
		return e.NewBusinessError(e.InvalidParameter)
	}
	db, err := item.GetDB()
	if err != nil {
		return err
	}
	return deleteDictItemByType(db, id, item.TypeCode)
}

// snapshotTypeByID 按字典类型 ID 读取审计快照。
func (s *SysDictService) snapshotTypeByID(id uint) (map[string]any, error) {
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
	return snapshotDictType(dictType)
}

// snapshotTypeByTypeCode 按类型编码读取字典类型审计快照。
func (s *SysDictService) snapshotTypeByTypeCode(typeCode string) (map[string]any, error) {
	dictType := model.NewSysDictType()
	if err := dictType.FindByTypeCode(strings.TrimSpace(typeCode)); err != nil {
		return nil, err
	}
	return snapshotDictType(dictType)
}

// snapshotDictType 提取字典类型字段和多语言名称，组成审计快照。
func snapshotDictType(dictType *model.SysDictType) (map[string]any, error) {
	if dictType == nil || dictType.ID == 0 {
		return nil, e.NewBusinessError(e.NotFound)
	}
	typeNameI18n, err := model.NewSysDictTypeI18n().LocaleNameMapByTypeID(dictType.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"type_code":      dictType.TypeCode,
		"type_name_i18n": typeNameI18n,
		"status":         dictType.Status,
		"sort":           dictType.Sort,
		"remark":         dictType.Remark,
	}, nil
}

// snapshotItemByID 按字典项 ID 读取审计快照。
func (s *SysDictService) snapshotItemByID(id uint) (map[string]any, error) {
	item := model.NewSysDictItem()
	if err := item.GetById(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, err
	}
	if item.ID == 0 {
		return nil, e.NewBusinessError(e.NotFound)
	}
	return snapshotDictItem(item)
}

// snapshotDictItem 提取字典项字段及多语言标签，组成审计快照。
func snapshotDictItem(item *model.SysDictItem) (map[string]any, error) {
	if item == nil || item.ID == 0 {
		return nil, e.NewBusinessError(e.NotFound)
	}
	labelI18n, err := model.NewSysDictItemI18n().LocaleLabelMapByItemID(item.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"type_code":  item.TypeCode,
		"label_i18n": labelI18n,
		"value":      item.ActualValue(),
		"color":      item.Color,
		"tag_type":   item.TagType,
		"is_default": item.IsDefault,
		"status":     item.Status,
		"sort":       item.Sort,
		"remark":     item.Remark,
	}, nil
}

// buildSysDictTypeDiffJSON 将字典类型前后快照的字段差异编码为审计 JSON。
func buildSysDictTypeDiffJSON(before, after map[string]any) string {
	return auditdiff.Marshal(auditdiff.BuildFieldDiff(before, after, sysDictTypeDiffRules))
}

// buildSysDictItemDiffJSON 将字典项前后快照的字段差异编码为审计 JSON。
func buildSysDictItemDiffJSON(before, after map[string]any) string {
	return auditdiff.Marshal(auditdiff.BuildFieldDiff(before, after, sysDictItemDiffRules))
}
