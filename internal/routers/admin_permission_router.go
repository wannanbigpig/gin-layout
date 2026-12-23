package routers

import (
	admin_v1 "github.com/wannanbigpig/gin-layout/internal/controller/admin_v1"
	"github.com/wannanbigpig/gin-layout/internal/model"
)

// dashboardGroup 声明全局运营概览、统计及系统监控路由。
func dashboardGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "dashboard",
		GroupCode: "dashboard",
		Routes: []RouteDef{
			GET("overview", "仪表盘概览", deps.Dashboard.Overview),
			GET("statistics", "仪表盘统计", deps.Dashboard.Statistics).WithDesc("默认最近7天；可通过 start_date 和 end_date 查询最多90天的自然日统计"),
			GET("monitor", "服务器监控", deps.Dashboard.Monitor),
		},
	}
}

// authSessionGroup 需要接口权限的在线会话管理组。
func authSessionGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "auth",
		GroupCode: "auth",
		Children: []RouteGroupDef{
			{
				Prefix:    "session",
				GroupCode: "session",
				Routes: []RouteDef{
					GET("list", "在线会话列表", deps.Session.List),
					POST("revoke", "撤销在线会话", deps.Session.Revoke),
				},
			},
		},
	}
}

// adminUserGroup 需要接口权限的管理员用户管理组。
func adminUserGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "admin-user",
		GroupCode: "adminUser",
		Routes: []RouteDef{
			GET("list", "管理员列表", deps.AdminUser.List),
			GET("options", "管理员选项", deps.AdminUser.Options).WithDesc("按账号/昵称搜索管理员，供下拉选择器使用"),
			GET("detail", "管理员详情", deps.AdminUser.Detail),
			GET("get-full-phone", "获取完整手机号", deps.AdminUser.GetFullPhone).WithDesc("脱敏前完整手机号"),
			GET("get-full-email", "获取完整邮箱", deps.AdminUser.GetFullEmail).WithDesc("脱敏前完整邮箱"),
			POST("create", "新增管理员", deps.AdminUser.Create),
			POST("update", "更新管理员", deps.AdminUser.Update),
			POST("delete", "删除管理员", deps.AdminUser.Delete),
			POST("bind-role", "绑定角色", deps.AdminUser.BindRole),
			GET("positions", "管理员任岗详情", deps.AdminUser.Positions),
			POST("bind-position", "分配管理员岗位", deps.AdminUser.BindPosition),
		},
	}
}

// permissionGroup 接口权限管理组
func permissionGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "permission",
		GroupCode: "permission",
		Routes: []RouteDef{
			POST("update", "更新接口", deps.Api.Update),
			GET("list", "接口列表", deps.Api.List),
			GET("options", "接口选项", deps.Api.Options).WithDesc("按名称/路由搜索接口权限，供菜单编辑时下拉选择器使用"),
		},
	}
}

// menuGroup 菜单管理组
func menuGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "menu",
		GroupCode: "menu",
		Routes: []RouteDef{
			GET("list", "菜单列表", deps.Menu.List),
			POST("delete", "删除菜单", deps.Menu.Delete),
			POST("create", "新增菜单", deps.Menu.Create),
			POST("update", "更新菜单", deps.Menu.Update),
			POST("update-all-menu-permissions", "刷新菜单权限缓存", deps.Menu.UpdateAllMenuPermissions),
			GET("detail", "菜单详情", deps.Menu.Detail),
		},
	}
}

// roleGroup 角色管理组
func roleGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "role",
		GroupCode: "role",
		Routes: []RouteDef{
			GET("list", "角色列表", deps.Role.List),
			GET("options", "角色选项", deps.Role.Options).WithDesc("按名称/编码搜索角色，供下拉选择器使用"),
			POST("create", "新增角色", deps.Role.Create),
			POST("update", "更新角色", deps.Role.Update),
			GET("detail", "角色详情", deps.Role.Detail),
			POST("delete", "删除角色", deps.Role.Delete),
		},
	}
}

// deptGroup 部门管理组
func deptGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "department",
		GroupCode: "department",
		Routes: []RouteDef{
			GET("list", "部门列表", deps.Dept.List),
			POST("create", "新增部门", deps.Dept.Create),
			POST("update", "更新部门", deps.Dept.Update),
			GET("detail", "部门详情", deps.Dept.Detail),
			POST("delete", "删除部门", deps.Dept.Delete),
			POST("bind-role", "部门绑定角色", deps.Dept.BindRole),
		},
	}
}

// positionGroup 声明岗位档案和岗位角色管理接口。
func positionGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix: "position", GroupCode: "position",
		Routes: []RouteDef{
			GET("list", "岗位列表", deps.Position.List),
			GET("detail", "岗位详情", deps.Position.Detail),
			GET("options", "岗位选项", deps.Position.Options),
			POST("create", "新增岗位", deps.Position.Create),
			POST("update", "更新岗位", deps.Position.Update),
			POST("delete", "删除岗位", deps.Position.Delete),
			POST("bind-role", "岗位绑定角色", deps.Position.BindRole),
		},
	}
}

// productGroup 产品管理组（示例：演示数据权限接入）
func productGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "product",
		GroupCode: "product",
		Routes: []RouteDef{
			GET("list", "产品列表", deps.Product.List),
			POST("create", "新增产品", deps.Product.Create),
			POST("update", "更新产品", deps.Product.Update),
			GET("detail", "产品详情", deps.Product.Detail),
			POST("delete", "删除产品", deps.Product.Delete),
		},
	}
}

// workOrderGroup 声明工单中心所需的鉴权接口。
func workOrderGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{Prefix: "work-order", GroupCode: "work_order", Routes: []RouteDef{
		GET("list", "个人工单列表", deps.WorkOrder.List).WithDesc("按本人负责的申请、待处理或已办视图查询工单"),
		GET("department-list", "部门工单队列", deps.WorkOrder.DepartmentList).WithDesc("按受理部门和当前管理授权查询队列"),
		GET("detail", "工单详情", deps.WorkOrder.Detail).WithDesc("校验当前访问关系后返回工单、审批记录和可执行操作"),
		GET("options", "工单发起选项", deps.WorkOrder.Options).WithDesc("列出适用的已启用流程与本人所属部门"),
		GET("candidates", "工单指派候选人", deps.WorkOrder.Candidates).WithDesc("按工单当前节点及办理权限查询可指派人员"),
		GET("attachment", "工单私有附件", deps.WorkOrder.Attachment).WithDesc("重新核对工单访问权并读取申请轮次关联的附件"),
		POST("upload", "上传工单附件", deps.WorkOrder.Upload).WithDesc("私有上传工单申请凭证，提交后绑定本轮申请").WithUploadBodyLimit(),
		POST("submit", "发起工单", deps.WorkOrder.Submit).WithDesc("以本人所属部门发起申请并固定启用的流程版本"),
		POST("resubmit", "补充后重提工单", deps.WorkOrder.Resubmit).WithDesc("由当前申请侧责任人补充资料后开始新一轮审批"),
		POST("claim", "认领工单", deps.WorkOrder.Act("claim")).WithDesc("在当前受理部门认领尚无有效经办人的节点"),
		POST("assign", "指派工单", deps.WorkOrder.Act("assign")).WithDesc("在当前节点的合格候选人内指派或转派"),
		POST("approve", "通过工单节点", deps.WorkOrder.Act("approve")).WithDesc("由当前经办人通过节点并推进下一步或办结"),
		POST("reject", "拒绝工单", deps.WorkOrder.Act("reject")).WithDesc("记录拒绝原因，按连线重新审批、退回补充或结束流程"),
		POST("return", "退回工单补充", deps.WorkOrder.Act("return")).WithDesc("由当前经办人退回给当前申请侧责任人并保留本轮记录"),
		GET("transfer-options", "工单移交候选人", deps.WorkOrder.TransferOptions).WithDesc("返回原发起部门内可以接手申请责任且不阻断剩余审批节点的成员"),
		POST("transfer", "移交工单申请责任", deps.WorkOrder.Transfer).WithDesc("移交未办结工单的申请责任，保留原申请人、历史和流程版本"),
	}}
}

// workflowGroup 声明流程管理所需的鉴权接口。
func workflowGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{Prefix: "workflow", GroupCode: "workflow", Routes: []RouteDef{
		GET("list", "审批流程列表", deps.Workflow.List).WithDesc("分页查询预置或自建审批流程"),
		GET("detail", "审批流程详情", deps.Workflow.Detail).WithDesc("读取配置草稿和当前发布状态"),
		GET("options", "流程组织选项", deps.Workflow.Options).WithDesc("查询配置流程可用的部门、岗位及指定部门成员"),
		GET("versions", "审批流程历史版本", deps.Workflow.Versions).WithDesc("查看流程已发布版本和当时的配置"),
		GET("preview", "预览审批流程", deps.Workflow.Preview).WithDesc("按选定申请部门解析当前草稿各节点的处理路径"),
		POST("save", "保存审批流程草稿", deps.Workflow.Save).WithDesc("创建或更新草稿，保留在途工单使用的发布版本"),
		POST("publish", "发布启用审批流程", deps.Workflow.Publish).WithDesc("校验组织和审批节点配置，生成可发起申请的新版本"),
		POST("disable", "停用审批流程", deps.Workflow.Disable).WithDesc("停止接受新申请，已发起工单继续按原版本流转"),
		POST("delete", "删除审批流程", deps.Workflow.Delete).WithDesc("软删除没有未办结工单的自建流程，保留历史工单及发布版本"),
	}}
}

// articleGroup 声明稿件维护、审核、上传及发布所需的管理端路由。
func articleGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "article",
		GroupCode: "article",
		Routes: []RouteDef{
			GET("list", "文章管理列表", deps.Article.List),
			GET("detail", "文章管理详情", deps.Article.Detail),
			GET("taxonomy-options", "文章类目和标签选项", deps.Article.TaxonomyOptions).WithDesc("返回启用的文章类目及业务类型为 article 的启用标签，供文章列表与编辑器选择，沿用文章操作权限"),
			GET("department-options", "文章部门选项", deps.Article.DepartmentOptions),
			POST("ai-assist", "文章 AI 写作辅助", deps.Article.Assist).WithDesc("按作者选择润色正文、生成摘要或建议标签，使用默认 AI 供应商，仅返回建议"),
			GET("attachment", "稿件附件", deps.Article.Attachment),
			POST("create", "创建文章", deps.Article.Create),
			POST("update", "保存文章改稿", deps.Article.Update),
			POST("submit", "提交文章审核", deps.Article.Transition(model.ArticleActionSubmit)).WithDesc("将草稿送审，读者继续访问当前发布修订"),
			POST("publish-immediately", "立即发布文章", deps.Article.Transition(model.ArticleActionPublishImmediately)).WithDesc("按已保存的阅读范围发布当前草稿或待审核修订，同时记录自动审核通过"),
			POST("approve", "通过文章审核", deps.Article.Transition(model.ArticleActionApprove)).WithDesc("由具备审核及相应范围发布权限的独立审核人通过当前修订，并立即按该修订的阅读范围发布"),
			POST("reject", "退回文章", deps.Article.Transition(model.ArticleActionReject)).WithDesc("填写退回原因并退回工作稿，读者继续访问当前发布修订"),
			POST("upload", "上传稿件附件", deps.Article.Upload).WithUploadBodyLimit(),
			POST("publish-public", "公开发布文章", deps.Article.Transition(model.ArticleActionPublishPublic)),
			POST("publish", "发布文章", deps.Article.Transition(model.ArticleActionPublish)),
			POST("unpublish", "下架文章", deps.Article.Transition(model.ArticleActionUnpublish)),
		},
	}
}

// tagGroup 声明维护公共业务标签的管理端路由。
func tagGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{Prefix: "tag", GroupCode: "tag", Routes: []RouteDef{
		GET("list", "公共标签列表", deps.Tag.List).WithDesc("按名称、业务类型和启停状态分页查询公共标签"),
		GET("business-types", "标签业务类型选项", deps.Tag.BusinessTypes).WithDesc("返回文章及已有标签的业务类型，包含停用标签所属类型"),
		POST("create", "创建公共标签", deps.Tag.Create).WithDesc("在指定业务类型下创建标签，同类型标签名称唯一"),
		POST("update", "更新公共标签", deps.Tag.Update).WithDesc("修改标签名称、排序和启停状态，创建后业务类型固定"),
		POST("delete", "删除公共标签", deps.Tag.Delete).WithDesc("删除公共标签，有文章修订引用的标签只能停用"),
	}}
}

// businessTagGroup 统一注册业务专属标签的维护接口，控制器固定所属业务，权限由各组单独绑定。
func businessTagGroup(prefix, groupCode, name string, ctl *admin_v1.TaxonomyController) RouteGroupDef {
	return RouteGroupDef{Prefix: prefix, GroupCode: groupCode, Routes: []RouteDef{
		GET("list", name+"列表", ctl.List).WithDesc("仅查询本业务标签，支持名称和启停状态筛选"),
		POST("create", "创建"+name, ctl.Create).WithDesc("在本业务下创建标签，业务类型由路由确定"),
		POST("update", "更新"+name, ctl.Update).WithDesc("修改本业务标签的名称、排序和启停状态"),
		POST("delete", "删除"+name, ctl.DeleteBusinessTag).WithDesc("删除本业务未被引用的标签"),
	}}
}

// articleCategoryGroup 声明维护文章类目的管理端路由。
func articleCategoryGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{Prefix: "article-category", GroupCode: "article_category", Routes: []RouteDef{
		GET("list", "文章类目列表", deps.ArticleCategory.List).WithDesc("按名称和启停状态分页查询文章类目"),
		POST("create", "创建文章类目", deps.ArticleCategory.Create).WithDesc("创建文章专用类目，类目名称唯一"),
		POST("update", "更新文章类目", deps.ArticleCategory.Update).WithDesc("修改类目名称、排序和启停状态，已有文章修订保留原名称"),
		POST("delete", "删除文章类目", deps.ArticleCategory.Delete).WithDesc("删除文章类目，有文章修订引用的类目只能停用"),
	}}
}

// systemGroup 需要接口权限的系统管理组。
func systemGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "system",
		GroupCode: "system",
		Children: []RouteGroupDef{
			{
				Prefix:    "config",
				GroupCode: "sysConfig",
				Routes: []RouteDef{
					GET("list", "系统参数列表", deps.SysConfig.List),
					GET("detail", "系统参数详情", deps.SysConfig.Detail),
					GET("value", "获取系统参数值", deps.SysConfig.Value),
					POST("create", "新增系统参数", deps.SysConfig.Create),
					POST("update", "更新系统参数", deps.SysConfig.Update),
					POST("delete", "删除系统参数", deps.SysConfig.Delete),
					POST("refresh", "刷新系统参数缓存", deps.SysConfig.Refresh),
				},
			},
			{
				Prefix:    "dict",
				GroupCode: "sysDict",
				Routes: []RouteDef{
					GET("type/list", "字典类型列表", deps.SysDict.TypeList),
					GET("type/detail", "字典类型详情", deps.SysDict.TypeDetail),
					POST("type/create", "新增字典类型", deps.SysDict.TypeCreate),
					POST("type/update", "更新字典类型", deps.SysDict.TypeUpdate),
					POST("type/delete", "删除字典类型", deps.SysDict.TypeDelete),
					GET("item/list", "字典项列表", deps.SysDict.ItemList),
					POST("item/create", "新增字典项", deps.SysDict.ItemCreate),
					POST("item/update", "更新字典项", deps.SysDict.ItemUpdate),
					POST("item/delete", "删除字典项", deps.SysDict.ItemDelete),
					GET("options", "字典选项", deps.SysDict.Options),
				},
			},
			{
				Prefix:    "file",
				GroupCode: "file",
				Routes: []RouteDef{
					GET("list", "文件资源列表", deps.File.List),
					GET("detail", "文件资源详情", deps.File.Detail),
					GET("folder/tree", "文件目录树", deps.File.FolderTree),
					GET("folder/stats", "目录统计信息", deps.File.FolderStats),
					POST("folder/create", "创建文件目录", deps.File.FolderCreate),
					POST("folder/update", "更新文件目录", deps.File.FolderUpdate),
					POST("folder/delete", "删除文件目录", deps.File.FolderDelete),
					POST("folder/move", "移动文件目录", deps.File.FolderMove),
					POST("update", "更新文件资源", deps.File.Update),
					POST("move", "移动文件资源", deps.File.Move),
					GET("upload/options", "文件上传能力", deps.File.UploadOptions),
					POST("upload/local", "本地上传文件资源", deps.File.UploadLocal).WithUploadBodyLimit(),
					POST("upload/credential", "获取文件直传凭证", deps.File.UploadCredential),
					POST("upload/credential/batch", "批量获取文件直传凭证", deps.File.UploadCredentialBatch),
					POST("upload/complete", "完成文件直传登记", deps.File.UploadComplete),
					POST("upload/complete/batch", "批量完成文件直传登记", deps.File.UploadCompleteBatch),
					POST("upload/multipart/init", "分片上传初始化", deps.File.MultipartInit),
					POST("upload/multipart/complete", "分片上传完成", deps.File.MultipartComplete),
					POST("upload/multipart/abort", "分片上传中止", deps.File.MultipartAbort),
					POST("delete", "删除文件资源", deps.File.Delete),
					POST("batch-delete", "批量删除文件资源", deps.File.BatchDelete),
					GET("trash/list", "文件回收站列表", deps.File.TrashList),
					POST("trash/restore", "恢复文件资源", deps.File.Restore),
					POST("trash/batch-restore", "批量恢复文件资源", deps.File.BatchRestore),
					POST("trash/destroy", "硬删除文件资源", deps.File.Destroy),
					POST("trash/batch-destroy", "批量硬删除文件资源", deps.File.BatchDestroy),

					GET("references", "文件引用列表", deps.File.References),
					POST("export", "导出文件资源", deps.File.Export),
				},
			},
			{
				Prefix:    "notification",
				GroupCode: "notification",
				Routes: []RouteDef{
					POST("send", "发送系统通知", deps.Message.Send),
				},
			},
			{
				Prefix:    "storage",
				GroupCode: "storage",
				Routes: []RouteDef{
					GET("config", "存储配置", deps.Storage.Config),
					GET("secret", "查看存储敏感信息", deps.Storage.Secret),
					POST("config", "保存存储配置", deps.Storage.Save),
					POST("test", "测试存储配置", deps.Storage.Test),
				},
			},
			{
				Prefix:    "ai-provider",
				GroupCode: "ai_provider",
				Routes: []RouteDef{
					GET("list", "AI 供应商列表", deps.AIProvider.List),
					POST("create", "新增 AI 供应商", deps.AIProvider.Create),
					POST("update", "编辑 AI 供应商", deps.AIProvider.Update),
					POST("delete", "删除 AI 供应商", deps.AIProvider.Delete),
					POST("set-default", "设为默认 AI 供应商", deps.AIProvider.SetDefault),
				},
			},
			{
				Prefix:    "sms",
				GroupCode: "sms",
				Routes: []RouteDef{
					GET("config", "短信配置", deps.SMS.Config),
					POST("config", "保存短信配置", deps.SMS.Save),
					POST("test", "测试短信发送", deps.SMS.Test).WithDesc("使用当前未保存的短信配置草稿发送测试短信，草稿不会入库"),
				},
			},
		},
	}
}

// logGroup 日志管理组
func logGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "log",
		GroupCode: "log",
		Children: []RouteGroupDef{
			{
				Prefix: "request",
				Routes: []RouteDef{
					GET("list", "请求日志列表", deps.RequestLog.List),
					GET("detail", "请求日志详情", deps.RequestLog.Detail),
					POST("export", "导出请求日志", deps.RequestLog.Export),
					GET("mask-config", "获取数据脱敏配置", deps.RequestLog.MaskConfig),
					POST("mask-config", "更新数据脱敏配置", deps.RequestLog.UpdateMaskConfig),
				},
			},
			{
				Prefix: "login",
				Routes: []RouteDef{
					GET("list", "登录日志列表", deps.LoginLog.List),
					GET("detail", "登录日志详情", deps.LoginLog.Detail),
				},
			},
		},
	}
}

// taskGroup 任务中心组
func taskGroup(deps *ControllerDeps) RouteGroupDef {
	return RouteGroupDef{
		Prefix:    "task",
		GroupCode: "task",
		Routes: []RouteDef{
			GET("list", "任务定义列表", deps.TaskCenter.TaskList),
			POST("trigger", "手动触发任务", deps.TaskCenter.Trigger),
			POST("record-policy", "更新任务记录策略", deps.TaskCenter.RecordPolicy),
			POST("operation-config", "更新任务运营配置", deps.TaskCenter.OperationConfig),
		},
		Children: []RouteGroupDef{
			{
				Prefix: "run",
				Routes: []RouteDef{
					GET("list", "任务执行记录列表", deps.TaskCenter.RunList).WithDesc("time_basis：1=创建时间（默认），2=结束时间"),
					GET("stats", "任务执行统计", deps.TaskCenter.RunStats).WithDesc("按完成时间小时桶统计，并返回失败类明细下钻的完成时间范围"),
					GET("stats/trend", "任务执行统计趋势", deps.TaskCenter.RunStatsTrend),
					GET("detail", "任务执行记录详情", deps.TaskCenter.RunDetail),
					GET("events", "任务执行事件列表", deps.TaskCenter.RunEvents),
					POST("retry", "重试失败任务", deps.TaskCenter.Retry),
					POST("cancel", "取消任务", deps.TaskCenter.Cancel),
				},
			},
			{
				Prefix: "cron",
				Routes: []RouteDef{
					GET("state", "定时任务最近状态", deps.TaskCenter.CronStateList),
					GET("incidents", "定时任务记录异常", deps.TaskCenter.CronRecordIncidents),
				},
			},
		},
	}
}
