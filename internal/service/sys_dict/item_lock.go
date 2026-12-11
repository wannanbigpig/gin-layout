package sys_dict

import (
	"encoding/json"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
)

// errDictItemScopeChanged 表示获取行锁前，目标类型或字典项的归属已经改变。
var errDictItemScopeChanged = errors.New("dictionary type or item ownership changed while locking")

// maxDictItemScopeAttempts 限制连续移动同一项或重建目标类型时的候选重查次数。
const maxDictItemScopeAttempts = 3

// runDictItemMutation 先在写事务外查找候选，再按主键顺序保护源和目标类型。
// 候选失效时结束整笔事务后重新定位，避免持有旧锁时回头获取较小的主键。
func runDictItemMutation(db *gorm.DB, itemID uint, typeCode string, mutate func(*gorm.DB, *model.SysDictType, string) error) error {
	for range maxDictItemScopeAttempts {
		targetID, err := findDictItemTargetID(db, typeCode)
		if err != nil {
			return err
		}
		if targetID == 0 {
			return e.NewBusinessError(e.InvalidParameter)
		}

		var source model.SysDictItem
		var sourceID uint
		if itemID != 0 {
			if err := db.Select("type_code").Where("id = ?", itemID).Find(&source).Error; err != nil {
				return err
			}
			if source.TypeCode != "" {
				sourceID, err = findDictTypeID(db, source.TypeCode)
				if err != nil {
					return err
				}
			}
		}
		err = access.RunInTransaction(db, func(tx *gorm.DB) error {
			parent, err := lockDictItemTypes(tx, sourceID, targetID, typeCode)
			if err != nil {
				return err
			}
			return mutate(tx, parent, source.TypeCode)
		})
		if !errors.Is(err, errDictItemScopeChanged) {
			return err
		}
	}
	return errDictItemScopeChanged
}

// deleteDictItemByType 与默认项变更统一先锁父类型，再按主键读取并删除当前字典项。
func deleteDictItemByType(db *gorm.DB, itemID uint, typeCode string) error {
	for range maxDictItemScopeAttempts {
		parentID, err := findDictTypeID(db, typeCode)
		if err != nil {
			return err
		}
		err = access.RunInTransaction(db, func(tx *gorm.DB) error {
			if parentID != 0 {
				if _, err := lockDictItemTypes(tx, 0, parentID, typeCode); err != nil {
					return err
				}
			}
			item := model.NewSysDictItem()
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(item, itemID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					// 初次查到可删除记录后，并发删除仍按原接口语义成功并清理残留译文。
					return model.NewSysDictItemI18n().DeleteByItemIDs([]uint{itemID}, tx)
				}
				return err
			}
			if item.TypeCode != typeCode {
				typeCode = item.TypeCode
				return errDictItemScopeChanged
			}
			if item.IsProtected() {
				return e.NewBusinessError(e.InvalidParameter)
			}
			if parentID == 0 {
				// 历史孤儿项仍可删除。等待字典项期间若已有同码类型提交，重新按父类型先行的顺序取锁。
				currentParentID, err := findDictTypeID(tx, typeCode)
				if err != nil {
					return err
				}
				if currentParentID != 0 {
					return errDictItemScopeChanged
				}
			}
			item.SetDB(tx)
			if _, err := item.DeleteByID(itemID); err != nil {
				return err
			}
			return model.NewSysDictItemI18n().DeleteByItemIDs([]uint{itemID}, tx)
		})
		if !errors.Is(err, errDictItemScopeChanged) {
			return err
		}
	}
	return errDictItemScopeChanged
}

// resetDictItemDefaults 清空已锁定类型中其他活动项的默认值，并保留统一的更新时间。
func resetDictItemDefaults(tx *gorm.DB, typeCode string, itemID uint) error {
	siblings := tx.Model(model.NewSysDictItem()).Where("type_code = ? AND id <> ? AND deleted_at = 0", typeCode, itemID)
	if tx.Dialector.Name() != "mysql" {
		return siblings.Update("is_default", 0).Error
	}
	updatedAt := tx.NowFunc()
	// 父类型已在首次一致读前保护，新增和换入的字典项无法越过父锁。正在删除的项由主键写入重新核验。
	var ids []uint
	if err := siblings.Order("id ASC").Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
		return err
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	// 历史孤儿项删除时，同码类型可能刚创建。默认项清理按主键点写，避免先锁分组索引后等待该项。
	return tx.Exec(`UPDATE JSON_TABLE(?, '$[*]' COLUMNS (id BIGINT UNSIGNED PATH '$')) AS candidates
		STRAIGHT_JOIN sys_dict_item AS sibling FORCE INDEX (PRIMARY) ON sibling.id = candidates.id
		SET sibling.is_default = 0, sibling.updated_at = ?
		WHERE sibling.type_code = ? AND sibling.deleted_at = 0`, string(encoded), updatedAt, typeCode).Error
}

// findDictTypeID 普通读取活动类型主键，不让候选查询提前固定写事务的读取快照。
func findDictTypeID(db *gorm.DB, typeCode string) (uint, error) {
	var parent model.SysDictType
	err := db.Select("id").Where("type_code = ?", typeCode).Find(&parent).Error
	return parent.ID, err
}

// findDictItemTargetID 查找目标类型，普通读未命中时保留等待并发新建类型提交的行为。
func findDictItemTargetID(db *gorm.DB, typeCode string) (uint, error) {
	id, err := findDictTypeID(db, typeCode)
	if err != nil || id != 0 || db.Dialector.Name() != "mysql" {
		return id, err
	}
	var parent model.SysDictType
	// 查询只读取唯一索引覆盖的主键，二级索引锁随短事务结束释放，再进入主键写事务。
	err = db.Transaction(func(tx *gorm.DB) error {
		return tx.Unscoped().Table("`sys_dict_type` FORCE INDEX (`uniq_type_code_active`)").
			Clauses(clause.Locking{Strength: "SHARE"}).Select("id").
			Where("type_code = ? AND active_unique_guard = 1", typeCode).Find(&parent).Error
	})
	return parent.ID, err
}

// lockDictItemTypes 按主键升序锁定两个类型并核对当前目标类型，等字典项也锁住后才建立读取快照。
func lockDictItemTypes(tx *gorm.DB, sourceID, targetID uint, typeCode string) (*model.SysDictType, error) {
	if sourceID != 0 && sourceID < targetID {
		if err := lockDictTypeMutationRow(tx, sourceID); err != nil {
			return nil, err
		}
	}
	query := tx.Clauses(clause.Locking{Strength: "UPDATE"})
	if tx.Dialector.Name() == "mysql" {
		query = query.Table("`sys_dict_type` FORCE INDEX (`PRIMARY`)")
	}
	var parent model.SysDictType
	if err := query.Where("id = ? AND type_code = ?", targetID, typeCode).Take(&parent).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errDictItemScopeChanged
		}
		return nil, err
	}
	if sourceID > targetID {
		if err := lockDictTypeMutationRow(tx, sourceID); err != nil {
			return nil, err
		}
	}
	return &parent, nil
}
