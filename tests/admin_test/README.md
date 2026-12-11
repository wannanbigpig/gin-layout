# tests/admin_test 索引

管理端路由由 `internal/routers/admin_router.go` 中的 `AdminRouteTree()` 汇总，各大组对应的文件声明具体子组。关闭 Debug 时有 `211` 个 `/admin/v1` 接口。开启 Debug 会额外注册 `GET /admin/v1/demo`，下文按此时的 `212` 个接口统计。

## 全路由覆盖机制

`route_coverage_test.go` 从 `routers.AppRouteTree()` 动态收集路由：

- `202` 个需要 access token 的接口全部执行匿名请求并断言 `401`，其中 `37` 个仅要求登录，`165` 个还校验接口权限。
- 所有受保护 GET 和写接口再使用真实认证进入参数或业务层；写接口使用不会污染业务数据的校验载荷，少数无必填字段接口使用隔离条件。
- 其余 `10` 个接口逐个断言预期 HTTP 状态，包括 `7` 个公开接口、`2` 个使用 refresh cookie 的接口和 `1` 个使用 WebSocket ticket 的接口。

这保证每个声明接口都有真实请求入口，但不把鉴权覆盖等同于业务成功。业务写接口继续按领域补充成功、校验和状态流。

`route_scenarios_test.go` 按请求方法和路径对全部 `212` 个接口分类，其中 `166` 个归入业务流程，`29` 个归入契约边界，`17` 个归入外部依赖场景。覆盖测试检查分类是否有遗漏、重复或已删除的接口。

## 分组与测试文件

| 路由分组 | 数量 | 主要测试文件 | 业务覆盖重点 |
| --- | ---: | --- | --- |
| other / login / auth_public / common_ws | 10 | `public_routes_test.go`、`auth_routes_test.go`、`common_routes_test.go` | demo、文件公开访问、验证码、登录/刷新/登出、WS ticket |
| dashboard / dashboard_personal | 4 | `dashboard_test.go` | personal、overview、statistics、monitor 成功路径与权限边界 |
| todo_personal | 13 | `todo_test.go` | 当前用户隔离、个人待办 CRUD、分组和提醒偏好 |
| common / auth / session | 5 | `common_routes_test.go`、`auth_routes_test.go`、`session_test.go` | 上传校验、token、真实会话列表和撤销 |
| adminUser | 18 | `admin_user_test.go`、`profile_security_test.go`、`positions_test.go` | 详情、options、CRUD、资料安全、角色绑定和岗位分配 |
| permission | 3 | `permission_routes_test.go` | 列表、options、更新校验 |
| menu | 6 | `menu_test.go` | 完整 CRUD、权限同步、i18n Replace 语义 |
| role | 6 | `role_test.go` | options、完整 CRUD 和菜单授权 |
| department | 6 | `department_test.go` | 完整 CRUD 和角色绑定 |
| position | 7 | `positions_test.go` | 岗位 CRUD、选项和角色绑定 |
| product | 5 | `product_test.go` | 使用真实部门前置的完整 CRUD |
| work_order | 14 | `work_order_test.go` | 工单提交、部门队列、认领、指派和审批 |
| workflow | 8 | `workflow_test.go` | 流程草稿、预览、版本发布与停用 |
| article / article_center | 17 | `articles_test.go`、`article_taxonomy_test.go` | 文章管理 14 个，读者端列表、详情和附件 3 个 |
| tag / article_category | 8 | `taxonomy_test.go`、`article_taxonomy_test.go` | 标签和文章类目各 4 个，覆盖列表、创建、更新和删除 |
| sysConfig | 7 | `system_routes_test.go` | 完整 CRUD、缓存刷新、可见性和 i18n PATCH 语义 |
| sysDict | 10 | `system_routes_test.go` | 类型/字典项完整 CRUD、options 和 i18n PATCH 语义 |
| file | 28 | `file_resource_test.go` | 目录生命周期、列表/回收站/引用、上传、导出和对象状态接口校验 |
| export_personal | 3 | `log_routes_test.go` | 列表、摘要和详情 NotFound |
| notification | 6 | `notification_test.go` | 指定用户发送、列表、未读数、单条/全部已读和删除 |
| storage | 4 | `storage_test.go`、`system_routes_test.go` | 配置读取/保存、本地存储连通性、敏感字段校验 |
| sms | 3 | `route_coverage_test.go`、`route_scenarios_test.go` | 短信配置读写和测试发送的鉴权与参数边界 |
| log / request_log_self | 9 | `log_routes_test.go` | 全局与个人请求日志、登录日志、详情边界、导出、脱敏配置 |
| task | 12 | `task_routes_test.go` | 定义/执行/统计/趋势/cron 查询和操作参数校验 |

合计 `212` 个管理端接口。

## MySQL 与前置数据

- `TestMain` 使用测试专用配置（`config.test.yaml` 或 `GOTEST_CONFIG`），创建并初始化独占的 MySQL 临时库。启用的 Redis 连接也会改用本进程独占的实例。配置或初始化失败时整个测试包失败。
- 默认认证主体是迁移种子中的 `ID=1` 超级管理员。迁移和初始数据由测试设施自动准备。
- product 流程会读取一个真实部门作为前置；session、notification、folder 流程创建专属记录并在结束时清理。
- 所有写入数据使用唯一名称或 marker，测试不能依赖运行顺序。

## 外部依赖边界

- Redis 启用时测试 WS ticket 到 Upgrade 校验；禁用时必须返回 `ServiceDependencyNotReady`。
- queue 未在测试 Router 初始化时，导出接口允许返回 `ServiceDependencyNotReady`；可用时验证提交成功。
- storage 使用 local driver 做连通性测试；OSS 直传和分片接口只做认证/参数契约，避免操作配置中的真实 Bucket。
