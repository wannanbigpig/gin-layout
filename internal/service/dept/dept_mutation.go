package dept

import (
	"context"
	"errors"
	"fmt"
	"uuid"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	casbinx "github.com/wannanbigpig/gin-layout/internal/access/casbin"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/workorder"
	utils2 "github.com/wannanbigpig/gin-layout/pkg/utils"
)

// deptMutation 部门变更参数，用于封装新增/更新部门的请求数据。
type deptMutation struct {
	Id          uint   // 部门 ID，0 表示新增
	Name        string // 部门名称
	Pid         uint   // 父部门 ID，0 表示顶级部门
	Description string // 部门描述
	Sort        uint   // 排序权重
}

// applyDeptMutation 在同一事务内保存部门并更新子树路径和父部门计数。
func (s *DeptService) applyDeptMutation(params *deptMutation) (*model.Department, error) {
	dept := model.NewDepartment()
	db, err := dept.GetDB()
	if err != nil {
		return nil, err
	}
	hierarchyChanged := false
	if err := access.RunPermissionTransaction(db, func(tx *gorm.DB) error {
		dept.SetDB(tx)
		originPids := "0"
		originPid := uint(0)
		originLevel := uint8(1)

		if params.Id > 0 {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(dept, params.Id).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return e.NewBusinessError(e.DepartmentNotFound)
				}
				return err
			}
			if dept.ID == 0 {
				return e.NewBusinessError(e.DepartmentNotFound)
			}
			originPids = dept.Pids
			originPid = dept.Pid
			originLevel = dept.Level
		}
		if params.Id > 0 && access.NewSystemDefaultsService().IsProtectedDepartment(dept) {
			if params.Pid != dept.Pid || params.Sort != dept.Sort {
				return e.NewBusinessError(e.InvalidParameter, "系统内置部门不允许调整层级或排序")
			}
		}

		if params.Pid > 0 && params.Pid != dept.Pid {
			parentDept := model.NewDepartment()
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(parentDept, params.Pid).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return e.NewBusinessError(e.ParentDeptNotExists)
				}
				return err
			}
			if parentDept.ID == 0 {
				return e.NewBusinessError(e.ParentDeptNotExists)
			}

			if dept.ID > 0 && utils2.WouldCauseCycle(dept.ID, params.Pid, parentDept.Pids) {
				return e.NewBusinessError(e.ParentDeptInvalid)
			}

			dept.Level = parentDept.Level + 1
			if parentDept.Pids == "0" || parentDept.Pids == "" {
				dept.Pids = fmt.Sprintf("%d", parentDept.ID)
			} else {
				dept.Pids = fmt.Sprintf("%s,%d", parentDept.Pids, parentDept.ID)
			}
			dept.Pid = params.Pid
		} else if params.Pid == deptRootPid {
			dept.Level = 1
			dept.Pids = "0"
			dept.Pid = deptRootPid
		} else {
			dept.Pid = params.Pid
		}
		if dept.Level > maxDeptLevel {
			return e.NewBusinessError(e.MaxDeptDepth)
		}

		if dept.Code == "" {
			dept.Code = s.generateDeptCode()
		}
		dept.Name = params.Name
		dept.Description = params.Description
		dept.Sort = params.Sort

		if err := dept.Save(); err != nil {
			return err
		}
		if dept.Pids != originPids {
			if err := updateDeptDescendants(tx, dept, originPids, originLevel); err != nil {
				return err
			}
		}

		if originPid > 0 && originPid != dept.Pid {
			if err := model.UpdateChildrenNum(model.NewDepartment(), originPid, tx); err != nil {
				return err
			}
		}
		if dept.Pid > 0 && dept.Pid != originPid {
			if err := model.UpdateChildrenNum(model.NewDepartment(), dept.Pid, tx); err != nil {
				return err
			}
		}
		if params.Id == 0 || dept.Pids != originPids {
			hierarchyChanged = true
			return casbinx.AdvancePermissionVersion(tx)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if hierarchyChanged {
		access.NewDataScopeFilter().InvalidateAllCache(context.Background())
	}
	return dept, nil
}

// departmentPath 组合祖先路径和本部门 ID，供子部门记录祖先链，根标记 "0" 不进入链中。
func departmentPath(pids string, id uint) string {
	if pids == "0" || pids == "" {
		return fmt.Sprint(id)
	}
	return fmt.Sprintf("%s,%d", pids, id)
}

// updateDeptDescendants 部门移动后校验后代层级上限，并在同一事务中更新后代的祖先路径和层级。
func updateDeptDescendants(tx *gorm.DB, dept *model.Department, originPids string, originLevel uint8) error {
	oldPath := departmentPath(originPids, dept.ID)
	levelDelta := int(dept.Level) - int(originLevel)
	var deepest int
	if err := tx.Model(&model.Department{}).
		Where("pids = ? OR pids LIKE ?", oldPath, oldPath+",%").
		Select("COALESCE(MAX(level), 0)").Scan(&deepest).Error; err != nil {
		return err
	}
	if deepest > 0 && deepest+levelDelta > maxDeptLevel {
		return e.NewBusinessError(e.MaxDeptDepth)
	}
	updateExpr := utils2.BuildPidsUpdateExpr(oldPath, departmentPath(dept.Pids, dept.ID))
	deptModel := model.NewDepartment()
	deptModel.SetDB(tx)
	return deptModel.UpdateChildrenPidsByParent(dept.ID, updateExpr, levelDelta)
}

// generateDeptCode 生成部门唯一编码，格式：dept_{uuid}。
func (s *DeptService) generateDeptCode() string {
	return "dept_" + uuid.New().String()
}

// executeDeleteTransaction 执行部门删除事务。
// 处理逻辑：
// 1. 查询部门关联的用户 ID 列表
// 2. 删除部门 - 角色、用户 - 部门关联
// 3. 删除部门记录
// 4. 更新原父部门的子部门数量
// 5. 同步受影响用户的权限缓存
func (s *DeptService) executeDeleteTransaction(dept *model.Department, id uint) error {
	db, err := dept.GetDB()
	if err != nil {
		return err
	}
	err = access.NewPermissionSyncCoordinator().RunAfterCommitWithCode(db, e.DepartmentCannotDelete, func(tx *gorm.DB) error {
		dept.SetDB(tx)
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(dept, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return e.NewBusinessError(e.DepartmentNotFound)
			}
			return err
		}
		if access.NewSystemDefaultsService().IsProtectedDepartment(dept) {
			return e.NewBusinessError(e.DepartmentCannotDelete, "系统内置部门不能删除")
		}
		// 权限版本及父部门已锁定。新增和移动也持有这些锁，因此首次普通读取即可检查真实子节点。
		var child model.Department
		childErr := tx.Where("pid = ?", id).Take(&child).Error
		if childErr == nil {
			return e.NewBusinessError(e.DepartmentHasChildren)
		}
		if !errors.Is(childErr, gorm.ErrRecordNotFound) {
			return childErr
		}
		if err := workorder.ProtectReferencedDepartment(tx, id); err != nil {
			return err
		}

		// 查询部门关联的所有用户 ID，用于后续权限同步
		affectedUserIDs, err := s.userIDsByDept(id, tx)
		if err != nil {
			return err
		}

		// 删除部门关联的所有角色
		deptRoleMap := model.NewDeptRoleMap()
		deptRoleMap.SetDB(tx)
		if err := deptRoleMap.DeleteWhere("dept_id = ?", id); err != nil {
			return err
		}

		// 删除用户 - 部门关联
		adminUserDeptMap := model.NewAdminUserDeptMap()
		adminUserDeptMap.SetDB(tx)
		if err := adminUserDeptMap.DeleteWhere("dept_id = ?", id); err != nil {
			return err
		}
		roleDataScopeDept := model.NewRoleDataScopeDept()
		roleDataScopeDept.SetDB(tx)
		if err := roleDataScopeDept.DeleteWhere("dept_id = ?", id); err != nil {
			return err
		}

		// 删除部门记录
		parentId := dept.Pid
		if _, err := dept.DeleteByID(id); err != nil {
			return err
		}
		// 更新原父部门的子部门数量（减 1）
		if parentId > 0 {
			if err := model.UpdateChildrenNum(model.NewDepartment(), parentId, tx); err != nil {
				return err
			}
		}

		if err := access.NewPermissionSyncCoordinator().SyncUsers(affectedUserIDs, tx); err != nil {
			return err
		}
		return casbinx.AdvancePermissionVersion(tx)
	})
	if err != nil {
		return err
	}
	access.NewDataScopeFilter().InvalidateAllCache(context.Background())
	return nil
}
