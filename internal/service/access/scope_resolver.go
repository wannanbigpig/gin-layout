package access

import (
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

// PermissionChangeScope 描述一次业务变更影响的权限对象范围。
type PermissionChangeScope struct {
	APIIDs        []uint // 本次变更涉及的接口记录 ID
	MenuIDs       []uint // 直接或经接口绑定受到影响的菜单 ID
	RoleIDs       []uint // 发生变更的角色 ID，用于查找经个人、部门或岗位获得这些角色的用户
	DepartmentIDs []uint // 需展开关联用户的部门 ID
	UserIDs       []uint // 调用方已确定受影响的管理员 ID，解析时还会合并间接受影响的用户
}

// AffectedUsersResolver 负责将资源变更转换成受影响用户集合。
type AffectedUsersResolver struct{}

// NewAffectedUsersResolver 创建受影响用户解析器。
func NewAffectedUsersResolver() *AffectedUsersResolver {
	return &AffectedUsersResolver{}
}

// Resolve 返回指定作用域下的受影响用户集合。
func (r *AffectedUsersResolver) Resolve(scope PermissionChangeScope, tx ...*gorm.DB) ([]uint, error) {
	userSet := make([]uint, 0, len(scope.UserIDs))
	userSet = append(userSet, scope.UserIDs...)

	menuIDs := UniqueUintSlice(scope.MenuIDs)
	if len(scope.APIIDs) > 0 {
		menuApiMapModel := model.NewMenuApiMap()
		if t := FirstTx(tx); t != nil {
			menuApiMapModel.SetDB(t)
		}
		apiMenuIDs, err := menuApiMapModel.MenuIdsByApiIds(scope.APIIDs)
		if err != nil {
			return nil, err
		}
		menuIDs = UniqueUintSlice(append(menuIDs, apiMenuIDs...))
	}

	roleIDs := UniqueUintSlice(scope.RoleIDs)
	if len(menuIDs) > 0 {
		roleMenuMapModel := model.NewRoleMenuMap()
		if t := FirstTx(tx); t != nil {
			roleMenuMapModel.SetDB(t)
		}
		menuRoleIDs, err := roleMenuMapModel.RoleIdsByMenuIds(menuIDs)
		if err != nil {
			return nil, err
		}
		roleIDs = UniqueUintSlice(append(roleIDs, menuRoleIDs...))
	}

	if len(roleIDs) > 0 {
		roleUserIDs, err := r.userIDsByRoles(roleIDs, tx...)
		if err != nil {
			return nil, err
		}
		userSet = append(userSet, roleUserIDs...)
	}

	if len(scope.DepartmentIDs) > 0 {
		deptMapModel := model.NewAdminUserDeptMap()
		if t := FirstTx(tx); t != nil {
			deptMapModel.SetDB(t)
		}
		deptUserIDs, err := deptMapModel.UidsByDeptIds(scope.DepartmentIDs)
		if err != nil {
			return nil, err
		}
		userSet = append(userSet, deptUserIDs...)
	}

	return UniqueUintSlice(userSet), nil
}

// userIDsByRoles 找出直接绑定角色、经所属部门或经岗位获得这些角色的用户。
func (r *AffectedUsersResolver) userIDsByRoles(roleIDs []uint, tx ...*gorm.DB) ([]uint, error) {
	roleIDs = UniqueUintSlice(roleIDs)
	if len(roleIDs) == 0 {
		return nil, nil
	}

	roleMapModel := model.NewAdminUserRoleMap()
	deptRoleMapModel := model.NewDeptRoleMap()
	deptMapModel := model.NewAdminUserDeptMap()
	if t := FirstTx(tx); t != nil {
		roleMapModel.SetDB(t)
		deptRoleMapModel.SetDB(t)
		deptMapModel.SetDB(t)
	}

	userIDs, err := roleMapModel.UidsByRoleIds(roleIDs)
	if err != nil {
		return nil, err
	}

	deptIDs, err := deptRoleMapModel.DeptIdsByRoleIds(roleIDs)
	if err != nil {
		return nil, err
	}
	db, err := roleMapModel.GetDB()
	if err != nil {
		return nil, err
	}
	var positionUsers []uint
	// 角色刚被禁用或删除时仍须找到旧任职人，才能撤销之前生成的策略。
	if err := db.Table("admin_user_position_map AS assignment").
		Joins("JOIN position_role_map AS pr ON pr.position_id = assignment.position_id").
		Where("pr.role_id IN ?", roleIDs).Distinct().Pluck("assignment.uid", &positionUsers).Error; err != nil {
		return nil, err
	}
	userIDs = append(userIDs, positionUsers...)

	deptUserIDs, err := deptMapModel.UidsByDeptIds(deptIDs)
	if err != nil {
		return nil, err
	}

	return UniqueUintSlice(append(userIDs, deptUserIDs...)), nil
}
