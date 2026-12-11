package article

import (
	"encoding/json"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

// activeArticleOwnerDepartmentSQL 供文章写入校验当前归属范围，历史归属已删除时视为未绑定。
const activeArticleOwnerDepartmentSQL = "COALESCE((SELECT owner_dept.id FROM department owner_dept WHERE owner_dept.id = article.dept_id AND owner_dept.deleted_at = 0),0)"

// activeArticleReaderDepartmentIDs 返回本修订仍能用于阅读鉴权或在编辑时沿用的部门。
func activeArticleReaderDepartmentIDs(db *gorm.DB, revisionID uint) ([]uint, error) {
	ids := []uint{}
	err := db.Table("article_revision_department reader").
		Joins("JOIN department d ON d.id = reader.dept_id AND d.deleted_at = 0").
		Where("reader.revision_id = ?", revisionID).Order("reader.dept_id").Pluck("reader.dept_id", &ids).Error
	return ids, err
}

// lockArticleReaderDepartments 在写入文章修订前保护仍有效的阅读部门。
func lockArticleReaderDepartments(tx *gorm.DB, ids []uint, protectDepartmentIdentity bool) (int, error) {
	if protectDepartmentIdentity {
		return lockArticleDepartmentKeys(tx, ids)
	}
	var found []uint
	err := tx.Model(&model.Department{}).Clauses(clause.Locking{Strength: "SHARE"}).
		Where("id IN ?", ids).Pluck("id", &found).Error
	return len(found), err
}

// lockArticleDepartmentKeys 只锁部门活动唯一键，阻止提交前被软删除，同时避免与层级移动竞争部门主键。
func lockArticleDepartmentKeys(tx *gorm.DB, ids []uint) (int, error) {
	requested, err := json.Marshal(ids)
	if err != nil {
		return 0, err
	}
	var protected []struct {
		ID          uint // 请求中的部门主键
		ActiveID    uint // 当前索引命中的部门主键，0 表示未命中
		NeedPrimary bool // 未见候选或历史空编码已变化，需要按部门 ID 重新核验
	}
	// 候选用快照按 ID 找编码，同一条语句只对覆盖活动索引做当前读。
	if err := tx.Raw(`SELECT requested.id, COALESCE(active.id, 0) AS active_id,
		(candidate.id IS NULL OR candidate.code = '') AS need_primary
		FROM JSON_TABLE(?, '$[*]' COLUMNS (id BIGINT UNSIGNED PATH '$')) AS requested
		LEFT JOIN department AS candidate FORCE INDEX (PRIMARY) ON candidate.id = requested.id AND candidate.deleted_at = 0
		LEFT JOIN department AS active FORCE INDEX (uniq_code_active)
			ON active.code = candidate.code AND active.active_unique_guard = 1 AND active.id = requested.id
		FOR SHARE OF active`, string(requested)).Scan(&protected).Error; err != nil {
		return 0, err
	}
	var count int
	var missing []uint
	for _, row := range protected {
		if row.ActiveID != 0 {
			count++
		} else if row.NeedPrimary {
			missing = append(missing, row.ID)
		}
	}
	if len(missing) == 0 {
		return count, nil
	}
	// 快照可能尚未看到新部门，移动历史部门也可能补齐空编码，沿用按部门 ID 的当前读。
	var latest []uint
	err = tx.Model(&model.Department{}).Clauses(clause.Locking{Strength: "SHARE"}).
		Where("id IN ?", missing).Pluck("id", &latest).Error
	return count + len(latest), err
}
