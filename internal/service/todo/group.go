package todo

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// ListGroups 列出当前用户自己的待办分组。
func (s *Service) ListGroups(ctx context.Context, userID uint) ([]*model.UserTodoGroup, error) {
	if userID == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	groups := make([]*model.UserTodoGroup, 0)
	err = db.Where("user_id = ?", userID).Order("id ASC").Find(&groups).Error
	return groups, err
}

// CreateGroup 校验分组名称后为当前用户创建待办分组。
func (s *Service) CreateGroup(ctx context.Context, userID uint, name string) (*model.UserTodoGroup, error) {
	if userID == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	name, err := validTodoGroupName(name)
	if err != nil {
		return nil, err
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	_, nested := db.Statement.ConnPool.(gorm.TxCommitter)
	standaloneMySQL := db.Dialector.Name() == "mysql" && !nested
	if standaloneMySQL {
		exists, err := todoGroupNameExistsForCreate(db, userID, name)
		if err != nil {
			return nil, err
		}
		if exists {
			return nil, e.NewBusinessError(e.InvalidParameter, "分组名称已存在")
		}
	}
	group := &model.UserTodoGroup{UserID: userID, Name: name}
	err = db.Create(group).Error
	var mysqlErr *mysqlDriver.MySQLError
	if standaloneMySQL && errors.As(err, &mysqlErr) && mysqlErr.Number == 1213 {
		// 分组也可能在预读结束后才被新建并删除。MySQL 已回滚整条独立插入，此时才重新尝试。
		group = &model.UserTodoGroup{UserID: userID, Name: name}
		err = db.Create(group).Error
	}
	if err != nil {
		if isTodoDuplicate(err) {
			return nil, e.NewBusinessError(e.InvalidParameter, "分组名称已存在")
		}
		return nil, err
	}
	return group, nil
}

// todoGroupNameExistsForCreate 在独立短事务中确认候选同名分组仍存在，释放读取锁后才允许新建。
func todoGroupNameExistsForCreate(db *gorm.DB, userID uint, name string) (bool, error) {
	var candidate model.UserTodoGroup
	result := db.Select("id").Where("user_id = ? AND name = ?", userID, name).Find(&candidate)
	if result.Error != nil || result.RowsAffected == 0 {
		return false, result.Error
	}

	var exists bool
	err := db.Transaction(func(tx *gorm.DB) error {
		var current model.UserTodoGroup
		// 只读完整唯一索引覆盖的主键，等待正在删除的同名分组且不请求其主键锁。
		result := tx.Table("`user_todo_groups` FORCE INDEX (`utg_user_name`)").
			Select("id").Where("user_id = ? AND name = ?", userID, name).
			Clauses(clause.Locking{Strength: "SHARE"}).Find(&current)
		exists = result.RowsAffected != 0
		return result.Error
	})
	return exists, err
}

// RenameGroup 重命名当前用户拥有的待办分组。
func (s *Service) RenameGroup(ctx context.Context, userID, id uint, name string) (*model.UserTodoGroup, error) {
	if userID == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	name, err := validTodoGroupName(name)
	if err != nil {
		return nil, err
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	group := model.NewUserTodoGroup()
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := lockOwnedTodoGroup(tx, userID, id, group); err != nil {
			return err
		}
		if group.Name == name {
			return nil
		}
		if err := tx.Model(group).Update("name", name).Error; err != nil {
			if isTodoDuplicate(err) {
				return e.NewBusinessError(e.InvalidParameter, "分组名称已存在")
			}
			return err
		}
		group.Name = name
		return nil
	})
	return group, err
}

// DeleteGroup 在事务内删除当前用户的分组，并将其中待办移回未分组。
func (s *Service) DeleteGroup(ctx context.Context, userID, id uint) error {
	if userID == 0 {
		return e.NewBusinessError(e.NotLogin)
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return err
	}
	_, nested := db.Statement.ConnPool.(gorm.TxCommitter)
	return db.Transaction(func(tx *gorm.DB) error {
		group := model.NewUserTodoGroup()
		if err := lockOwnedTodoGroup(tx, userID, id, group); err != nil {
			return err
		}
		if err := clearTodoGroupMembership(tx, userID, id, !nested); err != nil {
			return err
		}
		return tx.Delete(group).Error
	})
}

// clearTodoGroupMembership 在锁定分组后清理所属待办，包含已软删除的记录。
func clearTodoGroupMembership(tx *gorm.DB, userID, groupID uint, freshSnapshot bool) error {
	todos := tx.Unscoped().Model(&model.UserTodo{}).Where("assignee_id = ? AND group_id = ?", userID, groupID)
	if tx.Dialector.Name() != "mysql" || !freshSnapshot {
		// 外层事务的普通查询可能漏掉快照之后移入的待办，继续用当前写入清理。
		return todos.Update("group_id", 0).Error
	}
	var ids []uint
	// 移入与新增都先锁目标分组。拿到分组锁后再建立快照，候选只可能移出。
	if err := todos.Session(&gorm.Session{}).Order("id ASC").Pluck("id", &ids).Error; err != nil {
		return err
	}
	// 与移组一样先锁待办主键。逐条复核负责人和原分组，避免覆盖刚提交的移出操作。
	todos = todos.Table("`user_todos` FORCE INDEX (`PRIMARY`)").Session(&gorm.Session{})
	updates := map[string]any{"group_id": 0, "updated_at": tx.NowFunc()}
	for _, id := range ids {
		if err := todos.Where("id = ?", id).Updates(updates).Error; err != nil {
			return err
		}
	}
	return nil
}

// MoveToGroup 将当前用户的待办移动到指定分组，分组 ID 为零时移回未分组。
func (s *Service) MoveToGroup(ctx context.Context, userID, todoID, groupID uint) (*model.UserTodo, error) {
	if userID == 0 {
		return nil, e.NewBusinessError(e.NotLogin)
	}
	db, err := s.dbOrDefault(ctx)
	if err != nil {
		return nil, err
	}
	var item *model.UserTodo
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := validateOwnedTodoGroup(tx, userID, groupID); err != nil {
			return err
		}
		item, err = loadOwnedTodoForUpdate(tx, userID, todoID)
		if err != nil {
			return err
		}
		if item.GroupID == groupID {
			return nil
		}
		if err := tx.Model(item).Update("group_id", groupID).Error; err != nil {
			return err
		}
		item.GroupID = groupID
		return nil
	})
	return item, err
}

// validTodoGroupName 校验分组名长度，并返回去除首尾空白的名称。
func validTodoGroupName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 40 {
		return "", e.NewBusinessError(e.InvalidParameter, "分组名称应为 1-40 个字符")
	}
	return name, nil
}

// validateOwnedTodoGroup 校验目标分组是否属于用户，零值表示未分组。
func validateOwnedTodoGroup(tx *gorm.DB, userID, groupID uint) error {
	if groupID == 0 {
		return nil
	}
	return lockOwnedTodoGroup(tx, userID, groupID, model.NewUserTodoGroup())
}

// lockOwnedTodoGroup 在事务内加写锁读取当前用户拥有的待办分组。
func lockOwnedTodoGroup(tx *gorm.DB, userID, groupID uint, group *model.UserTodoGroup) error {
	if groupID == 0 {
		return e.NewBusinessError(e.InvalidParameter)
	}
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND user_id = ?", groupID, userID).First(group).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return e.NewBusinessError(e.NotFound)
	}
	return err
}
