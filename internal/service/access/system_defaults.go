package access

import (
	"errors"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
)

// SystemDefaultsService 负责校验和补齐默认管理员账号、部门与两者的关联关系。
type SystemDefaultsService struct{}

// NewSystemDefaultsService 创建系统默认数据服务实例。
func NewSystemDefaultsService() *SystemDefaultsService {
	return &SystemDefaultsService{}
}

// Ensure 确保系统默认数据和关联关系存在。
func (s *SystemDefaultsService) Ensure(tx ...*gorm.DB) error {
	existingTx := FirstTx(tx)
	if existingTx != nil {
		return s.ensureWithTx(existingTx)
	}

	db, err := model.NewAdminUsers().GetDB()
	if err != nil {
		return err
	}
	return db.Transaction(func(execTx *gorm.DB) error {
		return s.ensureWithTx(execTx)
	})
}

// IsProtectedDepartment 判断部门是否为系统保护部门。
func (s *SystemDefaultsService) IsProtectedDepartment(dept *model.Department) bool {
	return dept != nil && dept.IsSystemDepartment() && dept.Code == global.DefaultDepartmentCode
}

// ensureWithTx 在同一事务内准备默认部门、根管理员及两者的关联。
func (s *SystemDefaultsService) ensureWithTx(tx *gorm.DB) error {
	dept, err := s.ensureDefaultDepartment(tx)
	if err != nil {
		return err
	}

	if err := s.ensureSuperAdminUser(tx); err != nil {
		return err
	}

	return s.ensureSuperAdminUserDept(tx, dept.ID)
}

// ensureDefaultDepartment 按系统默认编码查找或创建部门，并校正其系统标记与根层级。
func (s *SystemDefaultsService) ensureDefaultDepartment(tx *gorm.DB) (*model.Department, error) {
	dept := model.NewDepartment()
	dept.SetDB(tx)
	if err := dept.FindByCode(global.DefaultDepartmentCode); err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}

		dept.Code = global.DefaultDepartmentCode
		dept.IsSystem = global.Yes
		dept.Pid = 0
		dept.Pids = "0"
		dept.Level = 1
		dept.Name = "默认部门"
		dept.Description = "系统默认部门"
		dept.Sort = 100
		if err := dept.Save(); err != nil {
			return nil, err
		}
		return dept, nil
	}

	updates := map[string]any{}
	if dept.IsSystem != global.Yes {
		updates["is_system"] = global.Yes
	}
	if dept.Pid != 0 {
		updates["pid"] = 0
	}
	if dept.Pids != "0" {
		updates["pids"] = "0"
	}
	if dept.Level != 1 {
		updates["level"] = 1
	}
	if dept.Code != global.DefaultDepartmentCode {
		updates["code"] = global.DefaultDepartmentCode
	}
	if len(updates) > 0 {
		if err := dept.UpdateById(dept.ID, updates); err != nil {
			return nil, err
		}
	}

	return dept, nil
}

// ensureSuperAdminUser 按固定 ID 校正根管理员的账号名、启用状态与超级管理员标记。
func (s *SystemDefaultsService) ensureSuperAdminUser(tx *gorm.DB) error {
	adminUser := model.NewAdminUsers()
	adminUser.SetDB(tx)
	if err := adminUser.GetById(global.SuperAdminId); err != nil {
		return err
	}

	updates := map[string]any{}
	if adminUser.IsSuperAdmin != global.Yes {
		updates["is_super_admin"] = global.Yes
	}
	if adminUser.Status != model.AdminUserStatusEnabled {
		updates["status"] = model.AdminUserStatusEnabled
	}
	if adminUser.Username != global.SuperAdminUsername {
		updates["username"] = global.SuperAdminUsername
	}
	if len(updates) == 0 {
		return nil
	}
	return adminUser.UpdateById(adminUser.ID, updates)
}

// ensureSuperAdminUserDept 将根管理员关联到默认部门，已有相同关联时直接返回。
func (s *SystemDefaultsService) ensureSuperAdminUserDept(tx *gorm.DB, deptID uint) error {
	rel := model.NewAdminUserDeptMap()
	rel.SetDB(tx)
	count, err := rel.CountByCondition("uid = ? AND dept_id = ?", global.SuperAdminId, deptID)
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	rel.Uid = global.SuperAdminId
	rel.DeptId = deptID
	return rel.CreateOne()
}
