<div align="center">
  <img src="./docs/images/gin-layout-mark.svg" width="88" height="88" alt="Gin Layout Logo" />
  <h1>gin-layout</h1>
</div>

<div align="center">
  <strong>中文</strong> | <a href="./README.en.md">English</a>
</div>

<br />

<div align="center">
  <strong>基于 Gin 的后台管理系统脚手架</strong>
</div>

<div align="center">
  内置 JWT 双 Token 认证、RBAC 权限、请求/登录日志、文件上传、任务中心、系统通知、readiness 探针、参数校验、请求语言国际化、声明式路由和 CLI 命令体系。
</div>

<br />

<div align="center">
  <img src="https://github.com/wannanbigpig/gin-layout/actions/workflows/go.yml/badge.svg" alt="go" />
  <img src="https://github.com/wannanbigpig/gin-layout/actions/workflows/codeql.yml/badge.svg" alt="codeql" />
  <img src="https://goreportcard.com/badge/github.com/wannanbigpig/gin-layout" alt="go report card" />
  <img src="https://img.shields.io/github/license/wannanbigpig/gin-layout" alt="license" />
  <img src="https://img.shields.io/badge/Go-%3E%3D1.27.5-blue.svg" alt="go version" />
</div>

<br />

## 项目定位

`gin-layout` 提供后台管理所需的 HTTP API、异步任务和定时任务。配套的 [Vue 管理端](https://github.com/wannanbigpig/go-admin-ui) 通过后端授权加载菜单和操作按钮。项目内置工单审批、文章管理、文件中心等模块，可直接查看一个请求如何经过鉴权、业务处理、通知和审计。

> **v0.12.0** · [后端下载](https://github.com/wannanbigpig/gin-layout/releases/tag/v0.12.0) · [配套管理端](https://github.com/wannanbigpig/go-admin-ui/releases/tag/v0.12.0) · [升级与回滚说明](docs/upgrades/0.12.0.md)
>
> 本版需要空库初始化。v0.11.x 数据库与本版使用相同的迁移版本号，直接运行 `migrate up` 会跳过已更新的初始化脚本。

## 核心特性

| 能力 | 说明 |
| --- | --- |
| Auth | 内置 JWT 双 Token 登录、Access Token 校验、Refresh Token Cookie 刷新、黑名单 |
| RBAC | 管理员、角色、部门、菜单、API 权限管理 |
| Route Metadata | 声明式路由树统一生成 Gin 路由和 API 元数据 |
| Logs | 内置登录日志、请求日志、统一响应结构 |
| Workflows | 可视化审批流程、部门与岗位分派、拒绝回退、版本快照和办理历史 |
| Personal Workspace | 个人工作台、最近操作与可扩展的个人 / 业务待办 |
| File Access | 文件上传与公开 / 私有文件访问 |
| Task Center | 内置异步任务、定时任务定义、运行记录、重试与运营配置 |
| Realtime | 系统通知、WebSocket 临时票据与实时消息连接 |
| I18n | 基于 `Accept-Language` 返回错误文案与菜单标题（支持 `zh-CN` / `en-US`） |
| Health Probes | 提供 `/ping` 与 `/health/readiness`，便于存活检测与依赖就绪检查 |
| Tooling | 提供 CLI 初始化、路由同步、权限重建、迁移配套能力 |
| Hot Reload | 支持部分配置热更新，失败时保留旧实例继续运行 |

## 相关资源

- 前端项目：[go-admin-ui](https://github.com/wannanbigpig/go-admin-ui)
- 在线文档：[Apifox](https://wannanbigpig.apifox.cn/)
- 演示地址：[在线演示](https://x-l-admin.wannanbigpig.com/)
- 命令与任务文档：[docs/COMMANDS_AND_TASKS.md](./docs/COMMANDS_AND_TASKS.md)
- 迁移命令详解：[docs/MIGRATE_COMMANDS.md](./docs/MIGRATE_COMMANDS.md)
- 前后端兼容与版本策略：[docs/COMPATIBILITY.md](./docs/COMPATIBILITY.md)

## 快速开始

### 1. 环境要求

- `Go >= 1.27.5`
- `MySQL >= 8.0`
- `Redis >= 6.2`（可选；启用 WebSocket ticket、Redis 缓存驱动、队列或分布式锁时需要）

### 2. 安装项目

```bash
git clone https://github.com/wannanbigpig/gin-layout.git
cd gin-layout
go mod download
```

本地依赖可用 `make dev-up` 启动。`docker-compose.dev.yml` 将 MinIO API 映射到宿主机 `9000`，控制台映射到 `9002`（容器内仍为 `9001`），避免与本项目 API 默认端口 `9001` 冲突。

### 3. 配置项目

源码运行时建议带上 `GO_ENV=development`。未显式传入 `-c` 时：

- 开发模式会把当前工作目录下的 `config/config.yaml.example` 自动复制为项目根目录 `config.yaml`
- 非开发模式会在可执行文件同级查找 `config.yaml`，若不存在则尝试从同目录 `config.yaml.example` 复制

首次运行先复制配置文件，再修改数据库连接、启用 `mysql.enable=true`，并配置 `jwt.secret_key`；迁移和接口同步命令会使用这个配置：

```bash
cp config/config.yaml.example config.yaml
```

最小配置示例：

```yaml
app:
  app_env: local
  debug: true
  language: zh_CN
  trusted_proxies:
    - 127.0.0.1
  watch_config: false
  # allow_degraded_startup: false

jwt:
  ttl: 1800
  refresh_ttl: 0
  refresh_token_ttl: 604800
  refresh_cookie_name: refresh_token
  refresh_cookie_path: /admin/v1/auth
  refresh_cookie_same_site: Lax
  refresh_cookie_secure: false
  secret_key: change-me-to-a-random-secret

mysql:
  enable: true
  host: 127.0.0.1
  port: 3306
  database: go_layout
  username: root
  password: your_password

redis:
  enable: true
  host: 127.0.0.1
  port: 6379
  password: ""
  database: 0

queue:
  enable: true
  use_default_redis: true
  namespace: go_layout
  concurrency: 8
  strict_priority: false
  queues:
    critical: 4
    default: 2
    audit: 2
    export: 2
    low: 1
  audit_max_retry: 3
  audit_timeout_seconds: 10
```

注意：

- `jwt.secret_key` 为必填项，不能为空
- `jwt.refresh_ttl` 已废弃，当前双 Token 方案实际使用 `jwt.refresh_token_ttl` 和 `jwt.refresh_cookie_*`
- 如果只启动 API、不启用异步任务，可以把 `queue.enable` 设为 `false`
- 如果 `queue.enable=true` 但不想复用 `redis.*`，请把 `queue.use_default_redis` 设为 `false`，并补齐 `queue.redis.*`
- 文件存储驱动和敏感存储参数保存在独立实体表 `sys_storage_config`，后台通过 `/admin/v1/system/storage/*` 管理；`config.yaml` 主要负责基础依赖与进程级配置

### 4. 执行迁移并同步接口

以下初始化命令仅用于全新空库。v0.11.x 及更早版本没有原地升级路径，需要保留数据时请继续使用旧程序和旧库。已确认按 v0.12.0 基准重建的开发库可跳过初始化。[v0.12.0 数据库切换说明](docs/upgrades/0.12.0.md)

```bash
go run main.go -c ./config.yaml command migrate check
go run main.go -c ./config.yaml command migrate up
go run main.go -c ./config.yaml command api-route -y
go run main.go -c ./config.yaml command task sync-definitions
```

迁移执行完成后会写入一套默认基础数据，其中包含超级管理员账号 `super_admin / 123456`。仅建议用于本地初始化，首次登录后请立即修改密码；个人改密必须提供当前密码，成功后会撤销该用户的全部既有会话。

迁移文件创建、时间戳命名规范、`down/goto/force/version` 等详细说明见：[docs/MIGRATE_COMMANDS.md](./docs/MIGRATE_COMMANDS.md)。

### 5. 启动服务

```bash
GO_ENV=development go run main.go -c ./config.yaml service
```

需要显式指定监听地址或端口时：

```bash
GO_ENV=development go run main.go -c ./config.yaml service -H 127.0.0.1 -P 9001
```

如果启用了 `queue.enable=true`，还需要单独启动 worker：

```bash
GO_ENV=development go run main.go -c ./config.yaml worker
```

本地开发如需热更新，项目已提供 Air 配置：

```bash
go install github.com/air-verse/air@latest
make dev-service
```

如果启用了 `queue.enable=true`，worker 也可以单独使用热更新：

```bash
make dev-worker
```

开发定时任务时，在项目根目录的另一个终端启动 `cron`。

```bash
make dev-cron
```

启用 `queue.enable=true` 后，也可以在项目根目录并行启动 `service`、`worker` 和 `cron`。

```bash
make -j3 dev-service dev-worker dev-cron
```

注意：

- `make dev-service` 使用根目录的 [`.air.toml`](./.air.toml) 启动 API 服务热更新。
- 三个 Air 入口都会显式传入 `-c ./config.yaml`，请先确保项目根目录已存在 `config.yaml`。
- `make dev-worker` 使用 [`.air.worker.toml`](./.air.worker.toml) 启动 worker 热更新，二进制和构建日志与 service 隔离，避免互相覆盖。
- 不要在运行 `make dev-worker` 的同时，再手动执行 `go run main.go worker` 或启动其他 worker 进程，否则会出现多个 worker 并发消费同一队列。
- worker 热更新会重启进程，执行中的任务可能被队列机制重试一次；这是开发环境的预期行为。
- `make dev-cron` 使用 [`.air.cron.toml`](./.air.cron.toml)。保存 Go 源文件后，Air 会重新编译，向旧 `cron` 发送 `SIGINT`，并给它最多 12 秒退出。切换前先停止手动启动的 `cron` 并等它退出，避免重复调度。

### 6. 验证服务

```bash
curl http://127.0.0.1:9001/ping
curl http://127.0.0.1:9001/health/readiness
```

- `/ping` 返回 `pong`，说明 HTTP 进程已正常启动
- `/health/readiness` 返回 `ready=true`，说明当前配置下需要的依赖已经就绪

## 设计思路

### 声明式路由优先

后台路由维护在一棵声明式路由树中，入口位于 `internal/routers/admin_router.go` 的 `AdminRouteTree()`。`internal/routers/catalog.go` 会一次性编译完整路径、分组、安全策略和 Handler 链，Gin 注册、API 元数据同步与 OpenAPI 都复用该 Catalog，避免多套递归逻辑长期分叉。

安全策略声明在路由组上，子路由默认继承。`api.is_auth` 仍保留为 `0/1/2` 兼容投影并由 `api-route` 同步，不允许在接口权限编辑页修改；新增路由时应选择 `SecurityPublic`、`SecurityRefreshCookie`、`SecurityWebSocketTicket`、`SecurityAccessToken` 或 `SecurityAccessTokenPermission`。

`Any("item", "接口名称", handler)` 调用 Gin 原生 `Any` 注册。所有匹配的方法共用一条 `method=ANY` 的 API 记录和一项权限。审计日志记录实际请求方法，`OPTIONS` 沿用全局 CORS 处理。同一路径需要按方法分别授权时，分别声明 `GET`、`POST` 等路由。

#### HTTP 限流

Gin 引擎在解析身份后执行全局规则 `api-throttle`。已验证会话按用户 ID 计数，其余按客户端 IP 计数。每个身份对每个 HTTP 方法和路由模板在任意连续一分钟内最多请求 60 次。例如，`GET /file/a` 和 `GET /file/b` 匹配同一条 `GET /file/:uuid` 路由时，共用这 60 次额度。密码登录、短信登录和登录验证码发送各自使用默认额度。短信验证码发送还受业务层配额控制。

```go
const apiThrottle = "api-throttle"

named := middleware.NamedFor(catalog.ExcludesMiddleware)
middlewares := []gin.HandlerFunc{
    // ... 身份和语言解析等已有中间件
    named(apiThrottle, middleware.RateLimit(60, time.Minute)),
    // ... 后续中间件
}
engine.Use(middlewares...)
```

路由或路由组可以用 `WithoutMiddleware("api-throttle")` 排除全局限流，子路由继承组的排除声明。要替换规则，先按名排除，再用 `UseMiddleware` 或 `UseNamedMiddleware` 挂载新规则。直接追加的规则与继承的规则同时生效。组内默认各接口独立计数，第三个参数传 `true` 时，继承该规则的接口共享额度，例如 `middleware.RateLimit(20, time.Minute, true)`。超过额度时返回 HTTP `429`，`Retry-After` 表示需要等待的秒数。

滑动窗口在放行和拒绝时都返回以下响应头。

| 响应头 | 含义 |
| --- | --- |
| `X-RateLimit-Limit` | 该规则在一个窗口内允许的请求数。 |
| `X-RateLimit-Remaining` | 本次检查后剩余的请求次数。 |
| `X-RateLimit-Reset` | 下一份额度恢复的时间，使用 GMT 的 HTTP-date 格式，向上取整到秒。 |

规则叠加时，放行响应展示剩余额度最少的规则。剩余次数相同则取恢复较晚的规则。限流返回的 `429` 展示实际拦截请求的规则，并通过 `Cache-Control: no-store` 禁止缓存。允许的跨域请求可读取这三个响应头和 `Retry-After`，包括携带凭证或使用自定义 `app.cors_expose_headers` 列表的请求。

默认部署中，`permission` 组沿用全局的 60 次额度。下面的示例将组内每个接口设为每分钟 20 次，`list` 单独设为每分钟 10 次。

```go
group := RouteGroupDef{
    Prefix:    "permission",
    GroupCode: "permission",
    Routes: []RouteDef{
        POST("update", "更新接口", deps.Api.Update),
        GET("list", "接口列表", deps.Api.List).
            WithoutMiddleware(apiThrottle).
            UseMiddleware(middleware.RateLimit(10, time.Minute)),
        GET("options", "接口选项", deps.Api.Options),
    },
}.WithoutMiddleware(apiThrottle).
    UseNamedMiddleware(apiThrottle, middleware.RateLimit(20, time.Minute))
```

限流使用 `cache.driver`。默认的 `memory` 让每个 API 实例独立计数，`redis` 让多个实例共享额度。运行中 Redis 限流请求失败时，当前实例使用本地内存滑动窗口。切换驱动后需重启进程。

全局规则的 Redis 计数键使用稳定的挂载标识 `engine:api-throttle`。从旧版本滚动升级时，新旧实例分别计数；最后一个旧实例停止后，旧窗口内的请求会在一分钟内过期。

旧 Go 路由声明若需保留每秒补充 20 个令牌、突发容量 40 的行为，请将 `RateLimit(20, 40)` 改为 `middleware.TokenBucket(20, 40)`。新版 `RateLimit` 的第二个参数是 `time.Duration`，裸整数 `40` 表示 40 纳秒。

从旧版本升级时可移除 `app.rate_limit_driver`、`app.rate_limit_enabled`、`app.rate_limit_rps`、`app.rate_limit_burst` 和 `app.login_rate_limit_*`。原先仅为限流启用 Redis 的部署，如需继续共享额度，应将 `cache.driver` 设为 `redis`，业务缓存也将使用 Redis。

### 数据库关系是权限真相

当前权限模型采用“数据库关系为真相，Casbin 负责最终接口判定”的方式。角色、部门、菜单和 API 的业务关系以数据库为准，`rebuild-user-permissions` 命令会按这些关系重建用户最终 API 权限。

账号开启 `is_super_admin` 后拥有全部管理功能和全部部门的数据权限，无需绑定角色。默认账号 ID 1 的超级管理员身份和直接角色绑定均为只读。其他管理员可以显式提交 `role_ids: []` 清空直接角色，部门与岗位继承的角色继续生效。

岗位管理使用全局岗位目录。进入「权限管理 → 岗位管理」维护岗位和绑定的角色，再从管理员列表的「分配岗位」选择所属部门。一次保存只替换该人在一个部门的岗位，传空数组可解除该部门全部任职。岗位停用会停止授予权限并保留任职记录；离开部门后再次加入需重新分配岗位。岗位仍有人员任职时不能删除。

岗位授予的角色与个人、部门角色合并去重。对接入数据范围的业务接口，岗位带来的操作以任职部门为上限；同一个人在甲部门的编辑权限不会借用乙部门的查看范围。未区分部门的系统功能（如系统参数）仍按其全局语义授权。角色预览显示菜单、按钮、角色数据范围和受影响人数。岗位是唯一授权来源时，不能把任职期间的权限写成账号直接角色或部门长期角色。岗位、文章及其目录已纳入 v0.11.0 的初始化基准。新库执行 `command migrate up` 和 `command api-route -y` 后，再启用各服务实例。


新库初始化时创建默认管理员账号和默认部门，初始账号的直接角色列表为空。

### 多实例鉴权与撤权

- **JWT 会话校验**先查 Redis 黑名单，命中就拒绝请求。未命中时仍查 MySQL，确认会话存在且未被撤销。Redis 连接失败后，该实例在 **3 秒**内直接查 MySQL。冷却到期后仅一个请求尝试读取 Redis，其余并发请求继续查库。读取成功即恢复使用 Redis，再次连接失败则重新计时。无法确认会话有效时拒绝请求。退出登录或踢下线一旦在 MySQL 中撤销了会话，下一次会话校验就会拒绝该 JWT。
- **Casbin 接口鉴权**在每个 `service` 实例本地执行。鉴权先读 Redis 中的权限版本，本地版本落后就从 MySQL 加载新策略再判定。Redis 版本键缺失或存在待提交标记（`dirty`）时直接查 MySQL。Redis 读取失败后，权限版本查询也在 **1 秒**内直接回源。同一实例通过 `singleflight` 合并并发的版本查询。无法取得所需版本或加载策略时拒绝请求。

撤权时，权限规则与全局版本在同一个 MySQL 事务中提交。写入实例会在提交前尝试设置 Redis 的 `dirty` 标记，提交后更新共享版本并通知其他实例刷新。行级数据权限使用同一版本，在计算和回填缓存后复核。部门树变更也在事务中推进版本。

**只有写入实例连不上 Redis 时**，撤权接口仍可在 MySQL 提交成功后返回成功。其他实例此时可能继续按 Redis 中的旧版本放行。版本键的 TTL 和各实例从 MySQL 刷新策略的周期均为 **30 秒**。从撤权接口返回成功算起，通常在约一个刷新周期内生效，实际时间取决于剩余 TTL 和策略加载耗时，前提是数据库读取成功。双实例测试中，另一实例使用同一枚 JWT 首次返回 `403` 的时间分别为 28.1、19.3 和 9.2 秒。如果断开 Redis 的是鉴权实例，它会直接从 MySQL 读到已提交的撤权。

`init_table` 创建权限版本表 `permission_policy_versions`，`init_data` 写入初始版本。缺少该表时，服务会拒绝需要权限判定的请求并记录错误。

### 文章管理和站内阅读

在「内容管理 → 文章管理」保存 Markdown 工作稿，点击「发布」送审。审核通过后，该修订按设置的阅读范围生效。审核人须与编辑人、提交人不同，并同时拥有 `article:approve` 和相应范围的发布权限。公开发布用 `article:publishPublic`，部门范围发布用 `article:publish`。作者可根据退回意见修改后再发。改稿、送审和退回期间，读者仍可查看前一份发布版。

在「内容管理 → 文章标签」维护文章标签，在「内容管理 → 文章类目」维护文章专用类目。文章可选一个类目及多个 `article` 标签。编辑人员用文章权限加载候选项，标签维护另授 `articleTag:*` 的对应权限。已发布版本和历史修订保留各自的类目、标签名称。停用项可以保留在原稿中，新增选择只显示启用项。其他业务接入时复用同一张标签表、目录服务和管理组件，详见[业务标签接入规范](docs/BUSINESS_TAGS.md)。

新文章默认公开，发布后所有登录用户均可在「文章中心」阅读。发布范围也可以设为仅归属部门或指定部门，仅相应部门成员可读。文章中心的列表、正文和附件接口均需登录。

| 方法与路径 | 用途 |
| --- | --- |
| `GET /admin/v1/article-center/list` | 分页查询本人可读的已发布文章，支持 `page`、`per_page`、`keyword`、`category_id`、`tag_id` 及历史类目名称 `category` |
| `GET /admin/v1/article-center/detail?id=12` | 读取当前发布版本的 Markdown 正文和附件清单 |
| `GET /admin/v1/article-center/attachment?id=12&uuid=…` | 按该文章当前发布版本的阅读范围读取附件，正文中的嵌图使用 `attachment:UUID` 引用 |

使用对象存储时，文章附件使用私有桶，客户端通过文章附件接口读取。

文章下架后，读者不能再从文章中心访问正文和附件。重新发布为部门可见时，正文和附件同步采用新的部门范围。

### 工单中心与流程管理

在「工单管理 → 流程管理」选择预置流程或新建模板，配置申请部门和表单字段，再用[流程设计器](https://github.com/wannanbigpig/go-admin-ui/blob/master/docs/images/workflow.png)连接节点。通过路径从申请表单出发，依次经过全部审批节点后到达结束，每个审批节点只经过一次。每个节点还可以配置一条拒绝线。

节点可跟随申请部门，也可固定到指定部门。经办人规则支持指定人员、指定岗位和部门受理队列。指定人员失去办理资格时，同部门备用岗位的合格成员可以接手。发布前可按申请部门预览候选人。

| 拒绝线指向 | 工单如何流转 |
| --- | --- |
| 此前的审批节点 | 从该节点重新审批，保留此前的办理记录。 |
| 申请表单 | 进入退回补充状态。重新提交后，从原流程版本的第一步开始审批。 |
| 结束，或未配置拒绝线 | 以拒绝状态办结。 |

工单提交时固定已发布版本。后续发布或停用只影响新申请。合格经办人可认领工单，主管可指派或转派。申请人不能审批自己的申请。系统在办理时复核资格，并在每次读取私有附件时检查访问权限。

**删除流程**需要 `workFlow:delete` 权限。调用 `POST /admin/v1/workflow/delete` 时提交当前 `id` 和 `version`。请假、报销、采购和通用协作四种预置流程不可删除。自建流程还有流转中或退回补充的工单时也不能删除。软删除后，系统保留流程编码、已发布版本和历史工单。

### 业务缓存

`cache.driver` 默认为 `memory`，每个进程保存自己的缓存。负载均衡部署时，在所有 `service`、`worker` 和 `cron` 的 `config.yaml` 中使用相同的配置。将 `redis.internal` 替换为共享 Redis 主机，并在每个进程的环境中设置生产 Redis 密码 `REDIS_PASSWORD`。

```yaml
app:
  app_env: production
cache:
  driver: redis
redis:
  enable: true
  host: redis.internal
  port: 6379
  password: ${REDIS_PASSWORD}
  database: 0
queue:
  namespace: go_layout_prod
```

各进程连接同一 MySQL 业务库、同一 Redis 实例及逻辑库。`app.app_env`、`queue.namespace` 和 `redis.database` 共同确定内部 Pub/Sub 通道名。所有实例共享同一个 JWT 签名密钥（`jwt.secret_key`），并为 `security.credential_encryption_key` 配置另一个各实例一致的密钥。

切换驱动后重启各进程。选择 Redis 时，三类进程都在启动前检查连接，失败就退出，即使已允许 HTTP 降级启动。运行中 Redis 断连会使 readiness 返回未就绪。已到达实例的普通缓存查询可以回源 MySQL。系统参数的运行时规则在启动时加载，收到通知后刷新，并每 30 秒回源校准。滚动升级若改变通道命名，旧版与新版会收不到彼此的通知，应协调重启全部进程后再恢复流量。

API 元数据兼容历史 Hash `api_info_map`，请为不同部署分配独立逻辑库。内存模式下，每个进程的 API 元数据条目从本地回填起 30 秒过期。其他进程修改元数据后，本实例在条目过期前仍可能读到旧值。Redis 模式在更新后整体替换路由快照，并设置 30 秒固定过期时间，以补偿写实例偶发断线。普通系统参数的内部读取使用业务缓存。管理端按键读取参数值时，从同一条 MySQL 记录获取值和敏感标记，避免缓存故障期间沿用旧的公开状态。审计脱敏规则仍由各进程接收通知并每 30 秒校准。HTTP 限流与业务缓存共用驱动。队列与分布式锁使用各自的配置。

新增查询缓存时，在 service 中调用 `cache.GetOrLoad(ctx, cache.Default(), cache.Key(...), ttl, load)`。键应包含所有影响结果的维度，数据库事务提交后删除受影响的键。普通查询允许并发旧读在 TTL 内回填，权限敏感结果沿用共享版本并在回填后复核。

### 配置热更新是分级的

项目支持配置热更新，但不是所有配置都会在运行中立即生效。支持热更新的资源会尝试重建；如果重建失败，会继续保留旧实例运行，避免把服务直接打挂。

### 请求语言驱动文案

项目会在请求链路读取 `Accept-Language`（当前支持 `zh-CN` / `en-US`），并做归一化与降级处理：

- 错误码文案：按请求语言返回；无法识别时降级到默认语言（`zh-CN`）。
- 参数无效、配置缺失、资源状态冲突、权限不足等可预期业务错误返回明确且可国际化的安全文案；未分类异常、数据库/SQL 错误、凭据和供应商原始响应只记录到服务端日志，对客户端统一返回通用服务端错误，避免泄露内部信息。
- 菜单列表/用户菜单树：仅返回 `title`，由后端按请求语言解析后返回。
- 菜单详情：返回 `title_i18n`（用于前端编辑回填），不返回 `title`。
- 菜单新增/编辑：写接口使用 `title_i18n`，目前支持 `zh-CN` 与 `en-US`，两者至少一种非空。

## 常用命令

查看帮助：

```bash
go run main.go -h
go run main.go command -h
go run main.go service --help
```

常用命令：

| 命令 | 说明 |
| --- | --- |
| `go run main.go version` | 输出当前版本号 |
| `go run main.go -c ./config.yaml service` | 启动 API 服务 |
| `go run main.go -c ./config.yaml service -H 0.0.0.0 -P 9001` | 显式指定监听地址与端口 |
| `go run main.go -c ./config.yaml worker` | 启动 Asynq 异步任务消费进程 |
| `go run main.go -c ./config.yaml cron` | 启动定时任务 |
| `go run main.go command demo` | 运行示例命令 |
| `go run main.go -c ./config.yaml command gen --from=docs/examples/scaffold-product.yml --dry-run` | 从随仓示例预览 CRUD 生成文件；正式生成时去掉 `--dry-run` |
| `go run main.go -c ./config.yaml command gen-openapi` | 从声明式路由 Catalog 生成 `docs/openapi.yaml` |
| `go run . command release-check` | 校验发布版本、API 和错误码变更。v0.11.0 → v0.12.0 的基准切换逐份校验包含岗位、文章、目录和工单流程的四份初始化 SQL。后续版本与上一发布标签逐文件比对，改写或删除历史迁移会失败。 |
| `go run main.go -c ./config.yaml command api-route -y` | 扫描声明式路由树并重建 `api` 路由表 |
| `go run main.go -c ./config.yaml command rebuild-user-permissions -y` | 按数据库关系重建用户最终 API 权限 |
| `go run main.go -c ./config.yaml command init-system` | 清空当前配置数据库对象并重建系统数据 |
| `go run main.go -c ./config.yaml command task sync-definitions` | 非破坏性同步内置任务定义到 `task_definitions` |
| `go run main.go -c ./config.yaml command task scan-async` | 扫描异步任务注册与任务定义镜像 |
| `go run main.go -c ./config.yaml command task scan-cron` | 扫描定时任务定义与任务定义镜像 |
| `go run main.go -c ./config.yaml command migrate check` | 校验迁移文件命名与 up/down 配对 |
| `go run main.go -c ./config.yaml command migrate up` | 执行全部未应用迁移 |
| `go run main.go -c ./config.yaml command migrate down 1` | 回滚 1 个迁移版本 |

如果配置文件不在默认位置，可以显式指定：

```bash
go run main.go -c /path/to/config.yaml service
go run main.go -c /path/to/config.yaml command init-system
```

迁移命令完整参数见：[docs/MIGRATE_COMMANDS.md](./docs/MIGRATE_COMMANDS.md)。

补充说明：

- CRUD 生成器的 `--table` 要求唯一的自增整数主键 `id`，以及日期时间列 `created_at`、`updated_at`。有 `deleted_at` 的表使用整数时间戳软删除，`0` 表示未删除。缺少该列时生成不可恢复的物理删除。YAML 新建表仍使用软删除。
- `api-route`、`rebuild-user-permissions` 默认会二次确认；自动化场景可以显式加 `-y`
- `init-system` 是高危重置命令，会清空当前配置数据库对象并重建系统数据；执行前会用红色提示当前环境、MySQL host、port、database、username、table_prefix，并要求确认已备份和输入当前库名
- `init-system -y` 只跳过普通确认，不能单独跳过高危确认；自动化场景必须同时传入 `--backup-confirmed --confirm-database <mysql.database>`，例如：

```bash
go run main.go -c ./config.yaml command init-system -y --backup-confirmed --confirm-database go_layout_test
```

- 新增内置异步任务或定时任务上线后，不要执行 `init-system`；使用 `command task sync-definitions` 同步任务定义，再用 `scan-async` / `scan-cron` 检查任务是否已在表中。同步只更新代码定义字段，会保留线上 `status`、`cron_spec`、是否允许手动触发、是否允许重试和记录策略等运营配置。
- v0.12.0 保留 `init_table` 与 `init_data` 两组初始化文件的原名。前者建表及索引，后者写入默认业务数据。旧库游标可能与新库相同，禁止使用 `migrate force` 切换基准。

## 配置说明

### 配置查找顺序

配置文件查找顺序：

1. 显式传入 `-c` / `--config`
2. `GO_ENV=development` 时，使用当前工作目录的 `config.yaml`
3. 若第 2 步缺失，则尝试从当前工作目录的 `config/config.yaml.example` 复制生成
4. 非开发模式下，使用可执行文件所在目录的 `config.yaml`
5. 若第 4 步缺失，则尝试从可执行文件同级的 `config.yaml.example` 复制生成

### 主要配置项

| 配置项 | 说明 |
| --- | --- |
| `app.base_path` | 日志、上传文件等本地路径的基础目录；未配置时默认按 `GO_ENV` 选择（development=当前工作目录，其他=可执行文件目录） |
| `app.max_request_body_mb` | 普通 API 请求体上限，默认 `16` MB |
| `app.request_body_read_timeout`、`app.upload_body_read_timeout` | 读取完整请求体的时限，普通 API 默认 `30s`，本地上传默认 `5m` |
| `app.max_upload_body_mb` | 本地 `multipart` 上传的整个请求体上限，默认 `256` MB；包含全部文件和表单字段，不替代 `storage.max_file_size_mb` 的单文件限制 |
| `app.allow_degraded_startup` | 仅对 `service` 生效，允许依赖未就绪时启动 HTTP 服务。显式选择 Redis 缓存时仍须通过 Redis 启动检查 |
| `app.base_url` | 文件访问 URL 前缀，用于生成公开文件地址 |
| `app.trusted_proxies` | 受信任代理地址或网段，影响 `ClientIP()` 与日志 IP |
| `jwt.secret_key` | 必填；生产环境不能使用弱占位值 |
| `security.credential_encryption_key` | 保存短信、OSS 等业务凭据前必填的独立随机主密钥，建议通过 `${CREDENTIAL_ENCRYPTION_KEY}` 注入；各用途使用独立派生密钥，所有实例必须一致，变更需协调重启并迁移 `enc:v1` 密文 |
| 系统配置 → 登录安全（`auth.session_limits`） | 新登录默认访问令牌和闲置 120 分钟、刷新令牌 1440 分钟、连续登录上限 4320 分钟、提前提醒 3 分钟（0 关闭）。刷新不延长闲置和总时限。登录使用系统参数覆盖 `jwt.ttl` 和 `jwt.refresh_token_ttl`，Cookie 属性仍由 `jwt.refresh_cookie_*` 决定。 |
| `mysql` | 使用 utf8mb4 和固定业务表名，table_prefix 必须为空。不同部署使用独立数据库。 |
| `mongodb` | 可选 MongoDB 连接，默认关闭，配置变更在进程重启后生效 |
| `cache.driver` | 业务缓存与 HTTP 限流共用的驱动，默认 `memory`，选择 `redis` 可跨实例共享，切换后重启进程 |
| `redis` | 共享 Redis 连接、黑名单和分布式锁配置 |
| `queue.use_default_redis` | `true` 复用 `redis.*`；`false` 时改用 `queue.redis.*` 独立连接 |
| `queue` | Asynq 异步任务开关、队列命名空间、并发度、优先级和审计日志重试策略 |
| `storage` | 运行时文件存储配置保存在独立实体表 `sys_storage_config`，由 `/admin/v1/system/storage/*` 管理；OSS AccessKey Secret 以 `enc:v1` AES-256-GCM 密文保存 |
| `todo.reminder_enabled` / `todo.reminder_sms_enabled` / `todo.reminder_catchup_minutes` | 待办提醒总开关、短信渠道总开关和 Cron 停机后的逾期补偿窗口，保存在 `sys_config`；短信默认关闭，提前时间由个人提醒偏好控制 |
| `logger` | 日志输出、切割和保留策略 |

文件日志由独占日志路径的进程负责写入和轮转。`service`、`worker`、`cron` 或同一命令的多个实例共用配置时，后启动的进程在路径已被占用时写入 `stderr`，并输出一条诊断。重启或变更日志配置会重新尝试获取日志路径。若每个实例都需要文件日志，请为每个实例配置不同的 `logger.file_name`。也可统一使用 `logger.output: stderr`，交给容器或进程管理器采集。日志旁的 `*_process_lock` 文件在进程退出后会保留，系统会自动释放锁。

如果通过 Nginx、Ingress 或负载均衡转发请求，需要同步配置 `app.trusted_proxies`，否则客户端 IP 可能记录不准确。

### 使用 MongoDB

本地 MongoDB 可用 `export MONGODB_URI='mongodb://127.0.0.1:27017'` 设置连接地址，然后在 `config.yaml` 中启用连接。

```yaml
mongodb:
  enable: true
  uri: ${MONGODB_URI}
  database: gin_layout
```

重启进程后，`data.InitData()` 创建共享连接池并通过 Ping 检查连接。业务代码通过 `data.MongoDB()` 取得配置指定的数据库，未启用或初始化失败时返回 `nil`。若开启降级启动且首次连接失败，可在 MongoDB 恢复后重新调用 `data.InitData()` 或重启进程。退出时由 `data.Shutdown()` 统一关闭连接。

下面的示例沿用调用方的上下文，将写入 `request_logs` 的超时设为两秒。项目现有的请求日志仍写入 MySQL。

```go
import (
	"context"
	"errors"
	"time"

	"github.com/wannanbigpig/gin-layout/data"
)

func insertRequestLog(ctx context.Context, requestID string) error {
	db := data.MongoDB()
	if db == nil {
		return errors.New("MongoDB is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	_, err := db.Collection("request_logs").InsertOne(ctx, map[string]any{
		"request_id": requestID,
		"created_at": time.Now().UTC(),
	})
	return err
}
```

### Worker 与 Cron

- `service`、`worker`、`cron` 是三类进程角色；扩容 API 时只增加 `service` 实例，不要把它们理解为三个 API 实例。
- `service` 负责提供 HTTP API。
- `worker` 负责消费 Asynq 异步任务，当前内置了请求审计日志落库、请求日志导出、文件资源导出 3 类任务。多个 `worker` 可以连接同一 Redis、使用相同 `queue.namespace` 和队列配置并发消费；正常情况下同一任务只交给一个实例。Asynq 仍是至少一次语义：请求审计以 `request_id` 唯一键 upsert；导出记录通过数据库条件更新和 `TaskID:attempt:N` 执行 token 领取执行权，同一 `task_run_id` 的异常并发只有一个初始执行者，同一 Task ID 的后续尝试可接管旧尝试释放或遗留的 `running` 状态。超时收尾使用独立短超时的上下文落库，并由 Asynq `ErrorHandler` 补偿无需等待 handler 返回的超时；状态更新校验 attempt/token，迟到的旧尝试不得覆盖新尝试。导出结果采用首个成功提交者获胜，未采用的临时文件会立即清理，清理失败则保留带过期时间的文件记录供定时任务重试。完成导出时会在记录中固化文件过期时间，导出列表展示导出总条数和实时已处理条数；到期后接口返回 `file_expired=true`、`download_ready=false`，前端显示“已过期”而不再提供下载。对象上传成功但后续数据库步骤失败时会补偿删除，删除失败的对象行标记为 `delete_failed`。对象存储与数据库仍不是同一事务，进程若恰好在对象上传后、补偿逻辑运行前被强制终止，仍需依赖对象存储生命周期或独立的对象对账能力；当前 `cron:clean-expired-files` 只处理已有 `upload_files.expires_at` 的记录，不能覆盖这个极窄窗口。WebSocket 实时提醒不作为交付凭据，最终状态以消息列表和导出记录为准。
- 使用导出能力时，`queue.queues` 必须包含可消费的 `export` 队列，并运行 `worker`；仅注册任务或启动 `service` 不会消费导出任务。
- 导出文件由顶部“我的导出”独立页面承接，不属于任务运维 Tab。`GET /admin/v1/system/export/list` 和 `detail?public_id=<UUID>` 只要求登录并在服务端限定当前用户；提交导出只返回随机 `public_id` 和状态，个人列表/详情、进度推送和结果通知不暴露任务执行 ID、队列或原始异常。任务运维中的执行记录继续供有权限的管理员排障。v0.11.0 的初始化迁移为 `sys_export_records.public_id` 创建唯一索引，新安装后运行 `command api-route -y` 同步接口认证元数据。公开编号用于识别和反馈问题，不代替登录及文件所有者校验。
- 请求日志与文件资源导出提交前会按导出筛选条件检查是否有记录；空集返回业务码 `NoExportData`（`10004`，暂无需要导出的数据），不会创建任务或导出记录。该检查不冻结数据，若记录在提交后发生变化，最终导出仍以 worker 执行时为准。
- `queue.enable=false` 时，不需要启动 `worker`；请求审计日志由 service 进程内的有界缓冲批量异步落库。缓冲满且存储健康时，新条目使用固定超时的同步写入兜底；存储已故障时不会让每个业务请求持续阻塞在 DB 上，而是计数并限频告警溢出丢失。导出类异步能力会随之不可用。
- `cron` 负责定时任务调度；代码内置任务会同步到 `task_definitions`，后台运营配置中的 `status/cron_spec/allow_manual/allow_retry` 会作为运行时真相，并通过进程缓存和 `cron_task_states` 维护最近同步/执行状态。普通 cron 的失败记录在允许重试时沿原 handler 手动执行，不依赖 Asynq；高危 cron 不允许开启重试，必须通过手动触发完成风险确认并获取分布式锁。
- `cron:todo-reminder` 默认每分钟扫描临期与最近逾期的待办。站内提醒先持久化到 `sys_messages`，再通过 WebSocket/Redis 通知在线客户端；可选短信先与业务事务一起写入 `sms_deliveries`，再由本次及后续扫描发送。`tdr:v1:{todo_id}:{due_at}:{type}` / `tds:v1:{todo_id}:{due_at}:{type}` 幂等键保证重复扫描不会重复创建同一提醒周期。明确失败最多尝试 3 次；供应商结果未知或进程在发送中断时转为 `10`（结果未知），不自动重试以避免重复计费。`accepted` 只表示供应商 API 已接受，不是手机送达回执。修改截止时间会进入新的提醒周期，完成、取消、关闭短信偏好、用户禁用/删除或手机号失效会取消未发送短信。每批预查渠道投递记录，已处理周期不再逐条加锁和重复插入。个人提前时间支持 0–43200 分钟，0 表示到期时提醒。补偿窗口设为 0 时，零提前量的待办仍会在每分钟扫描时覆盖上一自然分钟及本分钟内已到期的事项，更早的积压不补发。短信全局总开关关闭时，待发和重试记录暂停，不消耗发送预算或尝试次数，重新开启后恢复。发送前重新读取当前提前时间，尚未进入临期窗口的记录保留，等待窗口到达或偏好再次调整；到期后按逾期提醒周期处理。新用户的个人提前量默认为 1440 分钟，原系统级设置保留为隐藏项。
- 演示定时任务初始化默认关闭。
- 不要把同一个周期任务同时注册到 `cron` 和 `worker` 体系里，否则会重复执行。
- 当前版本必须只运行一个 `cron` 实例。普通任务只有进程内 `WithoutOverlapping` 保护，多实例会对同一调度周期重复执行或重复入队。Redis 分布式锁仅覆盖标记为高风险的 cron 任务，只提供执行期间的跨实例互斥，不提供每个调度周期的唯一触发保证；锁固定 30 分钟 TTL、没有自动续期，超过 TTL 的长任务也可能再次并发。释放锁会校验持有者 token，避免旧实例删除新持有者的锁。需要多 `cron` 实例前，必须另行实现按调度周期去重和锁续期，不能仅依赖现有高风险任务锁。

整库重建仅可通过带备份确认和库名校验的 `command init-system` 执行。升级时先停止旧版 service、worker 和 cron。新版同步时退役旧重置任务定义，保留历史执行记录。

#### 业务任务的提交与取消

- 在 [registerApplicationTasks](cmd/bootstrapx/app_tasks.go) 集中注册。直接执行的五个内置 Cron 保持原样。投递型 Cron 使用 `taskkit.RegisterDispatchCron`，业务通过 `taskkit.RegisterAsync` 声明 Worker 处理器。自动扫描、手动扫描和扫描重试共享提交逻辑。投递型 Cron 不进入历史兼容消费路径。
- 在空库执行 `command migrate up` 时，`init_table` 会创建 `task_outbox`。确认建表后，更新 Worker 和 Cron，再启用新提交方。启用队列的 Cron 只初始化发布器，直接扫描待补投记录和待通知结果。请保持三个进程的队列命名空间与消费配置一致。缺少 Cron 时，待投递消息和取消结果通知不能自动恢复。运行中检查投递表遇到临时错误会在下一轮重试，确认缺表后需完成迁移并重启 Cron。
- `Submit` 以任务编码、含数据范围的业务键和版本去重。`BindTx` 与任务登记共用事务。重复扫描返回已有凭据，重新预约须使用新版本。登记成功后按 `DispatchStatus` 区分待投递和已入队。手动 Cron 的 `task_id` 用于追踪来源，前次结束后同一 ID 可再次执行。
- 请求日志与文件列表导出仍是每次独立生成一份。个人列表和详情仅在任务仍待执行且投递耗尽时附带 `dispatch_status=failed`（投递未确认）。请按 `public_id` 核对原任务，避免重复提交。仅当前关联导出的运行可在满足其他条件时重试。
- 业务可在 `OnRequestTx` 拒绝取消或更新同库状态。使用 `RevokeOnAccept` 时，最终发布结果也要校验本次运行的执行资格。运行中的任务等待处理器退出，按真实结果收尾。可选的 `OnResolved` 在提交后按事件 ID 幂等处理，`taskkit.OnCanceled` 只接收已取消结果。通知失败仅重试通知。业务入口先完成鉴权和归属检查，再调用 `CancelBusinessTask`。
- 参考[预约报表示例和导出回归](internal/service/taskcenter/dispatch_test.go)，运行 `go test ./internal/service/taskcenter -run 'TestScheduledReport|TestDispatchCronRecovery|TestAtomicExportAndRetry|TestExportDispatchExhaustion' -count=1`。

### 热更新

启用方式：

```yaml
app:
  watch_config: true
```

支持热更新：

- `logger.*`
- `mysql.*` 中的账号凭据、连接池和日志设置（目标数据库不变时）
- `redis.*`
- `app.base_url`
- `app.cors_*`
- `jwt.*`（`jwt.secret_key` 变更会被检测，但实际生效仍需重启）

仅检测并提示“需要重启”：

- `app.trusted_proxies`
- `mysql.enable`、`mysql.host`、`mysql.port`、`mysql.database`（协调重启所有后端进程）
- `cache.driver`
- 队列开关、命名空间、队列连接和 worker 调度参数。共享 Redis 热切换后，已有 Asynq 连接在进程重启时切换。
- `app.language`
- `app.allow_degraded_startup`
- `jwt.secret_key`
- 服务监听地址与端口
- 路由结构

说明：

- `watch_config=true` 只表示启用监听，不代表所有配置都能无损切换
- 支持热更新的 MySQL、Redis、Casbin 实例会按新配置重建，失败时保留旧实例
- CORS 在启动和热更新时使用同一套校验。允许跨域请求携带凭证时，启用 `app.cors_credentials` 并逐项配置允许的来源。
- JWT 密钥当前不支持热更新，修改后会记录告警并继续使用旧密钥，直到进程重启

## 开发指南

### 新增接口流程

1. 在 `internal/controller/` 编写控制器
2. 在 `internal/service/` 编写业务逻辑
3. 在 `internal/validator/form/` 定义请求参数
4. 在 `AdminRouteTree()` 的合适安全策略分组中声明路由
5. 需要更新 API 路由表时执行 `go run main.go -c ./config.yaml command api-route`

### 参数校验约定

- 枚举字段（如 `status`、`is_auth`、`method`）建议使用 `oneof` 显式约束。
- ID 数组字段（如 `role_ids`、`menu_list`、`api_list`）建议统一使用 `dive,gt=0`，避免无效 ID（如 `0`）进入业务层。
- 新增/修改校验规则时，建议同时补充正反例单测，避免后续回归。

### 测试

```bash
go test ./...
go test ./tests/admin_test
```

`tests` 下的接口集成测试只使用测试专用配置（根目录 `config.test.yaml`，或环境变量 `GOTEST_CONFIG`）。每个测试进程需要连接真实 MySQL，并自动创建、初始化和回收自己的临时库。启用的 Redis 连接使用进程级隔离实例。请在专用测试实例授予 `go_layout_test_*` 库的创建、迁移、读写和删除权限。详见 `tests/README.md` 与 `config/config.test.yaml.example`。

文件上传约定：`GET /admin/v1/system/file/upload/options` 需要 `file:create` 权限，只返回当前驱动、大小和类型白名单、直传/分片能力等最小配置，不返回密钥、`bucket` 或 endpoint。上传初始化由服务端创建 session 并签发 `complete_token`；complete 只接受 token 对应的服务端元数据，multipart abort 只接受 `complete_token`。直传完成时，服务端把临时对象流复制到独立最终 key，并对实际内容计算 SHA-256 后校验；客户端 hash 只用于完整性声明，不再据此执行秒传复用。升级前已创建的旧版秒传复用会话会被拒绝，客户端需重新初始化上传。

存储驱动通过 `filestorage.DriverDefinition` 编译期注册。二开供应商实现基础 `Driver`，按需实现 `DirectUploadCapable`、`MultipartCapable`、`StatCapable`、`ImageThumbnailCapable`，再调用 `filestorage.RegisterDriver`；业务层不再按驱动名称分支。自定义配置使用 `Config.DecodeProviderConfig` / `SetProviderConfig` 保存在 `config.<driver>`，未知供应商配置会原位保留；顶层字符串密钥通过 `SensitiveFields` 与 `ProviderString` / `SetProviderString` 接入统一的加密、掩码、空值清除、查看权限和审计脱敏。配套前端新增一个供应商表单并调用 `registerStorageProviderForm`，无需修改 `StorageConfigPanel.vue`。驱动 ID 会持久化到文件记录，发布后必须保持稳定，历史对象迁移完成前不能移除旧驱动注册。

存储测试 `POST /admin/v1/system/storage/test` 会按当前草稿端点实际写入、读取和删除随机测试对象。`storage:config`、`storage:test` 和 `storage:secret` 只应授予可信的基础设施管理员；生产环境通过出站网络规则限制到批准的对象存储域名或网段。合法内网对象存储仍受支持，端点非空校验不代表已具备 SSRF 网络隔离。

OSS 桶版本控制处于 `Enabled` 或 `Suspended` 时，删除在 OSS 中生成标记，隐藏对象的当前版本。已有历史版本由存储桶保留策略及生命周期管理，仍可能占用存储容量。驱动按桶记录首次收到的删除标记。显式存储连接测试在服务日志报告版本状态，缺少 `oss:GetBucketVersioning` 等查询条件时记录无法核实的原因，并继续读写测试。 [OSS 删除接口与版本控制](https://www.alibabacloud.com/help/en/oss/developer-reference/deleteobject)

请求日志的密码、令牌、认证 Header 和已登记供应商凭据使用不可移除的脱敏基线；`audit.sensitive_fields` 只配置额外业务字段，清空或删除配置字段不能关闭这些保护。基线覆盖请求、响应、查询参数和审计差异，非敏感字段仍按业务配置处理。无法可靠结构化脱敏的文本请求体（如 XML、YAML、TOML 和纯文本）只记录省略说明；无法解析的查询字符串也省略，接口原有参数绑定行为不变。

审计日志统一落在 `request_logs` 的 `change_diff` 字段；有字段级差异的写操作可通过 `has_change_diff=1` 在列表和导出中筛选。已认证用户的后台业务请求不参与随机采样；`queue.audit_sample_get_keep_every` 仅用于无法关联登录用户的低风险成功只读流量。`/ping`、`/health/readiness`和未匹配路由的 404 噪声既不写入请求日志，也不进入面向业务的每日请求统计；已命中业务路由的 404 仍保留。基础设施总流量应由 ingress/Prometheus 等监控链路采集，不用 MySQL 审计表代替。每日请求统计写入有短超时和独立故障冷却，不会熔断主审计；数据库故障时统计允许少量缺失，不能作为计费或合规口径。内存缓冲不主动驱逐已接收记录，短暂数据库不可用时保留当前批次并等待重试；字段在持久化边界按表宽归一化，明确的永久行错误会被隔离，避免单条坏记录阻塞整个批次。该链路仍为 best-effort：队列和数据库同时不可用且缓冲溢出、停机 drain 超时或进程崩溃时不承诺零丢失；溢出丢失会计数并限频记录，不会反复阻塞业务请求。非数据库触发器也不会覆盖人工 SQL。

服务停服时会先排空已接收的登录日志，再关闭数据库。登录日志排空超过 3 秒时会告警并继续等待。

工作台和日志采用“个人可见、全局授权”的边界：所有登录用户可访问个人工作台与个人请求日志，但服务端固定按当前 Token 的 UID 查询，不能传入其他用户 ID；全局指标、服务器监控和全部请求日志仍分别要求 `dashboard:*`、`requestLog:*` 权限。首页“今日操作”和“我的最近操作”只统计写操作、失败、高风险或有字段变更的记录，并排除 WebSocket 建连/临时票据及个人日志自查询等后台技术请求，避免连接重建和页面轮询淹没真实业务操作；完整审计记录仍保留在请求日志中。`GET /admin/v1/dashboard/statistics` 默认查询最近 7 个自然日，也接受包含首尾日期的 `start_date` / `end_date`（`YYYY-MM-DD`），最多 90 天，供工作台的 7 天、30 天和自定义范围共用同一真实统计口径。个人日志默认使用 `scope=regular` 隐藏“个人请求日志列表/详情”自身产生的读取记录，避免每次查询和翻页持续制造噪声；用户可选择 `scope=self_reads`，或明确填写操作名称，重新查询这些审计记录。个人列表和详情不返回 JWT、Header、查询参数、请求体、响应体或原始 JSON 差异，只对用户、角色、部门、菜单、字典、系统配置、个人资料、Product 和文件/目录等已登记操作按 route、action、field 三级白名单生成自然语言摘要，敏感值继续脱敏或隐藏；未知结构只显示“已省略”，不会回退展示原文。管理员详情保留结构化 JSON，便于排障和审计。服务器监控响应的 `app.audit` 同时提供进程内接收、采样、入队、降级、持久化、失败、永久丢弃、溢出丢弃、缓冲待处理和存储不可用指标；多实例部署需按实例采集聚合。

个人待办、系统通知和任务中心是三个不同概念：待办表示“某个用户还需要完成的事情”，登录用户始终只能读取自己的 `user_todos`；系统通知表示“需要告知用户的信息”，可以已读但不代表业务已处理；任务中心表示“后端异步或定时执行过程”，用于查看运行状态、重试和导出结果。任务中心内部继续保持定义、可抽样执行明细、按完成时间聚合的全量统计和 Cron 运行态四层边界；失败、超时、中断、取消明细始终保留，统计响应提供 `detail_time_basis/detail_start_time/detail_end_time`，前端据此按 `finished_at` 精确下钻。明细和统计的完成时间统一四舍五入到秒，执行耗时按原始时间计算。查询范围内没有整点时，`detail_start_time`、`detail_end_time`、`detail_start_at`、`detail_end_at` 均为 `null`，管理端禁用明细跳转。成功明细允许采样，因此成功总数不承诺与明细列表逐条对账。待办到期提醒只创建通知，不自动改变待办状态。手工待办可由本人创建、编辑、推进状态和删除；业务待办由业务模块通过 `assignee_id + source_type + source_key` 幂等写入，用户只能跳转到站内业务页面处理，完成或取消必须由业务模块调用 `CloseBusinessTodo`，避免待办状态与订单、审批等业务真相分叉。业务模块和通知的 `action_url` 只允许站内相对路径。列表按“逾期、紧急程度、截止时间”排序。参考 Product 模块已接入首个真实生命周期：禁用产品为创建者生成待启用事项，禁用态编辑刷新同一事项，启用后完成，删除时取消；产品再次由启用变为禁用会显式开启新一轮待办，普通消息重试不会重开历史终态。“我的待办”页面是登录可见的隐藏路由，不出现在侧栏，唯一产品入口为首页待办卡的“查看全部”。

### 短信渠道扩展边界

当前版本已实现可选的阿里云短信验证码登录和待办到期短信提醒，两者均默认关闭。拥有 `sms:config` 的管理员可在“系统配置 → 短信配置”维护供应商、模板、场景路由与验证码限制，`sms:update` 用于保存，`sms:test` 用于向指定号码发送一次受控测试。配置保存到独立实体表 `sys_sms_config`，AccessKey Secret 使用 `security.credential_encryption_key` 派生的短信专用密钥进行 AES-256-GCM 加密，读取接口只返回 `********`，请求日志和审计差异不会记录明文密钥、手机号或验证码。

启用条件如下：

- Redis 必须可用；验证码挑战、错误次数、手机号/IP 配额与一次性消费均以 Redis Lua 原子执行，Redis 故障时短信登录 fail-closed，不回退进程内存。
- 手机号日限额与全局日预算只在通过冷却检查、准备实际发送时原子占用；`sms:test` 另受操作者、目标号码和全局预算限制。
- 当前首版只接受中国大陆手机号（国家代码 `86`）；初始化表通过生成列唯一索引约束未删除账号的非空完整手机号。
- 初始化超级管理员不预置示例手机号；手机号必须在已有密码登录态下由本人（需当前密码）或具备用户管理权限的管理员显式配置，随后每次短信登录仍由 OTP 证明当前持有。首版没有开放匿名绑定或注册流程。
- 登录页先读取 `GET /admin/v1/login/options`，只有 `sms.config.enabled=true` 且配置校验通过才显示“验证码登录”标签；密码登录接口保持兼容。
- 发送接口同时校验图形验证码并对不存在、禁用或重复手机号返回一致结构，降低账号枚举风险；OTP 使用 HMAC 保存、限制错误次数并在成功时删除。
- 手机号已经成为登录凭据：个人修改手机号必须验证当前密码，管理员代改或个人改号都会撤销该用户已有会话。
- 待办短信还必须同时满足 `todo.reminder_enabled=true`、`todo.reminder_sms_enabled=true`、存在场景 2（待办到期）的有效路由、用户已绑定手机号并在 `GET/POST /admin/v1/todo/reminder-preference` 中主动开启短信渠道；默认偏好为站内开启、短信关闭。
- 短信测试接口接收当前页面的完整草稿配置并仅在内存中校验、发送，不会先写入 `sms.config`；草稿中的 `********` 密钥会安全复用已保存密钥，空值表示明确清除，新密钥只用于本次调用。请求日志会递归脱敏供应商登记的敏感字段、手机号和验证码。阿里云 `endpoint` 是固定的完整官方 URL `https://dysmsapi.aliyuncs.com`，不是 `cn-hangzhou` 这类 Region ID。
- 阿里云登录验证码 `SendSms` 不自动重试。供应商返回 `5xx`、请求超时或连接中断时，发送结果为未知。已签发的验证码挑战保留到有效期结束或被消费。待办短信记录为状态 `10`，停止自动重试。明确拒绝的待办短信最多重试 3 次。生产启用前仍应在阿里云侧配置配额/告警，并限制 RAM 凭据权限。

短信扩展采用“场景 → 模板 → 供应商路由”，业务模块只提交 `scene`、接收人和模板变量：

```text
1（登录验证码） ──> aliyun ──> SMS_OTP_TEMPLATE
2（待办到期）   ──> aliyun ──> SMS_TODO_TEMPLATE
```

配置结构按供应商、模板和场景路由分离，不能把 `todo_due_template_code` 一类字段写死在阿里云配置中：

```json
{
  "providers": {
    "aliyun": { "enabled": true, "access_key_id": "...", "access_key_secret": "...", "endpoint": "https://dysmsapi.aliyuncs.com" }
  },
  "templates": {
    "aliyun": {
      "login_otp": { "sign_name": "示例签名", "template_code": "SMS_OTP_TEMPLATE", "variables": ["code"] },
      "todo_due": { "sign_name": "示例签名", "template_code": "SMS_TODO_TEMPLATE", "variables": ["title", "due_at"] }
    }
  },
  "routes": {
    "1": { "provider": "aliyun", "template": "login_otp" },
    "2": { "provider": "aliyun", "template": "todo_due" }
  }
}
```

- 统一 Provider 契约为 `Send(ctx, input)`，第一方只注册阿里云。新增供应商时实现 Provider 和 Factory，并在 `RegisterBuiltinProviders` 登记 `ProviderDefinition`；顶层密钥字段写入 `SensitiveFields` 后会统一获得掩码保留、空值清除、AES-256-GCM 入库、读取脱敏和审计清理，不再修改 service 分支。供应商代码不能判断 `login_otp`、`todo_due` 等业务场景。Go 使用编译期注册而非动态 `.so` 插件；配套前端在短信供应商表单注册表中增加一个显式 Vue 表单，同时必须原样保留尚未识别的 providers/templates/routes 数据。
- 场景由代码白名单声明，管理员只能为既有场景选择模板和供应商，不能通过配置创造任意业务场景；模板同时声明允许变量，登录模板必须且只能接收 `code`，待办模板必须且只能接收 `title`、`due_at`。初始化配置预留待办模板但不创建路由，必须配置真实模板后再显式启用。
- 待办短信使用持久化 `sms_deliveries` Outbox、业务幂等键、Redis 全局日预算和用户渠道偏好；不复用同步 OTP 发送流程。Outbox 不持久化明文手机号，发送前重新读取当前绑定手机号和偏好；已取消、已完成、改期、手机号失效或关闭偏好的待办会取消未发送记录。当前没有供应商送达回执和人工重放状态 10（结果未知）的接口。
- `security.credential_encryption_key` 必须通过 `${CREDENTIAL_ENCRYPTION_KEY}` 等环境变量提供，并与 `jwt.secret_key` 分离；同一部署的 `service`、`worker`、`cron` 及所有副本必须使用相同值。主密钥按短信凭据、OTP/HMAC、配额 HMAC、OSS 凭据等用途独立派生，不能跨用途复用。它只在进程启动时读取，轮换需要先用旧密钥离线解密现有 `enc:v1` 凭据、用新密钥重加密，再协调重启全部实例；轮换期间混用新旧值会导致部分实例无法解密。后续可迁移到 RAM Role/KMS 与多 key version。
- v0.11.0 基准包含短信配置表及默认权限，后续变更追加成对迁移。

### 版本与升级策略

- v0.12.0 一次性合并初始化基准，旧版历史保存在原标签。此后所有表结构、权限和默认数据演进均在新基准后追加成对的 `up/down` 迁移。
- `docs/openapi.yaml` 随源码纳入版本控制；路由、安全策略或 API 元数据变化后必须重新生成，CI 和 Release 会校验生成结果无漂移，发布归档同时携带该文件。 业务目录源在 `docs/api/`；维护字段及示例后用 Node.js 24 执行 `node scripts/generate-api-documentation.mjs`，提交 `docs/api-documentation.json`。CI、Release 和正式构建检查其无漂移，官网按后端正式 Release 自动发现并切换整份版本文档。
- 发布版本遵循 SemVer：`0.x` 阶段的破坏兼容调整升级 minor，兼容修复升级 patch；进入 `1.x` 后，破坏兼容调整升级 major，向后兼容功能升级 minor，兼容修复升级 patch。tag 触发 release workflow，并校验 tag、源码版本和 CHANGELOG 条目一致，执行单元测试、`go vet`、迁移检查和 MySQL 接口集成测试；产物包含二进制、示例配置、RBAC 模型、迁移、README、CHANGELOG、兼容说明、LICENSE 和校验和。
- 对已经采用 v0.12.0 基准的数据库，后续增量升级的顺序为：备份数据库与配置 → `command migrate check` → `command migrate up` → 按变更说明执行 `api-route -y` / `task sync-definitions` → 协调重启 `service/worker/cron` → 验证 readiness 与关键权限流程。
- 回滚必须同时评估二进制与数据库：仅在新迁移明确支持安全 `down` 时回退数据库；涉及数据转换或破坏性结构变更时优先前向修复，不自动降级。每个正式版本应在 release notes 中列出兼容边界、升级命令、回滚限制和已知风险。

## 部署说明

### 构建

```bash
go build -o go-layout main.go
./go-layout service
```

如果没有显式传 `-c`，请在开发环境使用 `GO_ENV=development`，并确保当前工作目录存在 `config/config.yaml.example`（或已生成 `config.yaml`）；部署二进制时请保证可执行文件同级存在配置文件。

### 负载均衡与多实例

多个 API 实例可以通过负载均衡或 Kubernetes Service 暴露。负载均衡器需支持 WebSocket Upgrade，并将 `/health/readiness` 用作 readiness 检查、`/ping` 用作存活检查；依赖未就绪时 readiness 返回非 2xx，实例不应继续接收流量。

默认 `local` 存储只适合单实例。多实例部署请启用 OSS 或其他共享对象存储，并让 API、`worker`、`cron` 使用同一存储配置；所有进程还必须共享同一 MySQL/Redis 逻辑库、JWT 密钥和环境 namespace。

### Supervisor

```ini
[program:go-layout]
command=/path/to/go-layout -c /path/to/config.yaml service
directory=/path/to/go-layout
autostart=true
autorestart=true
startsecs=5
user=www-data
redirect_stderr=true
stdout_logfile=/path/to/go-layout/supervisord.log
```

### Nginx

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 80;
    server_name api.example.com;

    location / {
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_pass http://127.0.0.1:9001;
    }
}
```

上例中的 `map` 放在 Nginx `http` 配置块中。如果由云负载均衡或 Ingress 转发，也要开启对应的 WebSocket Upgrade 和长连接超时。

如果前面有反向代理，请把代理地址或网段加入 `app.trusted_proxies`。

## 目录结构

```text
gin-layout/
├── cmd/                    # 命令行入口
├── config/                 # 配置结构与示例配置
├── data/                   # MySQL / Redis 与迁移
├── docs/                   # 补充文档与资源
├── internal/
│   ├── access/             # 权限基础设施
│   ├── controller/         # 控制器
│   ├── middleware/         # 中间件
│   ├── model/              # 数据模型
│   ├── resources/          # 资源转换
│   ├── routers/            # 声明式路由
│   ├── service/            # 业务逻辑
│   └── validator/          # 参数验证
├── pkg/                    # 通用工具
├── storage/                # 文件存储
├── tests/                  # 路由与集成测试
└── README.md
```

## 💝 赞助项目

感谢你使用 `gin-layout`。

如果这个项目对你有帮助，欢迎支持项目的持续开发与维护。

<a href="./docs/DONATE.md">
  <img src="https://img.shields.io/badge/BUY_ME_A_COFFEE-%E6%94%AF%E6%8C%81%E4%BD%9C%E8%80%85-f08a24?style=for-the-badge&logo=buymeacoffee&logoColor=ffdd00&labelColor=4a4a4a" alt="支持作者" />
</a>

## 许可证

本项目采用 MIT 许可证，详见 [LICENSE](LICENSE)。

## 贡献

欢迎提交 Issue 和 Pull Request。

## 免责声明

本项目按 **“现状”提供**，不附带任何明示或默示担保。项目可能存在缺陷、安全漏洞或与特定业务场景不匹配的实现；上线前请自行完成代码审查、安全加固、配置审查、权限验收和数据备份。因使用、依赖、部署、改造或运维本项目导致的问题，由使用者自行承担。

发布前执行 `go run . command release-check`；版本声明见 `docs/release.json`，每次升级说明放在 `docs/upgrades/<version>.md`。正式构建使用 `./build.sh --release`（要求干净版本 Tag），开发构建包含 dev/commit/dirty；`version --json` 可读取构建身份。后端与管理端独立发版，按兼容范围配套；官网不维护独立版本，API 文档标示后端版本和配套管理端 Tag，详见 [版本策略](docs/COMPATIBILITY.md)。
