<div align="center">
  <img src="./docs/images/gin-layout-mark.svg" width="88" height="88" alt="Gin Layout Logo" />
  <h1>gin-layout</h1>
</div>

<div align="center">
  <a href="./README.md">中文</a> | <strong>English</strong>
</div>

<br />

<div align="center">
  <strong>A Gin-based admin backend scaffold</strong>
</div>

<div align="center">
  Built with JWT dual-token auth, RBAC, request/login logging, file upload, a task center, system notifications, readiness probes, validation, request-locale i18n, declarative routing, and CLI commands.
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

## Overview

`gin-layout` provides the API, background workers and scheduled jobs for an admin system. The [Vue admin app](https://github.com/wannanbigpig/go-admin-ui) uses the same permission model for navigation, actions and business data. The included workflows cover requests, approvals, reassignment and audit history.

> **v0.12.0** · Pair the [backend release](https://github.com/wannanbigpig/gin-layout/releases/tag/v0.12.0) with the [admin release](https://github.com/wannanbigpig/go-admin-ui/releases/tag/v0.12.0). This version requires an empty database. Running `migrate up` on a v0.11.x database skips the revised initialization scripts. Read the [upgrade and rollback guide](docs/upgrades/0.12.0.md) before switching.

## Highlights

| Capability | Description |
| --- | --- |
| Auth | JWT dual-token login, access-token verification, refresh-token cookie refresh, and blacklist support |
| RBAC | Admin, role, department, menu, and API permission management |
| Route Metadata | Declarative route tree generates both Gin routes and API metadata |
| Logs | Built-in login logs, request logs, and unified response structure |
| Workflows | Visual routing, department and position assignments, versioned approvals and rejection paths |
| Personal Workspace | Personal dashboard, recent activity, and extensible personal / business todos |
| File Access | File upload and public / private file access |
| Task Center | Built-in async jobs, cron task definitions, run records, retries, and operation settings |
| Realtime | System notifications, WebSocket temporary tickets, and real-time message connections |
| I18n | Error messages and menu titles are resolved by `Accept-Language` (`zh-CN` / `en-US`) |
| Health Probes | Built-in `/ping` and `/health/readiness` for liveness and dependency-readiness checks |
| Tooling | CLI commands for initialization, route sync, permission rebuild, and migrations |
| Hot Reload | Partial config hot reload with fallback to previous live instances on failure |

## Related Resources

- Frontend project: [go-admin-ui](https://github.com/wannanbigpig/go-admin-ui)
- Online docs: [Apifox](https://wannanbigpig.apifox.cn/)
- Demo: [Live Demo](https://x-l-admin.wannanbigpig.com/)
- Commands and jobs guide: [docs/COMMANDS_AND_TASKS.en.md](./docs/COMMANDS_AND_TASKS.en.md)
- Migration command guide: [docs/MIGRATE_COMMANDS.en.md](./docs/MIGRATE_COMMANDS.en.md)
- Frontend/backend compatibility and version policy: [docs/COMPATIBILITY.md](./docs/COMPATIBILITY.md)

## Quick Start

### 1. Requirements

- `Go >= 1.27.5`
- `MySQL >= 8.0`
- `Redis >= 6.2` (optional; required for WebSocket tickets, the Redis cache driver, queues, or distributed locks)

### 2. Install

```bash
git clone https://github.com/wannanbigpig/gin-layout.git
cd gin-layout
go mod download
```

Start local dependencies with `make dev-up`. In `docker-compose.dev.yml`, the MinIO API uses host port `9000` and its console uses host port `9002` (container port `9001`), avoiding a conflict with this project’s default API port `9001`.

### 3. Configure

For source runs, `GO_ENV=development` is recommended. Without `-c`:

- development mode uses `config.yaml` in the current working directory
- if missing, it copies from `config/config.yaml.example` in the current working directory
- non-development mode resolves `config.yaml` next to the executable and copies from sibling `config.yaml.example` when needed

For the first run, copy the config file, edit the database connection, set `mysql.enable=true`, and configure `jwt.secret_key`. Migration and API synchronization commands use this file:

```bash
cp config/config.yaml.example config.yaml
```

Minimal example:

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

Notes:

- `jwt.secret_key` is required and cannot be empty
- `jwt.refresh_ttl` is deprecated; the current dual-token flow uses `jwt.refresh_token_ttl` and `jwt.refresh_cookie_*`
- If you only run the API and do not need async jobs, set `queue.enable` to `false`
- If `queue.enable=true` but you do not want to reuse `redis.*`, set `queue.use_default_redis` to `false` and fill in `queue.redis.*`
- The active storage driver and sensitive storage settings are persisted in the dedicated entity table `sys_storage_config` and managed through `/admin/v1/system/storage/*`; `config.yaml` mainly covers process-level dependencies and runtime knobs

### 4. Run Migrations And Synchronize APIs

Run the following initialization commands only against a new, empty database. Version 0.12.0 has no in-place upgrade from 0.11.x or earlier. Keep the old application and database together if you need to preserve their data. A development database already rebuilt from the 0.12.0 baseline can skip initialization. [0.12.0 database transition guide](docs/upgrades/0.12.0.md)

```bash
go run main.go -c ./config.yaml command migrate check
go run main.go -c ./config.yaml command migrate up
go run main.go -c ./config.yaml command api-route -y
go run main.go -c ./config.yaml command task sync-definitions
```

After migrations finish, a default baseline dataset is inserted, including the super admin account `super_admin / 123456`. It is only recommended for local initialization. Change the password immediately after the first login; a profile password change requires the current password and revokes all existing sessions for that user after success.

For migration file creation, timestamp naming rules, and full `down/goto/force/version` usage, see [docs/MIGRATE_COMMANDS.en.md](./docs/MIGRATE_COMMANDS.en.md).

### 5. Start Service

```bash
GO_ENV=development go run main.go -c ./config.yaml service
```

To explicitly set the listen host or port:

```bash
GO_ENV=development go run main.go -c ./config.yaml service -H 127.0.0.1 -P 9001
```

If `queue.enable=true`, start the worker in a separate process as well:

```bash
GO_ENV=development go run main.go -c ./config.yaml worker
```

For local development on scheduled tasks, run `cron` in a separate terminal. With `config.yaml` in the project root, run the following commands there. Skip the install command if Air is already installed.

```bash
go install github.com/air-verse/air@latest
make dev-cron
```

`make dev-cron` uses [`.air.cron.toml`](./.air.cron.toml). Saving a Go source file triggers a rebuild. Air sends `SIGINT` to the old `cron` process and gives it up to 12 seconds to exit. Before switching, stop any manually started `cron` and wait for it to exit to avoid duplicate scheduling.

With `queue.enable=true`, you can start `service`, `worker`, and `cron` in parallel from the project root.

```bash
make -j3 dev-service dev-worker dev-cron
```

### 6. Verify

```bash
curl http://127.0.0.1:9001/ping
curl http://127.0.0.1:9001/health/readiness
```

- `/ping` returns `pong` when the HTTP process is alive.
- `/health/readiness` returns `ready=true` when required dependencies are ready for the current runtime mode.

## Core Ideas

### Prefer Declarative Routing

Admin routes are maintained in one declarative route tree rooted at `AdminRouteTree()` in `internal/routers/admin_router.go`. `internal/routers/catalog.go` compiles full paths, groups, security policies, and handler chains once; Gin registration, API metadata sync, and OpenAPI all consume that Catalog so independent walkers cannot drift.

Security policies are declared on route groups and inherited by child routes. `api.is_auth` remains a compatible `0/1/2` projection generated by `api-route`; it is not editable from API permission maintenance. New routes should be placed under `SecurityPublic`, `SecurityRefreshCookie`, `SecurityWebSocketTicket`, `SecurityAccessToken`, or `SecurityAccessTokenPermission` as appropriate.

`Any("item", "Item", handler)` registers the route with Gin’s native `Any`. All matching methods share one API record with `method=ANY` and one permission. Audit logs retain the actual request method, and global CORS middleware handles `OPTIONS`. To grant access separately by method on the same path, declare individual routes such as `GET` and `POST`.

#### HTTP Rate Limiting

The Gin engine runs the global `api-throttle` rule after resolving the request identity. A verified session uses the user ID. Other requests use the client IP. Each identity can make up to 60 requests in any rolling minute per HTTP method and route template. For example, `GET /file/a` and `GET /file/b` share the quota for `GET /file/:uuid`. Password login, SMS login, and login code requests each receive the default quota. Business quotas for sending SMS codes also apply.

```go
const apiThrottle = "api-throttle"

named := middleware.NamedFor(catalog.ExcludesMiddleware)
middlewares := []gin.HandlerFunc{
    // ... existing middleware, including identity and locale resolution
    named(apiThrottle, middleware.RateLimit(60, time.Minute)),
    // ... subsequent middleware
}
engine.Use(middlewares...)
```

Call `WithoutMiddleware("api-throttle")` on a route or group to exclude the global limit. Child routes inherit group exclusions. To replace a rule, exclude it by name before adding a new one with `UseMiddleware` or `UseNamedMiddleware`. Adding a rule alone applies it alongside inherited limits. Each endpoint in a group gets its own quota by default. Pass `true` as the third argument to share a quota across routes that inherit the rule, for example `middleware.RateLimit(20, time.Minute, true)`. Exceeding a quota returns HTTP `429` with the wait time in seconds in `Retry-After`.

The sliding window reports these headers on both allowed and denied requests.

| Response header | Meaning |
| --- | --- |
| `X-RateLimit-Limit` | The number of requests the rule allows per window. |
| `X-RateLimit-Remaining` | The number of requests still available after this check. |
| `X-RateLimit-Reset` | When the next slot becomes available, expressed as GMT HTTP-date and rounded up to a whole second. |

When several rules apply, allowed requests report the rule with the fewest remaining requests. If the counts are equal, the later reset takes precedence. A limiter-generated `429` reports the rule that blocked the request and includes `Cache-Control: no-store`. Allowed cross-origin requests can read these three headers and `Retry-After`, including requests with credentials or a custom `app.cors_expose_headers` list.

The default `permission` group inherits the global limit of 60. The example below sets a separate quota of 20 requests per minute for each endpoint in the group and a quota of 10 per minute for `list`.

```go
group := RouteGroupDef{
    Prefix:    "permission",
    GroupCode: "permission",
    Routes: []RouteDef{
        POST("update", "Update API", deps.Api.Update),
        GET("list", "List APIs", deps.Api.List).
            WithoutMiddleware(apiThrottle).
            UseMiddleware(middleware.RateLimit(10, time.Minute)),
        GET("options", "API options", deps.Api.Options),
    },
}.WithoutMiddleware(apiThrottle).
    UseNamedMiddleware(apiThrottle, middleware.RateLimit(20, time.Minute))
```

HTTP rate limiting uses `cache.driver`. With the default `memory` driver, each API instance counts requests locally. The `redis` driver shares quotas across replicas. If a Redis rate-limit operation fails at runtime, the instance uses a local in-memory sliding window. Restart the processes after switching drivers.

The global rule uses the stable mount identifier `engine:api-throttle` in its Redis keys. During a rolling upgrade from the previous version, old and new instances count requests separately. Entries in the old window expire within one minute of the last old instance stopping.

To keep the old behavior of 20 tokens per second with a burst of 40, change existing Go route declarations from `RateLimit(20, 40)` to `middleware.TokenBucket(20, 40)`. The second argument to `RateLimit` is now a `time.Duration`, so a bare `40` means 40 nanoseconds.

When upgrading, remove the old `app.rate_limit_driver`, `app.rate_limit_enabled`, `app.rate_limit_rps`, `app.rate_limit_burst`, and `app.login_rate_limit_*` settings. Deployments that previously enabled Redis only for rate limiting can keep sharing quotas by setting `cache.driver` to `redis`. This also selects Redis for the business cache.

### Database Relations Are The Source Of Truth

The current permission model treats database relations as the source of truth, while Casbin performs final API authorization checks. The `rebuild-user-permissions` command rebuilds each user's final API permissions from user, department, role, menu, and API relationships stored in the database.

Accounts with `is_super_admin` enabled have all management permissions and access across departments, regardless of role assignments. The default account (ID 1) has a fixed super admin status and read-only direct role assignments. Other administrators can submit `role_ids: []` to clear their direct roles while keeping roles inherited from departments and positions.

Manage positions and their roles under Permissions → Positions. Use Assign positions on an administrator to replace their positions in one department. An empty list clears assignments for that department. Disabling a position suspends its grants and retains its assignments. Leaving a department removes its assignments, including when the user later rejoins. A position with assignees cannot be deleted.

Effective roles combine direct, department and active position grants. On endpoints with department-level access control, a position grants its operations within the assigned department. Read access in another department does not expand those operations. System-wide functions such as system settings retain their global scope. Role previews show menus, actions, data scope and the number of assignees. A position as the sole source of authority cannot grant permanent roles directly to an account or department. The v0.11.0 baseline includes positions, articles and their catalogs. On a fresh database, run `command migrate up` followed by `command api-route -y` before starting the services.


Fresh installations seed the default administrator and department. The default account starts with an empty list of direct roles.

### Authentication and revocation across replicas

- **JWT session checks** reject a token found in the Redis blacklist. On a miss, the instance still checks MySQL to confirm that the session exists and remains active. After a Redis connection failure, that instance checks MySQL directly for **3 seconds**. When the cooldown expires, one request retries Redis while concurrent requests continue to use MySQL. A successful read restores the Redis path. Another connection failure restarts the cooldown. The request is denied if the session cannot be verified. Once a logout or forced sign-out revokes the session in MySQL, the next session check rejects the JWT.
- **Casbin API authorization** runs locally on each `service` instance. It reads the policy version from Redis. If the local version is behind, it reloads the policies from MySQL before authorizing the request. A missing version key or a pending-write marker (`dirty`) also triggers a MySQL lookup. After a Redis read failure, policy version reads go directly to MySQL for **1 second**. Each instance uses `singleflight` to combine concurrent fallback reads. The request is denied if the required version or policy cannot be loaded.

A revocation commits the policy changes and the global version in one MySQL transaction. The writer attempts to set the Redis `dirty` marker before commit, then updates the shared version and notifies the other instances to reload. Row-level data scopes use the same version and recheck it after computation and cache writes. Department tree changes also advance the version in their transaction.

**If only the writer loses Redis connectivity**, the revocation API can return success once MySQL commits. Other instances may still allow requests using the old version in Redis. Both the version key TTL and the interval at which each instance reloads policies from MySQL are **30 seconds**. From the successful API response, revocation usually takes effect within about one refresh cycle, depending on the remaining TTL and how long it takes to load the policy successfully. In three two-instance trials, the other instance first returned `403` for the same JWT after 28.1, 19.3 and 9.2 seconds. If the instance handling authorization loses Redis instead, it reads the committed revocation directly from MySQL.

`init_table` creates `permission_policy_versions`, and `init_data` seeds the initial version. If the table is missing, authorization fails closed and the service logs the error.

### Article management and the article center

Use Content → Manage articles to save a Markdown draft and select Publish to send it for review. Approval publishes the revision for its configured audience. The reviewer must differ from the editor and submitter and hold both `article:approve` and the relevant publishing permission. Use `article:publishPublic` for public articles and `article:publish` for department audiences. Authors can revise and resubmit returned drafts. Readers retain access to the previous published version while a revision is being edited, reviewed, or returned.

Manage article tags and categories under Content. An article can have one category and multiple tags of business type `article`. Article permissions grant access to the selection options. Article tag maintenance uses separate `articleTag:*` permissions for each action. Published and historical revisions keep their category and tag names. Existing selections may retain disabled entries. New selections use active entries. Other modules share the tag table, catalog service and management component. See the [business tag integration guide](docs/BUSINESS_TAGS.md).

New articles default to public visibility. Once published, every signed-in user can read them in the article center. Authors can also restrict a publication to its owning department or selected departments. The list, detail and attachment endpoints all require an access token.

| Method and path | Purpose |
| --- | --- |
| `GET /admin/v1/article-center/list` | List publications the current reader can access, with optional `page`, `per_page`, `keyword`, `category_id` and `tag_id`, plus the legacy `category` name filter |
| `GET /admin/v1/article-center/detail?id=12` | Read the published Markdown body and its attachment list |
| `GET /admin/v1/article-center/attachment?id=12&uuid=…` | Read an attachment within the current publication’s scope, including images referenced as `attachment:UUID` in the body |

Use a private bucket for article attachments in object storage and serve files through the article attachment endpoint.

Unpublishing removes the article and its attachments from the article center. Republishing with department visibility restricts both the body and its files to members of the selected departments.

### Work order center and approval workflows

In **Work management → Approval workflows**, configure a preset or create a workflow. Choose applicant departments, define form fields and connect the approval steps. The approval path must visit each step once between the form and the end. Each step can have one approval link and one optional rejection link. See the [workflow editor](https://github.com/wannanbigpig/go-admin-ui/blob/master/docs/images/workflow.png).

Steps can use the applicant’s department or a fixed department. Assign a member, position or department queue. A backup position in the same department can take over when a named reviewer loses eligibility. Preview the candidates for an applicant department before publishing.

| Rejection destination | What happens next |
| --- | --- |
| Earlier approval step | A new review starts at that step. The previous decisions stay in the history. |
| Application form | The applicant can provide more information. Resubmission starts at the first step of the same version. |
| End or no rejection link | The order closes as rejected. |

A submission pins its published workflow version. Publishing a new draft or disabling a workflow only affects new submissions. Eligible staff can claim work, and supervisors can assign or reassign it. Applicants cannot approve their own requests. The service checks eligibility again when an action is submitted and checks access on each private attachment request.

**Soft deletion.** `POST /admin/v1/workflow/delete` requires `workFlow:delete` and the current `id` and `version`. The leave, expense, purchase and collaboration presets are protected. Orders in progress or awaiting changes block deletion of a custom workflow. After deletion, the code remains reserved and completed orders retain their published versions and history.

### Business cache

`cache.driver` defaults to `memory`, which gives each process its own cache. For load-balanced deployments, use the same settings in `config.yaml` on every `service`, `worker` and `cron` process. Replace `redis.internal` with the shared Redis host and set `REDIS_PASSWORD` in each process environment to the production Redis password.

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

Point all processes at the same MySQL application database and the same Redis instance and logical database. The combination of `app.app_env`, `queue.namespace` and `redis.database` determines the internal Pub/Sub channel names. Share one JWT signing key (`jwt.secret_key`) across replicas and a separate, shared key for `security.credential_encryption_key`.

Restart the processes after switching drivers. With the Redis driver, all three process types check connectivity at startup and exit if the check fails, even when degraded HTTP startup is enabled. A runtime disconnect makes readiness fail. Ordinary cache-backed queries that reach an instance can fall back to MySQL. Runtime system settings load at startup, refresh on notification and reconcile with MySQL every 30 seconds. If an upgrade changes channel names, old and new versions cannot receive each other's notifications. Coordinate the restart of all processes before resuming traffic.

Reserve the Redis logical database for this deployment because the legacy API metadata hash is named `api_info_map`. With the memory driver, each API metadata entry expires 30 seconds after the local process fills it. If another process updates the metadata, this instance may read the old value until the entry expires. The Redis driver atomically replaces the route snapshot and uses a fixed 30-second expiry to recover from a missed refresh during a writer outage. Internal reads of ordinary system parameters use the business cache. The admin value endpoint reads the value and its sensitivity flag from the same MySQL row, so an outage cannot expose a value after its classification changes. Local audit rules continue to reload on notification and reconcile every 30 seconds. HTTP rate limiting uses the business cache driver. The broker and distributed locks use their own settings.

For new read caches use `cache.GetOrLoad(ctx, cache.Default(), cache.Key(...), ttl, load)` in the service. Include every dimension that changes the result and delete affected keys after database commit. A concurrent read may refill an ordinary key before its TTL expires. Permission-sensitive results use the shared policy version and recheck it after filling.

### Hot Reload Is Tiered

The project supports config hot reload, but not every setting can be applied live. Supported resources are rebuilt when possible. If a rebuild fails, the previous live instance is kept so the service can continue running.

### Request-Locale Driven Texts

The request pipeline parses `Accept-Language` (currently `zh-CN` / `en-US`) and applies normalized fallback behavior:

- Error messages are resolved by request locale, with fallback to default locale (`zh-CN`).
- Expected failures such as invalid input, missing configuration, resource-state conflicts, and authorization denial return explicit, localized, safe messages. Unclassified failures, database/SQL errors, credentials, and raw provider responses are logged server-side and exposed only as a generic server error.
- Menu list / user menu tree returns localized `title` only.
- Menu detail returns `title_i18n` for edit backfill, not `title`.
- Menu create/update writes `title_i18n`; at least one of `zh-CN` / `en-US` must be non-empty.

## Commands

Help:

```bash
go run main.go -h
go run main.go command -h
go run main.go service --help
```

Common commands:

| Command | Description |
| --- | --- |
| `go run main.go version` | Print the current version |
| `go run main.go -c ./config.yaml service` | Start the API service |
| `go run main.go -c ./config.yaml service -H 0.0.0.0 -P 9001` | Explicitly set the listen host and port |
| `go run main.go -c ./config.yaml worker` | Start the Asynq async worker |
| `go run main.go -c ./config.yaml cron` | Start scheduled jobs |
| `go run main.go command demo` | Run the demo command |
| `go run main.go -c ./config.yaml command gen --from=docs/examples/scaffold-product.yml --dry-run` | Preview CRUD generation from the bundled example. Omit `--dry-run` to write files. |
| `go run main.go -c ./config.yaml command gen-openapi` | Generate `docs/openapi.yaml` from the declarative route Catalog |
| `go run . command release-check` | Check the release version and changes to APIs and error codes. The one-time transition from v0.11.0 to v0.12.0 checks the four baseline SQL files, including positions, articles, catalogs and approval workflows, by name and content. Later releases compare each published migration against the previous tag and fail if one is edited or deleted. |
| `go run main.go -c ./config.yaml command api-route` | Scan the declarative route tree and rebuild the `api` route table |
| `go run main.go -c ./config.yaml command rebuild-user-permissions` | Rebuild final user API permissions from database relationships |
| `go run main.go -c ./config.yaml command init-system` | Drop objects in the configured database and rebuild system data |
| `go run main.go -c ./config.yaml command task sync-definitions` | Non-destructively sync built-in task definitions into `task_definitions` |
| `go run main.go -c ./config.yaml command task scan-async` | Scan async task registration against the task-definition mirror |
| `go run main.go -c ./config.yaml command task scan-cron` | Scan cron task definitions against the task-definition mirror |
| `go run main.go -c ./config.yaml command migrate check` | Validate migration naming and up/down pairing |
| `go run main.go -c ./config.yaml command migrate up` | Apply all pending migrations |
| `go run main.go -c ./config.yaml command migrate down 1` | Roll back one migration version |

If the config file is not in the default location:

```bash
go run main.go -c /path/to/config.yaml service
go run main.go -c /path/to/config.yaml command init-system
```

See [docs/MIGRATE_COMMANDS.en.md](./docs/MIGRATE_COMMANDS.en.md) for full migration command details.

Notes:

- CRUD generation with `--table` requires an auto-increment integer `id` as the sole primary key and the `created_at` and `updated_at` date-time columns. An integer `deleted_at` column enables soft deletion with `0` for active rows. A table without that column uses permanent deletion. New tables from YAML use soft deletion.
- `api-route` and `rebuild-user-permissions` prompt for confirmation by default; automation can pass `-y`.
- `init-system` is destructive. It drops objects in the configured database and rebuilds system data. Before running, it prints a red warning with app environment and MySQL host, port, database, username, and table prefix, then requires a backup confirmation and the current database name.
- `init-system -y` only skips the ordinary prompt. Automation must also pass `--backup-confirmed --confirm-database <mysql.database>`, for example:

```bash
go run main.go -c ./config.yaml command init-system -y --backup-confirmed --confirm-database go_layout_test
```

- After adding built-in async or cron tasks in a deployed environment, do not run `init-system`. Run `command task sync-definitions` to sync task definitions, then use `scan-async` / `scan-cron` to verify that tasks exist in the table. The sync only updates code-owned definition fields and preserves operational settings such as `status`, `cron_spec`, manual trigger, retry, and record policies.
- The 0.12.0 baseline keeps the original names of the `init_table` and `init_data` pairs. They create the schema and indexes and seed the initial data. Old and new databases can report the same migration version. Never use `migrate force` to switch baselines.

## Configuration

### Config Resolution

Config lookup order:

1. Explicit `-c` / `--config`
2. `config.yaml` in the current working directory for development mode
3. if missing, copy from `config/config.yaml.example` in the current working directory
4. `config.yaml` next to the executable for non-development mode
5. if missing, copy from sibling `config.yaml.example`

### Key Settings

| Key | Description |
| --- | --- |
| `app.base_path` | Base directory for logs, uploaded files, and other local paths; when not set it follows `GO_ENV` (development=current working directory, otherwise executable directory) |
| `app.max_request_body_mb` | General API request-body limit, `16` MB by default |
| `app.request_body_read_timeout`, `app.upload_body_read_timeout` | Full body read deadlines. Defaults to `30s` for general APIs and `5m` for local uploads. |
| `app.max_upload_body_mb` | Total request-body limit for local `multipart` uploads, `256` MB by default; includes all files and form fields and does not replace the per-file `storage.max_file_size_mb` limit |
| `app.allow_degraded_startup` | Allows the HTTP service to start with unavailable dependencies. An explicitly selected Redis cache must still pass its startup check. |
| `app.base_url` | URL prefix used to generate public file access URLs |
| `app.trusted_proxies` | Trusted proxy addresses or CIDRs that affect `ClientIP()` and log IPs |
| `jwt.secret_key` | Required; do not use weak placeholder values in production |
| `security.credential_encryption_key` | Independent random master key required before storing SMS, OSS, or other business credentials; inject it with `${CREDENTIAL_ENCRYPTION_KEY}`. Purpose-specific keys are derived from it, every instance must use the same value, and rotation requires ciphertext migration plus a coordinated restart |
| System configuration → Login security (`auth.session_limits`) | New sessions default to a 120-minute access and idle lifetime, a 1440-minute refresh lifetime, a 4320-minute absolute limit and a 3-minute warning (0 disables it). Refresh preserves both deadlines. Login settings override `jwt.ttl` and `jwt.refresh_token_ttl`. Cookie attributes still use `jwt.refresh_cookie_*`. |
| `mysql` | Uses utf8mb4 and fixed table names. Leave table_prefix empty and give each deployment its own database. |
| `mongodb` | Optional MongoDB connection, disabled by default. Changes take effect after a process restart |
| `cache.driver` | Backend for the business cache and HTTP rate limiting. Defaults to `memory`. Select `redis` to share cache entries and rate limits across replicas. Restart the processes after switching. |
| `redis` | Shared Redis connection, blacklist and distributed lock settings |
| `queue.use_default_redis` | `true` reuses `redis.*`; `false` uses the independent `queue.redis.*` connection |
| `queue` | Asynq enable flag, queue concurrency, priorities, and audit-log retry settings |
| `storage` | Runtime file-storage settings in the dedicated entity table `sys_storage_config`, managed through `/admin/v1/system/storage/*`; OSS AccessKey Secret is stored as `enc:v1` AES-256-GCM ciphertext |
| `todo.reminder_enabled` / `todo.reminder_sms_enabled` / `todo.reminder_catchup_minutes` | Todo reminder master switch, SMS channel switch, and overdue catch-up window after cron downtime, stored in `sys_config`; SMS defaults off and personal preferences control lead time |
| `logger` | Log output, rotation, and retention strategy |

One process owns and rotates each file log. If `service`, `worker`, `cron`, or multiple instances of the same command share a configuration, a later process that finds the path in use writes to `stderr` and emits a diagnostic. Restarting the process or changing its logger configuration retries file ownership. Set a distinct `logger.file_name` for each instance that needs file logs, or set `logger.output: stderr` and let the container runtime or process manager collect the logs. The `*_process_lock` file persists after exit. The operating system releases the lock automatically.

If requests pass through Nginx, Ingress, or a load balancer, keep `app.trusted_proxies` aligned or client IP logging may be inaccurate.

### Using MongoDB

For a local MongoDB instance, set `export MONGODB_URI='mongodb://127.0.0.1:27017'` and enable the connection in `config.yaml`.

```yaml
mongodb:
  enable: true
  uri: ${MONGODB_URI}
  database: gin_layout
```

Restart the process to apply the configuration. At startup, `data.InitData()` creates a shared connection pool and pings MongoDB. Application code calls `data.MongoDB()` to get the configured database. It returns `nil` when MongoDB is disabled or initialization fails. If degraded startup is enabled and the initial connection fails, call `data.InitData()` again or restart the process once MongoDB recovers. The process closes the connection through `data.Shutdown()` on exit.

This example inserts a document into `request_logs` using the caller's context and a two-second timeout. The built-in request logger continues to write to MySQL.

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

### Worker And Cron

- `service`, `worker`, and `cron` are three process roles. Scale the API by adding `service` replicas; they are not three API instances.
- `service` serves the HTTP API.
- `worker` consumes Asynq jobs. The current built-ins cover request-audit persistence, request-log export, and file-list export. Multiple workers may consume concurrently when they share the same Redis deployment, `queue.namespace`, and queue configuration; under normal operation one task is delivered to one instance. Asynq still provides at-least-once delivery: request audits upsert on the unique `request_id`; export records claim execution through a conditional database update and a `TaskID:attempt:N` execution token. Exceptional concurrent deliveries of the same `task_run_id` have only one initial executor; later attempts of the same Task ID may take over a previous attempt’s released or leftover `running` state. Timeout finalization uses an independent context with a short deadline, and the Asynq `ErrorHandler` compensates when a timeout does not wait for the handler to return. State updates check the attempt/token so a late previous attempt cannot overwrite a newer one. The first successful export commit wins; an unselected generated file is deleted immediately, or remains as an expiring file record for the cleanup job when immediate deletion fails. A completed export snapshots the file expiration time; the export list shows total rows and live processed rows, and an expired result is returned as `file_expired=true` with `download_ready=false`, so the UI shows Expired instead of a download action. If object upload succeeds but a later database step fails, the worker compensates by deleting the object and marks its object row as `delete_failed` when deletion fails. Object storage and the database still do not share a transaction: a forced process termination in the narrow interval after upload but before compensation still requires an object-store lifecycle rule or a separate object-reconciliation facility. The current `cron:clean-expired-files` only sees records with `upload_files.expires_at` and cannot cover that interval. WebSocket delivery is not a receipt; the message list and export record are the final source of truth.
- To use exports, `queue.queues` must include a consumable `export` queue and a `worker` must be running; registering a task or starting `service` alone does not consume export jobs.
- Export files live on a separate My Exports page, not in the task-operations tabs. `GET /admin/v1/system/export/list` and `detail?public_id=<UUID>` require login and are scoped to the current user in the database query. Submission returns only a random `public_id` and status; personal list/detail, progress events, and result notifications do not expose task-run IDs, queue names, or raw exceptions. Authorized operators can still troubleshoot via task-run records. The 0.11.0 initialization creates the unique `sys_export_records.public_id` index. Run `command api-route -y` after a fresh installation to synchronize API security metadata. The public reference identifies an export but never replaces login or file-owner checks.
- Request-log and file-resource export submissions check for matching rows before creating a task. An empty result returns business code `NoExportData` (`10004`, “No data to export”) without creating a task or export record. This preflight does not freeze the dataset; the worker uses the data available when it runs.
- When `queue.enable=false`, you do not need to start `worker`; the service process writes request audit logs asynchronously in bounded batches. When the buffer is full and storage is healthy, a new entry uses a synchronous insert with a fixed timeout. During a known storage outage, overflow is counted and reported with rate-limited errors instead of repeatedly blocking every business request on the database. Persistence normalizes fields to table widths and isolates explicit permanent row errors so one bad record cannot poison the whole batch. Daily dashboard statistics use a short deadline and an independent failure cooldown, so their failure cannot trip the main audit circuit; they may be incomplete during an outage and are not a billing or compliance source. Export-related async capabilities are unavailable.
- `cron` owns scheduled jobs. Built-in task definitions are synced into `task_definitions`, and runtime truth comes from operational fields such as `status`, `cron_spec`, `allow_manual`, and `allow_retry`, with recent sync/run state tracked through in-process cache plus `cron_task_states`. When retry is allowed, failed ordinary cron runs execute their original handler on manual retry without depending on Asynq. High-risk cron tasks cannot enable retries; they require manual triggering with risk confirmation and a distributed lock.
- `cron:todo-reminder` scans due-soon and recently overdue todos every minute by default. It persists in-app reminders to `sys_messages` before WebSocket/Redis notification; optional SMS is committed to `sms_deliveries` with the business transaction and is sent by the current or a later scan. Deterministic `tdr:v1:{todo_id}:{due_at}:{type}` / `tds:v1:{todo_id}:{due_at}:{type}` keys prevent duplicate creation in one reminder cycle. Definite failures retry at most three times. An uncertain provider result or interruption while sending becomes terminal status `10` (unknown) and is not retried automatically, avoiding duplicate billing. `accepted` means only that the provider API accepted the request, not handset delivery. Rescheduling starts a new cycle; completion, cancellation, SMS opt-out, a disabled/deleted recipient, or loss of a usable phone cancels unsent SMS. Each batch checks channel delivery records before locking individual todos, avoiding repeated inserts for completed cycles. Personal lead time supports 0–43200 minutes, with 0 meaning a reminder at the deadline. When the catch-up window is also zero, each scan still covers deadlines in the previous calendar minute and the elapsed part of the current minute. Earlier deadlines are skipped. Disabling the global SMS switch pauses pending and retry records without consuming a sending budget or an attempt; re-enabling resumes delivery. The sender rereads the current lead time and retains records outside the due-soon window until the window opens or preferences change again. At the deadline, the overdue reminder cycle applies. New users default to a personal lead time of 1440 minutes. The old system-wide setting is hidden.
- The demo cron task is disabled by default.
- Do not register the same recurring business task in both `cron` and the async worker flow, or it will run twice.
- The current release must run exactly one `cron` instance. Ordinary tasks only have process-local `WithoutOverlapping` protection, so multiple instances can execute or enqueue the same schedule occurrence more than once. The Redis distributed lock covers only cron tasks marked as high risk and provides cross-instance mutual exclusion while a task is running; it does not guarantee one trigger per schedule occurrence. The lock has a fixed 30-minute TTL and no renewal, so a longer task can overlap after expiry. Release checks the owner token so an old holder cannot delete a newer holder's lock. Before running multiple `cron` instances, implement schedule-occurrence deduplication and lock renewal instead of relying on the current high-risk lock alone.

Only the `command init-system` CLI can rebuild the database. Stop old service, worker and cron processes before upgrading. The new version retires the previous reset task during definition sync and retains its execution history.

#### Business task submission and cancellation

- Register application tasks in [registerApplicationTasks](cmd/bootstrapx/app_tasks.go). The five built-in Cron jobs continue to run directly. Use `taskkit.RegisterDispatchCron` for scans that submit work and `taskkit.RegisterAsync` for Worker handlers. Automatic, manual and retried scans share the same submission logic. Dispatching scans are excluded from legacy queue consumption.
- On a new database, `command migrate up` creates `task_outbox` as part of `init_table`. Verify the table exists, upgrade Worker and Cron, then enable new producers. With queues enabled, Cron creates a publisher and checks the database for pending messages and result notifications. Keep queue namespaces and consumer settings consistent across processes. Automatic recovery requires a running Cron process. It retries transient metadata errors on the next tick. If the table is absent, migrate and restart Cron.
- `Submit` deduplicates by task code, scoped business key and generation. `BindTx` runs in the registration transaction. Repeated scans return the existing receipt. Use a new generation for a new reservation. Check `DispatchStatus` to distinguish pending delivery from confirmed enqueueing. A manual Cron `task_id` identifies the source. Submitting the same ID after completion can run the job again.
- Each request-log or file-list export remains independent. Personal list and detail responses include `dispatch_status=failed` only while the export is pending and delivery attempts are exhausted. Delivery is unconfirmed. Check the original task by `public_id` before resubmitting. Only the run still linked to the export can qualify for retry.
- Use `OnRequestTx` to reject cancellation or update business state in the same database. With `RevokeOnAccept`, also verify that the current run still owns the right to publish its result. Running jobs settle when their handler exits. Optional `OnResolved` subscribers must be idempotent by event ID. Use `taskkit.OnCanceled` for confirmed cancellations. Failed notifications retry independently. Business endpoints must authorize the request and verify ownership before calling `CancelBusinessTask`.
- See the [scheduled report and export tests](internal/service/taskcenter/dispatch_test.go). Run `go test ./internal/service/taskcenter -run 'TestScheduledReport|TestDispatchCronRecovery|TestAtomicExportAndRetry|TestExportDispatchExhaustion' -count=1`.

### Hot Reload

Enable it with:

```yaml
app:
  watch_config: true
```

Hot-reload supported:

- `logger.*`
- MySQL credentials, connection pool, and logging settings when the target database stays the same
- `redis.*`
- `app.base_url`
- `app.cors_*`
- `jwt.*` (`jwt.secret_key` changes are detected, but still require restart to take effect)

Detected but requires restart:

- `app.trusted_proxies`
- `mysql.enable`, `mysql.host`, `mysql.port`, and `mysql.database` (coordinate a restart of all backend processes)
- `cache.driver`
- Queue enablement, namespace, broker connection and worker scheduling options. After a shared Redis change, existing Asynq connections switch on process restart.
- `app.language`
- `app.allow_degraded_startup`
- `jwt.secret_key`
- service listen address and port
- route structure

Notes:

- `watch_config=true` only enables file watching; it does not mean every setting is safely swappable
- MySQL, Redis, and Casbin instances that support hot reload are rebuilt from the new config. A failed rebuild leaves the previous instance running.
- Startup and hot reload apply the same CORS validation. Configure explicit origins for cross-origin requests that use `app.cors_credentials`.
- JWT secret hot reload is not currently supported; changes are logged and only take effect after restart

## Development

### Add A New Endpoint

1. Write the controller in `internal/controller/`
2. Write the business logic in `internal/service/`
3. Define request params in `internal/validator/form/`
4. Declare the route under the appropriate security-policy group in `AdminRouteTree()`
5. Run `go run main.go -c ./config.yaml command api-route` if the API route table needs to be refreshed

### Validation Conventions

- For enum-like fields (for example `status`, `is_auth`, `method`), prefer explicit `oneof` constraints.
- For ID arrays (for example `role_ids`, `menu_list`, `api_list`), prefer `dive,gt=0` so invalid IDs such as `0` are rejected at validation stage.
- When adding/changing validation rules, add both positive and negative tests to prevent regressions.

### Test

```bash
go test ./...
go test ./tests/admin_test
```

HTTP integration tests under `tests` use only a dedicated test config (root `config.test.yaml`, or the `GOTEST_CONFIG` environment variable). Each test process creates, initializes, and removes its own temporary database on a real MySQL instance. Enabled Redis connections use process-local instances. On the dedicated test server, grant access to create, migrate, read, write, and drop databases named `go_layout_test_*`. See `tests/README.md` and `config/config.test.yaml.example`.

File-upload contract: `GET /admin/v1/system/file/upload/options` requires `file:create` permission and returns only the minimum current-driver, size/type allowlist, and direct/multipart capability settings; it does not return credentials, `bucket`, or endpoint. Upload initialization creates a server-side session and signs a `complete_token`; complete accepts only server metadata bound to that token, and multipart abort accepts only `complete_token`. On direct-upload completion, the server streams the temporary object into an independent final key and validates the actual content with SHA-256; the client hash is an integrity declaration and is not used for instant server-side reuse. Legacy sessions created for unverified instant reuse are rejected after upgrade; clients must initialize a new upload.

Storage drivers use compile-time `filestorage.DriverDefinition` registration. A second-party provider implements the base `Driver`, optionally implements `DirectUploadCapable`, `MultipartCapable`, `StatCapable`, and `ImageThumbnailCapable`, then calls `filestorage.RegisterDriver`; business services no longer branch on driver names. Custom configuration is stored under `config.<driver>` through `Config.DecodeProviderConfig` / `SetProviderConfig`, while unknown provider keys round-trip unchanged. Top-level string credentials opt into common encryption, masking, empty-to-clear, privileged reveal, and audit redaction through `SensitiveFields` plus `ProviderString` / `SetProviderString`. The paired frontend registers one explicit provider form with `registerStorageProviderForm` without changing `StorageConfigPanel.vue`. Driver IDs are persisted on file records and must remain stable; keep old registrations until historical objects are migrated.

The storage test endpoint, `POST /admin/v1/system/storage/test`, writes, reads, and deletes a random test object using the current draft endpoint. Grant `storage:config`, `storage:test`, and `storage:secret` only to trusted infrastructure administrators. Restrict production outbound traffic to approved object-storage domains or networks. Private-network object storage remains supported; checking that an endpoint is nonempty does not provide SSRF network isolation.

When an OSS bucket has versioning `Enabled` or `Suspended`, a delete marker hides the current object. Existing versions follow the bucket's retention and lifecycle policies and can continue to incur storage charges. The driver logs the first delete marker it receives for each bucket. The explicit storage connection test reports the versioning state in service logs and continues its read and write checks if the state cannot be verified, including when the credentials lack `oss:GetBucketVersioning`. [OSS DeleteObject and versioning](https://www.alibabacloud.com/help/en/oss/developer-reference/deleteobject)

Passwords, tokens, authentication headers, and registered provider credentials use an immutable request-log redaction baseline. `audit.sensitive_fields` configures additional business fields; clearing a list or removing a field cannot disable credential protection. The baseline covers requests, responses, query parameters, and audit diffs, while other fields remain configurable. Text request bodies that cannot be safely redacted structurally, including XML, YAML, TOML, and plain text, are replaced with an omission marker in logs. Malformed query strings are also omitted; request binding behavior is unchanged.

Audit logs use the `request_logs.change_diff` field. Writes with field-level differences can be filtered in list and export APIs with `has_change_diff=1`. Authenticated back-office business requests are never randomly sampled. `queue.audit_sample_get_keep_every` applies only to low-risk successful read-only traffic that cannot be associated with a signed-in user. `/ping`, `/health/readiness`, and unmatched-route 404 noise are excluded from both request logs and business-facing daily request statistics; a 404 returned by a matched business route is retained. Infrastructure traffic belongs in ingress/Prometheus-style telemetry rather than MySQL audit counters. The in-memory fallback does not evict accepted records, and it restores the current batch for retry after a transient database outage. The pipeline remains best-effort: simultaneous queue and database outages with buffer overflow, shutdown drain timeouts, and process crashes cannot guarantee zero loss. Overflow losses are counted and reported with rate-limited errors instead of repeatedly blocking business requests. Non-database triggers do not cover manual SQL.

During shutdown, the service drains accepted login logs before closing the database. It logs a warning after three seconds and continues waiting.

The dashboard and logs follow a “personal by default, global by permission” boundary. Every signed-in user may open the personal dashboard and personal request-log pages, but the server always scopes queries to the UID from the current token and never accepts another user ID. Global metrics, server monitoring, and all-user request logs still require the corresponding `dashboard:*` or `requestLog:*` permissions. Today's Operations and My Recent Operations include only writes, failures, high-risk events, or records with field changes, while excluding background WebSocket connections/tickets and self-log reads; the complete audit records remain available in request logs. `GET /admin/v1/dashboard/statistics` defaults to the latest seven calendar days and also accepts inclusive `start_date` / `end_date` values in `YYYY-MM-DD` format, up to 90 days, so the 7-day, 30-day, and custom dashboard controls share one server-side source of truth. The personal log defaults to `scope=regular`, which hides reads of its own list and detail endpoints so that searches and pagination do not flood the timeline; users can select `scope=self_reads` or explicitly filter by operation name to retrieve those audit records. Personal list and detail responses never expose JWTs, headers, queries, request or response bodies, or raw JSON differences. Natural-language summaries are generated only for registered user, role, department, menu, dictionary, system-config, profile, Product, file, and folder operations through route, action, and field allowlists; sensitive values stay masked or hidden, and unknown structures are omitted instead of falling back to raw content. Administrator details retain structured JSON for diagnostics and audit. The server-monitor response also exposes process-local audit counters under `app.audit` for accepted, sampled, queued, fallback, persisted, failed, permanently dropped, overflow-dropped, pending-buffer, and storage-unavailable states; aggregate them per instance in multi-replica deployments.

Personal todos, system notifications, and the task center serve different purposes. A todo means that one user still has work to complete, and signed-in users can only read their own `user_todos`. A notification communicates information; marking it as read does not mean the related business action is complete. The task center tracks backend asynchronous or scheduled execution, including run status, retries, and export results. It retains separate layers for definitions, sampled run details, full statistics aggregated by completion time, and Cron runtime state. Failed, timed-out, interrupted, and canceled details are always retained; statistics return `detail_time_basis/detail_start_time/detail_end_time` so the UI can drill down precisely by `finished_at`. Both details and statistics use the completion time rounded to the nearest second. Durations use the original timestamps. If the query includes no hourly window start, `detail_start_time`, `detail_end_time`, `detail_start_at` and `detail_end_at` are all `null`, and the UI disables drilldown. Successful details may be sampled, so successful totals do not promise a row-for-row detail reconciliation. A due reminder creates a notification but never changes todo state. Users may create, edit, change status, and delete manual todos. Business modules upsert business todos idempotently with `assignee_id + source_type + source_key`; users can only follow their internal action link, while completion or cancellation must come from the source module through `CloseBusinessTodo` so todo state cannot diverge from an order or approval record. Business and notification `action_url` values must be internal relative paths. Lists are ordered by overdue state, priority, and due date. The reference Product module now demonstrates the first real lifecycle: a disabled product creates an activation todo for its creator, disabled-state edits refresh that todo, enabling completes it, deletion cancels it, and a later enabled-to-disabled transition explicitly starts a new cycle without allowing ordinary retries to reopen historical terminal records. The My Todos page is a signed-in hidden route: it is omitted from the sidebar and its only product entry is View All on the dashboard todo card.

### SMS Channel Extension Boundary

This release implements optional Alibaba Cloud SMS-code login and todo due SMS reminders; both are disabled by default. Administrators with `sms:config` manage providers, templates, scene routes, and OTP limits under System Config; `sms:update` saves configuration and `sms:test` sends one controlled test message. The configuration is stored in the dedicated entity table `sys_sms_config`, encrypts AccessKey Secret with AES-256-GCM using an SMS-specific key derived from `security.credential_encryption_key`, returns only `********` through the API, and excludes plaintext credentials, phone numbers, and OTP values from request logs and audit diffs.

SMS login is exposed only when Redis is available and the enabled configuration is valid. OTP challenges, retry counters, phone/IP quotas, and one-time consumption use atomic Redis Lua operations and fail closed when Redis is unavailable. Phone and global daily budgets are reserved only after the resend cooldown passes; `sms:test` also has actor, recipient, and global limits. The initial implementation accepts mainland China numbers only. A generated unique index protects non-empty active phone identities. Fresh initialization does not assign a sample phone to the super administrator; a phone must be explicitly provisioned from an existing password-authenticated session by the user (with the current password) or an authorized administrator. Changing a login phone number revokes existing sessions. Todo SMS additionally requires both todo system switches, a valid route for scene 2 (todo due), a bound phone, and explicit user opt-in through `GET/POST /admin/v1/todo/reminder-preference`; the default is in-app on and SMS off. The SMS test endpoint accepts the complete current form draft, validates and sends with it in memory, and never persists it first. A `********` draft secret safely reuses the stored secret, an empty value explicitly clears it, and a newly entered secret is used only for that call. Request logging recursively masks provider-declared sensitive fields, phone numbers, and OTP values. Alibaba Cloud `endpoint` is the fixed full official URL `https://dysmsapi.aliyuncs.com`, not a Region ID such as `cn-hangzhou`. Login OTP sends never auto-retry. A provider `5xx`, a timeout, or a broken connection leaves the send outcome unknown. An issued OTP challenge remains valid until it expires or is consumed. Todo SMS records status `10` (unknown) and stops automatic retries. A definite rejection can still be retried up to three times for todo SMS.

SMS routing follows `scene -> template -> provider`; business modules submit only a scene, recipient, and template variables:

```text
1 (login OTP) --> aliyun --> SMS_OTP_TEMPLATE
2 (todo due)  --> aliyun --> SMS_TODO_TEMPLATE
```

The schema separates providers, templates, and scene routes. Provider-specific configuration must not hard-code fields such as `todo_due_template_code`:

```json
{
  "providers": {
    "aliyun": { "enabled": true, "access_key_id": "...", "access_key_secret": "...", "endpoint": "https://dysmsapi.aliyuncs.com" }
  },
  "templates": {
    "aliyun": {
      "login_otp": { "sign_name": "Example", "template_code": "SMS_OTP_TEMPLATE", "variables": ["code"] },
      "todo_due": { "sign_name": "Example", "template_code": "SMS_TODO_TEMPLATE", "variables": ["title", "due_at"] }
    }
  },
  "routes": {
    "1": { "provider": "aliyun", "template": "login_otp" },
    "2": { "provider": "aliyun", "template": "todo_due" }
  }
}
```

- The Provider contract is `Send(ctx, input)`, and Alibaba Cloud is the only first-party registration. To add a provider, implement Provider and its Factory, then register a `ProviderDefinition` in `RegisterBuiltinProviders`. Top-level credential names declared in `SensitiveFields` automatically receive mask-to-reuse, empty-to-clear, AES-256-GCM persistence, masked reads, and audit cleanup without service-level provider branches. Provider code must not branch on business scenes. Go uses compile-time registration rather than dynamic `.so` plugins; the paired frontend adds one explicit Vue form to its provider-form registry and must preserve providers/templates/routes it does not recognize.
- Scenes are code allowlisted. Administrators may route existing scenes but cannot invent behavior through configuration. Templates declare allowed variables: login accepts only `code`, while todo reminders accept only `title` and `due_at`. The initial config reserves the todo template but omits its route, so a real template must be configured before explicit enablement.
- Todo SMS uses the persistent `sms_deliveries` outbox, a business idempotency key, the Redis global daily budget, and per-user channel preferences; it does not reuse synchronous OTP delivery. The outbox never persists a plaintext phone number and rechecks the current bound phone and preference before sending. Completion, cancellation, rescheduling, loss of a usable phone, and opt-out cancel unsent records. Provider delivery receipts and manual replay of status 10 (unknown) are intentionally out of scope.
- Supply `security.credential_encryption_key` through an environment variable such as `${CREDENTIAL_ENCRYPTION_KEY}` and keep it separate from `jwt.secret_key`. Every `service`, `worker`, `cron`, and replica in one deployment must use the same value. The master key is independently derived for SMS credentials, OTP/HMAC, quota HMAC, and OSS credentials; derived keys are not reused across purposes. It is read only at process startup. Rotation requires offline old-key decryption and new-key re-encryption of existing `enc:v1` credentials followed by a coordinated restart; mixing old and new values makes some instances unable to decrypt. RAM Role/KMS and multiple key versions remain future options.
- The 0.11.0 baseline includes the SMS configuration table and its default permissions. Later changes require a new migration pair.

### Versioning and upgrade policy

- Version 0.12.0 consolidates the initialization migrations once. Earlier releases keep their history in their original tags. Subsequent schema, permission, and seed changes must append a new `up/down` pair to the 0.12.0 baseline.
- `docs/openapi.yaml` is versioned with the source. Regenerate it after route, security-policy, or API-metadata changes; CI and Release reject generator drift, and release archives include the generated contract. Maintain business fields and examples in `docs/api/`, run `node scripts/generate-api-documentation.mjs` with Node.js 24, and commit `docs/api-documentation.json`. CI, Release and formal builds reject bundle drift; the website discovers formal backend Releases and reads the complete documentation at each tagged commit.
- Releases follow SemVer: during `0.x`, incompatible changes increment the minor version and compatible fixes increment the patch version; after `1.x`, incompatible changes increment the major version, backward-compatible features increment the minor version, and compatible fixes increment the patch version. A tag triggers the release workflow, which verifies that the tag, source version, and CHANGELOG entry agree and runs unit tests, `go vet`, migration checks, and MySQL API integration tests; its archives include the binary, example configuration, RBAC model, migrations, READMEs, CHANGELOG, compatibility notes, LICENSE, and checksums.
- For later incremental upgrades of a database already on the 0.12.0 baseline, back up database and configuration → `command migrate check` → `command migrate up` → run `api-route -y` / `task sync-definitions` when required by the release notes → coordinate restart of `service/worker/cron` → verify readiness and critical authorization flows.
- Rollback must evaluate both binary and database state. Roll the database back only when the new migration explicitly provides a safe `down`; prefer a forward fix for data transformations or destructive schema changes. Every formal release should list compatibility boundaries, upgrade commands, rollback limits, and known risks in its release notes.

## Deployment

### Build

```bash
go build -o go-layout main.go
./go-layout service
```

If `-c` is not provided, use `GO_ENV=development` in development and ensure `config/config.yaml.example` exists in the current working directory or `config.yaml` has already been generated. For binary deployment, keep the config file next to the executable.

### Load Balancing And Multiple Instances

Multiple API instances can be exposed through a load balancer or Kubernetes Service. The load balancer must support WebSocket Upgrade. Use `/health/readiness` for readiness and `/ping` for liveness; readiness returns a non-2xx status when required dependencies are unavailable, so the instance should not receive traffic.

The default `local` storage is for a single instance. For multiple instances, enable OSS or another shared object store and use the same storage configuration for `service`, `worker`, and `cron`. All processes must also share the same MySQL/Redis logical database, JWT secret, and environment namespace.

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

Place the `map` in the Nginx `http` block. If a cloud load balancer or Ingress is used, enable its WebSocket Upgrade support and long-connection timeout as well.

If you are behind a reverse proxy, add the proxy address or CIDR to `app.trusted_proxies`.

## Project Layout

```text
gin-layout/
├── cmd/                    # CLI entrypoints
├── config/                 # Config structs and example config
├── data/                   # MySQL / Redis and migrations
├── docs/                   # Supplementary docs and resources
├── internal/
│   ├── access/             # Access and permission infrastructure
│   ├── controller/         # Controllers
│   ├── middleware/         # Middlewares
│   ├── model/              # Data models
│   ├── resources/          # Resource transformers
│   ├── routers/            # Declarative routing
│   ├── service/            # Business services
│   └── validator/          # Request validation
├── pkg/                    # Shared utilities
├── storage/                # File storage
├── tests/                  # Route and integration tests
└── README.md
```

## 💝 Support This Project

Thanks for using `gin-layout`.

If this project helps you, you can support its ongoing development and maintenance.

<a href="./docs/DONATE.en.md">
  <img src="https://img.shields.io/badge/BUY_ME_A_COFFEE-SUPPORT_AUTHOR-f08a24?style=for-the-badge&logo=buymeacoffee&logoColor=ffdd00&labelColor=4a4a4a" alt="Support the author" />
</a>

## License

This project is released under the MIT License. See [LICENSE](LICENSE).

## Contributing

Issues and pull requests are welcome.

## Disclaimer

This project is provided **“as is”**, without any express or implied warranty. It may contain defects, security vulnerabilities, or implementations that do not fit a specific business scenario. Before using it in production, you should perform your own code review, security hardening, configuration review, permission validation, and data backup. Any issues caused by using, relying on, deploying, modifying, or operating this project are the responsibility of the user.

Before releasing, run `go run . command release-check`. Maintain `docs/release.json` and `docs/upgrades/<version>.md`. `./build.sh --release` requires a clean version tag; development builds include dev/commit/dirty metadata. Use `version --json` for build identity. Backend and admin UI versions advance independently; deploy only mutually supported compatibility ranges. The website has no separate release version; its API docs identify the backend version and matching admin UI tag. See [version policy](docs/COMPATIBILITY.md).
