package workorder

import (
	"context"
	"fmt"
	"strconv"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/service/notification"
	"github.com/wannanbigpig/gin-layout/internal/service/todo"
)

// syncWorkItems 随流转事务更新个人待办与通知；只在外层提交成功后广播。
func syncWorkItems(ctx context.Context, tx *gorm.DB, order *model.WorkOrder, oldStep, newStep *model.WorkOrderStep, action string, actorID, previousResponsible uint) (func(), error) {
	todos := todo.NewServiceWithDB(tx)
	messages := notification.NewServiceWithDeps(notification.ServiceDeps{DB: tx})
	var created []*model.SysMessage
	link := "/work/orders?id=" + strconv.FormatUint(uint64(order.ID), 10)
	label := fmt.Sprintf("工单 #%d", order.ID)
	// 收件人离岗后仍能查看自己的通知记录，只保留编号，附件和表单在工单详情重新鉴权。
	notify := func(uid uint, title string) error {
		item, fresh, err := messages.Persist(ctx, notification.CreateMessageInput{
			UserID: uid, Category: model.MessageCategorySystem, Topic: model.MessageTopicWorkOrder,
			Title: title, Content: label, ActionURL: link, ActionLabel: "查看工单",
			BatchID: fmt.Sprintf("work-order:%d:%d:%s", order.ID, order.Version, action),
		})
		if err == nil && fresh {
			created = append(created, item)
		}
		return err
	}
	closeItem := func(uid uint, key string, status uint8) error {
		_, err := todos.CloseBusinessTodo(ctx, todo.BusinessTodoCloseInput{AssigneeID: uid, SourceType: "work_order", SourceKey: key, Status: status})
		return err
	}
	openItem := func(uid uint, key, title string) error {
		_, err := todos.UpsertBusinessTodo(ctx, todo.BusinessTodoInput{AssigneeID: uid, CreatorID: actorID, SourceType: "work_order", SourceKey: key, Title: title + " · " + label, ActionURL: link, StartNewCycle: true})
		if err != nil {
			return err
		}
		return notify(uid, title)
	}
	changed := oldStep == nil || newStep == nil || oldStep.ID != newStep.ID || oldStep.AssigneeID != newStep.AssigneeID
	if changed && oldStep != nil && oldStep.AssigneeID != 0 {
		status := model.TodoStatusCanceled
		if action == "approve" || action == "reject" || action == "return" {
			status = model.TodoStatusCompleted
		}
		if err := closeItem(oldStep.AssigneeID, fmt.Sprintf("step:%d", oldStep.ID), status); err != nil {
			return nil, err
		}
	}
	if changed && newStep != nil && newStep.AssigneeID != 0 {
		if err := openItem(newStep.AssigneeID, fmt.Sprintf("step:%d", newStep.ID), "待办理工单"); err != nil {
			return nil, err
		}
	}
	key := fmt.Sprintf("supplement:%d", order.ID)
	responsible := order.ApplicantResponsibility()
	switch {
	case action == "transfer" && order.Status == 2:
		if err := closeItem(previousResponsible, key, model.TodoStatusCanceled); err != nil {
			return nil, err
		}
		if err := openItem(responsible, key, "工单已移交，请补充申请"); err != nil {
			return nil, err
		}
	case action == "transfer":
		if err := notify(responsible, "工单已移交给你"); err != nil {
			return nil, err
		}
	case action == "return" || action == "reject" && order.Status == 2:
		if err := openItem(responsible, key, "工单已退回，请补充申请"); err != nil {
			return nil, err
		}
	case action == "resubmit":
		if err := closeItem(responsible, key, model.TodoStatusCompleted); err != nil {
			return nil, err
		}
	case action == "reject" && newStep != nil:
		if err := notify(responsible, "工单已退回重新审批"); err != nil {
			return nil, err
		}
	case action == "reject":
		if err := notify(responsible, "工单申请已被拒绝"); err != nil {
			return nil, err
		}
	case action == "approve" && newStep == nil:
		if err := notify(responsible, "工单已通过"); err != nil {
			return nil, err
		}
	}
	return dispatchWorkMessages(ctx, created), nil
}

// dispatchWorkMessages 只为本事务首次持久化的通知创建提交后推送回调。
func dispatchWorkMessages(ctx context.Context, created []*model.SysMessage) func() {
	if len(created) == 0 {
		return nil
	}
	return func() {
		sender := notification.NewService()
		for _, item := range created {
			if err := sender.DispatchCreated(context.WithoutCancel(ctx), item); err != nil && logger.Logger != nil {
				logger.Logger.Warn("工单通知已保存，实时推送失败", zap.Uint("message_id", item.ID), zap.Error(err))
			}
		}
	}
}
