# tests 目录说明

`tests` 是项目 HTTP 接口集成测试入口，以 `internal/routers.AppRouteTree()` 为路由真相。

接口数量由路由目录动态决定，根路由包含 `GET /ping`、`GET /health/readiness`，管理端路由位于 `/admin/v1`；Release 模式不注册 `GET /admin/v1/demo`。可运行 `go test ./internal/routers -run TestRouteCatalogCounts -v` 查看当前开发和发布模式的实际数量。

所有声明路由都至少会实际发起一次请求：根路由和公开路由使用显式场景，受保护路由由 `route_coverage_test.go` 自动生成鉴权用例；全部受保护 GET 和写接口还会带认证进入参数或业务处理层。新增路由若没有进入对应覆盖规则，测试会直接失败。

`admin_test/route_scenarios_test.go` 进一步要求每个管理端路由显式归类为已有业务成功或状态流、参数/NotFound/权限/幂等契约、或依赖 Redis/queue/multipart 文件系统/隔离对象存储的场景。实际数量以该文件和路由目录为准；新增路由未分类、重复分类或删除路由后遗留分类都会导致测试失败。

## 测试配置与真实 MySQL 约束

- 接口测试**只**读取测试专用配置，**不会**回退业务 `config.yaml`。
- 解析顺序：环境变量 `GOTEST_CONFIG`（或 `TEST_CONFIG`）→ 项目根 `config.test.yaml`。
- 首次准备：`cp config/config.test.yaml.example ./config.test.yaml`，填写专用测试 MySQL 实例的连接信息。`mysql.enable` 必须为 `true`，用户需要在 `go_layout_test_*` 范围内创建、迁移、读写和删除数据库的权限。
- 每个接口测试进程都会创建一个名称唯一的 `go_layout_test_*` 库，应用仓库迁移和种子，并同步内置任务、API 和权限。配置中的 `mysql.database` 保留为连接配置项，其对应数据库不会被测试读取或写入。连接或初始化失败时测试直接失败。
- 启用 Redis 或独立队列连接时，测试进程会使用自己的临时 Redis，限流计数和队列键彼此隔离。文件和日志放在各自的临时目录。
- 正常退出或初始化失败时，测试进程只回收自己创建的资源。进程被强制终止时，遗留的临时库可核对名称和归属后单独删除。

CI 提供测试 MySQL 实例，然后直接运行接口测试或 `make test-coverage`，测试进程负责准备和回收临时库。

## 目录职责

- `test.go`：管理每个接口测试进程的配置、路由和隔离资源生命周期。
- `ping_test.go`、`readiness_test.go`：根路由测试和根路由覆盖守卫。
- `admin_test/admin_test.go`：管理端 `TestMain`、请求发送、认证头和统一响应解析。
- `admin_test/route_coverage_test.go`：全部管理端声明路由的自动覆盖守卫、匿名鉴权边界和认证后 handler smoke 测试。
- `admin_test/*_test.go`：按资源域组织成功、校验、鉴权和状态流测试。
- `admin_test/test_helpers_test.go`：真实库测试数据查询、创建和清理辅助函数。

## 前置流程原则

- CRUD 流程按“创建前置数据 → 调接口 → 回读数据库/详情接口 → 更新/状态转换 → 删除或清理”执行。
- session、notification、file folder 等状态接口先创建可控且唯一的前置记录，并用 `defer` 清理。
- Redis、queue、对象存储等非 MySQL 依赖按测试 Router 的实际初始化状态断言成功、`ServiceDependencyNotReady` 或参数校验结果，不以 `Skip` 冒充通过。
- 文件直传、分片和硬删除不使用配置中的真实 OSS 做破坏性流程；这些端点当前覆盖认证和请求校验，完整对象存储生命周期应在隔离存储环境执行。

## 常用命令

```bash
# 确保根目录存在 config.test.yaml（复制 config/config.test.yaml.example）
go test ./tests/... -count=1
go test ./tests/admin_test -count=1
# 或显式指定测试配置
GOTEST_CONFIG=config.test.yaml go test ./tests/admin_test -count=1
go test ./...
make test-coverage
```

`make test-coverage` 使用全部测试统计全仓语句覆盖率，默认最低门槛为 `60%`；可通过 `COVERAGE_MIN` 和 `COVERAGE_FILE` 覆盖默认值。

## 维护规则

- 新增接口时必须补业务场景；自动路由守卫只保证最低鉴权/handler 覆盖，不能替代成功路径测试。
- 管理端接口默认放到 `tests/admin_test`，同一资源的读写和状态流放在同一个 `*_test.go` 文件。
- 测试数据必须唯一、可回读、可清理，不依赖用例执行顺序。
- 不允许恢复 MySQL fallback、数据库不可用 `Skip`、吞掉前置失败或只断言非 404。
