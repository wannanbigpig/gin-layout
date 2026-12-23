import { buildEndpointDocumentation } from './examples.mjs'

const api = (group, basePath, auth, entries) =>
  entries.map(([method, path, title, description = '']) => {
    const endpoint = {
      group,
      method,
      path: `/${[basePath, path].filter(Boolean).join('/')}`.replace(/\/{2,}/g, '/'),
      title,
      description,
      auth
    }
    return { ...endpoint, ...buildEndpointDocumentation(endpoint) }
  })

export const apiGroups = [
  '全部',
  '基础探针',
  '认证会话',
  '个人中心',
  '仪表盘',
  '管理员',
  '权限菜单',
  '组织角色',
  '工单中心',
  '流程管理',
  '文章内容',
  '公共标签',
  '产品示例',
  '系统配置',
  'AI 供应商',
  '字典',
  '文件中心',
  '通知导出',
  '存储',
  '短信服务',
  '日志审计',
  '任务中心'
]

export const apiCatalog = [
  ...api('工单中心', '/admin/v1/work-order', '接口权限', [
    ['GET', 'list', '个人工单列表', '按本人负责的申请、待处理或已办视图查询工单'],
    ['GET', 'department-list', '部门工单队列', '按受理部门和当前管理授权查询队列'],
    ['GET', 'detail', '工单详情', '校验当前访问关系后返回工单、审批记录和可执行操作。可拒绝时 reject_to_node 为重审节点名称，reject_to_applicant 为 true 表示回到申请表单，两者均缺省表示拒绝办结。工单 step_no 为模板节点序号，历史 step_no 为本轮办理实例序号'],
    ['GET', 'options', '工单发起选项', '列出适用的已启用流程与本人所属部门'],
    ['GET', 'candidates', '工单指派候选人', '按工单当前节点及办理权限查询可指派人员'],
    ['GET', 'transfer-options', '工单移交候选人', '按发起部门和剩余审批路径查询可接手申请侧工作的人员'],
    ['GET', 'attachment', '工单私有附件', '重新核对工单访问权并读取申请轮次关联的附件'],
    ['POST', 'upload', '上传工单附件', '私有上传工单申请凭证，提交后绑定本轮申请'],
    ['POST', 'submit', '发起工单', '以本人所属部门发起申请并固定启用的流程版本'],
    ['POST', 'resubmit', '补充后重提工单', '由当前申请侧责任人补充资料后开始新一轮审批'],
    ['POST', 'claim', '认领工单', '在当前受理部门认领尚无有效经办人的节点'],
    ['POST', 'assign', '指派工单', '在当前节点的合格候选人内指派或转派'],
    ['POST', 'transfer', '移交工单申请责任', '变更申请侧责任人，并同步退回后的补充待办'],
    ['POST', 'approve', '通过工单节点', '由当前经办人通过节点并推进下一步或办结'],
    ['POST', 'reject', '拒绝工单', '由当前经办人记录原因，沿固定版本的拒绝线重新审批或退回补充，连到结束或未连线时拒绝办结'],
    ['POST', 'return', '退回工单补充', '由当前经办人退回给当前申请侧责任人并保留本轮记录'],
  ]),
  ...api('流程管理', '/admin/v1/workflow', '接口权限', [
    ['GET', 'list', '审批流程列表', '分页查询预置或自建审批流程'],
    ['GET', 'detail', '审批流程详情', '读取配置草稿和当前发布状态'],
    ['GET', 'options', '流程组织选项', '查询配置流程可用的部门、岗位及指定部门成员'],
    ['GET', 'versions', '审批流程历史版本', '查看流程已发布版本和当时的配置'],
    ['GET', 'preview', '预览审批流程', '按选定申请部门解析当前草稿各节点的处理路径'],
    ['POST', 'save', '保存审批流程草稿', '创建或更新草稿，保留在途工单使用的发布版本'],
    ['POST', 'publish', '发布启用审批流程', '校验组织和审批节点配置，生成可发起申请的新版本'],
    ['POST', 'disable', '停用审批流程', '停止接受新申请，已发起工单继续按原版本流转'],
    ['POST', 'delete', '删除审批流程', '软删除没有未办结工单的自建流程，保留历史工单及发布版本'],
  ]),
  ...api('AI 供应商', '/admin/v1/system/ai-provider', '接口权限', [
    ['GET', 'list', 'AI 供应商列表', '分页返回供应商配置、当前默认标记和是否已配置凭据。'],
    ['POST', 'create', '新增 AI 供应商', '保存供应商连接参数并加密存储 API 密钥。'],
    ['POST', 'update', '编辑 AI 供应商', '更新连接配置。同一 HTTPS 源可保留原凭据，更换主机或有效端口时须提供新密钥。'],
    ['POST', 'delete', '删除 AI 供应商', '移除供应商配置，删除当前默认供应商时清空默认选择。'],
    ['POST', 'set-default', '设为默认 AI 供应商', '将一个已启用的供应商设置为后台 AI 写作使用的默认供应商。']
  ]),
  ...api('文章内容', '/admin/v1/article', '接口权限', [
    ['POST', 'ai-assist', '文章 AI 写作辅助', '需 article:aiAssist 及当前归属部门的稿件写作权限。根据 action 返回正文润色、摘要或标签建议。作者确认并保存后才会产生新修订或标签'],
    ['GET', 'list', '文章管理列表', '按当前工作稿的状态、类目或标签筛选。返回该稿件保存的类目名称、标签及当前用户可执行的动作编号 allowed_actions'],
    ['GET', 'detail', '文章管理详情', '返回工作稿使用的编辑器类型，以及当前工作稿或指定历史修订的类目、标签与正文。history.action 和 allowed_actions 使用相同的动作编号，1=创建，2=编辑，3=提交审核，4=审核通过，5=退回，6=部门范围发布，7=公开发布，8=下架，9=立即发布。创建只出现在历史中'],
    ['GET', 'department-options', '文章部门选项'],
    ['GET', 'taxonomy-options', '文章类目和标签选项', '返回启用的文章类目和业务类型为 article 的启用标签。拥有 article:list、article:create 或 article:update 中任一权限即可选择'],
    ['GET', 'attachment', '稿件附件'],
    ['POST', 'create', '创建文章', '保存文章草稿，可选择一个文章类目和多个文章标签。editor_type 为 1=Markdown、2=富文本，省略时默认 Markdown'],
    ['POST', 'update', '保存文章改稿', '为新修订保存所选类目、标签及阅读范围。显式提交 editor_type 时随工作稿保存，省略时沿用当前类型。退回后可编辑保存为新草稿，再发起审核。已发布版本继续供原范围内的读者查看'],
    ['POST', 'submit', '提交文章审核', '将已保存的草稿提交审核，需 article:submit。待审核期间读者继续读取当前发布版'],
    ['POST', 'publish-immediately', '立即发布文章', '需 article:publishImmediately。按稿件已保存的阅读范围发布当前草稿或待审核修订，同时记录自动审核通过和立即发布事件'],
    ['POST', 'approve', '通过文章审核', '通过待审核修订并在同一事务按该修订的阅读范围发布。审核人须与编辑人和提交人不同，在文章归属部门同时拥有 article:approve 和对应的 article:publishPublic（公开）或 article:publish（部门范围）'],
    ['POST', 'reject', '退回文章', '独立审核人填写退回原因。后续可编辑为新草稿并再次送审。已发布修订的正文、附件与范围继续生效'],
    ['POST', 'upload', '上传稿件附件'],
    ['POST', 'publish-public', '公开发布文章', '将状态为 3 的历史已审核公开修订发布，需 article:publishPublic'],
    ['POST', 'publish', '发布文章', '将状态为 3 的历史已审核部门范围修订发布，需 article:publish'],
    ['POST', 'unpublish', '下架文章']
  ]),
  ...api('文章内容', '/admin/v1/article-center', 'Access Token', [
    ['GET', 'list', '文章中心列表', '在当前人员可读的已发布版本中按类目或标签筛选'],
    ['GET', 'detail', '文章中心详情', '返回可读的已发布版本，类目和标签名称取自该版本'],
    ['GET', 'attachment', '已发布文章附件']
  ]),
  ...api('公共标签', '/admin/v1/tag', '接口权限', [
    ['GET', 'business-types', '标签业务类型选项', '跨业务管理时选择内置及已有标签的业务类型；使用 tag:list 或 tag:create 权限'],
    ['GET', 'list', '公共标签列表', '需要 tag:list 权限，可按名称、业务类型和启停状态分页查询'],
    ['POST', 'create', '创建公共标签', '需要 tag:create 权限，同一业务类型内标签名称唯一'],
    ['POST', 'update', '更新公共标签', '需要 tag:update 权限，可修改名称、排序和启停状态，创建后业务类型固定'],
    ['POST', 'delete', '删除公共标签', '需要 tag:delete 权限，文章修订仍引用的标签可停用，删除会被拒绝']
  ]),
  ...api('文章内容', '/admin/v1/article-tag', '接口权限', [
    ['GET', 'list', '文章标签列表', '需要 articleTag:list 权限，只查询文章标签，可按名称和状态筛选'],
    ['POST', 'create', '创建文章标签', '需要 articleTag:create 权限，由服务端固定写入 article 业务类型'],
    ['POST', 'update', '更新文章标签', '需要 articleTag:update 权限，按标签 ID 和 article 类型定位记录'],
    ['POST', 'delete', '删除文章标签', '需要 articleTag:delete 权限，只能删除未被文章修订引用的文章标签']
  ]),
  ...api('文章内容', '/admin/v1/article-category', '接口权限', [
    ['GET', 'list', '文章类目列表', '需要 articleCategory:list 权限，可按名称和启停状态分页查询'],
    ['POST', 'create', '创建文章类目', '需要 articleCategory:create 权限，文章类目名称唯一'],
    ['POST', 'update', '更新文章类目', '需要 articleCategory:update 权限，可修改名称、排序和启停状态，既有文章修订保留原名称'],
    ['POST', 'delete', '删除文章类目', '需要 articleCategory:delete 权限，文章修订仍引用的类目可停用，删除会被拒绝']
  ]),
  ...api('基础探针', '', '公开', [
    ['GET', '/ping', 'ping', '确认 HTTP 进程已经启动'],
    ['GET', '/health/readiness', 'readiness', '确认当前配置要求的依赖已经就绪']
  ]),
  ...api('认证会话', '/admin/v1', '公开', [
    ['GET', 'login-captcha', '验证码', '返回验证码 id 与图片 b64s；answer 仅在 local/test 环境非空'],
    ['POST', 'login', '登录', '换取 access token 并建立 refresh 会话；expires_at 为过期时间的 Unix 秒数'],
    ['GET', 'login/options', '登录方式', '获取当前启用的登录方式'],
    ['POST', 'login/sms/send-code', '发送短信登录验证码', '向管理员手机号发送验证码'],
    ['POST', 'login/sms', '短信验证码登录', '通过手机号与短信验证码换取 token；expires_at 为过期时间的 Unix 秒数'],
    ['GET', 'file/:uuid', '获取文件']
  ]),
  ...api('认证会话', '/admin/v1/auth', 'Refresh Cookie', [
    ['POST', 'refresh', '刷新 Token', '通过 HttpOnly refresh_token Cookie 刷新访问令牌；expires_at 为过期时间的 Unix 秒数，previous_session_id 为可选的刷新前会话 ID'],
    ['POST', 'logout', '退出登录', '撤销会话凭证并清除 refresh_token Cookie']
  ]),
  ...api('认证会话', '/admin/v1/auth', 'Access Token', [
    ['POST', 'activity', '上报用户操作', '仅人工操作时调用。server_time、idle_expires_at、session_expires_at 为服务端当前时间、闲置截止时间、最长登录截止时间（Unix 秒）。warning_seconds 为提前提醒秒数，0=不提醒。'],
    ['GET', 'check-token', '检查 Token']
  ]),
  ...api('认证会话', '/admin/v1/auth/session', '接口权限', [
    ['GET', 'list', '在线会话列表'],
    ['POST', 'revoke', '撤销在线会话']
  ]),
  ...api('个人中心', '/admin/v1/common', 'Access Token', [
    ['POST', 'upload', '上传文件'],
    ['POST', 'ws-ticket', '生成 WebSocket 临时票据', '返回一次性 ticket，有效期 30 秒']
  ]),
  ...api('个人中心', '/admin/v1/common', 'WebSocket Ticket', [
    ['GET', 'ws', '通用实时连接 WebSocket', '使用一次性 ticket 建立认证连接']
  ]),
  ...api('个人中心', '/admin/v1/admin-user', 'Access Token', [
    ['GET', 'get', '获取当前用户信息'],
    ['GET', 'user-menu-info', '获取用户权限信息'],
    ['POST', 'update-profile', '更新个人资料'],
    ['GET', 'profile-security/options', '个人资料安全选项', '查询当前是否需要短信验证'],
    ['POST', 'profile-security/send-code', '发送个人资料验证码', '改密发送到当前绑定号码，换号发送到新号码'],
    ['POST', 'change-phone', '换绑手机号', '校验当前密码，启用手机号登录时还需新号码验证码'],
    ['POST', 'avatar/upload', '上传头像']
  ]),
  ...api('个人中心', '/admin/v1/todo', 'Access Token', [
    ['GET', 'list', '我的待办列表', '查询分配给当前用户的待办事项'],
    ['GET', 'summary', '我的待办摘要', '统计个人待办状态分布'],
    ['GET', 'groups', '我的待办分组', '查询当前用户创建的待办分组'],
    ['GET', 'reminder-preference', '待办提醒偏好', '获取个人待办通知偏好配置'],
    ['POST', 'create', '创建个人待办', '新增待办事项'],
    ['POST', 'update', '更新个人待办', '修改待办内容、优先级或截止时间'],
    ['POST', 'status', '更新待办状态', '流转待办状态（待办/进行中/完成/取消）'],
    ['POST', 'delete', '删除个人待办', '删除指定待办事项'],
    ['POST', 'group/create', '创建待办分组', '创建当前用户的私有分组'],
    ['POST', 'group/rename', '重命名待办分组', '修改当前用户的分组名称'],
    ['POST', 'group/delete', '删除待办分组', '删除分组并将其中待办移回未分组'],
    ['POST', 'group/move', '调整待办分组', '将当前用户的待办移入指定分组或未分组'],
    ['POST', 'reminder-preference', '更新待办提醒偏好', '修改站内提醒和短信提醒开关']
  ]),
  ...api('仪表盘', '/admin/v1/dashboard', '接口权限', [
    ['GET', 'overview', '仪表盘概览'],
    ['GET', 'statistics', '仪表盘统计'],
    ['GET', 'monitor', '服务器监控']
  ]),
  ...api('仪表盘', '/admin/v1/dashboard', 'Access Token', [
    ['GET', 'personal', '个人工作台']
  ]),
  ...api('管理员', '/admin/v1/admin-user', '接口权限', [
    ['GET', 'list', '管理员列表'],
    ['GET', 'options', '管理员选项'],
    ['GET', 'detail', '管理员详情'],
    ['GET', 'get-full-phone', '获取完整手机号'],
    ['GET', 'get-full-email', '获取完整邮箱'],
    ['POST', 'create', '新增管理员'],
    ['POST', 'update', '更新管理员'],
    ['POST', 'delete', '删除管理员'],
    ['POST', 'bind-role', '绑定角色'],
    ['GET', 'positions', '管理员任岗详情'],
    ['POST', 'bind-position', '分配管理员岗位']
  ]),
  ...api('权限菜单', '/admin/v1/permission', '接口权限', [
    ['GET', 'list', '接口列表'],
    ['GET', 'options', '接口选项'],
    ['POST', 'update', '更新接口']
  ]),
  ...api('权限菜单', '/admin/v1/menu', '接口权限', [
    ['GET', 'list', '菜单列表'],
    ['GET', 'detail', '菜单详情'],
    ['POST', 'create', '新增菜单'],
    ['POST', 'update', '更新菜单'],
    ['POST', 'delete', '删除菜单'],
    ['POST', 'update-all-menu-permissions', '刷新菜单权限缓存']
  ]),
  ...api('组织角色', '/admin/v1/role', '接口权限', [
    ['GET', 'list', '角色列表'],
    ['GET', 'options', '角色选项'],
    ['GET', 'detail', '角色详情'],
    ['POST', 'create', '新增角色'],
    ['POST', 'update', '更新角色'],
    ['POST', 'delete', '删除角色']
  ]),
  ...api('组织角色', '/admin/v1/position', '接口权限', [
    ['GET', 'list', '岗位列表'],
    ['GET', 'detail', '岗位详情'],
    ['GET', 'options', '岗位选项'],
    ['POST', 'create', '新增岗位'],
    ['POST', 'update', '更新岗位'],
    ['POST', 'delete', '删除岗位'],
    ['POST', 'bind-role', '岗位绑定角色']
  ]),
  ...api('组织角色', '/admin/v1/department', '接口权限', [
    ['GET', 'list', '部门列表'],
    ['GET', 'detail', '部门详情'],
    ['POST', 'create', '新增部门'],
    ['POST', 'update', '更新部门'],
    ['POST', 'delete', '删除部门', '流转中或退回补充的工单仍引用该部门时拒绝删除'],
    ['POST', 'bind-role', '部门绑定角色']
  ]),
  ...api('产品示例', '/admin/v1/product', '接口权限', [
    ['GET', 'list', '产品列表'],
    ['GET', 'detail', '产品详情'],
    ['POST', 'create', '新增产品'],
    ['POST', 'update', '更新产品'],
    ['POST', 'delete', '删除产品']
  ]),
  ...api('系统配置', '/admin/v1/system/config', '接口权限', [
    ['GET', 'list', '系统参数列表'],
    ['GET', 'detail', '系统参数详情'],
    ['GET', 'value', '获取系统参数值'],
    ['POST', 'create', '新增系统参数'],
    ['POST', 'update', '更新系统参数'],
    ['POST', 'delete', '删除系统参数'],
    ['POST', 'refresh', '刷新系统参数缓存']
  ]),
  ...api('字典', '/admin/v1/system/dict', '接口权限', [
    ['GET', 'type/list', '字典类型列表'],
    ['GET', 'type/detail', '字典类型详情'],
    ['POST', 'type/create', '新增字典类型'],
    ['POST', 'type/update', '更新字典类型'],
    ['POST', 'type/delete', '删除字典类型'],
    ['GET', 'item/list', '字典项列表'],
    ['POST', 'item/create', '新增字典项'],
    ['POST', 'item/update', '更新字典项'],
    ['POST', 'item/delete', '删除字典项'],
    ['GET', 'options', '字典选项']
  ]),
  ...api('文件中心', '/admin/v1/system/file', '接口权限', [
    ['GET', 'list', '文件资源列表'],
    ['GET', 'detail', '文件资源详情'],
    ['GET', 'folder/tree', '文件目录树', '同级目录按 sort 从大到小排列，sort 相同时按 ID 从小到大排列'],
    ['GET', 'folder/stats', '目录统计信息'],
    ['POST', 'folder/create', '创建文件目录'],
    ['POST', 'folder/update', '更新文件目录'],
    ['POST', 'folder/delete', '删除文件目录'],
    ['POST', 'folder/move', '移动文件目录'],
    ['POST', 'update', '更新文件资源'],
    ['POST', 'move', '移动文件资源'],
    ['GET', 'upload/options', '文件上传能力', 'max_file_size_mb 限制单个文件，max_upload_body_mb 限制本地上传的整个 multipart 请求，包含所有文件和表单开销；单位均为 MiB。'],
    ['POST', 'upload/local', '本地上传文件资源'],
    ['POST', 'upload/credential', '获取文件直传凭证'],
    ['POST', 'upload/credential/batch', '批量获取文件直传凭证'],
    ['POST', 'upload/complete', '完成文件直传登记'],
    ['POST', 'upload/complete/batch', '批量完成文件直传登记'],
    ['POST', 'upload/multipart/init', '分片上传初始化', 'OSS 初始化会校验分片数量和文件布局，分片上传地址与完成会话使用同一截止时间'],
    ['POST', 'upload/multipart/complete', '分片上传完成'],
    ['POST', 'upload/multipart/abort', '分片上传中止'],
    ['POST', 'delete', '删除文件资源'],
    ['POST', 'batch-delete', '批量删除文件资源'],
    ['GET', 'trash/list', '文件回收站列表'],
    ['POST', 'trash/restore', '恢复文件资源', '恢复回收站文件；目标目录已有同名文件时自动添加编号，保留两份文件'],
    ['POST', 'trash/batch-restore', '批量恢复文件资源', '在同一事务中恢复所选文件，同名文件自动添加编号'],
    ['POST', 'trash/destroy', '硬删除文件资源', '仅允许永久删除回收站中没有业务引用的文件'],
    ['POST', 'trash/batch-destroy', '批量硬删除文件资源', '逐项校验回收站状态及业务引用，返回成功数和失败明细'],
    ['GET', 'references', '文件引用列表'],
    ['POST', 'export', '导出文件资源']
  ]),
  ...api('通知导出', '/admin/v1/system/notification', 'Access Token', [
    ['GET', 'list', '系统消息列表'],
    ['GET', 'unread-count', '系统消息未读数'],
    ['POST', 'read', '标记消息已读'],
    ['POST', 'delete', '删除个人消息', '删除当前用户的一条站内消息'],
    ['POST', 'read-all', '全部标记已读']
  ]),
  ...api('通知导出', '/admin/v1/system/notification', '接口权限', [
    ['POST', 'send', '发送系统通知']
  ]),
  ...api('通知导出', '/admin/v1/system/export', 'Access Token', [
    ['GET', 'list', '我的导出列表'],
    ['GET', 'summary', '我的导出摘要', '统计当前用户全部导出记录的状态分布'],
    ['GET', 'detail', '我的导出详情']
  ]),
  ...api('存储', '/admin/v1/system/storage', '接口权限', [
    ['GET', 'config', '存储配置'],
    ['GET', 'secret', '查看存储敏感信息'],
    ['POST', 'config', '保存存储配置'],
    ['POST', 'test', '测试存储配置']
  ]),
  ...api('短信服务', '/admin/v1/system/sms', '接口权限', [
    ['GET', 'config', '短信配置', '获取当前短信服务商及模板配置'],
    ['POST', 'config', '保存短信配置', '保存短信渠道密钥与模板'],
    ['POST', 'test', '测试短信发送', '使用草稿配置向测试手机号发送验证码']
  ]),
  ...api('日志审计', '/admin/v1/log/request', 'Access Token', [
    ['GET', 'self-list', '个人请求日志列表'],
    ['GET', 'self-detail', '个人请求日志详情']
  ]),
  ...api('日志审计', '/admin/v1/log/request', '接口权限', [
    ['GET', 'list', '请求日志列表'],
    ['GET', 'detail', '请求日志详情'],
    ['POST', 'export', '导出请求日志'],
    ['GET', 'mask-config', '获取数据脱敏配置'],
    ['POST', 'mask-config', '更新数据脱敏配置']
  ]),
  ...api('日志审计', '/admin/v1/log/login', '接口权限', [
    ['GET', 'list', '登录日志列表'],
    ['GET', 'detail', '登录日志详情']
  ]),
  ...api('任务中心', '/admin/v1/task', '接口权限', [
    ['GET', 'list', '任务定义列表'],
    ['POST', 'trigger', '手动触发任务'],
    ['POST', 'record-policy', '更新任务记录策略'],
    ['POST', 'operation-config', '更新任务运营配置']
  ]),
  ...api('任务中心', '/admin/v1/task/run', '接口权限', [
    ['GET', 'list', '任务执行记录列表'],
    ['GET', 'stats', '任务执行统计'],
    ['GET', 'stats/trend', '任务执行统计趋势'],
    ['GET', 'detail', '任务执行记录详情'],
    ['GET', 'events', '任务执行事件列表'],
    ['POST', 'retry', '重试失败任务'],
    ['POST', 'cancel', '取消任务']
  ]),
  ...api('任务中心', '/admin/v1/task/cron', '接口权限', [
    ['GET', 'state', '定时任务最近状态'],
    ['GET', 'incidents', '定时任务记录异常']
  ])
]

export const authDescription = {
  公开: '无需登录即可访问。',
  'Access Token': '请求头携带 Bearer access token，不额外校验接口权限。',
  'Refresh Cookie': '通过 HttpOnly refresh_token Cookie 识别会话，并携带 X-Requested-With: XMLHttpRequest。',
  'WebSocket Ticket': '使用一次性 ticket 建立认证 WebSocket 连接。',
  接口权限: '请求头携带 Bearer access token，并通过 Casbin 校验接口权限。'
}
