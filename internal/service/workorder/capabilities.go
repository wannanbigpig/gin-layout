package workorder

import (
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/workgrant"
)

// candidateKey 标识实际处理部门和快照指定的目标，不随申请人变化。
type candidateKey struct {
	dept   uint  // 处理部门 ID
	kind   uint8 // 1=部门，2=岗位，3=指定人员
	target uint  // 岗位或人员 ID
	backup uint  // 主人员不能办理时的备用岗位 ID
}

// deptAction 标识本人在单一处理部门的操作。
type deptAction struct {
	dept   uint   // 处理部门 ID
	action string // 路由动作
}

// capabilities 在一页数据或一次办理事务内复用资格查询，跨请求重新计算。
type capabilities struct {
	db      *gorm.DB                                     // 当前读取连接或持有权限版本锁的事务
	super   bool                                         // 是否可跨部门协调申请侧责任
	uid     uint                                         // 当前请求账号
	groups  map[candidateKey][]resources.WorkOrderOption // 各目标的有效审批候选及姓名，自审限制按工单单独扣除
	actions map[deptAction]bool                          // 不同部门与动作的可用标识
}

// newCapabilities 创建当前请求专用的权限查询。
func newCapabilities(db *gorm.DB, actor access.DataScopeInput) *capabilities {
	return &capabilities{db: db, uid: actor.UID, super: actor.IsSuperAdmin, groups: make(map[candidateKey][]resources.WorkOrderOption), actions: make(map[deptAction]bool)}
}

// candidates 返回该节点可选的审批人，同页相同规则只查询一次。
func (c *capabilities) candidates(r *itemRow) ([]resources.WorkOrderOption, error) {
	key := candidateKey{r.HandlingDeptID, r.TargetType, r.TargetID, r.BackupPositionID}
	group, ok := c.groups[key]
	node := stepNode(key.dept, key.kind, key.target, key.backup, r.StepName)
	if !ok {
		var err error
		group, err = workgrant.CandidatePool(c.db, node, r.DeptID)
		if err != nil {
			return nil, err
		}
		c.groups[key] = group
	}
	return workgrant.ResolveCandidates(group, node.UserID, r.ApplicantID, r.AssigneeID, r.ResponsibleID), nil
}

// addIfGranted 只将当前部门有效的操作追加到响应。
func (c *capabilities) addIfGranted(r *itemRow, dept uint, action string) error {
	key := deptAction{dept, action}
	ok, seen := c.actions[key]
	if !seen {
		var err error
		ok, err = allowedMember(c.db, c.uid, dept, action)
		if err != nil {
			return err
		}
		c.actions[key] = ok
	}
	if ok {
		r.AllowedActions = append(r.AllowedActions, action)
	}
	return nil
}

// apply 根据申请人、当前有效经办人及处理部门规则设置实际可执行动作。
func (c *capabilities) apply(r *itemRow) error {
	r.AllowedActions = []string{}
	if r.Status == 2 {
		if r.ResponsibleID == c.uid {
			if err := c.addIfGranted(r, r.DeptID, "resubmit"); err != nil {
				return err
			}
		}
		return c.addTransfer(r)
	}
	if r.Status != 1 {
		return nil
	}
	group, err := c.candidates(r)
	if err != nil {
		return err
	}
	if !optionContains(group, r.AssigneeID) {
		r.AssigneeID = 0
		r.AssigneeName = ""
	}
	if r.TargetType == 3 && optionContains(group, r.TargetID) {
		r.AssigneeID = r.TargetID
		r.AssigneeName = group[0].Name
	}
	reachable, err := workgrant.PoolReachable(c.db, r.HandlingDeptID, group, r.AssigneeID)
	if err != nil {
		return err
	}
	r.Blocked = !reachable
	if optionContains(group, c.uid) {
		switch r.AssigneeID {
		case 0:
			if err := c.addIfGranted(r, r.HandlingDeptID, "claim"); err != nil {
				return err
			}
		case c.uid:
			// 进入候选集时已经验证过 approve 权限。
			r.AllowedActions = append(r.AllowedActions, "approve")
			for _, action := range []string{"reject", "return"} {
				if err := c.addIfGranted(r, r.HandlingDeptID, action); err != nil {
					return err
				}
			}
		}
	}
	if !r.Blocked {
		if err := c.addIfGranted(r, r.HandlingDeptID, "assign"); err != nil {
			return err
		}
	}
	return c.addTransfer(r)
}

// addTransfer 将申请责任移交限定在原发起部门，超级管理员可协调所有部门。
func (c *capabilities) addTransfer(r *itemRow) error {
	if c.super {
		r.AllowedActions = append(r.AllowedActions, "transfer")
		return nil
	}
	return c.addIfGranted(r, r.DeptID, "transfer")
}
