const parameter = (name, location, type, required, description, example) => ({
  name,
  location,
  type,
  required,
  description,
  example
})

const query = (name, type, required, description, example, queryEncoding) => ({
  ...parameter(name, 'Query', type, required, description, example),
  ...(queryEncoding && { queryEncoding })
})
const body = (name, type, required, description, example) => parameter(name, 'Body', type, required, description, example)
const sortBody = (max, required = false) => body('sort', 'integer', required, '排序值，0 至 ' + max + '，越大越靠前', 100)
const path = (name, type, required, description, example) => parameter(name, 'Path', type, required, description, example)
const header = (name, type, required, description, example) => parameter(name, 'Header', type, required, description, example)

const sessionTiming = {
  session_id: 'fc7d04ea-85b3-45f1-a533-98dd1db13bc0',
  server_time: 1790805600,
  idle_expires_at: 1790812800,
  session_expires_at: 1791064800,
  access_seconds: 7200,
  refresh_seconds: 86400,
  warning_seconds: 180
}
const paginate = [
  query('page', 'integer', false, '页码，从 1 开始', 1),
  query('per_page', 'integer', false, '每页条数，最大 200', 10)
]
// 普通列表按字段名排序，导出中心单独使用数字排序字段。
const sortedPage = (...fields) => [
  ...paginate,
  query('sort_by', 'string', false, '可排序字段：' + fields.join('、'), fields[0]),
  query('sort_order', 'integer', false, '排序方向，1=升序，2=降序', 1)
]
const idQuery = [query('id', 'integer', true, '资源 ID', 1)]
const idBody = [body('id', 'integer', true, '资源 ID', 1)]
const dateRange = [
  query('start_time', 'string', false, '开始时间', '2026-09-01 00:00:00'),
  query('end_time', 'string', false, '结束时间', '2026-09-30 23:59:59')
]
const taskDateRange = [
  query('start_time', 'string', false, '包含的开始时间，支持 RFC3339 或服务端时区的 YYYY-MM-DD HH:mm:ss', '2026-09-01T00:00:00+08:00'),
  query('end_time', 'string', false, '包含的结束时间，支持 RFC3339 或服务端时区的 YYYY-MM-DD HH:mm:ss', '2026-09-07T23:59:59+08:00')
]

const success = (data = {}) => ({ code: 0, msg: 'OK', data: data == null ? {} : (Array.isArray(data) || typeof data !== 'object' ? { result: data } : data), cost: '2.31ms', request_id: '7d9d6d0e-51a3-4b80-a3b2-6ec759f5cd30' })
const collection = (item, extra = {}) => success({ total: 1, per_page: 10, current_page: 1, last_page: 1, data: [item], ...extra })

const dictValueDescription = '内置数字字典填写整数，自定义字典和 HTTP 方法填写文本'
const apiAuthModeDescription = '接口鉴权，0=不校验访问令牌（端点可另验刷新 Cookie 或 WebSocket 票据），1=仅校验访问令牌，2=校验访问令牌及接口权限'
const runStatusDescription = '运行状态，1=等待，2=执行中，3=成功，4=失败，5=取消，6=等待重试，7=超时，8=中断'
const exportDeliveryDescription = '仅当导出仍在等待（status=1）且自动投递次数耗尽时，返回 dispatch_status=failed，表示投递未确认。请提供 public_id 联系管理员核对，避免重复提交。'
const taskStatsQuery = [
  query('task_code', 'string', false, '任务编码', 'cron:file-access-flush'),
  query('kind', 'integer', false, '任务类型，1=异步，2=定时', 2),
  query('source', 'integer', false, '任务来源，1=队列，2=定时调度，3=手动触发', 3),
  ...taskDateRange
]
const taskDeliveryDescription = 'status 表示执行结果。can_cancel 表示任务中心可否申请取消或重发信号，操作还需 task:cancel 权限。受限原因见 cancel_block_reason。dispatch_status 表示队列投递，pending=待投递，sent=已入队，failed=投递未确认（已耗尽自动尝试次数），stopped=已停止投递。cancel_sync_status 表示取消结果通知，pending=待同步，sent=已同步，failed=同步失败。无对应投递记录时省略该状态。示例中的任务在协作取消期间先执行成功，最终结果仍待通知。'
const fileTypeDescription = '文件类别，1=图片，2=PDF，3=Word，4=Excel，5=PPT，6=压缩包，7=文本，8=音频，9=视频，10=其他'

const dashboardLogin = { last_login: '2026-09-16 09:12:00', last_ip: '127.0.0.1' }
const dashboardStorage = { total_count: 10, total_size_bytes: 524288, by_type: [{ file_type: 1, count: 10, size_bytes: 524288 }] }

const samples = {
  admin: { id: 10000, username: 'zhangsan', nickname: '张三', phone_number: '138****8000', email: 'z***@example.com', status: 1, status_name: '启用', dept_id: 0, departments: [{ id: 3, name: '运营部', pid: 1 }], role_list: [], created_at: '2026-09-16 10:20:30' },
  permission: {
    id: 12,
    name: 'API Permission List',
    description: 'List API permissions',
    name_zh_cn: '接口列表',
    description_zh_cn: '获取接口权限列表',
    method: 'GET',
    route: '/admin/v1/permission/list',
    is_auth: 2,
    is_auth_name: '校验访问令牌及接口权限',
    is_effective: 1,
    sort: 100
  },
  menu: { id: 10, title: '产品管理', name: 'Product', code: 'product', path: '/product', type: 2, status: 1, is_show: 1, api_list: [12, 13] },
  role: { id: 2, name: '运营管理员', code: 'operator', status: 1, data_scope: 2, menu_list: [10, 11], dept_ids: [1] },
  department: { id: 1, name: '总部', pid: 0, sort: 100, description: '默认组织', children: [] },
  product: { id: 1, name: '示例产品', description: '用于演示后台 CRUD', price: 19900, status: 1, status_name: '启用', dept_id: 1, dept_name: '总部', created_at: '2026-09-16 10:20:30' },
  config: { id: 8, config_key: 'system.name', config_name: '系统名称', config_value: 'Gin Layout', value_type: 1, group_code: 'base', status: 1 },
  dictType: { id: 3, type_code: 'sales_channel', type_name: '销售渠道', status: 1, sort: 100 },
  dictItem: { id: 9, type_code: 'sales_channel', label: '直营网店', value: 'web', color: '#22c55e', status: 1, sort: 100 },
  file: { id: 21, uuid: 'a73d42cfe53b4d19b8d65470a1c5ad89', origin_name: 'avatar.png', mime_type: 'image/png', file_type: 1, upload_source: 1, upload_status: 3, storage_status: 3, size: 245760, is_public: 1, storage_driver: 'local', folder_id: 0, created_at: '2026-09-16 10:20:30' },
  notification: { id: 15, topic: 1, category: 'export', title: '任务执行完成', content: '导出任务已完成', is_read: false, action_url: '/system/export', created_at: '2026-09-16 10:20:30' },
  exportRecord: { public_id: 'c6317363-7e0f-42f6-90cd-30469f046bcd', export_name: '请求日志', scene: 1, status: 3, stage: 10, progress: 100, total_count: 100, processed_count: 100, file_uuid: 'a73d42cf-e53b-4d19-b8d6-5470a1c5ad89', file_name: 'request-log-20260916.csv', file_size: 245760, file_expires_at: '2026-09-23 10:20:31', file_expired: false, download_ready: true, format: 1, created_at: '2026-09-16 10:20:30', finished_at: '2026-09-16 10:20:31' },
  requestLog: { id: 31, request_id: 'req_01J8ABCD', method: 'POST', request_kind: 1, execution_time_scope: 1, base_url: '/admin/v1/product/update', operation_name: '更新产品', operator_account: 'zhangsan', operation_status: 0, is_high_risk: 0, execution_time_us: 23840, created_at: '2026-09-16 10:20:30' },
  loginLog: { id: 18, username: 'zhangsan', ip: '127.0.0.1', os: 'macOS', browser: 'Chrome', login_status: 1, login_status_name: '成功', is_revoked: 1, revoked_code: 6, revoked_code_name: '本人变更登录凭据（密码或手机号）', created_at: '2026-09-16 10:20:30' },
  task: { id: 4, code: 'cron:file-access-flush', name: '文件访问时间回写', kind: 2, record_success_mode: 3, status: 1, allow_manual: 1, allow_retry: 0, cron_spec: '0 * * * * *' },
  businessTask: { id: 9, code: 'report:preview', name: '生成报表预览', kind: 1, queue: 'default', record_success_mode: 1, status: 1, allow_manual: 0, allow_retry: 1, business_submit_only: true },
  taskRun: {
    id: 42, task_code: 'report:preview', kind: 1, source: 1, source_id: 'managed:ac49c8d6-cfd2-4377-a8af-485e7be70e95', queue: 'default', status: 3, detail_record_mode: 3,
    can_cancel: false, cancel_block_reason: '任务已完成或状态已变化，无法取消', dispatch_status: 'sent', cancel_sync_status: 'pending',
    started_at: '2026-09-06 10:20:30', finished_at: '2026-09-06 10:20:35', cancel_requested_at: '2026-09-06 10:20:34', duration_ms: 5000
  },
  cronState: { task_code: 'cron:file-access-flush', last_status: 3, last_sync_status: 3, last_run_at: '2026-09-16 03:00:00', next_run_at: '2026-09-17 03:00:00' }
}

const adminListParams = [...sortedPage('id', 'username', 'nickname', 'created_at', 'updated_at'), query('username', 'string', false, '登录账号', 'zhangsan'), query('nickname', 'string', false, '昵称', '张三'), query('status', 'integer', false, '状态：0=禁用，1=启用', 1), query('dept_id', 'integer', false, '部门 ID', 1)]

const menuNode = { id: 10, name: 'Product', path: '/business/product', component_key: 'product:index', pid: 0, type: 2, status: 1, is_show: 1, is_auth: 1 }
const menuTitles = { 'zh-CN': '产品管理', 'en-US': 'Products' }

const families = [
  {
    prefix: '/admin/v1/admin-user/', sample: samples.admin,
    list: adminListParams,
    create: [body('username', 'string', true, '用户名，3~20 位字母、数字或下划线', 'zhangsan'), body('nickname', 'string', true, '昵称', '张三'), body('password', 'string', true, '密码，6~32 位', 'ChangeMe123!'), body('email', 'string', false, '邮箱', 'zhangsan@example.com'), body('status', 'integer', false, '状态：0=禁用，1=启用', 1), body('dept_ids', 'integer[]', false, '部门 ID 列表', [1])]
  },
  {
    prefix: '/admin/v1/permission/', sample: samples.permission,
    list: [
      ...sortedPage('code', 'route', 'method', 'sort'),
      header('Accept-Language', 'string', false, 'name 和 description 使用请求语言，name_zh_cn 和 description_zh_cn 始终提供可编辑的中文原文', 'en-US'),
      query('keyword', 'string', false, '名称或路由关键词', 'permission'),
      query('method', 'string', false, '按接口声明的方法筛选。ANY 表示同一路径支持全部方法', 'GET'),
      query('is_auth', 'integer', false, apiAuthModeDescription, 2),
      query('is_effective', 'integer', false, '接口是否有效：0=否，1=是', 1)
    ],
    create: [body('name', 'string', true, '接口名称', '产品列表'), body('description', 'string', false, '接口说明', '查询产品分页列表'), sortBody(2147483647, true)]
  },
  {
    prefix: '/admin/v1/menu/', sample: { ...menuNode, title_i18n: menuTitles, api_list: [12, 13] },
    create: [body('title_i18n', 'object', true, '多语言标题', { 'zh-CN': '产品管理', 'en-US': 'Products' }), body('type', 'integer', true, '菜单类型：1=目录，2=菜单，3=按钮', 2), body('name', 'string', false, '前端路由名称', 'Product'), body('path', 'string', false, '前端路由地址', '/product'), body('code', 'string', false, '按钮权限标识，type=3 时必填', 'product:list'), body('api_list', 'integer[]', false, '绑定的接口 ID', [12, 13]), body('status', 'integer', false, '状态：0=禁用，1=启用', 1), sortBody(2147483647)]
  },
  {
    prefix: '/admin/v1/role/', sample: samples.role,
    list: [...sortedPage('id', 'name', 'code', 'sort', 'created_at', 'updated_at'), query('name', 'string', false, '角色名称', '运营'), query('code', 'string', false, '角色编码', 'operator'), query('status', 'integer', false, '状态：0=禁用，1=启用', 1)],
    create: [body('name', 'string', true, '角色名称', '运营管理员'), body('code', 'string', false, '角色编码', 'operator'), body('description', 'string', false, '角色说明', '负责日常运营'), body('status', 'integer', false, '状态：0=禁用，1=启用', 1), body('data_scope', 'integer', false, '数据范围：1~5', 2), body('menu_list', 'integer[]', false, '菜单 ID 列表', [10, 11]), body('dept_ids', 'integer[]', false, '部门 ID 列表', [1]), sortBody(8388607)]
  },
  {
    prefix: '/admin/v1/department/', sample: samples.department,
    create: [body('name', 'string', true, '部门名称', '研发部'), body('pid', 'integer', false, '上级部门 ID，0 表示根节点', 1), body('description', 'string', false, '部门说明', '产品研发团队'), sortBody(2147483647)]
  },
  {
    prefix: '/admin/v1/product/', sample: samples.product,
    list: [...sortedPage('id', 'name', 'price', 'created_at'), query('name', 'string', false, '产品名称', '示例产品'), query('status', 'integer', false, '状态：0=禁用，1=启用', 1)],
    create: [body('name', 'string', true, '产品名称，最长 200 字符', '示例产品'), body('description', 'string', false, '产品说明', '用于演示后台 CRUD'), body('price', 'integer', false, '价格，单位由业务约定', 19900), body('status', 'integer', false, '状态：0=禁用，1=启用', 1), body('dept_id', 'integer', false, '所属部门；不传使用用户默认部门', 1)]
  },
  {
    prefix: '/admin/v1/system/config/', sample: samples.config,
    list: [...sortedPage('id', 'config_key', 'group_code', 'sort', 'updated_at'), query('config_key', 'string', false, '参数键名', 'system.name'), query('config_name', 'string', false, '参数名称', '系统名称'), query('group_code', 'string', false, '参数分组', 'base'), query('value_type', 'integer', false, '配置值类型，1=文本，2=数字，3=布尔，4=JSON', 1), query('status', 'integer', false, '状态：0=禁用，1=启用', 1)],
    create: [body('config_key', 'string', true, '参数键名', 'system.name'), body('config_name_i18n', 'object', true, '多语言参数名称', { 'zh-CN': '系统名称', 'en-US': 'System name' }), body('config_value', 'string', false, '参数值', 'Gin Layout'), body('value_type', 'integer', true, '配置值类型，1=文本，2=数字，3=布尔，4=JSON', 1), body('group_code', 'string', false, '参数分组', 'base'), body('status', 'integer', false, '状态：0=禁用，1=启用', 1), sortBody(4294967295)]
  },
  {
    prefix: '/admin/v1/system/dict/type/', sample: samples.dictType,
    list: [...sortedPage('id', 'type_code', 'sort', 'updated_at'), query('type_code', 'string', false, '字典类型编码', 'sales_channel'), query('type_name', 'string', false, '字典类型名称', '销售渠道'), query('status', 'integer', false, '状态：0=禁用，1=启用', 1)],
    create: [body('type_code', 'string', true, '字典类型编码', 'sales_channel'), body('type_name_i18n', 'object', true, '多语言名称', { 'zh-CN': '销售渠道', 'en-US': 'Sales channel' }), body('status', 'integer', false, '状态：0=禁用，1=启用', 1), sortBody(4294967295)]
  },
  {
    prefix: '/admin/v1/system/dict/item/', sample: samples.dictItem,
    list: [...sortedPage('id', 'value', 'sort', 'updated_at'), query('type_code', 'string', true, '字典类型编码', 'sales_channel'), query('label', 'string', false, '字典标签', '直营网店'), query('value', 'integer|string', false, dictValueDescription, 'web'), query('status', 'integer', false, '状态：0=禁用，1=启用', 1)],
    create: [body('type_code', 'string', true, '字典类型编码', 'sales_channel'), body('label_i18n', 'object', true, '多语言标签', { 'zh-CN': '直营网店', 'en-US': 'Online store' }), body('value', 'integer|string', true, dictValueDescription, 'web'), body('color', 'string', false, '展示颜色', '#22c55e'), body('is_default', 'integer', false, '是否默认：0=否，1=是', 0), body('status', 'integer', false, '状态：0=禁用，1=启用', 1), sortBody(4294967295)]
  }
]

const requestBodyFrom = (parameters) => Object.fromEntries(parameters.filter((item) => item.location === 'Body' && item.example !== undefined).map((item) => [item.name, item.example]))

// 更新表单逐接口对应后端 form，不能从创建参数推断必填性或不可修改字段。
const updateParameters = {
  '/admin/v1/admin-user/': [
    ...idBody,
    body('username', 'string', false, '用户名，3~20 位字母、数字或下划线', 'zhangsan'),
    body('nickname', 'string', false, '昵称', '张三'),
    body('password', 'string', false, '新密码，6~32 位；不改密码时省略', undefined),
    body('phone_number', 'string', false, '手机号', '13800138000'),
    body('country_code', 'string', false, '国家代码：86 或 +86', '86'),
    body('email', 'string', false, '邮箱', 'zhangsan@example.com'),
    body('status', 'integer', false, '状态：0=禁用，1=启用', 1),
    body('is_super_admin', 'integer', false, '超级管理员身份，0=否，1=拥有全部管理功能和部门数据权限。默认账号 ID 1 的身份固定为 1', 0),
    body('avatar', 'string', false, '头像地址', undefined),
    body('dept_ids', 'integer[]', false, '部门 ID 列表；不传保持原值', [1])
  ],
  '/admin/v1/permission/': [
    ...idBody,
    body('name', 'string', true, '接口名称的中文原文，编辑时取列表的 name_zh_cn，最长 60 字符', '接口列表'),
    body('description', 'string', false, '接口说明的中文原文，编辑时取列表的 description_zh_cn，可为空', '获取接口权限列表'),
    sortBody(2147483647, true)
  ],
  '/admin/v1/menu/': [
    ...idBody,
    body('title_i18n', 'object', true, '完整多语言标题；省略已有语言表示删除，zh-CN/en-US 至少一种非空', { 'zh-CN': '产品管理', 'en-US': 'Products' }),
    body('type', 'integer', true, '菜单类型：1=目录，2=菜单，3=按钮', 2),
    body('name', 'string', false, '前端路由名称；type=2 时必填', 'Product'),
    body('code', 'string', false, '按钮权限标识；type=3 时必填', ''),
    body('path', 'string', false, '前端路由地址', '/business/product'),
    body('component_key', 'string', false, '前端 componentMap 注册的语义标识，不是组件文件路径', 'product:index'),
    body('pid', 'integer', false, '上级菜单 ID，0=根节点', 0),
    body('icon', 'string', false, '菜单图标', ''),
    body('api_list', 'integer[]', false, '绑定的接口 ID', [12, 13]),
    body('is_show', 'integer', false, '是否显示：0=否，1=是', 1),
    body('is_auth', 'integer', false, '是否需要授权：0=否，1=是', 1),
    body('is_new_window', 'integer', false, '新窗口打开：0=否，1=是', 0),
    body('is_external_links', 'integer', false, '是否外链：0=否，1=是', 0),
    body('redirect', 'string', false, '重定向地址', ''),
    body('status', 'integer', false, '状态：0=禁用，1=启用', 1),
    sortBody(2147483647),
    body('description', 'string', false, '菜单说明', ''),
    body('animate_enter', 'string', false, '进入动画类名', ''),
    body('animate_leave', 'string', false, '离开动画类名', ''),
    body('animate_duration', 'number', false, '动画持续时间（秒，0-99999999，保存2位小数）', 1.5)
  ],
  '/admin/v1/role/': [
    ...idBody,
    body('name', 'string', true, '角色名称；角色编码创建后不能修改', '运营管理员'),
    body('description', 'string', false, '角色说明', '负责日常运营'),
    body('status', 'integer', false, '状态：0=禁用，1=启用', 1),
    sortBody(8388607),
    body('data_scope', 'integer', false, '数据范围：1=全部，2=本部门及子部门，3=本部门，4=本人，5=自定义部门', 2),
    body('menu_list', 'integer[]', false, '真实授权菜单或按钮 ID 列表', [10, 11]),
    body('dept_ids', 'integer[]', false, '自定义部门 ID 列表，data_scope=5 时使用', [])
  ],
  '/admin/v1/department/': [
    ...idBody,
    body('name', 'string', true, '部门名称', '研发部'),
    body('pid', 'integer', false, '上级部门 ID，0=根部门', 0),
    body('description', 'string', false, '部门说明', '产品研发团队'),
    sortBody(2147483647)
  ],
  '/admin/v1/product/': [
    ...idBody,
    body('name', 'string', true, '产品名称，最长 200 字符', '示例产品'),
    body('description', 'string', false, '产品说明', '用于演示后台 CRUD'),
    body('price', 'integer', false, '价格，非负整数', 19900),
    body('status', 'integer', false, '状态：0=禁用，1=启用', 1),
    body('dept_id', 'integer', false, '所属部门 ID', 1)
  ],
  '/admin/v1/system/config/': [
    ...idBody,
    body('config_key', 'string', true, '参数键名，最长 100 字符', 'system.name'),
    body('config_name_i18n', 'object', true, '多语言名称，按提交的语言合并', { 'zh-CN': '系统名称', 'en-US': 'System name' }),
    body('config_value', 'string', false, '参数值', 'Gin Layout'),
    body('value_type', 'integer', true, '配置值类型，1=文本，2=数字，3=布尔，4=JSON', 1),
    body('group_code', 'string', false, '参数分组', 'base'),
    body('is_sensitive', 'integer', false, '是否敏感：0=否，1=是', 0),
    body('is_visible', 'integer', false, '是否展示：0=否，1=是', 1),
    body('manage_tab', 'string', false, '专属配置页签', ''),
    body('status', 'integer', false, '状态：0=禁用，1=启用', 1),
    sortBody(4294967295),
    body('remark', 'string', false, '备注，最长 255 字符', '')
  ],
  '/admin/v1/system/dict/type/': [
    ...idBody,
    body('type_name_i18n', 'object', true, '多语言名称，按提交的语言合并；类型编码创建后不能修改', { 'zh-CN': '销售渠道', 'en-US': 'Sales channel' }),
    body('status', 'integer', false, '状态：0=禁用，1=启用', 1),
    sortBody(4294967295),
    body('remark', 'string', false, '备注，最长 255 字符', '')
  ],
  '/admin/v1/system/dict/item/': [
    ...idBody,
    body('type_code', 'string', true, '字典类型编码，最长 100 字符', 'sales_channel'),
    body('label_i18n', 'object', true, '多语言标签，按提交的语言合并', { 'zh-CN': '直营网店', 'en-US': 'Online store' }),
    body('value', 'integer|string', true, dictValueDescription, 'web'),
    body('color', 'string', false, '展示颜色', '#22c55e'),
    body('tag_type', 'string', false, '标签类型', 'success'),
    body('is_default', 'integer', false, '是否默认：0=否，1=是', 0),
    body('status', 'integer', false, '状态：0=禁用，1=启用', 1),
    sortBody(4294967295),
    body('remark', 'string', false, '备注，最长 255 字符', '')
  ]
}

const familyDocumentation = (endpoint) => {
  const family = families.find((item) => endpoint.path.startsWith(item.prefix))
  if (!family) return null
  const action = endpoint.path.slice(family.prefix.length)
  if (action === 'list') return { parameters: family.list, responseExample: collection(family.sample), source: 'form' }
  if (action === 'options') return { parameters: [query('keyword', 'string', false, '远程搜索关键词', '')], responseExample: success([{ id: family.sample.id, name: family.sample.name || family.sample.title || '示例选项' }]), source: 'form' }
  if (action === 'detail') return { parameters: idQuery, responseExample: success(family.sample), source: 'form' }
  if (action === 'create') return { parameters: family.create, requestBody: requestBodyFrom(family.create), responseExample: success({}), source: 'form' }
  if (action === 'update' && updateParameters[family.prefix]) {
    const parameters = updateParameters[family.prefix]
    return { parameters, requestBody: requestBodyFrom(parameters), responseExample: success({}), source: 'form' }
  }
  if (action === 'delete') return { parameters: idBody, requestBody: { id: 1 }, responseExample: success({}), source: 'form' }
  return null
}

const requestKindDescription = '请求类型，1=HTTP，2=WebSocket'
const executionScopeDescription = '耗时口径，1=单次请求，2=连接存续时间，3=不统计'
const requestMethodDescription = '实际请求方法，可选 GET、POST、PUT、PATCH、DELETE、HEAD、OPTIONS、CONNECT、TRACE'
const requestLogParams = [...paginate, query('request_kind', 'integer', false, requestKindDescription, 1), query('execution_time_scope', 'integer', false, executionScopeDescription, 1), query('request_id', 'string', false, '请求 ID', 'req_01J8ABCD'), query('operator_account', 'string', false, '操作账号', 'zhangsan'), query('operation_status', 'integer', false, '操作结果筛选，0=成功，1=所有非零错误码', 0), query('is_high_risk', 'integer', false, '是否高风险：0=否，1=是', 0), query('method', 'string', false, requestMethodDescription, 'POST'), ...dateRange]
const fileIncludeHiddenDescription = '是否包含隐藏目录及其整个子树，0=排除，1=包含。普通管理员传 1 时需有 file:showHidden 权限'
const fileListParams = [
  ...paginate,
  query('uuid', 'string', false, '文件 UUID，精确匹配', samples.file.uuid),
  query('origin_name', 'string', false, '原始文件名', 'avatar.png'),
  query('file_type', 'integer[]', false, fileTypeDescription + '。多个编号以逗号分隔', [1, 2], 'csv'),
  query('folder_id', 'integer', false, '目录 ID', 0),
  query('include_hidden', 'integer', false, fileIncludeHiddenDescription, 0),
  query('storage_driver', 'string', false, '存储驱动：local/aliyun_oss', 'local'),
  query('is_deleted', 'integer', false, '是否已删除：0=否，1=是', 0)
]

const jsonPost = (parameters, responseExample = success({})) => ({ parameters, requestBody: requestBodyFrom(parameters), responseExample, source: 'form' })
const queryGet = (parameters, responseExample) => ({ parameters, responseExample, source: 'form' })
const noParams = (responseExample, responseKind = 'JSON') => ({ parameters: [], responseExample, responseKind, source: 'none' })
const todoSample = { id: 12, group_id: 3, title: '核对订单', description: '今天完成', priority: 2, status: 1, source_type: 'manual', due_at: '2026-09-24 18:00:00', can_edit: true, can_delete: true, can_update_status: true }
const todoSummarySample = { total: 5, pending: 3, processing: 1, completed: 1, canceled: 0, overdue: 1, due_today: 2 }
const exportSummarySample = { total: 7, pending: 1, running: 1, retrying: 1, success: 2, failed: 1, canceled: 1, timeout: 0, interrupted: 0 }
const todoGroupQuery = query('group_id', 'integer', false, '分组 ID；不传查全部，0=未分组', 3)
const smsConfigSample = {
  enabled: true,
  providers: { aliyun: { enabled: true, access_key_id: '<access_key_id>', access_key_secret: '********', endpoint: 'https://dysmsapi.aliyuncs.com' } },
  templates: { aliyun: { login_otp: { sign_name: '示例签名', template_code: 'SMS_123456789', variables: ['code'] } } },
  routes: { 1: { provider: 'aliyun', template: 'login_otp' } },
  otp: { ttl_seconds: 300, resend_interval_seconds: 60, max_attempts: 5, ip_limit_per_10_minutes: 10, phone_daily_limit: 20, global_daily_limit: 1000 }
}

const positionSample = { id: 7, code: 'content_editor', name: '内容编辑', status: 1, sort: 10, remark: '维护部门文章' }
const positionRole = { id: 2, name: '运营管理员', code: 'operator', status: 1 }
const positionRolePreview = { ...positionRole, data_scope: 3, departments: [], menus: [{ id: 12, code: 'product:list', title: '查看产品', type: 3, status: 1 }] }
const positionOption = { id: 7, code: 'content_editor', name: '内容编辑', status: 1, has_roles: true, roles: [positionRole] }
const positionFields = [
  body('code', 'string', true, '岗位唯一编码，最长 60 字符', 'content_editor'),
  body('name', 'string', true, '岗位名称，最长 60 字符', '内容编辑'),
  body('status', 'integer', false, '岗位状态，0=停用，1=启用', 1),
  body('sort', 'integer', false, '排序权重，0 至 16777215，越大越靠前', 10),
  body('remark', 'string', false, '岗位说明，最长 255 字符', '维护部门文章')
]

const articleAsset = { uuid: 'a73d42cfe53b4d19b8d65470a1c5ad89', name: '封面.png', mime_type: 'image/png', size: 245760 }
const articleCategory = { id: 4, name: '活动' }
const articleTag = { id: 9, name: '活动纪要' }
const articleTaxonomy = { category_id: articleCategory.id, category: articleCategory.name, tags: [articleTag] }
const articleReading = { id: 12, title: '秋季活动纪要', summary: '活动安排与现场记录', ...articleTaxonomy, published_at: '2026-10-09 09:00:00' }
const articleText = '## 活动记录\n\n![现场](attachment:' + articleAsset.uuid + ')'
const articleQuery = [
  ...paginate,
  query('keyword', 'string', false, '标题或摘要关键词，最多 200 字', '活动'),
  query('category_id', 'integer', false, '文章版本保存的类目 ID，0 或省略时不限类目', articleCategory.id),
  query('tag_id', 'integer', false, '文章版本包含的标签 ID，0 或省略时不限标签', articleTag.id),
  query('category', 'string', false, '按文章版本保存的类目名称精确筛选，兼容历史分类文本，最多 100 字', articleCategory.name)
]
const articleRevision = query('revision_id', 'integer', false, '同一文章的历史修订 ID；缺省返回当前工作稿', 23)
const articleFileQuery = query('uuid', 'string', true, '所读文章版本中的附件 UUID', articleAsset.uuid)
const articleWorking = { id: 12, version: 5, editor_type: 1, dept_id: 3, dept_name: '运营部', created_by: 18, title: articleReading.title, summary: articleReading.summary, ...articleTaxonomy, status: 1, visibility: 1, current_revision_id: 23, published_revision_id: 20, allowed_actions: [2, 3], updated_at: '2026-10-10 09:00:00' }
const articleFields = [
  body('title', 'string', true, '文章标题，最多 200 字', articleReading.title),
  body('summary', 'string', false, '摘要，最多 1000 字', articleReading.summary),
  body('category_id', 'integer', false, '单选文章类目，0=清空。改稿省略类目字段时沿用已关联类目，停用类目仅可保留原选择', articleCategory.id),
  body('category', 'string', false, '旧客户端使用的分类文本，最多 100 字。传入 category_id 时以所选类目为准'),
  body('tag_ids', 'integer[]', false, '业务类型为 article 的标签 ID，按传入顺序保存，最多 100 个且不可重复。改稿省略沿用原标签，空数组清空，停用标签仅可保留原选择', [articleTag.id]),
  body('tag_names', 'string[]', false, '手填文章标签，名称首尾去空白后不能为空，区分大小写，每项最多 100 字。保存草稿时复用同名文章标签或创建启用标签，按输入顺序追加到已选标签，合并去重后最多 100 个', ['活动复盘']),
  body('content', 'string', true, 'Markdown 正文，最多 100000 字；可通过 attachment:UUID 引用本版本附件', articleText),
  body('visibility', 'integer', false, '1=公开，发布后所有登录用户可读（新建默认），2=归属部门，3=指定部门。改稿省略时沿用当前范围', 1),
  body('reader_dept_ids', 'integer[]', false, '新建或切换到 visibility=3 时须提供非空部门列表；在原指定部门范围上改稿时，省略可沿用原列表', []),
  body('attachment_uuids', 'string[]', false, '属于此修订的完整附件 UUID 列表', [articleAsset.uuid])
]
const aiProvider = { id: 1, name: '编辑部写作模型', protocol: 1, base_url: 'https://llm.example.com/v1', model: 'editor-model', enabled: 1, is_default: 1, has_api_key: true }
const aiProviderFields = [
  body('name', 'string', true, '供应商显示名称，最多 100 字', aiProvider.name),
  body('protocol', 'integer', true, '请求协议，1=OpenAI 兼容 Chat Completions，2=Anthropic Messages', aiProvider.protocol),
  body('base_url', 'string', true, 'HTTPS API 根地址，包含版本前缀，最多 500 字', aiProvider.base_url),
  body('model', 'string', true, '供应商认可的模型标识，最多 200 字', aiProvider.model),
  body('enabled', 'integer', false, '0=停用，1=启用。新建默认启用，修改时省略沿用原状态。停用默认供应商会清空默认选择', aiProvider.enabled)
]
const articleVersion = body('version', 'integer', true, '当前工作版本号，冲突时重新读取详情', 5)
const articleWrite = success({ id: 12, version: 6, editor_type: 1 })

const taxonomyStatus = '状态，0=停用，1=启用'
const tagBusinessType = '业务类型标识，以小写字母开头，仅含小写字母、数字和下划线，最多 40 个字符。article 表示文章标签'
const taxonomyQuery = [
  ...paginate,
  query('keyword', 'string', false, '按名称模糊查询，最多 100 字', '活动'),
  query('status', 'integer', false, taxonomyStatus + '，省略时查询全部状态', 1)
]
const taxonomyFields = [
  body('status', 'integer', false, taxonomyStatus + '，创建默认启用，更新省略时沿用原值', 1),
  body('sort', 'integer', false, '排序权重，0 至 16777215，越大越靠前，更新省略时沿用原值', 10)
]
const tagName = body('name', 'string', true, '标签名称，最多 100 字，同一业务类型内唯一', articleTag.name)
const categoryName = body('name', 'string', true, '文章类目名称，最多 100 字，类目名称唯一', articleCategory.name)
const taxonomyRow = { status: 1, sort: 10, created_at: '2026-10-08 09:00:00', updated_at: '2026-10-08 09:00:00' }
const tagID = body('id', 'integer', true, '公共标签 ID', articleTag.id)
const categoryID = body('id', 'integer', true, '文章类目 ID', articleCategory.id)

const workDept = { id: 3, name: '销售部' }
const financeDept = { id: 6, name: '财务部' }
const workUser = { id: 18, name: '陈悦' }
const workflowDefinition = {
  department_ids: [workDept.id],
  fields: [{ key: 'amount', label: '报销金额', type: 'money', required: true }],
  nodes: [{ key: 'finance', name: '财务审核', dept_mode: 'fixed', dept_id: financeDept.id, assignee_mode: 'position', position_id: 9, user_id: 0 }],
  graph: {
    positions: { apply: { x: 100, y: 0 }, finance: { x: 100, y: 160 }, end: { x: 100, y: 320 } },
    edges: [
      { source: 'apply', target: 'finance', action: 'approve' },
      { source: 'finance', target: 'end', action: 'approve' },
      { source: 'finance', target: 'apply', action: 'reject', source_anchor: { side: 'left', offset: 0.7 }, target_anchor: { side: 'left', offset: 0.3 } }
    ]
  }
}
const flowExample = { id: 2, code: 'expense', name: '费用报销', is_preset: true, enabled: true, version: 3, published_version_id: 5, draft: workflowDefinition }
const workRow = { id: 31, template_id: 2, template_name: '费用报销', dept_id: workDept.id, dept_name: workDept.name, applicant_id: 12, applicant_name: '林安', responsible_id: 12, responsible_name: '林安', title: '差旅报销', round: 1, step_no: 1, step_name: '财务审核', handling_dept_id: financeDept.id, handling_dept_name: financeDept.name, assignee_id: 0, assignee_name: '', status: 1, blocked: false, can_view: true, version: 1, allowed_actions: ['claim'], updated_at: '2026-12-02 09:00:00' }
const workVersion = body('version', 'integer', true, '最近一次读取的版本号，版本冲突需刷新', 3)
const flowKey = [body('id', 'integer', true, '流程模板 ID', flowExample.id), workVersion]
const workKey = [body('id', 'integer', true, '工单 ID', workRow.id), workVersion]
const workFilters = [...paginate, query('keyword', 'string', false, '搜索申请标题', '差旅'), query('status', 'integer', false, '1=流转中，2=退回补充，3=通过，4=拒绝', 1)]
const workForm = [
  body('title', 'string', true, '申请标题，最多 200 字', workRow.title),
  body('form_data', 'object', false, '当前轮次的完整表单，键、类型和必填项由该流程版本定义', { amount: 128.5 }),
  body('attachment_uuids', 'string[]', false, '本轮申请附件的完整 UUID 列表，最多 50 个', [articleAsset.uuid])
]
const workSaved = success({ id: workRow.id, version: 4 })
const workReason = body('reason', 'string', true, '处理原因，最多 1000 字', '请补充发票明细')
const workEndpoints = {
  'GET /admin/v1/workflow/list': queryGet([...paginate, query('keyword', 'string', false, '按流程编码或名称查询', '报销')], collection(flowExample)),
  'GET /admin/v1/workflow/detail': queryGet(idQuery, success(flowExample)),
  'GET /admin/v1/workflow/versions': queryGet(idQuery, success({ versions: [{ id: 5, number: 1, name: flowExample.name, definition: workflowDefinition, created_at: '2026-12-01 09:00:00' }] })),
  'GET /admin/v1/workflow/options': queryGet([query('dept_id', 'integer', false, '只返回指定部门的人员选项', financeDept.id)], success({ departments: [workDept, financeDept], positions: [{ id: 9, name: '财务审核岗' }], users: [{ ...workUser, dept_id: financeDept.id }] })),
  'GET /admin/v1/workflow/preview': queryGet([...idQuery, query('dept_id', 'integer', true, '模拟申请人的所属部门', workDept.id)], success({ ready: true, issues: [], nodes: [{ name: '财务审核', dept_id: financeDept.id, department_name: financeDept.name, candidates: [workUser] }] })),
  'POST /admin/v1/workflow/save': jsonPost([
    body('id', 'integer', false, '已有流程 ID，省略或 0 表示新建', 2), body('version', 'integer', false, '编辑已有流程时必填当前版本', 2),
    body('code', 'string', true, '流程唯一编码，保存后固定', 'expense'), body('name', 'string', true, '流程名称', flowExample.name),
    body('draft', 'object', true, 'department_ids 为空表示不限申请部门。fields 定义字段，省略 graph 时按 nodes 顺序审批。配置 graph 时节点 key 唯一，positions 为节点坐标，edges 的 source/target 为起止节点键，action 为 approve=从 apply 沿通过线依次经过全部节点到 end、reject=回到之前的审批节点或 apply 补充申请。source_anchor 和 target_anchor 为可选的起止位置，side 为 top=上边、right=右边、bottom=下边、left=左边，offset 为从左或从上起算的边长比例（0 到 1）。每个节点每种动作最多一条线，reject 连到 end 或未配置时拒绝办结。dept_mode 为 applicant=随发起部门、fixed=固定部门。assignee_mode 为 person=指定人员、position=岗位、department=部门队列。指定人员可选 backup_position_id 作为原人失去资格时的同部门备用岗位', workflowDefinition)
  ], success(flowExample)),
  'POST /admin/v1/workflow/publish': jsonPost(flowKey, success({ ...flowExample, version: 4, published_version_id: 6 })),
  'POST /admin/v1/workflow/disable': jsonPost(flowKey, success({ ...flowExample, version: 4, enabled: false })),
  'POST /admin/v1/workflow/delete': jsonPost([body('id', 'integer', true, '自建流程 ID，is_preset=true 的预置流程不可删除。流转中、退回补充的工单均会阻止删除', 15), workVersion]),
  'GET /admin/v1/work-order/options': queryGet([
    query('template_id', 'integer', false, '流程模板 ID，与 dept_id 一起传入时预检申请资格和办理链', 2),
    query('dept_id', 'integer', false, '申请部门 ID，必须与 template_id 同时传入；均省略时返回 departments 和 templates', 3)
  ], success({ ready: true })),
  'GET /admin/v1/work-order/list': queryGet([...workFilters, query('scope', 'string', false, 'mine=我负责的申请，含接手的工单；pending=待我处理；handled=我已处理', 'pending')], collection(workRow)),
  'GET /admin/v1/work-order/department-list': queryGet(workFilters, collection(workRow)),
  'GET /admin/v1/work-order/detail': queryGet(idQuery, success({ ...workRow, fields: workflowDefinition.fields, form_data: { amount: 128.5 }, attachments: [articleAsset], history: [{ id: 79, round: 1, action: 'submit', actor_id: 12, actor_name: '林安', title: workRow.title, form_data: { amount: 128.5 }, attachments: [articleAsset], created_at: workRow.updated_at }] })),
  'GET /admin/v1/work-order/candidates': queryGet(idQuery, success({ users: [workUser] })),
  'GET /admin/v1/work-order/transfer-options': queryGet(idQuery, success({ users: [{ id: 16, name: '王嘉' }] })),
  'POST /admin/v1/work-order/submit': jsonPost([body('template_id', 'integer', true, '已经启用的流程模板', 2), body('dept_id', 'integer', true, '申请人当前所属部门', workDept.id), ...workForm], success({ id: workRow.id, version: 1 })),
  'POST /admin/v1/work-order/resubmit': jsonPost([...workKey, ...workForm], workSaved),
  'POST /admin/v1/work-order/claim': jsonPost(workKey, workSaved),
  'POST /admin/v1/work-order/assign': jsonPost([...workKey, body('assignee_id', 'integer', true, '当前节点合格候选人 ID', workUser.id), workReason], workSaved),
  'POST /admin/v1/work-order/transfer': jsonPost([...workKey, body('responsible_id', 'integer', true, '符合发起部门和审批路径要求的接手人 ID', 16), workReason], workSaved),
  'POST /admin/v1/work-order/approve': jsonPost([...workKey, body('reason', 'string', false, '处理意见', '凭证已核对')], workSaved),
  'POST /admin/v1/work-order/reject': jsonPost([...workKey, workReason], workSaved),
  'POST /admin/v1/work-order/return': jsonPost([...workKey, workReason], workSaved),
  'POST /admin/v1/work-order/upload': { parameters: [body('file', 'file', true, '私有附件', '@receipt.pdf')], requestBody: { file: '@receipt.pdf' }, responseExample: success({ ...articleAsset, name: '发票.pdf', mime_type: 'application/pdf' }), contentType: 'multipart/form-data', source: 'form' },
  'GET /admin/v1/work-order/attachment': queryGet([...idQuery, query('uuid', 'string', true, '该工单提交记录引用的附件 UUID', articleAsset.uuid)], 'Binary file stream')
}

const specials = {
  ...workEndpoints,
  'GET /admin/v1/article-center/list': queryGet(articleQuery, collection(articleReading)),
  'GET /admin/v1/article-center/detail': queryGet(idQuery, success({ ...articleReading, content: articleText, attachments: [articleAsset] })),
  'GET /admin/v1/article-center/attachment': queryGet([...idQuery, articleFileQuery], 'Binary file stream'),
  'GET /admin/v1/tag/list': queryGet([...taxonomyQuery, query('business_type', 'string', false, tagBusinessType, 'article')], collection({ ...articleTag, business_type: 'article', ...taxonomyRow })),
  'GET /admin/v1/tag/business-types': noParams(success({ types: ['article', 'crm'] })),
  'GET /admin/v1/article-tag/list': queryGet(taxonomyQuery, collection({ ...articleTag, business_type: 'article', ...taxonomyRow })),
  'POST /admin/v1/article-tag/create': jsonPost([tagName, ...taxonomyFields]),
  'POST /admin/v1/article-tag/update': jsonPost([tagID, tagName, ...taxonomyFields]),
  'POST /admin/v1/article-tag/delete': jsonPost([tagID]),
  'POST /admin/v1/tag/create': jsonPost([tagName, body('business_type', 'string', true, tagBusinessType, 'article'), ...taxonomyFields]),
  'POST /admin/v1/tag/update': jsonPost([tagID, tagName, body('business_type', 'string', false, '省略时沿用原业务类型，若传入则必须等于原值', 'article'), ...taxonomyFields]),
  'POST /admin/v1/tag/delete': jsonPost([tagID]),
  'GET /admin/v1/article-category/list': queryGet(taxonomyQuery, collection({ ...articleCategory, ...taxonomyRow })),
  'POST /admin/v1/article-category/create': jsonPost([categoryName, ...taxonomyFields]),
  'POST /admin/v1/article-category/update': jsonPost([categoryID, categoryName, ...taxonomyFields]),
  'POST /admin/v1/article-category/delete': jsonPost([categoryID]),
  'GET /admin/v1/system/ai-provider/list': queryGet(paginate, collection(aiProvider)),
  'POST /admin/v1/system/ai-provider/create': jsonPost([...aiProviderFields, body('api_key', 'string', true, '供应商 API 密钥，最多 4096 字，调用时填写；服务端加密保存')], success({ id: aiProvider.id })),
  'POST /admin/v1/system/ai-provider/update': jsonPost([...idBody, ...aiProviderFields, body('api_key', 'string', false, '替换供应商密钥，最多 4096 字。相同 HTTPS 源省略或传空时沿用原凭据；更换主机或有效端口时必填，否则返回参数错误')], success({ id: aiProvider.id })),
  'POST /admin/v1/system/ai-provider/delete': jsonPost(idBody),
  'POST /admin/v1/system/ai-provider/set-default': jsonPost(idBody),
  'POST /admin/v1/article/ai-assist': jsonPost([
    body('id', 'integer', false, '当前编辑的文章 ID，省略或 0=尚未保存的新稿', articleWorking.id),
    body('dept_id', 'integer', true, '稿件归属部门 ID，已有稿件须与保存记录一致', articleWorking.dept_id),
    body('action', 'integer', true, '1=润色正文，2=生成摘要，3=建议标签。前两项返回 text，标签建议返回 tags', 2),
    body('title', 'string', false, '当前标题，最多 200 字', articleWorking.title),
    body('content', 'string', true, '当前 Markdown 正文，最多 100000 字，仅在作者调用时提交', articleText)
  ], success({ text: '本文介绍活动筹备、执行和复盘的工作安排。', tags: [] })),
  'GET /admin/v1/article/list': queryGet([...articleQuery, query('dept_id', 'integer', false, '归属部门', 3), query('status', 'integer', false, '工作修订状态，1=草稿，2=待审核，3=历史已通过待发布，4=已发布，5=已退回，6=已下架。省略时不限', 1)], collection(articleWorking)),
  'GET /admin/v1/article/detail': queryGet([...idQuery, articleRevision], success({ ...articleWorking, revision_id: 23, content: articleText, reader_dept_ids: [], attachments: [articleAsset], history: [{ id: 6, revision_id: 23, action: 2, actor_id: 18, actor_name: '陈悦', reason: '', created_at: articleWorking.updated_at }] })),
  'GET /admin/v1/article/department-options': noParams(success({ owner_departments: [{ id: 3, name: '运营部' }], reader_departments: [{ id: 7, name: '财务部' }] })),
  'GET /admin/v1/article/taxonomy-options': noParams(success({ categories: [articleCategory], tags: [articleTag] })),
  'GET /admin/v1/article/attachment': queryGet([...idQuery, articleRevision, articleFileQuery], 'Binary file stream'),
  'POST /admin/v1/article/create': jsonPost([body('dept_id', 'integer', true, '文章归属部门', 3), body('editor_type', 'integer', false, '首次保存时指定编辑器类型，1=Markdown（默认），2=富文本', 1), ...articleFields], success({ id: 12, version: 1, editor_type: 1 })),
  'POST /admin/v1/article/update': jsonPost([...idBody, articleVersion, body('editor_type', 'integer', false, '1=Markdown，2=富文本。显式传入时随工作稿保存，省略时沿用当前类型', 2), ...articleFields], success({ id: 12, version: 6, editor_type: 2 })),
  'POST /admin/v1/article/upload': { parameters: [body('file', 'file', true, '以私有文件保存的文章附件', '@cover.png')], requestBody: { file: '@cover.png' }, responseExample: success(articleAsset), contentType: 'multipart/form-data', source: 'form' },
  ...Object.fromEntries(['submit', 'approve', 'publish', 'publish-public', 'unpublish'].map(action => ['POST /admin/v1/article/' + action, jsonPost([...idBody, articleVersion], articleWrite)])),
  'POST /admin/v1/article/publish-immediately': jsonPost([...idBody, articleVersion, body('reason', 'string', false, '立即发布的操作说明，可省略', '内容已确认')], articleWrite),
  'POST /admin/v1/article/reject': jsonPost([...idBody, articleVersion, body('reason', 'string', true, '退回修改的原因', '请补充活动日期')], articleWrite),
  'GET /ping': noParams('pong', 'text/plain'),
  'GET /health/readiness': noParams({
    ready: true, timestamp: '2026-09-16T10:20:30Z',
    dependencies: {
      mysql: { enabled: true, required: true, ready: true },
      redis: { enabled: true, required: false, ready: true },
      queue: { enabled: true, required: false, ready: true }
    }
  }),
  'GET /admin/v1/login-captcha': noParams(success({ id: 'b37d3e28-baf6-4280-913c-46f292a58b8e', b64s: 'data:image/png;base64,...', answer: '' })),
  'POST /admin/v1/login': jsonPost([body('username', 'string', true, '用户名，3~20 位', 'super_admin'), body('password', 'string', true, '密码，6~32 位', 'ChangeMe123!'), body('captcha', 'string', true, '验证码内容', '8m2k'), body('captcha_id', 'string', true, '验证码接口返回的 id', 'b37d3e28-baf6-4280-913c-46f292a58b8e')], success({ access_token: '<access_token>', token_type: 'Bearer', expires_at: 1790812800, session: sessionTiming })),
  'GET /admin/v1/login/options': noParams(success({ sms_login_enabled: true })),
  'POST /admin/v1/login/sms/send-code': jsonPost([body('country_code', 'string', true, '国家代码：86 或 +86', '86'), body('phone_number', 'string', true, '登录手机号', '13800138000'), body('captcha', 'string', true, '图形验证码', '8m2k'), body('captcha_id', 'string', true, '验证码接口返回的 id', 'b37d3e28-baf6-4280-913c-46f292a58b8e')], success({ challenge_id: 'b37d3e28-baf6-4280-913c-46f292a58b8e', retry_after: 60, expires_in: 300 })),
  'POST /admin/v1/login/sms': jsonPost([body('country_code', 'string', true, '国家代码：86 或 +86', '86'), body('phone_number', 'string', true, '登录手机号', '13800138000'), body('challenge_id', 'string', true, '发送验证码返回的 challenge_id', 'b37d3e28-baf6-4280-913c-46f292a58b8e'), body('sms_code', 'string', true, '6 位短信验证码', '123456')], success({ access_token: '<access_token>', token_type: 'Bearer', expires_at: 1790812800, session: sessionTiming })),
  'GET /admin/v1/file/:uuid': queryGet([path('uuid', 'string', true, '文件 UUID', 'a73d42cfe53b4d19b8d65470a1c5ad89')], 'Binary file stream'),
  'POST /admin/v1/auth/refresh': {
    ...noParams(success({
      access_token: '<access_token>',
      token_type: 'Bearer',
      expires_at: 1790812800,
      session: sessionTiming,
      previous_session_id: 'fc7d04ea-85b3-45f1-a533-98dd1db13bc0'
    })),
    parameters: [header('X-Requested-With', 'string', true, 'Cookie 接口的 CSRF 防护标记', 'XMLHttpRequest')],
    source: 'cookie'
  },
  'POST /admin/v1/auth/logout': { ...noParams(success({})), parameters: [header('X-Requested-With', 'string', true, 'Cookie 接口的 CSRF 防护标记', 'XMLHttpRequest')], source: 'cookie' },
  'POST /admin/v1/auth/activity': noParams(success(sessionTiming)),
  'GET /admin/v1/auth/check-token': noParams(success(true)),
  'GET /admin/v1/auth/session/list': queryGet([...sortedPage('uid', 'token_expires', 'created_at'), query('uid', 'integer', false, '用户 ID', 1), query('username', 'string', false, '登录账号', 'zhangsan'), query('ip', 'string', false, '登录 IP', '127.0.0.1'), query('is_revoked', 'integer', false, '是否撤销：0=否，1=是', 0), ...dateRange], collection({ id: 1, uid: 1, username: 'zhangsan', jwt_id: 'session_01J8', ip: '127.0.0.1', os: 'macOS', browser: 'Chrome', is_revoked: 0 })),
  'POST /admin/v1/auth/session/revoke': jsonPost([body('id', 'integer', true, '会话 ID', 1), body('reason', 'string', false, '撤销原因', '账号安全处理')]),
  'POST /admin/v1/common/upload': { parameters: [body('files', 'file', true, '图片文件，多张时重复提交 files', '@avatar.png')], requestBody: { files: '@avatar.png' }, responseExample: success([{ uuid: samples.file.uuid, origin_name: 'avatar.png', size: 245760, mime_type: 'image/png', status: 3 }]), contentType: 'multipart/form-data', source: 'form' },
  'POST /admin/v1/common/ws-ticket': noParams(success({ ticket: '<one_time_ticket>' })),
  'GET /admin/v1/common/ws': queryGet([query('ticket', 'string', true, '一次性 WebSocket ticket', '<one_time_ticket>')], 'HTTP/1.1 101 Switching Protocols'),
  'GET /admin/v1/admin-user/list': queryGet(adminListParams, collection({ ...samples.admin, positions: [{ dept_id: 3, dept_name: '运营部', position_id: 7, position_name: '内容编辑', status: 1 }] })),
  'GET /admin/v1/admin-user/get': noParams(success({ ...samples.admin, dept_id: 3, effective_role_ids: [2], can_bind_direct_roles: true, can_bind_department_roles: true })),
  'GET /admin/v1/admin-user/user-menu-info': noParams(success([{
    id: 10,
    title: '产品管理',
    name: 'Product',
    type: 2,
    pid: 0,
    code: '',
    path: '/business/product',
    full_path: '/business/product',
    component_key: 'product:index',
    animate_enter: 'fadeIn',
    animate_leave: 'fadeOut',
    animate_duration: 0.3,
    status: 1,
    is_auth: 1,
    is_show: 1
  }])),
  'POST /admin/v1/admin-user/update-profile': jsonPost([body('nickname', 'string', false, '昵称', '张三'), body('current_password', 'string', false, '修改密码时必填', 'OldPassword123!'), body('password', 'string', false, '新密码，6~32 位', 'NewPassword123!'), body('sms_challenge_id', 'string', false, '启用手机号登录且改密时必填的验证码标识', 'b37d3e28-baf6-4280-913c-46f292a58b8e'), body('sms_code', 'string', false, '启用手机号登录且改密时必填的 6 位验证码', '123456'), body('email', 'string', false, '邮箱', 'zhangsan@example.com')]),
  'GET /admin/v1/admin-user/profile-security/options': noParams(success({ sms_verification_required: true })),
  'POST /admin/v1/admin-user/profile-security/send-code': jsonPost([body('purpose', 'integer', true, '验证码用途，1=换绑手机号，2=修改密码', 1), body('country_code', 'string', false, '换号时的新号码区号，目前为 86 或 +86', '86'), body('phone_number', 'string', false, '换号时的新手机号', '13900139000'), body('current_password', 'string', false, '换号时的当前密码', 'OldPassword123!')], success({ challenge_id: 'b37d3e28-baf6-4280-913c-46f292a58b8e', retry_after: 60, expires_in: 300 })),
  'POST /admin/v1/admin-user/change-phone': jsonPost([body('country_code', 'string', true, '新号码区号，目前为 86 或 +86', '86'), body('phone_number', 'string', true, '新手机号', '13900139000'), body('current_password', 'string', true, '当前登录密码', 'OldPassword123!'), body('sms_challenge_id', 'string', false, '启用手机号登录时必填的新号码验证码标识', 'b37d3e28-baf6-4280-913c-46f292a58b8e'), body('sms_code', 'string', false, '启用手机号登录时必填的新号码 6 位验证码', '123456')]),
  'GET /admin/v1/permission/options': queryGet([
    query('page', 'integer', false, '页码，从 1 开始，每页最多 200 条', 1),
    query('keyword', 'string', false, '按接口名称、路径或编码筛选', '菜单'),
    query('is_auth', 'integer', false, apiAuthModeDescription, 2)
  ], success([{ id: 12, name: '菜单列表', code: 'menu_list', method: 'GET', route: '/admin/v1/menu/list' }])),
  'GET /admin/v1/todo/list': queryGet([...sortedPage('due_at'), query('keyword', 'string', false, '标题或描述关键词', '订单'), query('status', 'integer', false, '待办状态，1=待处理，2=处理中，3=已完成，5=已取消', 1), query('priority', 'integer', false, '优先级，1=低，2=普通，3=高，4=紧急', 3), query('source_type', 'string', false, '业务来源编码', 'manual'), query('due_scope', 'integer', false, '截止范围，1=已逾期，2=今天到期，3=明天及以后到期，4=无截止时间', 2), todoGroupQuery], collection(todoSample, { summary: todoSummarySample })),
  'GET /admin/v1/todo/summary': queryGet([todoGroupQuery], success(todoSummarySample)),
  'GET /admin/v1/todo/groups': noParams(success({ groups: [{ id: 3, name: '工作' }] })),
  'POST /admin/v1/todo/group/create': jsonPost([body('name', 'string', true, '分组名称，去除首尾空白后 1~40 个字符；同用户名称唯一', '工作')], success({ id: 3, name: '工作' })),
  'POST /admin/v1/todo/group/rename': jsonPost([body('id', 'integer', true, '当前用户的分组 ID', 3), body('name', 'string', true, '新分组名称，去除首尾空白后 1~40 个字符', '项目工作')], success({ id: 3, name: '项目工作' })),
  'POST /admin/v1/todo/group/delete': jsonPost([body('id', 'integer', true, '当前用户的分组 ID；组内待办移回未分组', 3)]),
  'POST /admin/v1/todo/group/move': jsonPost([body('id', 'integer', true, '当前用户的待办 ID', 12), body('group_id', 'integer', false, '目标分组 ID；0 或不传表示移回未分组', 3)], success(todoSample)),
  'GET /admin/v1/todo/reminder-preference': noParams(success({ in_app_enabled: true, sms_enabled: false, sms_available: true, lead_minutes: 1440 })),
  'POST /admin/v1/todo/create': jsonPost([body('title', 'string', true, '待办标题，最长 255 字符', '核对订单'), body('description', 'string', false, '待办说明', '今天完成'), body('priority', 'integer', false, '优先级，1=低，2=普通，3=高，4=紧急', 2), body('due_at', 'string', false, '截止时间', '2026-09-24 18:00:00'), body('group_id', 'integer', false, '当前用户的分组 ID，0=未分组', 3)], success(todoSample)),
  'POST /admin/v1/todo/update': jsonPost([body('id', 'integer', true, '待办 ID', 12), body('title', 'string', false, '待办标题', '核对订单'), body('priority', 'integer', false, '优先级，1=低，2=普通，3=高，4=紧急', 3), body('due_at', 'string', false, '截止时间；空字符串表示清除', '2026-09-24 18:00:00'), body('group_id', 'integer', false, '目标分组 ID；不传保持原分组，0=未分组', 3)], success({ ...todoSample, priority: 3 })),
  'POST /admin/v1/todo/status': jsonPost([body('id', 'integer', true, '待办 ID', 12), body('status', 'integer', true, '待办状态，1=待处理，2=处理中，3=已完成，5=已取消', 2)], success({ ...todoSample, status: 2 })),
  'POST /admin/v1/todo/delete': jsonPost([body('id', 'integer', true, '待办 ID', 12)]),
  'POST /admin/v1/todo/reminder-preference': jsonPost([body('in_app_enabled', 'boolean', true, '是否开启站内提醒', true), body('sms_enabled', 'boolean', true, '是否开启短信提醒', false), body('lead_minutes', 'integer', false, '提前提醒分钟数，0~43200；0=到期时提醒，不传保留已有值', 1440)], success({ in_app_enabled: true, sms_enabled: false, sms_available: true, lead_minutes: 1440 })),
  'POST /admin/v1/admin-user/avatar/upload': { parameters: [body('file', 'file', true, '头像文件', '@avatar.png')], requestBody: { file: '@avatar.png' }, responseExample: success({ avatar: '/uploads/avatar/a73d42cf.png' }), contentType: 'multipart/form-data', source: 'form' },
  'GET /admin/v1/dashboard/overview': noParams(success({
    metrics: [
      { key: 1, title: '活跃用户', value: 42, suffix: '', compare: '较昨日', change: '+5.0%', type: 'success' },
      { key: 2, title: '请求总量', value: 1462, suffix: '', compare: '较昨日', change: '+14.2%', type: 'success' },
      { key: 3, title: '异常告警', value: 2, suffix: '', compare: '较昨日', change: '+100.0%', type: 'danger' },
      { key: 4, title: '任务完成率', value: 98.5, suffix: '%', compare: '计划完成', change: '+0.0%', type: 'primary' }
    ],
    user_login: dashboardLogin, activities: [], storage: dashboardStorage,
    trend: {
      dates: ['09-10', '09-11', '09-12', '09-13', '09-14', '09-15', '09-16'],
      requests: [832, 856, 921, 1040, 1104, 1280, 1462], errors: [0, 0, 1, 2, 0, 1, 2], logins: [24, 18, 26, 30, 32, 36, 42]
    },
    error_codes: [{ status_code: 404, count: 1 }, { status_code: 500, count: 1 }]
  })),
  'GET /admin/v1/dashboard/statistics': {
    description: '趋势和耗时按所选自然日统计，最多 90 天。errors.total 是失败请求数，HTTP 和业务错误可重叠，各自最多返回 10 项。存储量为当前值。',
    ...queryGet([query('start_date', 'string', false, '开始日期，YYYY-MM-DD', '2026-09-15'), query('end_date', 'string', false, '结束日期，YYYY-MM-DD', '2026-09-16')], success({
      window_days: 2, window_start: '2026-09-15', window_end: '2026-09-16T23:59:59+08:00', generated_at: '2026-09-16T16:12:00+08:00',
      summary: { total_requests: 2742, total_errors: 3, total_logins: 78, avg_response_ms: 96.4, storage_total_count: 10, storage_total_size_bytes: 524288 },
      trend: { days: [
        { date: '2026-09-15', login_count: 36, request_count: 1280, error_count: 1 },
        { date: '2026-09-16', login_count: 42, request_count: 1462, error_count: 2 }
      ] },
      response_time: { avg_ms: 96.4, buckets: [
        { label: 'lt_100ms', lower_ms: 0, upper_ms: 100, count: 2016 },
        { label: '100_300ms', lower_ms: 100, upper_ms: 300, count: 604 },
        { label: '300_1000ms', lower_ms: 300, upper_ms: 1000, count: 108 },
        { label: '1s_3s', lower_ms: 1000, upper_ms: 3000, count: 12 },
        { label: 'gt_3s', lower_ms: 3000, count: 2 }
      ] },
      errors: {
        total: 3, categories: [{ key: 1, title: 'HTTP 4xx', count: 2 }, { key: 2, title: 'HTTP 5xx', count: 1 }, { key: 3, title: '业务失败', count: 3 }],
        status_codes: [{ status_code: 404, count: 2 }, { status_code: 500, count: 1 }],
        biz_status_codes: [{ status_code: 404, count: 2 }, { status_code: 500, count: 1 }]
      },
      storage: dashboardStorage
    }))
  },
  'GET /admin/v1/dashboard/monitor': noParams(success({
    host: {
      cpu: { usage_percent: 18.6, cores: 4 },
      memory: { total: 8589934592, used: 3221225472, available: 5368709120, usage_percent: 37.5 },
      disk: { total: 107374182400, used: 21474836480, free: 85899345920, usage_percent: 20 },
      load: { load1: 0.4, load5: 0.6, load15: 0.5 },
      uptime: 86400, hostname: 'app-01', os: 'linux', platform: 'ubuntu', updated_at: '2026-09-16T16:12:00+08:00'
    },
    runtime: { goroutines: 83, heap_alloc: 16777216, heap_inuse: 18874368, heap_sys: 25165824, heap_released: 4194304, gc_cycles: 120, gc_pause_total_ns: 10420000, go_version: 'go1.26.0' },
    app: {
      online_sessions: 21, ws_online: 17, queue_pending: 0, queue_retrying: 0, queue_running: 0, queue_stats: [],
      audit: { accepted: 1462, sampled_out: 0, queue_enqueued: 1462, queue_fallback: 0, fallback_buffered: 0, persisted: 1462, persist_failures: 0, permanent_dropped: 0, overflow_dropped: 0, stats_failures: 0, fallback_pending: 0, storage_unavailable: false }
    }
  })),
  'GET /admin/v1/dashboard/personal': noParams(success({
    user_login: dashboardLogin, activities: [],
    summary: { today_operations: 0, today_failures: 0, today_changes: 0, unread_notifications: 2 }
  })),
  'GET /admin/v1/admin-user/get-full-phone': queryGet(idQuery, success({ phone_number: '13800138000' })),
  'GET /admin/v1/admin-user/get-full-email': queryGet(idQuery, success({ email: 'zhangsan@example.com' })),
  'GET /admin/v1/position/list': queryGet([...paginate, query('keyword', 'string', false, '岗位名称或编码关键词', '编辑'), query('status', 'integer', false, '岗位状态，0=停用，1=启用', 1)], collection(positionSample)),
  'GET /admin/v1/position/options': queryGet([query('keyword', 'string', false, '启用岗位名称或编码关键词', '编辑')], success([positionOption])),
  'GET /admin/v1/position/detail': queryGet([...idQuery, query('preview_roles', 'integer', false, '1=预览拟选角色权限，0=查看已保存配置', 1), query('role_ids', 'integer[]', false, '拟选角色 ID，使用重复的 role_ids 查询参数', [2, 3], 'repeat')], success({ ...positionSample, assigned_user_count: 8, role_ids: [2], roles: [positionRolePreview], preview_roles: [positionRolePreview] })),
  'POST /admin/v1/position/create': jsonPost(positionFields),
  'POST /admin/v1/position/update': jsonPost([...idBody, ...positionFields]),
  'POST /admin/v1/position/delete': jsonPost(idBody),
  'POST /admin/v1/position/bind-role': jsonPost([body('position_id', 'integer', true, '岗位 ID', 7), body('role_ids', 'integer[]', true, '岗位授予的角色，传 [] 清空', [2])]),
  'GET /admin/v1/admin-user/positions': queryGet([query('user_id', 'integer', true, '待查看岗位的管理员 ID', 10000)], success({ direct_roles: [], departments: [{ dept_id: 3, dept_name: '运营部', department_roles: [], positions: [positionOption], can_assign_positions: true, can_assign_role_positions: true }], can_assign_role_positions: true })),
  'POST /admin/v1/admin-user/bind-position': jsonPost([body('user_id', 'integer', true, '管理员 ID', 10000), body('dept_id', 'integer', true, '该人员所属部门 ID', 3), body('position_ids', 'integer[]', true, '该部门内的岗位集合，传 [] 解除该部门全部任岗', [7])]),
  'POST /admin/v1/admin-user/bind-role': jsonPost([body('user_id', 'integer', true, '管理员 ID，默认账号 ID 1 的角色绑定不可修改', 10000), body('role_ids', 'integer[]', true, '直接绑定的角色 ID 列表。传 [] 清空直接绑定，保留部门和岗位继承角色。漏传或传 null 会报参数错误', [])]),
  'GET /admin/v1/department/list': queryGet([
    query('name', 'string', false, '部门名称', '总部'),
    query('pid', 'integer', false, '上级部门 ID，0 表示顶级部门', 0)
  ], success([{ id: 1, name: '总部', pid: 0, sort: 100, level: 1, children_num: 0, role_list: [] }])),
  'POST /admin/v1/department/bind-role': jsonPost([body('dept_id', 'integer', true, '部门 ID', 1), body('role_ids', 'integer[]', true, '角色 ID 列表', [2])]),
  'GET /admin/v1/menu/list': queryGet([
    query('keyword', 'string', false, '标题、路径模糊匹配或编码精确匹配', '产品'),
    query('is_auth', 'integer', false, '是否鉴权：0=否，1=是', 1),
    query('status', 'integer', false, '状态：0=禁用，1=启用', 1)
  ], success([{ ...menuNode, title: menuTitles['zh-CN'] }])),
  'POST /admin/v1/menu/update-all-menu-permissions': noParams(success({})),
  'GET /admin/v1/system/config/value': queryGet([query('config_key', 'string', true, '参数键名', 'system.name')], success({ result: 'Gin Layout' })),
  'POST /admin/v1/system/config/refresh': noParams(success({})),
  'GET /admin/v1/system/dict/options': queryGet([query('type_code', 'string', true, '字典类型编码。内置数字字典返回数值选项，自定义字典及 HTTP 方法返回文本选项', 'common_status')], success([{ label: '启用', value: 1, color: '#22c55e' }, { label: '禁用', value: 0, color: '#94a3b8' }])),
  'GET /admin/v1/system/file/list': queryGet([...fileListParams, query('article_attachable', 'integer', false, '传 1 时只返回未删除、可用且未过期的本人文件或公开文件，用于选择文章附件', 1)], collection(samples.file)),
  'GET /admin/v1/system/file/detail': queryGet(idQuery, success(samples.file)),
  'GET /admin/v1/system/file/folder/tree': queryGet([query('include_hidden', 'integer', false, fileIncludeHiddenDescription, 0)], success([{ id: 1, parent_id: 0, name: '素材', logical_path: '/素材', sort: 100, children: [] }])),
  'GET /admin/v1/system/file/folder/stats': queryGet([query('id', 'integer', true, '目录 ID', 1)], success({ folder_id: 1, file_count: 12, folder_count: 3, total_size: 2457600 })),
  'POST /admin/v1/system/file/folder/create': jsonPost([body('parent_id', 'integer', false, '上级目录 ID', 0), body('name', 'string', true, '目录名称，最长 120 字符', '素材')], success({ id: 1, parent_id: 0, name: '素材' })),
  'POST /admin/v1/system/file/folder/update': jsonPost([body('id', 'integer', true, '目录 ID', 1), body('name', 'string', true, '新目录名称', '品牌素材')]),
  'POST /admin/v1/system/file/folder/delete': jsonPost([body('id', 'integer', true, '目录 ID', 1), body('deleted_reason', 'string', false, '删除原因', '目录清理'), body('confirm', 'integer', true, '确认标记，固定传 1', 1)]),
  'POST /admin/v1/system/file/folder/move': jsonPost([body('id', 'integer', true, '目录 ID', 1), body('target_parent_id', 'integer', false, '目标上级目录 ID', 2)]),
  'POST /admin/v1/system/file/update': jsonPost([body('id', 'integer', true, '文件资源 ID', 21), body('origin_name', 'string', true, '显示文件名', 'new-avatar.png')]),
  'POST /admin/v1/system/file/move': jsonPost([body('ids', 'integer[]', true, '文件资源 ID 列表', [21, 22]), body('folder_id', 'integer', false, '目标目录 ID', 1)]),
  'GET /admin/v1/system/file/upload/options': noParams(success({
    active_driver: 'local',
    max_file_size_mb: 10,
    max_upload_body_mb: 256,
    allowed_extensions: ['.jpg', '.png', '.pdf'],
    allowed_mime_types: ['image/jpeg', 'image/png', 'application/pdf'],
    supports_direct_upload: false,
    supports_multipart_upload: false
  })),
  'POST /admin/v1/system/file/upload/local': { parameters: [body('files', 'file', true, '上传文件，多份时重复提交 files', '@report.pdf'), body('folder_id', 'integer', false, '目录 ID', 1), body('is_public', 'integer', false, '是否公开：0=否，1=是', 1), body('upload_scene', 'string', false, '上传场景', 'document')], requestBody: { files: '@report.pdf', folder_id: 1, is_public: 1, upload_scene: 'document' }, responseExample: success(samples.file), contentType: 'multipart/form-data', source: 'form' },
  'POST /admin/v1/system/file/upload/credential': jsonPost([body('origin_name', 'string', true, '原始文件名', 'report.pdf'), body('mime_type', 'string', true, 'MIME 类型', 'application/pdf'), body('size', 'integer', true, '文件大小，字节', 245760), body('hash', 'string', true, 'SHA-256，64 位十六进制', 'a'.repeat(64)), body('folder_id', 'integer', false, '目录 ID', 1), body('is_public', 'integer', false, '是否公开：0=否，1=是', 1), body('driver', 'string', false, '存储驱动，目前支持 aliyun_oss', 'aliyun_oss')], success({ upload_url: 'https://example-bucket.oss-cn.example.com/...', method: 'PUT', headers: { 'Content-Type': 'application/pdf' }, complete_token: '<complete_token>', expires_in: 900 })),
  'POST /admin/v1/system/file/upload/credential/batch': jsonPost([body('is_public', 'integer', false, '默认公开状态', 1), body('driver', 'string', false, '存储驱动', 'aliyun_oss'), body('items', 'array<object>', true, '文件信息；每项含 client_id、origin_name、mime_type、size、hash', [{ client_id: 'file-1', origin_name: 'report.pdf', mime_type: 'application/pdf', size: 245760, hash: 'a'.repeat(64) }])], success({ items: [{ client_id: 'file-1', upload_url: 'https://example-bucket.oss-cn.example.com/...', complete_token: '<complete_token>' }] })),
  'POST /admin/v1/system/file/upload/complete': jsonPost([body('complete_token', 'string', true, 'init/credential 阶段签发的完成令牌', '<complete_token>'), body('folder_id', 'integer', false, '目录 ID', 1), body('reuse', 'boolean', false, '是否复用已有物理对象', false), body('origin_name', 'string', false, '显示文件名', 'report.pdf')], success(samples.file)),
  'POST /admin/v1/system/file/upload/complete/batch': jsonPost([body('items', 'array<object>', true, '完成信息；每项含 client_id 和 complete_token', [{ client_id: 'file-1', complete_token: '<complete_token>' }])], success({ items: [{ client_id: 'file-1', file: samples.file }] })),
  'POST /admin/v1/system/file/upload/multipart/init': jsonPost([body('hash', 'string', true, 'SHA-256，64 位十六进制', 'a'.repeat(64)), body('origin_name', 'string', true, '原始文件名', 'video.mp4'), body('size', 'integer', true, '文件大小，字节', 52428800), body('mime_type', 'string', false, 'MIME 类型', 'video/mp4'), body('chunk_size', 'integer', false, '分片大小，字节。与 part_count 一同传入时，分片数量须等于文件大小除以分片大小后向上取整', 5242880), body('part_count', 'integer', false, '分片数量，省略时为 1。OSS 支持 1 至 10000 片', 10)], success({ upload_id: 'upload_01J8', complete_token: '<complete_token>', parts: [{ part_number: 1, upload_url: 'https://example-bucket.oss-cn.example.com/part/1' }] })),
  'POST /admin/v1/system/file/upload/multipart/complete': jsonPost([body('complete_token', 'string', true, '初始化阶段签发的完成令牌', '<complete_token>'), body('upload_id', 'string', false, '对象存储上传 ID', 'upload_01J8'), body('parts', 'array<object>', false, '已上传分片及 ETag', [{ part_number: 1, etag: 'etag-part-1' }])], success(samples.file)),
  'POST /admin/v1/system/file/upload/multipart/abort': jsonPost([body('complete_token', 'string', true, '初始化阶段签发的完成令牌', '<complete_token>')]),
  'POST /admin/v1/system/file/delete': jsonPost([
    body('id', 'integer', true, '文件资源 ID', 21),
    body('deleted_reason', 'string', false, '删除原因', '文件过期'),
    body('force', 'integer', false, '强制移入回收站：0=被引用时拒绝，1=保留引用并软删除；不允许永久删除被引用文件', 0)
  ]),
  'POST /admin/v1/system/file/batch-delete': jsonPost([
    body('ids', 'integer[]', true, '文件资源 ID 列表', [21, 22]),
    body('deleted_reason', 'string', false, '删除原因', '批量清理'),
    body('force', 'integer', false, '强制移入回收站：0=被引用时拒绝，1=保留引用并软删除', 0)
  ]),
  'GET /admin/v1/system/file/trash/list': queryGet(fileListParams.map((item) => item.name === 'is_deleted' ? { ...item, description: '固定按已删除资源筛选', example: 1 } : item), collection(samples.file)),
  'POST /admin/v1/system/file/trash/restore': jsonPost([body('id', 'integer', true, '文件资源 ID', 21)]),
  'POST /admin/v1/system/file/trash/batch-restore': jsonPost([body('ids', 'integer[]', true, '文件资源 ID 列表', [21, 22])]),
  'POST /admin/v1/system/file/trash/destroy': jsonPost([body('id', 'integer', true, '文件资源 ID', 21)]),
  'POST /admin/v1/system/file/trash/batch-destroy': jsonPost([body('ids', 'integer[]', true, '文件资源 ID 列表', [21, 22])]),
  'GET /admin/v1/system/file/references': queryGet([
    ...paginate,
    query('file_id', 'integer', false, '文件资源 ID', 21),
    query('uuid', 'string', false, '文件 UUID，精确匹配', samples.file.uuid),
    query('owner_type', 'string', false, '引用方类型', 'admin_user'),
    query('owner_id', 'integer', false, '引用方 ID', 1)
  ], collection({ id: 5, file_id: 21, owner_type: 'admin_user', owner_id: 1, owner_field: 'avatar' })),
  'POST /admin/v1/system/file/export': jsonPost([body('file_type', 'integer[]', false, fileTypeDescription, [1, 2]), body('folder_id', 'integer', false, '目录 ID', 1), body('include_hidden', 'integer', false, fileIncludeHiddenDescription, 0), body('limit', 'integer', false, '最大导出条数，最多 50000', 1000)], success({ public_id: samples.exportRecord.public_id, status: 1 })),
  'GET /admin/v1/system/notification/list': queryGet([...paginate, query('category', 'string', false, '消息分类', 'system'), query('is_read', 'integer', false, '是否已读：0=未读，1=已读', 0)], collection(samples.notification)),
  'GET /admin/v1/system/notification/unread-count': noParams(success({ count: 3 })),
  'POST /admin/v1/system/notification/read': jsonPost([body('id', 'integer', true, '消息 ID', 15)]),
  'POST /admin/v1/system/notification/delete': jsonPost([body('id', 'integer', true, '当前用户的消息 ID', 15)]),
  'POST /admin/v1/system/notification/read-all': jsonPost([body('category', 'string', false, '只标记指定分类；不传表示全部', 'system')]),
  'POST /admin/v1/system/notification/send': jsonPost([body('title', 'string', true, '消息标题', '系统维护通知'), body('message', 'string', true, '消息内容', '系统将于今晚 23:00 维护'), body('category', 'string', false, '消息分类', 'system'), body('audience_type', 'integer', true, '接收对象，1=所有用户，2=指定用户', 2), body('user_ids', 'integer[]', false, 'audience_type=2 时必填', [1, 2]), body('action_url', 'string', false, '操作链接', '/dashboard')], success({ batch_id: 'msg_01J8', recipient_count: 2 })),
  'GET /admin/v1/system/export/list': {
    description: exportDeliveryDescription,
    ...queryGet([...paginate, query('scene', 'integer', false, '导出场景，1=请求日志，2=文件列表', 1), query('status', 'integer', false, runStatusDescription, 3), query('public_id', 'string', false, '导出记录公开标识，UUID', samples.exportRecord.public_id), query('sort_by', 'integer', false, '排序字段，1=创建时间，2=结束时间，3=文件大小', 1), query('sort_order', 'integer', false, '排序方向，1=升序，2=降序', 2)], collection(samples.exportRecord, { summary: exportSummarySample }))
  },
  'GET /admin/v1/system/export/summary': noParams(success(exportSummarySample)),
  'GET /admin/v1/system/export/detail': {
    description: exportDeliveryDescription,
    ...queryGet([query('public_id', 'string', true, '当前用户导出记录的公开标识，UUID', samples.exportRecord.public_id)], success(samples.exportRecord))
  },
  'GET /admin/v1/system/storage/config': noParams(success({ active_driver: 'local', config: { local: { root: './storage' }, aliyun_oss: { endpoint: 'oss-cn-hangzhou.aliyuncs.com', bucket: 'example-bucket' } } })),
  'GET /admin/v1/system/storage/secret': queryGet([query('driver', 'string', true, '存储驱动，目前仅 aliyun_oss', 'aliyun_oss'), query('field', 'string', true, '敏感字段，目前仅 access_key_secret', 'access_key_secret')], success({ value: '******' })),
  'POST /admin/v1/system/storage/config': jsonPost([body('active_driver', 'string', true, '当前驱动：local/aliyun_oss', 'aliyun_oss'), body('config', 'object', true, '驱动配置', { aliyun_oss: { endpoint: 'oss-cn-hangzhou.aliyuncs.com', bucket: 'example-bucket', access_key_id: '<access_key_id>', access_key_secret: '<access_key_secret>' } })]),
  'POST /admin/v1/system/storage/test': jsonPost([body('active_driver', 'string', true, '待测试驱动', 'aliyun_oss'), body('config', 'object', true, '待测试驱动配置', { aliyun_oss: { endpoint: 'oss-cn-hangzhou.aliyuncs.com', bucket: 'example-bucket' } })], success({ reachable: true, latency_ms: 86 })),
  'GET /admin/v1/system/sms/config': noParams(success(smsConfigSample)),
  'POST /admin/v1/system/sms/config': jsonPost([body('enabled', 'boolean', false, '是否启用短信服务', true), body('providers', 'object', true, '供应商配置', smsConfigSample.providers), body('templates', 'object', true, '短信模板配置', smsConfigSample.templates), body('routes', 'object', true, '场景路由', smsConfigSample.routes), body('otp', 'object', true, '验证码有效期、频控与次数', smsConfigSample.otp)]),
  'POST /admin/v1/system/sms/test': jsonPost([body('country_code', 'string', true, '国家代码：86 或 +86', '86'), body('phone_number', 'string', true, '测试手机号', '13800138000'), body('config', 'object', true, '待测试的完整短信配置草稿，不会保存', smsConfigSample)]),
  'GET /admin/v1/log/request/self-list': queryGet([...requestLogParams, query('scope', 'integer', false, '个人范围，1=常规，2=全部，3=重要操作，4=有变更，5=失败，6=高危，7=本人查看日志', 1)], collection(samples.requestLog)),
  'GET /admin/v1/log/request/self-detail': queryGet(idQuery, success({ ...samples.requestLog, change_summary: { has_changes: true, omitted_count: 0, items: [{ change_type: 2, label: '名称', before_text: '旧名称', after_text: '新名称' }] } })),
  'GET /admin/v1/log/request/list': queryGet(requestLogParams, collection(samples.requestLog)),
  'GET /admin/v1/log/request/detail': queryGet(idQuery, success({ ...samples.requestLog, request_query: '{}', request_body: '{"id":1}', response_body: '{"code":0}' })),
  'POST /admin/v1/log/request/export': jsonPost([body('request_kind', 'integer', false, requestKindDescription, 1), body('execution_time_scope', 'integer', false, executionScopeDescription, 1), body('request_id', 'string', false, '请求 ID', 'req_01J8ABCD'), body('operator_account', 'string', false, '操作账号', 'zhangsan'), body('method', 'string', false, requestMethodDescription, 'POST'), body('start_time', 'string', false, '开始时间', '2026-09-01 00:00:00'), body('end_time', 'string', false, '结束时间', '2026-09-30 23:59:59'), body('limit', 'integer', false, '导出上限，最大 5000', 1000)], success({ public_id: samples.exportRecord.public_id, status: 1 })),
  'GET /admin/v1/log/request/mask-config': noParams(success({ common: ['password', 'token'], request_header: ['authorization'], request_body: ['password'], response_header: [], response_body: ['access_token'] })),
  'POST /admin/v1/log/request/mask-config': jsonPost([body('common', 'string[]', false, '请求和响应共同脱敏字段', ['password', 'token']), body('request_header', 'string[]', false, '请求头脱敏字段', ['authorization']), body('request_body', 'string[]', false, '请求体脱敏字段', ['password']), body('response_header', 'string[]', false, '响应头脱敏字段', []), body('response_body', 'string[]', false, '响应体脱敏字段', ['access_token'])]),
  'GET /admin/v1/log/login/list': queryGet([...sortedPage('id', 'username', 'execution_time', 'created_at'), query('username', 'string', false, '登录账号', 'zhangsan'), query('login_status', 'integer', false, '登录状态：0=失败，1=成功', 1), query('ip', 'string', false, '登录 IP', '127.0.0.1'), ...dateRange], collection(samples.loginLog)),
  'GET /admin/v1/log/login/detail': queryGet(idQuery, success(samples.loginLog)),
  'GET /admin/v1/task/list': {
    description: '注册型异步任务的定义返回只读标记 business_submit_only=true，表示只能从业务入口提交，优先于历史 allow_manual 配置。其他任务省略该标记，内置导出仍从对应业务页面发起。',
    ...queryGet([...sortedPage('id', 'code', 'name', 'updated_at'), query('code', 'string', false, '任务编码', samples.businessTask.code), query('name', 'string', false, '任务名称', samples.businessTask.name), query('kind', 'integer', false, '任务类型，1=异步，2=定时', 1), query('status', 'integer', false, '状态，0=禁用，1=启用', 1), query('allow_manual', 'integer', false, '手动触发配置，0=禁止，1=允许', 0)], collection(samples.businessTask))
  },
  'POST /admin/v1/task/trigger': jsonPost([body('task_code', 'string', true, '已启用并允许手动触发的任务编码。可手动触发投递型 Cron 扫描。通过 taskkit.RegisterAsync 注册的异步任务仅从业务入口提交', 'cron:file-access-flush'), body('queue', 'string', false, '队列名', 'default'), body('task_id', 'string', false, '异步任务的队列标识或手动 Cron 的来源标识。前次 Cron 结束后使用同一 ID 仍可再次执行。子任务由 Submit 按任务编码、业务键和版本去重。managed: 前缀由框架保留', 'manual-20260916-001'), body('payload', 'object', false, '任务载荷', { dry_run: true }), body('confirm', 'string', false, '高风险任务确认文本', 'CONFIRM'), body('reason', 'string', false, '触发原因', '人工验证')], success({ run_id: 42, task_id: 'manual-20260916-001', queue: '', type: 'cron:file-access-flush' })),
  'POST /admin/v1/task/record-policy': jsonPost([body('task_code', 'string', true, '任务编码', 'cron:file-access-flush'), body('record_success_mode', 'integer', true, '成功明细记录策略，1=全量，2=按比例采样，3=按时间间隔，4=不记录', 2), body('record_success_rate', 'integer', false, '抽样比例，0~100', 10), body('record_success_interval_seconds', 'integer', false, '间隔记录秒数', 300), body('record_detail_on_manual', 'integer', false, '手动任务记录详情：0/1', 1), body('record_detail_on_failure', 'integer', false, '失败任务记录详情：0/1', 1)], success({ ...samples.task, record_success_mode: 2, record_success_rate: 10, record_success_interval_seconds: 300, record_detail_on_manual: 1, record_detail_on_failure: 1 })),
  'POST /admin/v1/task/operation-config': jsonPost([body('task_code', 'string', true, '任务编码', samples.businessTask.code), body('status', 'integer', true, '状态，0=禁用，1=启用', 1), body('allow_manual', 'integer', true, '手动触发，0=禁止，1=允许。business_submit_only=true 或内置导出任务只允许传 0', 0), body('allow_retry', 'integer', true, '人工重试，0=禁止，1=允许', 1), body('cron_spec', 'string', false, '仅定时任务填写含秒字段的 Cron 表达式', '')], success(samples.businessTask)),
  'GET /admin/v1/task/run/list': {
    description: taskDeliveryDescription,
    ...queryGet([...sortedPage('id', 'task_code', 'duration_ms', 'started_at', 'finished_at'), query('task_code', 'string', false, '任务编码', samples.taskRun.task_code), query('kind', 'integer', false, '任务类型，1=异步，2=定时', 1), query('source', 'integer', false, '任务来源，1=队列，2=定时调度，3=手动触发', 1), query('status', 'integer', false, runStatusDescription + '，9=取消中', 3), query('detail_record_mode', 'integer', false, '明细模式，1=全量，2=采样，3=强制记录，4=不记录', 3), query('time_basis', 'integer', false, '时间口径，1=创建时间，2=结束时间', 1), ...taskDateRange], collection(samples.taskRun))
  },
  'GET /admin/v1/task/run/stats': {
    description: '查询执行记录时保留筛选条件，传 time_basis=detail_time_basis（2=结束时间），将 detail_start_at 和 detail_end_at 传给 start_time 和 end_time。边界均为空时无可下钻的统计窗口。',
    ...queryGet(taskStatsQuery, success({ task_code: 'cron:file-access-flush', kind: 2, source: 3, detail_time_basis: 2, detail_start_time: '2026-09-01 00:00:00', detail_end_time: '2026-09-07 23:59:59', detail_start_at: '2026-09-01T00:00:00+08:00', detail_end_at: '2026-09-07T23:59:59+08:00', total_count: 120, success_count: 116, failed_count: 3, canceled_count: 1, timeout_count: 0, interrupted_count: 0, sampled_success_count: 101, duration_total_ms: 6400, duration_max_ms: 130, duration_avg_ms: 53.33, success_rate: 96.67 }))
  },
  'GET /admin/v1/task/run/stats/trend': {
    description: 'window_start 为统计窗口起点。window_size 为 1 时按小时，超过 24 小时的范围按天汇总，值为 2。',
    ...queryGet(taskStatsQuery, success([
      { window_start: '2026-09-01 00:00:00', window_size: 2, total_count: 50, success_count: 48, failed_count: 1, canceled_count: 1, timeout_count: 0, interrupted_count: 0, sampled_success_count: 41, duration_total_ms: 2600, duration_max_ms: 92 },
      { window_start: '2026-09-02 00:00:00', window_size: 2, total_count: 70, success_count: 68, failed_count: 2, canceled_count: 0, timeout_count: 0, interrupted_count: 0, sampled_success_count: 60, duration_total_ms: 3800, duration_max_ms: 130 }
    ]))
  },
  'GET /admin/v1/task/run/detail': {
    description: taskDeliveryDescription,
    ...queryGet([query('id', 'integer', true, '任务运行 ID', 42)], success(samples.taskRun))
  },
  'GET /admin/v1/task/run/events': queryGet([query('run_id', 'integer', true, '任务运行 ID', 42)], success([
    { id: 1, run_id: 42, event_type: 2, message: '任务开始执行', created_at: samples.taskRun.started_at },
    { id: 2, run_id: 42, event_type: 9, message: '任务取消请求', created_at: samples.taskRun.cancel_requested_at },
    { id: 3, run_id: 42, event_type: 3, message: '任务执行成功', created_at: samples.taskRun.finished_at }
  ])),
  'POST /admin/v1/task/run/retry': jsonPost([body('run_id', 'integer', true, '任务运行 ID', 42)], success({ run_id: 43, task_id: 'export:request-log:retry:42:1', queue: 'export', type: 'export:request-log', retry_from_run: 42, retry_root_run: 42, retry_seq: 1 })),
  'POST /admin/v1/task/run/cancel': jsonPost([body('run_id', 'integer', true, '异步任务运行 ID。需 task:cancel 权限且任务允许从任务中心取消。待执行或等待重试时取消生效返回状态 5。等待 Worker 确认时返回状态 9，可重发取消信号。协作取消期间若任务先结束，以实际终态为准', 42), body('reason', 'string', false, '取消原因。重发时沿用首次申请人和原因', '任务已不再需要')], success({ run_id: 42, task_id: samples.taskRun.source_id, status: 9, canceled_by: 1, canceled_by_account: 'admin', cancel_reason: '任务已不再需要' })),
  'GET /admin/v1/task/cron/state': queryGet([...sortedPage('id', 'task_code', 'next_run_at', 'updated_at'), query('task_code', 'string', false, '任务编码', 'cron:file-access-flush'), query('last_status', 'integer', false, runStatusDescription, 3)], collection(samples.cronState)),
  'GET /admin/v1/task/cron/incidents': queryGet([
    query('page', 'integer', false, '页码', 1),
    query('per_page', 'integer', false, '每页条数', 10),
    query('task_code', 'string', false, '任务编码片段', 'cron:file-access-flush'),
    query('phase', 'string', false, 'start=开始登记失败，finish=结束记账异常', 'finish'),
    ...dateRange
  ], success({
    available: true,
    incidents: { start_count: 0, finish_count: 1, total: 1, page: 1, per_page: 10, items: [{
      id: '540b42dc-a8fc-4d33-89dd-82c8e2e4468a', task_code: 'cron:file-access-flush',
      phase: 'finish', run_id: 42, attempts: 3, occurred_at: '2026-09-16T10:20:30+08:00', reason: 'deadlock', mysql_code: 1213
    }] }
  }))
}

export function buildEndpointDocumentation(endpoint) {
  const key = `${endpoint.method} ${endpoint.path}`
  const special = specials[key]
  if (special) return special

  const family = familyDocumentation(endpoint)
  if (family) return family

  return {
    parameters: [],
    responseExample: success({}),
    source: 'fallback'
  }
}
