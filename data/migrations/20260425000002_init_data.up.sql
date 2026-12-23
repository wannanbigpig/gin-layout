BEGIN;

SET @init_time = NOW();

-- 初始化系统数据

-- 初始密码 123456
INSERT INTO `admin_user` (`id`, `nickname`, `username`, `password`, `phone_number`, `full_phone_number`,
                            `country_code`, `email`, `avatar`, `status`,
                            `is_super_admin`,
                            `created_at`, `updated_at`, `deleted_at`)
VALUES (1, '超级管理员', 'super_admin', '$2a$10$OuKQoJGH7xkCgwFISmDve.euBDbOCnYEJX6R22QMeLxCLwdoJ4iyi', '',
        '', '86', 'admin@go-layout.com', 'https://avatars.githubusercontent.com/u/48752601?v=4', 1, 1,
        @init_time, @init_time, 0);

INSERT INTO `department` (`id`, `code`, `is_system`, `pid`, `pids`, `name`, `description`, `level`, `sort`,
                          `children_num`, `user_number`, `created_at`, `updated_at`, `deleted_at`)
VALUES (1, 'default_department', 1, 0, '0', '默认部门', '系统默认部门', 1, 100, 0, 1,
        @init_time, @init_time, 0);

INSERT INTO `admin_user_department_map` (`uid`, `dept_id`, `is_admin`, `created_at`, `updated_at`)
VALUES (1, 1, 1, @init_time, @init_time);

-- 默认管理员的待办到期提醒（场景 2）提前一天发站内消息，短信渠道关闭。
INSERT INTO `notification_preferences` (`user_id`, `scene`, `in_app_enabled`, `sms_enabled`, `lead_minutes`, `created_at`, `updated_at`)
VALUES (1, 2, 1, 0, 1440, @init_time, @init_time);

-- 所有服务实例核对同一行权限版本，首次加载从版本 1 开始。
INSERT INTO `permission_policy_versions` (`id`, `version`)
VALUES (1, 1);

-- 初始化权限分组数据
INSERT INTO `api_group` (`id`, `pid`, `code`, `name`, `created_at`, `updated_at`)
VALUES (1, 0, 'other', '其他', @init_time, @init_time),
       (2, 0, 'login', '登录模块', @init_time, @init_time),
       (3, 0, 'auth', '认证与权限模块', @init_time, @init_time),
       (4, 3, 'adminUser', '管理员模块', @init_time, @init_time),
       (5, 3, 'permission', '接口权限模块', @init_time, @init_time),
       (6, 3, 'role', '角色模块', @init_time, @init_time),
       (7, 3, 'menu', '菜单模块', @init_time, @init_time),
       (8, 0, 'common', '公共模块', @init_time, @init_time),
       (9, 0, 'log', '日志模块', @init_time, @init_time),
       (10, 0, 'system', '系统管理模块', @init_time, @init_time),
       (11, 10, 'sysConfig', '系统参数模块', @init_time, @init_time),
       (12, 10, 'sysDict', '系统字典模块', @init_time, @init_time),
       (13, 0, 'task', '任务中心模块', @init_time, @init_time),
       (14, 10, 'file', '文件资源模块', @init_time, @init_time),
       (15, 3, 'session', '在线会话模块', @init_time, @init_time),
       (16, 0, 'product', '产品模块', @init_time, @init_time),
       (17, 10, 'sms', '短信配置模块', @init_time, @init_time),
       (18, 3, 'auth_public', '认证会话模块', @init_time, @init_time),
       (19, 8, 'common_ws', '实时连接模块', @init_time, @init_time),
       (20, 10, 'export_personal', '个人导出模块', @init_time, @init_time),
       (21, 0, 'todo_personal', '个人待办模块', @init_time, @init_time),
       (22, 0, 'dashboard', '仪表盘模块', @init_time, @init_time),
       (23, 22, 'dashboard_personal', '个人工作台模块', @init_time, @init_time),
       (24, 9, 'request_log_self', '个人请求日志模块', @init_time, @init_time),
       (25, 3, 'department', '部门模块', @init_time, @init_time),
       (26, 10, 'notification', '系统消息模块', @init_time, @init_time),
       (27, 10, 'storage', '存储配置模块', @init_time, @init_time),
       (28, 3, 'position', '岗位模块', @init_time, @init_time),
       (29, 0, 'article', '文章管理', @init_time, @init_time),
       (30, 0, 'article_center', '文章中心', @init_time, @init_time),
       (32, 10, 'tag', '公共标签', @init_time, @init_time),
       (33, 29, 'article_category', '文章类目', @init_time, @init_time),
       (34, 0, 'work_order', '工单中心', @init_time, @init_time),
       (35, 34, 'workflow', '流程管理', @init_time, @init_time),
       (36, 29, 'article_tag', '文章标签', @init_time, @init_time),
       (37, 10, 'ai_provider', 'AI 供应商', @init_time, @init_time);

-- 初始化菜单数据
INSERT INTO `menu` (`id`, `icon`, `code`, `path`, `full_path`, `redirect`, `name`, `component_key`, `animate_enter`, `animate_leave`, `animate_duration`, `is_show`, `status`, `is_auth`, `is_external_links`, `is_new_window`, `sort`, `type`, `pid`, `level`, `pids`, `children_num`, `description`, `created_at`, `updated_at`, `deleted_at`) VALUES
(1, 'ep:menu', '', '', '/', '', 'Home', 'home:index', '', '', 0.00, 1, 1, 0, 0, 0, 100, 2, 0, 1, '0', 3, '', @init_time, @init_time, 0),
(2, 'ant-design:lock-outlined', '', 'permission', '/permission', 'AdminUserList', 'Permission', '', '', '', 0.00, 1, 1, 1, 0, 0, 99, 1, 0, 1, '0', 6, '', @init_time, @init_time, 0),
(3, 'ant-design:api-outlined', '', 'list', '/permission/list', '', 'PermissionList', 'permission:api', '', '', 0.00, 1, 1, 1, 0, 0, 100, 2, 2, 2, '0,2', 2, '', @init_time, @init_time, 0),
(4, 'ant-design:menu-outlined', '', 'menu-list', '/permission/menu-list', '', 'MenuList', 'permission:menuList', '', '', 0.00, 1, 1, 1, 0, 0, 105, 2, 2, 2, '0,2', 6, '', @init_time, @init_time, 0),
(5, 'lucide:info', '', '/about', '/about', '', 'About', 'about:index', '', '', 0.00, 1, 1, 1, 0, 0, 78, 2, 0, 1, '0', 0, '', @init_time, @init_time, 0),
(7, 'ep:user', '', 'admin-user-list', '/permission/admin-user-list', '', 'AdminUserList', 'permission:adminUser', '', '', 0.00, 1, 1, 1, 0, 0, 120, 2, 2, 2, '0,2', 6, '', @init_time, @init_time, 0),
(8, 'ant-design:usergroup-add-outlined', '', 'role-list', '/permission/role-list', '', 'RoleList', 'permission:role', '', '', 0.00, 1, 1, 1, 0, 0, 115, 2, 2, 2, '0,2', 4, '', @init_time, @init_time, 0),
(9, 'tdesign:tree-square-dot', '', 'department-list', '/permission/department-list', '', 'DepartmentList', 'permission:department', '', '', 0.00, 1, 1, 1, 0, 0, 115, 2, 2, 2, '0,2', 6, '', @init_time, @init_time, 0),
(10, 'ant-design:edit-filled', 'adminUser:update', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 7, 3, '0,2,7', 0, '', @init_time, @init_time, 0),
(11, 'ant-design:plus-outlined', 'adminUser:add', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 7, 3, '0,2,7', 0, '', @init_time, @init_time, 0),
(12, 'ant-design:user-switch-outlined', 'adminUser:bindRole', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 7, 3, '0,2,7', 0, '', @init_time, @init_time, 0),
(13, 'ant-design:delete-outlined', 'adminUser:delete', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 7, 3, '0,2,7', 0, '', @init_time, @init_time, 0),
(14, 'ant-design:plus-outlined', 'menu:add', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 4, 3, '0,2,4', 0, '', @init_time, @init_time, 0),
(15, 'ant-design:plus-circle-outlined', 'menu:addChild', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 4, 3, '0,2,4', 0, '', @init_time, @init_time, 0),
(16, 'ant-design:edit-filled', 'menu:update', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 4, 3, '0,2,4', 0, '', @init_time, @init_time, 0),
(17, 'ant-design:delete-outlined', 'menu:delete', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 4, 3, '0,2,4', 0, '', @init_time, @init_time, 0),
(27, 'ep:refresh', 'menu:refreshPermissionCache', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 90, 3, 4, 3, '0,2,4', 0, '', @init_time, @init_time, 0),
(18, 'ant-design:plus-outlined', 'role:add', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 8, 3, '0,2,8', 0, '', @init_time, @init_time, 0),
(19, 'ant-design:edit-filled', 'role:update', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 8, 3, '0,2,8', 0, '', @init_time, @init_time, 0),
(20, 'ant-design:delete-outlined', 'role:delete', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 8, 3, '0,2,8', 0, '', @init_time, @init_time, 0),
(21, 'ant-design:plus-outlined', 'department:add', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 9, 3, '0,2,9', 0, '', @init_time, @init_time, 0),
(22, 'ant-design:plus-circle-outlined', 'department:addChild', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 9, 3, '0,2,9', 0, '', @init_time, @init_time, 0),
(23, 'ant-design:edit-filled', 'department:update', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 9, 3, '0,2,9', 0, '', @init_time, @init_time, 0),
(24, 'ant-design:user-switch-outlined', 'department:bindRole', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 9, 3, '0,2,9', 0, '', @init_time, @init_time, 0),
(25, 'ant-design:delete-outlined', 'department:delete', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 9, 3, '0,2,9', 0, '', @init_time, @init_time, 0),
(26, 'ant-design:edit-filled', 'api:update', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 3, 3, '0,2,3', 0, '', @init_time, @init_time, 0),
(29, 'ep:tickets', '', 'log', '/log', 'RequestLog', 'Log', '', '', '', 0.00, 1, 1, 1, 0, 0, 98, 1, 0, 1, '0', 3, '', @init_time, @init_time, 0),
(30, 'ep:document', '', 'request-log', '/log/request-log', '', 'RequestLog', 'log:request', '', '', 0.00, 1, 1, 1, 0, 0, 100, 2, 29, 2, '0,29', 3, '', @init_time, @init_time, 0),
(31, 'ep:document', '', 'admin-login-log', '/log/admin-login-log', '', 'AdminLoginLog', 'log:adminLogin', '', '', 0.00, 1, 1, 1, 0, 0, 100, 2, 29, 2, '0,29', 2, '', @init_time, @init_time, 0),
(32, 'ep:document', 'adminLoginLog:detail', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 31, 3, '0,29,31', 0, '', @init_time, @init_time, 0),
(33, 'ep:document', 'requestLog:detail', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 30, 3, '0,29,30', 0, '', @init_time, @init_time, 0),
(34, 'ant-design:search-outlined', 'adminUser:list', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 7, 3, '0,2,7', 0, '', @init_time, @init_time, 0),
(35, 'ant-design:search-outlined', 'department:list', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 9, 3, '0,2,9', 0, '', @init_time, @init_time, 0),
(36, 'ant-design:search-outlined', 'role:list', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 8, 3, '0,2,8', 0, '', @init_time, @init_time, 0),
(37, 'ant-design:search-outlined', 'menu:list', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 4, 3, '0,2,4', 0, '', @init_time, @init_time, 0),
(38, 'ant-design:search-outlined', 'api:list', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 3, 3, '0,2,3', 0, '', @init_time, @init_time, 0),
(39, 'ant-design:search-outlined', 'adminLoginLog:list', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 31, 3, '0,29,31', 0, '', @init_time, @init_time, 0),
(40, 'ant-design:search-outlined', 'requestLog:list', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 30, 3, '0,29,30', 0, '', @init_time, @init_time, 0),
(42, 'ep:setting', '', 'system', '/system', 'SysConfig', 'System', '', '', '', 0.00, 1, 1, 1, 0, 0, 96, 1, 0, 1, '0', 6, '', @init_time, @init_time, 0),
(43, 'ep:operation', '', 'config', '/system/config', '', 'SysConfig', 'system:config', '', '', 0.00, 1, 1, 1, 0, 0, 100, 2, 42, 2, '0,42', 13, '', @init_time, @init_time, 0),
(44, 'ep:collection-tag', '', 'dict', '/system/dict', '', 'SysDict', 'system:dict', '', '', 0.00, 1, 1, 1, 0, 0, 90, 2, 42, 2, '0,42', 4, '', @init_time, @init_time, 0),
(45, 'ant-design:search-outlined', 'sysConfig:list', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 43, 3, '0,42,43', 0, '', @init_time, @init_time, 0),
(46, 'ant-design:plus-outlined', 'sysConfig:add', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 90, 3, 43, 3, '0,42,43', 0, '', @init_time, @init_time, 0),
(47, 'ant-design:edit-filled', 'sysConfig:update', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 80, 3, 43, 3, '0,42,43', 0, '', @init_time, @init_time, 0),
(48, 'ant-design:delete-outlined', 'sysConfig:delete', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 70, 3, 43, 3, '0,42,43', 0, '', @init_time, @init_time, 0),
(49, 'ep:refresh', 'sysConfig:refresh', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 60, 3, 43, 3, '0,42,43', 0, '', @init_time, @init_time, 0),
(50, 'ant-design:search-outlined', 'sysDict:list', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 44, 3, '0,42,44', 0, '', @init_time, @init_time, 0),
(51, 'ant-design:plus-outlined', 'sysDict:add', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 90, 3, 44, 3, '0,42,44', 0, '', @init_time, @init_time, 0),
(52, 'ant-design:edit-filled', 'sysDict:update', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 80, 3, 44, 3, '0,42,44', 0, '', @init_time, @init_time, 0),
(53, 'ant-design:delete-outlined', 'sysDict:delete', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 70, 3, 44, 3, '0,42,44', 0, '', @init_time, @init_time, 0),
(54, 'ri:task-line', '', 'task', '/task', 'TaskCenter', 'Task', '', '', '', 0.00, 1, 1, 1, 0, 0, 97, 1, 0, 1, '0', 2, '', @init_time, @init_time, 0),
(55, 'ri:task-line', '', 'center', '/task/center', '', 'TaskCenter', 'system:task', '', '', 0.00, 1, 1, 1, 0, 0, 100, 2, 54, 2, '0,54', 6, '', @init_time, @init_time, 0),
(56, 'ant-design:search-outlined', 'task:list', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 55, 3, '0,54,55', 0, '', @init_time, @init_time, 0),
(57, 'ep:video-play', 'task:trigger', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 90, 3, 55, 3, '0,54,55', 0, '', @init_time, @init_time, 0),
(58, 'ep:refresh-right', 'task:retry', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 80, 3, 55, 3, '0,54,55', 0, '', @init_time, @init_time, 0),
(59, 'ep:circle-close', 'task:cancel', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 70, 3, 55, 3, '0,54,55', 0, '', @init_time, @init_time, 0),
(60, 'ep:view', 'task:detail', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 60, 3, 55, 3, '0,54,55', 0, '', @init_time, @init_time, 0),
(61, 'ant-design:search-outlined', 'requestLog:export', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 80, 3, 30, 3, '0,29,30', 0, '', @init_time, @init_time, 0),
(62, 'ep:setting', 'requestLog:maskConfig', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 70, 3, 43, 3, '0,42,43', 0, '', @init_time, @init_time, 0),
(63, 'ep:folder-opened', '', 'file', '/system/file', '', 'FileResource', 'system:file', '', '', 0.00, 1, 1, 1, 0, 0, 80, 2, 42, 2, '0,42', 6, '', @init_time, @init_time, 0),
(64, 'ant-design:search-outlined', 'file:list', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 63, 3, '0,42,63', 0, '', @init_time, @init_time, 0),
(65, 'ant-design:delete-outlined', 'file:delete', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 90, 3, 63, 3, '0,42,63', 0, '', @init_time, @init_time, 0),
(66, 'ep:monitor', '', 'session', '/log/session', '', 'OnlineSession', 'log:session', '', '', 0.00, 1, 1, 1, 0, 0, 90, 2, 29, 2, '0,29', 2, '', @init_time, @init_time, 0),
(67, 'ant-design:search-outlined', 'session:list', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 66, 3, '0,29,66', 0, '', @init_time, @init_time, 0),
(68, 'ep:circle-close', 'session:revoke', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 90, 3, 66, 3, '0,29,66', 0, '', @init_time, @init_time, 0),
(70, 'ant-design:search-outlined', 'storage:config', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 43, 3, '0,42,43', 0, '', @init_time, @init_time, 0),
(71, 'ant-design:edit-filled', 'storage:update', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 90, 3, 43, 3, '0,42,43', 0, '', @init_time, @init_time, 0),
(72, 'ep:connection', 'storage:test', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 80, 3, 43, 3, '0,42,43', 0, '', @init_time, @init_time, 0),
(77, 'ant-design:eye-outlined', 'storage:secret', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 70, 3, 43, 3, '0,42,43', 0, '', @init_time, @init_time, 0),
(73, 'ep:refresh-left', 'file:restore', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 80, 3, 63, 3, '0,42,63', 0, '', @init_time, @init_time, 0),
(74, 'ant-design:delete-filled', 'file:destroy', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 70, 3, 63, 3, '0,42,63', 0, '', @init_time, @init_time, 0),
(75, 'ant-design:edit-filled', 'file:update', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 85, 3, 63, 3, '0,42,63', 0, '', @init_time, @init_time, 0),
(76, 'ant-design:plus-outlined', 'file:create', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 95, 3, 63, 3, '0,42,63', 0, '', @init_time, @init_time, 0),
(78, 'ep:data-line', 'dashboard:overview', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 1, 2, '0,1', 0, '全局运营概览 / Global operational overview', @init_time, @init_time, 0),
(79, 'ep:trend-charts', 'dashboard:statistics', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 90, 3, 1, 2, '0,1', 0, '全局趋势与运行统计 / Global trends and operational statistics', @init_time, @init_time, 0),
(80, 'ep:monitor', 'dashboard:monitor', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 80, 3, 1, 2, '0,1', 0, '服务器运行状态监控 / Server health monitoring', @init_time, @init_time, 0),
(81, 'ep:message', '', 'notification-manage', '/system/notification-manage', '', 'NotificationManage', 'system:notificationManage', '', '', 0.00, 1, 1, 1, 0, 0, 55, 2, 42, 2, '0,42', 1, '', @init_time, @init_time, 0),
(82, 'ep:promotion', 'notification:send', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 81, 3, '0,42,81', 0, '', @init_time, @init_time, 0),
(83, 'ep:goods', '', 'business', '/business', 'Product', 'Business', '', '', '', 0.00, 1, 1, 1, 0, 0, 95, 1, 0, 1, '0', 1, '产品示例业务分组', @init_time, @init_time, 0),
(84, 'ep:box', '', 'product', '/business/product', '', 'Product', 'product:index', '', '', 0.00, 1, 1, 1, 0, 0, 100, 2, 83, 2, '0,83', 4, '产品数据权限示例菜单', @init_time, @init_time, 0),
(85, 'ant-design:search-outlined', 'product:list', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 100, 3, 84, 3, '0,83,84', 0, '', @init_time, @init_time, 0),
(86, 'ant-design:plus-outlined', 'product:create', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 90, 3, 84, 3, '0,83,84', 0, '', @init_time, @init_time, 0),
(87, 'ant-design:edit-filled', 'product:update', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 80, 3, 84, 3, '0,83,84', 0, '', @init_time, @init_time, 0),
(88, 'ant-design:delete-outlined', 'product:delete', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 70, 3, 84, 3, '0,83,84', 0, '', @init_time, @init_time, 0),
(90, 'ep:message', 'sms:config', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 55, 3, 43, 3, '0,42,43', 0, '', @init_time, @init_time, 0),
(91, 'ant-design:edit-filled', 'sms:update', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 54, 3, 43, 3, '0,42,43', 0, '', @init_time, @init_time, 0),
(92, 'ep:promotion', 'sms:test', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 53, 3, 43, 3, '0,42,43', 0, '', @init_time, @init_time, 0),
(93, 'ant-design:setting-outlined', 'task:update', '', '', '', '', '', '', '', 0.00, 1, 1, 1, 0, 0, 50, 3, 55, 3, '0,54,55', 0, '', @init_time, @init_time, 0),
(94, 'ep:data-analysis', 'task:stats', 'stats', '/task/stats', '', 'TaskStats', 'system:taskStats', '', '', 0.00, 1, 1, 1, 0, 0, 90, 2, 54, 2, '0,54', 0, '任务执行全量统计', @init_time, @init_time, 0),
(95, 'ep:briefcase', 'position', 'position-list', '/permission/position-list', '', 'PositionList', 'permission:position', '', '', 0.0, 1, 1, 1, 0, 0, 110, 2, 2, 2, '0,2', 5, '', @init_time, @init_time, 0),
(96, 'ep:search', 'position:list', '', '', '', '', '', '', '', 0.0, 1, 1, 1, 0, 0, 100, 3, 95, 3, '0,2,95', 0, '', @init_time, @init_time, 0),
(97, 'ep:plus', 'position:add', '', '', '', '', '', '', '', 0.0, 1, 1, 1, 0, 0, 90, 3, 95, 3, '0,2,95', 0, '', @init_time, @init_time, 0),
(98, 'ep:edit', 'position:edit', '', '', '', '', '', '', '', 0.0, 1, 1, 1, 0, 0, 80, 3, 95, 3, '0,2,95', 0, '', @init_time, @init_time, 0),
(99, 'ep:user', 'position:bindRole', '', '', '', '', '', '', '', 0.0, 1, 1, 1, 0, 0, 70, 3, 95, 3, '0,2,95', 0, '', @init_time, @init_time, 0),
(100, 'ep:delete', 'position:delete', '', '', '', '', '', '', '', 0.0, 1, 1, 1, 0, 0, 60, 3, 95, 3, '0,2,95', 0, '', @init_time, @init_time, 0),
(101, 'ep:briefcase', 'adminUser:bindPosition', '', '', '', '', '', '', '', 0.0, 1, 1, 1, 0, 0, 95, 3, 7, 3, '0,2,7', 0, '', @init_time, @init_time, 0),
(103, 'ep:reading', 'content', 'content', '/content', '', 'Content', '', '', '', 0.0, 1, 1, 0, 0, 0, 94, 1, 0, 1, '0', 4, '', @init_time, @init_time, 0),
(104, 'ep:document', 'article', 'articles', '/content/articles', '', 'ArticleManagement', 'content:article', '', '', 0.0, 1, 1, 1, 0, 0, 100, 2, 103, 2, '0,103', 10, '', @init_time, @init_time, 0),
(105, 'ep:reading', 'articleCenter', 'reader', '/content/reader', '', 'ArticleReader', 'content:reader', '', '', 0.0, 1, 1, 0, 0, 0, 90, 2, 103, 2, '0,103', 0, '', @init_time, @init_time, 0),
(106, 'ep:search', 'article:list', '', '', '', '', '', '', '', 0.0, 1, 1, 1, 0, 0, 100, 3, 104, 3, '0,103,104', 0, '', @init_time, @init_time, 0),
(107, 'ep:plus', 'article:create', '', '', '', '', '', '', '', 0.0, 1, 1, 1, 0, 0, 90, 3, 104, 3, '0,103,104', 0, '', @init_time, @init_time, 0),
(108, 'ep:edit', 'article:update', '', '', '', '', '', '', '', 0.0, 1, 1, 1, 0, 0, 80, 3, 104, 3, '0,103,104', 0, '', @init_time, @init_time, 0),
(109, 'ep:upload', 'article:submit', '', '', '', '', '', '', '', 0.0, 1, 1, 1, 0, 0, 70, 3, 104, 3, '0,103,104', 0, '', @init_time, @init_time, 0),
(110, 'ep:check', 'article:approve', '', '', '', '', '', '', '', 0.0, 1, 1, 1, 0, 0, 60, 3, 104, 3, '0,103,104', 0, '', @init_time, @init_time, 0),
(111, 'ep:back', 'article:reject', '', '', '', '', '', '', '', 0.0, 1, 1, 1, 0, 0, 50, 3, 104, 3, '0,103,104', 0, '', @init_time, @init_time, 0),
(112, 'ep:promotion', 'article:publish', '', '', '', '', '', '', '', 0.0, 1, 1, 1, 0, 0, 40, 3, 104, 3, '0,103,104', 0, '', @init_time, @init_time, 0),
(113, 'ep:promotion', 'article:publishPublic', '', '', '', '', '', '', '', 0.0, 1, 1, 1, 0, 0, 35, 3, 104, 3, '0,103,104', 0, '', @init_time, @init_time, 0),
(114, 'ep:download', 'article:unpublish', '', '', '', '', '', '', '', 0.0, 1, 1, 1, 0, 0, 30, 3, 104, 3, '0,103,104', 0, '', @init_time, @init_time, 0),
(115, 'ep:collection-tag', 'tag', 'tags', '/system/tags', '', 'TagManagement', 'system:tag', '', '', 0, 1, 1, 1, 0, 0, 85, 2, 42, 2, '0,42', 4, '公共标签管理', @init_time, @init_time, 0),
(116, 'ep:search', 'tag:list', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 100, 3, 115, 3, '0,42,115', 0, '', @init_time, @init_time, 0),
(117, 'ep:plus', 'tag:create', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 90, 3, 115, 3, '0,42,115', 0, '', @init_time, @init_time, 0),
(118, 'ep:edit', 'tag:update', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 80, 3, 115, 3, '0,42,115', 0, '', @init_time, @init_time, 0),
(119, 'ep:delete', 'tag:delete', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 70, 3, 115, 3, '0,42,115', 0, '', @init_time, @init_time, 0),
(120, 'ep:folder', 'articleCategory', 'categories', '/content/categories', '', 'ArticleCategories', 'content:category', '', '', 0, 1, 1, 1, 0, 0, 85, 2, 103, 2, '0,103', 4, '文章类目管理', @init_time, @init_time, 0),
(121, 'ep:search', 'articleCategory:list', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 100, 3, 120, 3, '0,103,120', 0, '', @init_time, @init_time, 0),
(122, 'ep:plus', 'articleCategory:create', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 90, 3, 120, 3, '0,103,120', 0, '', @init_time, @init_time, 0),
(123, 'ep:edit', 'articleCategory:update', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 80, 3, 120, 3, '0,103,120', 0, '', @init_time, @init_time, 0),
(124, 'ep:delete', 'articleCategory:delete', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 70, 3, 120, 3, '0,103,120', 0, '', @init_time, @init_time, 0),
(125, 'ep:tickets', 'work', 'work', '/work', '', 'Work', '', '', '', 0, 1, 1, 0, 0, 0, 93, 1, 0, 1, '0', 2, '', @init_time, @init_time, 0),
(126, 'ep:document', 'workOrder', 'orders', '/work/orders', '', 'WorkOrders', 'work:orders', '', '', 0, 1, 1, 1, 0, 0, 100, 2, 125, 2, '0,125', 8, '', @init_time, @init_time, 0),
(127, 'ep:search', 'workOrder:list', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 118, 3, 126, 3, '0,125,126', 0, '', @init_time, @init_time, 0),
(128, 'ep:office-building', 'workOrder:department', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 117, 3, 126, 3, '0,125,126', 0, '', @init_time, @init_time, 0),
(129, 'ep:plus', 'workOrder:submit', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 116, 3, 126, 3, '0,125,126', 0, '', @init_time, @init_time, 0),
(130, 'ep:handbag', 'workOrder:claim', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 115, 3, 126, 3, '0,125,126', 0, '', @init_time, @init_time, 0),
(131, 'ep:user', 'workOrder:assign', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 114, 3, 126, 3, '0,125,126', 0, '', @init_time, @init_time, 0),
(132, 'ep:check', 'workOrder:approve', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 113, 3, 126, 3, '0,125,126', 0, '', @init_time, @init_time, 0),
(133, 'ep:close', 'workOrder:reject', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 112, 3, 126, 3, '0,125,126', 0, '', @init_time, @init_time, 0),
(134, 'ep:back', 'workOrder:return', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 111, 3, 126, 3, '0,125,126', 0, '', @init_time, @init_time, 0),
(135, 'ep:connection', 'workFlow', 'flows', '/work/flows', '', 'WorkFlows', 'work:flows', '', '', 0, 1, 1, 1, 0, 0, 90, 2, 125, 2, '0,125', 5, '', @init_time, @init_time, 0),
(136, 'ep:search', 'workFlow:list', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 109, 3, 135, 3, '0,125,135', 0, '', @init_time, @init_time, 0),
(137, 'ep:edit', 'workFlow:save', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 108, 3, 135, 3, '0,125,135', 0, '', @init_time, @init_time, 0),
(138, 'ep:promotion', 'workFlow:publish', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 107, 3, 135, 3, '0,125,135', 0, '', @init_time, @init_time, 0),
(139, 'ep:switch-button', 'workFlow:disable', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 106, 3, 135, 3, '0,125,135', 0, '', @init_time, @init_time, 0),
(140, 'ep:collection-tag', 'articleTag', 'tags', '/content/tags', '', 'ArticleTags', 'content:articleTags', '', '', 0, 1, 1, 1, 0, 0, 80, 2, 103, 2, '0,103', 4, '文章标签管理', @init_time, @init_time, 0),
(141, 'ep:search', 'articleTag:list', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 100, 3, 140, 3, '0,103,140', 0, '', @init_time, @init_time, 0),
(142, 'ep:plus', 'articleTag:create', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 90, 3, 140, 3, '0,103,140', 0, '', @init_time, @init_time, 0),
(143, 'ep:edit', 'articleTag:update', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 80, 3, 140, 3, '0,103,140', 0, '', @init_time, @init_time, 0),
(144, 'ep:delete', 'articleTag:delete', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 70, 3, 140, 3, '0,103,140', 0, '', @init_time, @init_time, 0),
(145, 'ep:cpu', 'aiProvider', 'ai-providers', '/system/ai-providers', '', 'AIProvider', 'system:aiProvider', '', '', 0, 1, 1, 1, 0, 0, 95, 2, 42, 2, '0,42', 5, 'AI 供应商管理', @init_time, @init_time, 0),
(146, 'ep:search', 'aiProvider:list', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 100, 3, 145, 3, '0,42,145', 0, '', @init_time, @init_time, 0),
(147, 'ep:plus', 'aiProvider:create', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 90, 3, 145, 3, '0,42,145', 0, '', @init_time, @init_time, 0),
(148, 'ep:edit', 'aiProvider:update', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 80, 3, 145, 3, '0,42,145', 0, '', @init_time, @init_time, 0),
(149, 'ep:delete', 'aiProvider:delete', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 70, 3, 145, 3, '0,42,145', 0, '', @init_time, @init_time, 0),
(150, 'ep:star', 'aiProvider:setDefault', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 60, 3, 145, 3, '0,42,145', 0, '', @init_time, @init_time, 0),
(151, 'ep:magic-stick', 'article:aiAssist', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 25, 3, 104, 3, '0,103,104', 0, '', @init_time, @init_time, 0),
(152, 'ep:delete', 'workFlow:delete', '', '', '', '', '', '', '', 0, 1, 1, 1, 0, 0, 105, 3, 135, 3, '0,125,135', 0, '', @init_time, @init_time, 0);

INSERT INTO `menu_i18n` (`menu_id`, `locale`, `title`, `created_at`, `updated_at`)
SELECT `id`,
       'zh-CN',
       CASE `id`
           WHEN 1 THEN '首页'
           WHEN 2 THEN '权限管理'
           WHEN 3 THEN '接口'
           WHEN 4 THEN '菜单'
           WHEN 5 THEN '关于'
           WHEN 7 THEN '管理员'
           WHEN 8 THEN '角色'
           WHEN 9 THEN '部门'
           WHEN 10 THEN '编辑'
           WHEN 11 THEN '新增管理员'
           WHEN 12 THEN '绑定角色'
           WHEN 13 THEN '删除'
           WHEN 14 THEN '新增菜单'
           WHEN 15 THEN '新增下级'
           WHEN 16 THEN '编辑'
           WHEN 17 THEN '删除'
           WHEN 27 THEN '刷新权限缓存'
           WHEN 18 THEN '新增角色'
           WHEN 19 THEN '编辑'
           WHEN 20 THEN '删除'
           WHEN 21 THEN '新增部门'
           WHEN 22 THEN '新增'
           WHEN 23 THEN '编辑'
           WHEN 24 THEN '绑定角色'
           WHEN 25 THEN '删除'
           WHEN 26 THEN '编辑'
           WHEN 29 THEN '日志管理'
           WHEN 30 THEN '请求日志'
           WHEN 31 THEN '管理员登录日志'
           WHEN 32 THEN '详情'
           WHEN 33 THEN '详情'
           WHEN 34 THEN '列表'
           WHEN 35 THEN '列表'
           WHEN 36 THEN '列表'
           WHEN 37 THEN '列表'
           WHEN 38 THEN '列表'
           WHEN 39 THEN '列表'
           WHEN 40 THEN '列表'
           WHEN 42 THEN '系统管理'
           WHEN 43 THEN '系统参数'
           WHEN 44 THEN '字典管理'
           WHEN 45 THEN '列表'
           WHEN 46 THEN '新增'
           WHEN 47 THEN '编辑'
           WHEN 48 THEN '删除'
           WHEN 49 THEN '刷新缓存'
           WHEN 50 THEN '列表'
           WHEN 51 THEN '新增'
           WHEN 52 THEN '编辑'
           WHEN 53 THEN '删除'
           WHEN 54 THEN '任务中心'
           WHEN 55 THEN '任务运维'
           WHEN 56 THEN '列表'
           WHEN 57 THEN '触发任务'
           WHEN 58 THEN '重试任务'
           WHEN 59 THEN '取消任务'
           WHEN 60 THEN '详情'
           WHEN 61 THEN '导出'
           WHEN 62 THEN '脱敏配置'
           WHEN 63 THEN '文件资源'
           WHEN 64 THEN '列表'
           WHEN 65 THEN '删除'
           WHEN 66 THEN '在线会话'
           WHEN 67 THEN '列表'
           WHEN 68 THEN '撤销'
           WHEN 70 THEN '配置'
           WHEN 71 THEN '更新'
           WHEN 72 THEN '测试'
           WHEN 77 THEN '查看密钥'
           WHEN 73 THEN '恢复'
           WHEN 74 THEN '硬删除'
           WHEN 75 THEN '编辑'
           WHEN 76 THEN '新增'
           WHEN 78 THEN '全局概览'
           WHEN 79 THEN '全局统计'
           WHEN 80 THEN '全局服务器监控'
           WHEN 81 THEN '通知管理'
           WHEN 82 THEN '发送通知'
           WHEN 83 THEN '业务管理'
           WHEN 84 THEN '产品示例'
           WHEN 85 THEN '列表'
           WHEN 86 THEN '新增'
           WHEN 87 THEN '编辑'
           WHEN 88 THEN '删除'
           WHEN 90 THEN '短信配置'
           WHEN 91 THEN '更新短信配置'
           WHEN 92 THEN '测试短信发送'
           WHEN 93 THEN '任务配置'
           WHEN 94 THEN '任务统计'
           WHEN 95 THEN '岗位管理'
           WHEN 96 THEN '查看岗位'
           WHEN 97 THEN '新增岗位'
           WHEN 98 THEN '编辑岗位'
           WHEN 99 THEN '绑定角色'
           WHEN 100 THEN '删除岗位'
           WHEN 101 THEN '分配岗位'
           WHEN 103 THEN '内容管理'
           WHEN 104 THEN '文章管理'
           WHEN 105 THEN '文章中心'
           WHEN 106 THEN '查看文章'
           WHEN 107 THEN '新建文章'
           WHEN 108 THEN '编辑文章'
           WHEN 109 THEN '提交审核'
           WHEN 110 THEN '审核通过'
           WHEN 111 THEN '退回修改'
           WHEN 112 THEN '部门发布'
           WHEN 113 THEN '公开发布'
           WHEN 114 THEN '下架文章'
           WHEN 115 THEN '公共标签'
           WHEN 116 THEN '查看公共标签'
           WHEN 117 THEN '新增公共标签'
           WHEN 118 THEN '编辑公共标签'
           WHEN 119 THEN '删除公共标签'
           WHEN 120 THEN '文章类目'
           WHEN 121 THEN '查看文章类目'
           WHEN 122 THEN '新增文章类目'
           WHEN 123 THEN '编辑文章类目'
           WHEN 124 THEN '删除文章类目'
           WHEN 125 THEN '工单管理'
           WHEN 126 THEN '工单中心'
           WHEN 127 THEN '查看工单'
           WHEN 128 THEN '查看部门队列'
           WHEN 129 THEN '提交申请'
           WHEN 130 THEN '认领工单'
           WHEN 131 THEN '指派或转派'
           WHEN 132 THEN '通过或完成'
           WHEN 133 THEN '驳回申请'
           WHEN 134 THEN '退回补充'
           WHEN 135 THEN '流程管理'
           WHEN 136 THEN '查看流程'
           WHEN 137 THEN '创建或编辑草稿'
           WHEN 138 THEN '发布并启用流程'
           WHEN 139 THEN '停用流程'
           WHEN 140 THEN '文章标签'
           WHEN 141 THEN '查看文章标签'
           WHEN 142 THEN '新增文章标签'
           WHEN 143 THEN '编辑文章标签'
           WHEN 144 THEN '删除文章标签'
           WHEN 145 THEN 'AI 供应商'
           WHEN 146 THEN '查看 AI 供应商'
           WHEN 147 THEN '新增 AI 供应商'
           WHEN 148 THEN '编辑 AI 供应商'
           WHEN 149 THEN '删除 AI 供应商'
           WHEN 150 THEN '设置默认 AI 供应商'
           WHEN 151 THEN 'AI 辅助写作'
           WHEN 152 THEN '删除流程'
           ELSE ''
           END,
       `created_at`,
       `updated_at`
FROM `menu`
WHERE `id` BETWEEN 1 AND 152 AND `id` NOT IN (6, 28, 41, 69, 89, 102) AND `deleted_at` = 0;

INSERT INTO `menu_i18n` (`menu_id`, `locale`, `title`, `created_at`, `updated_at`)
SELECT `id`,
       'en-US',
       CASE `id`
           WHEN 1 THEN 'Home'
           WHEN 2 THEN 'Permission'
           WHEN 3 THEN 'API'
           WHEN 4 THEN 'Menu'
           WHEN 5 THEN 'About'
           WHEN 7 THEN 'Administrators'
           WHEN 8 THEN 'Roles'
           WHEN 9 THEN 'Departments'
           WHEN 10 THEN 'Edit'
           WHEN 11 THEN 'Add Administrator'
           WHEN 12 THEN 'Bind Roles'
           WHEN 13 THEN 'Delete'
           WHEN 14 THEN 'Add Menu'
           WHEN 15 THEN 'Add Child'
           WHEN 16 THEN 'Edit'
           WHEN 17 THEN 'Delete'
           WHEN 27 THEN 'Refresh Permission Cache'
           WHEN 18 THEN 'Add Role'
           WHEN 19 THEN 'Edit'
           WHEN 20 THEN 'Delete'
           WHEN 21 THEN 'Add Department'
           WHEN 22 THEN 'Add'
           WHEN 23 THEN 'Edit'
           WHEN 24 THEN 'Bind Roles'
           WHEN 25 THEN 'Delete'
           WHEN 26 THEN 'Edit'
           WHEN 29 THEN 'Log Management'
           WHEN 30 THEN 'Request Logs'
           WHEN 31 THEN 'Admin Login Logs'
           WHEN 32 THEN 'Detail'
           WHEN 33 THEN 'Detail'
           WHEN 34 THEN 'List'
           WHEN 35 THEN 'List'
           WHEN 36 THEN 'List'
           WHEN 37 THEN 'List'
           WHEN 38 THEN 'List'
           WHEN 39 THEN 'List'
           WHEN 40 THEN 'List'
           WHEN 42 THEN 'System'
           WHEN 43 THEN 'System Config'
           WHEN 44 THEN 'Dictionary'
           WHEN 45 THEN 'List'
           WHEN 46 THEN 'Add'
           WHEN 47 THEN 'Edit'
           WHEN 48 THEN 'Delete'
           WHEN 49 THEN 'Refresh Cache'
           WHEN 50 THEN 'List'
           WHEN 51 THEN 'Add'
           WHEN 52 THEN 'Edit'
           WHEN 53 THEN 'Delete'
           WHEN 54 THEN 'Task Center'
           WHEN 55 THEN 'Task Operations'
           WHEN 56 THEN 'List'
           WHEN 57 THEN 'Trigger Task'
           WHEN 58 THEN 'Retry Task'
           WHEN 59 THEN 'Cancel Task'
           WHEN 60 THEN 'Detail'
           WHEN 61 THEN 'Export'
           WHEN 62 THEN 'Mask Config'
           WHEN 63 THEN 'File Resources'
           WHEN 64 THEN 'List'
           WHEN 65 THEN 'Delete'
           WHEN 66 THEN 'Online Sessions'
           WHEN 67 THEN 'List'
           WHEN 68 THEN 'Revoke'
           WHEN 70 THEN 'Config'
           WHEN 71 THEN 'Update'
           WHEN 72 THEN 'Test'
           WHEN 77 THEN 'View Secret'
           WHEN 73 THEN 'Restore'
           WHEN 74 THEN 'Destroy'
           WHEN 75 THEN 'Edit'
           WHEN 76 THEN 'Create'
           WHEN 78 THEN 'Global Overview'
           WHEN 79 THEN 'Global Statistics'
           WHEN 80 THEN 'Global Server Monitor'
           WHEN 81 THEN 'Notification Management'
           WHEN 82 THEN 'Send Notification'
           WHEN 83 THEN 'Business'
           WHEN 84 THEN 'Reference Products'
           WHEN 85 THEN 'List'
           WHEN 86 THEN 'Create'
           WHEN 87 THEN 'Edit'
           WHEN 88 THEN 'Delete'
           WHEN 90 THEN 'SMS Config'
           WHEN 91 THEN 'Update SMS Config'
           WHEN 92 THEN 'Test SMS Sending'
           WHEN 93 THEN 'Task Config'
           WHEN 94 THEN 'Task Stats'
           WHEN 95 THEN 'Positions'
           WHEN 96 THEN 'View positions'
           WHEN 97 THEN 'Create position'
           WHEN 98 THEN 'Edit position'
           WHEN 99 THEN 'Assign roles'
           WHEN 100 THEN 'Delete position'
           WHEN 101 THEN 'Assign positions'
           WHEN 103 THEN 'Content'
           WHEN 104 THEN 'Manage articles'
           WHEN 105 THEN 'Article center'
           WHEN 106 THEN 'View articles'
           WHEN 107 THEN 'Create article'
           WHEN 108 THEN 'Edit article'
           WHEN 109 THEN 'Submit for review'
           WHEN 110 THEN 'Approve article'
           WHEN 111 THEN 'Return for revision'
           WHEN 112 THEN 'Publish to departments'
           WHEN 113 THEN 'Publish publicly'
           WHEN 114 THEN 'Unpublish article'
           WHEN 115 THEN 'Tags'
           WHEN 116 THEN 'View tags'
           WHEN 117 THEN 'Create tags'
           WHEN 118 THEN 'Edit tags'
           WHEN 119 THEN 'Delete tags'
           WHEN 120 THEN 'Article categories'
           WHEN 121 THEN 'View categories'
           WHEN 122 THEN 'Create categories'
           WHEN 123 THEN 'Edit categories'
           WHEN 124 THEN 'Delete categories'
           WHEN 125 THEN 'Work management'
           WHEN 126 THEN 'Work orders'
           WHEN 127 THEN 'View work orders'
           WHEN 128 THEN 'View department queue'
           WHEN 129 THEN 'Submit request'
           WHEN 130 THEN 'Claim work order'
           WHEN 131 THEN 'Assign or transfer'
           WHEN 132 THEN 'Approve or complete'
           WHEN 133 THEN 'Reject request'
           WHEN 134 THEN 'Return for changes'
           WHEN 135 THEN 'Approval workflows'
           WHEN 136 THEN 'View workflows'
           WHEN 137 THEN 'Create or edit draft'
           WHEN 138 THEN 'Publish and enable'
           WHEN 139 THEN 'Disable workflow'
           WHEN 140 THEN 'Article tags'
           WHEN 141 THEN 'View article tags'
           WHEN 142 THEN 'Create article tags'
           WHEN 143 THEN 'Edit article tags'
           WHEN 144 THEN 'Delete article tags'
           WHEN 145 THEN 'AI providers'
           WHEN 146 THEN 'View AI providers'
           WHEN 147 THEN 'Create AI providers'
           WHEN 148 THEN 'Edit AI providers'
           WHEN 149 THEN 'Delete AI providers'
           WHEN 150 THEN 'Set default AI provider'
           WHEN 151 THEN 'AI writing assistance'
           WHEN 152 THEN 'Delete workflow'
           ELSE ''
           END,
       `created_at`,
       `updated_at`
FROM `menu`
WHERE `id` BETWEEN 1 AND 152 AND `id` NOT IN (6, 28, 41, 69, 89, 102) AND `deleted_at` = 0;

INSERT INTO `sys_config` (`config_key`, `config_value`, `value_type`, `group_code`, `is_system`,
                          `is_sensitive`, `is_visible`, `manage_tab`, `status`, `sort`, `remark`, `created_at`, `updated_at`, `deleted_at`)
VALUES ('auth.login_lock_enabled', 'true', 3, 'auth', 1, 0, 1, '', 1, 89, '是否开启登录失败锁定', @init_time, @init_time, 0),
       ('auth.login_max_failures', '5', 2, 'auth', 1, 0, 1, '', 1, 88, '登录连续失败阈值', @init_time, @init_time, 0),
       ('auth.login_lock_minutes', '15', 2, 'auth', 1, 0, 1, '', 1, 87, '登录锁定时长（分钟）', @init_time, @init_time, 0),
       ('task.cron_demo_enabled', 'false', 3, 'task', 1, 0, 1, '', 1, 80, '是否启用演示定时任务，默认关闭', @init_time, @init_time, 0),
       ('todo.reminder_enabled', 'true', 3, 'todo', 1, 0, 1, '', 1, 79, '是否启用待办临期与逾期提醒', @init_time, @init_time, 0),
       ('todo.reminder_sms_enabled', 'false', 3, 'todo', 1, 0, 1, '', 1, 76, '是否启用待办提醒短信渠道，仍需用户主动开启', @init_time, @init_time, 0),
       ('todo.reminder_lead_minutes', '1440', 2, 'todo', 1, 0, 0, '', 1, 78, '待办到期前多少分钟发送站内提醒', @init_time, @init_time, 0),
       ('todo.reminder_catchup_minutes', '10080', 2, 'todo', 1, 0, 1, '', 1, 77, 'Cron 停机恢复后补发多少分钟内的逾期提醒', @init_time, @init_time, 0),
       ('audit.sensitive_fields', '{"common":["password","pwd","passwd","pass","secret","token","access_token","refresh_token","api_key","apikey","apiKey","pin","cvv","cvc","cvv2","security_code","sms_code","otp","captcha","code_hash"],"request_header":["authorization","auth","cookie","x-api-key","x-access-token","x-auth-token","x-token"],"request_body":["phone","mobile","tel","telephone","phone_number","mobile_number","email","mail","id_card","idcard","identity","id_number","bank_card","bankcard","card_number","card_no","ssn","social_security","real_name","realname"],"response_header":["set-cookie","authorization","auth","x-api-key","refresh-exp","cookie"],"response_body":["phone","mobile","tel","telephone","phone_number","mobile_number","email","mail","id_card","idcard","identity","id_number","bank_card","bankcard","card_number","card_no","ssn","social_security"]}', 4, 'audit', 1, 1, 0, 'audit_mask', 1, 95, '数据脱敏字段配置', @init_time, @init_time, 0),
       ('auth.session_limits', '{"access_minutes":120,"refresh_minutes":1440,"max_minutes":4320,"warning_minutes":3}',
        4, 'auth', 1, 0, 0, '', 1, 90, '单位为分钟，闲置时长跟随访问令牌，提醒为 0 时关闭', @init_time, @init_time, 0)
ON DUPLICATE KEY UPDATE `updated_at` = VALUES(`updated_at`);

INSERT INTO `sys_storage_config` (`id`, `active_driver`, `config`, `signed_url_ttl_seconds`, `max_file_size_mb`, `allowed_mime_types`, `created_at`, `updated_at`, `deleted_at`)
VALUES (1, 'local', '{"local":{},"aliyun_oss":{},"signed_url_ttl_seconds":300,"max_file_size_mb":10,"allowed_mime_types":["image/jpeg","image/png","image/gif","image/webp","application/pdf","text/plain","text/csv","application/vnd.openxmlformats-officedocument.spreadsheetml.sheet","application/vnd.openxmlformats-officedocument.wordprocessingml.document"],"allowed_extensions":[".jpg",".jpeg",".png",".gif",".webp",".pdf",".txt",".csv",".xlsx",".docx"],"export_temp_file_ttl_days":7}', 300, 10, '["image/jpeg","image/png","image/gif","image/webp","application/pdf","text/plain","text/csv","application/vnd.openxmlformats-officedocument.spreadsheetml.sheet","application/vnd.openxmlformats-officedocument.wordprocessingml.document"]', @init_time, @init_time, 0)
ON DUPLICATE KEY UPDATE `updated_at` = VALUES(`updated_at`);

-- 路由 JSON 用场景编号作键，初始化只绑定登录验证码（1）；待办到期（2）预置模板，管理员配置路由后才能发送。
INSERT INTO `sys_sms_config` (`id`, `enabled`, `providers`, `templates`, `routes`, `otp_config`, `created_at`, `updated_at`, `deleted_at`)
VALUES (1, 0,
        '{"aliyun":{"enabled":false,"access_key_id":"","access_key_secret":"","endpoint":"https://dysmsapi.aliyuncs.com"}}',
        '{"aliyun":{"login_otp":{"sign_name":"","template_code":"","variables":["code"]},"todo_due":{"sign_name":"","template_code":"","variables":["title","due_at"]}}}',
        '{"1":{"provider":"aliyun","template":"login_otp"}}',
        '{"ttl_seconds":300,"resend_interval_seconds":60,"max_attempts":5,"ip_limit_per_10_minutes":10,"phone_daily_limit":20,"global_daily_limit":1000}',
        @init_time, @init_time, 0)
ON DUPLICATE KEY UPDATE `updated_at` = VALUES(`updated_at`);

INSERT INTO `sys_dict_type` (`type_code`, `is_system`, `status`, `sort`, `remark`, `created_at`,
                             `updated_at`, `deleted_at`)
VALUES ('common_status', 1, 1, 100, '0=禁用,1=启用', @init_time, @init_time, 0),
       ('yes_no', 1, 1, 90, '0=否,1=是', @init_time, @init_time, 0),
       ('menu_type', 1, 1, 80, '1=目录,2=菜单,3=按钮', @init_time, @init_time, 0),
       ('api_auth_mode', 1, 1, 70, '0=不校验访问令牌（端点可另验刷新 Cookie 或 WebSocket 票据），1=仅校验访问令牌，2=校验访问令牌及接口权限', @init_time, @init_time, 0),
       ('http_method', 1, 1, 60, '常用 HTTP 方法', @init_time, @init_time, 0),
       ('task_kind', 1, 1, 50, '任务类型', @init_time, @init_time, 0),
       ('task_source', 1, 1, 40, '任务来源', @init_time, @init_time, 0),
       ('task_run_status', 1, 1, 30, '任务执行状态', @init_time, @init_time, 0),
       ('task_record_success_mode', 1, 1, 20, '任务成功明细记录策略', @init_time, @init_time, 0),
       ('task_detail_record_mode', 1, 1, 10, '任务明细记录模式', @init_time, @init_time, 0)
ON DUPLICATE KEY UPDATE `updated_at` = VALUES(`updated_at`);

-- 数字字典使用 number_value，HTTP 方法保留协议原文写入 value。后续翻译按字典类型和实际值关联。
INSERT INTO `sys_dict_item` (`type_code`, `value`, `number_value`, `color`, `tag_type`, `is_default`, `is_system`, `status`,
                             `sort`, `remark`, `created_at`, `updated_at`, `deleted_at`)
VALUES ('common_status', NULL, 0, '#909399', 'info', 0, 1, 1, 10, '', @init_time, @init_time, 0),
       ('common_status', NULL, 1, '#67c23a', 'success', 1, 1, 1, 20, '', @init_time, @init_time, 0),
       ('yes_no', NULL, 0, '#909399', 'info', 1, 1, 1, 10, '', @init_time, @init_time, 0),
       ('yes_no', NULL, 1, '#67c23a', 'success', 0, 1, 1, 20, '', @init_time, @init_time, 0),
       ('menu_type', NULL, 1, '#409eff', 'primary', 0, 1, 1, 30, '', @init_time, @init_time, 0),
       ('menu_type', NULL, 2, '#67c23a', 'success', 1, 1, 1, 20, '', @init_time, @init_time, 0),
       ('menu_type', NULL, 3, '#e6a23c', 'warning', 0, 1, 1, 10, '', @init_time, @init_time, 0),
       ('api_auth_mode', NULL, 0, '#909399', 'info', 0, 1, 1, 30, '', @init_time, @init_time, 0),
       ('api_auth_mode', NULL, 1, '#409eff', 'primary', 1, 1, 1, 20, '', @init_time, @init_time, 0),
       ('api_auth_mode', NULL, 2, '#f56c6c', 'danger', 0, 1, 1, 10, '', @init_time, @init_time, 0),
       ('http_method', 'GET', NULL, '#67c23a', 'success', 1, 1, 1, 70, '', @init_time, @init_time, 0),
       ('http_method', 'POST', NULL, '#409eff', 'primary', 0, 1, 1, 60, '', @init_time, @init_time, 0),
       ('http_method', 'PUT', NULL, '#e6a23c', 'warning', 0, 1, 1, 50, '', @init_time, @init_time, 0),
       ('http_method', 'DELETE', NULL, '#f56c6c', 'danger', 0, 1, 1, 40, '', @init_time, @init_time, 0),
       ('http_method', 'PATCH', NULL, '#909399', 'info', 0, 1, 1, 30, '', @init_time, @init_time, 0),
       ('http_method', 'OPTIONS', NULL, '#909399', 'info', 0, 1, 1, 20, '', @init_time, @init_time, 0),
       ('http_method', 'HEAD', NULL, '#909399', 'info', 0, 1, 1, 10, '', @init_time, @init_time, 0),
       ('task_kind', NULL, 1, '#909399', 'info', 1, 1, 1, 20, '', @init_time, @init_time, 0),
       ('task_kind', NULL, 2, '#e6a23c', 'warning', 0, 1, 1, 10, '', @init_time, @init_time, 0),
       ('task_source', NULL, 1, '#409eff', 'primary', 1, 1, 1, 30, '', @init_time, @init_time, 0),
       ('task_source', NULL, 2, '#e6a23c', 'warning', 0, 1, 1, 20, '', @init_time, @init_time, 0),
       ('task_source', NULL, 3, '#67c23a', 'success', 0, 1, 1, 10, '', @init_time, @init_time, 0),
       ('task_run_status', NULL, 1, '#909399', 'info', 1, 1, 1, 60, '', @init_time, @init_time, 0),
       ('task_run_status', NULL, 2, '#e6a23c', 'warning', 0, 1, 1, 50, '', @init_time, @init_time, 0),
       ('task_run_status', NULL, 3, '#67c23a', 'success', 0, 1, 1, 40, '', @init_time, @init_time, 0),
       ('task_run_status', NULL, 4, '#f56c6c', 'danger', 0, 1, 1, 30, '', @init_time, @init_time, 0),
       ('task_run_status', NULL, 5, '#909399', 'info', 0, 1, 1, 20, '', @init_time, @init_time, 0),
       ('task_run_status', NULL, 6, '#e6a23c', 'warning', 0, 1, 1, 10, '', @init_time, @init_time, 0),
       ('task_run_status', NULL, 7, '#f56c6c', 'danger', 0, 1, 1, 8, '', @init_time, @init_time, 0),
       ('task_run_status', NULL, 8, '#909399', 'info', 0, 1, 1, 6, '', @init_time, @init_time, 0),
       ('task_run_status', NULL, 9, '#e6a23c', 'warning', 0, 1, 1, 5, '', @init_time, @init_time, 0),
       ('task_record_success_mode', NULL, 1, '#67c23a', 'success', 1, 1, 1, 40, '', @init_time, @init_time, 0),
       ('task_record_success_mode', NULL, 2, '#409eff', 'primary', 0, 1, 1, 30, '', @init_time, @init_time, 0),
       ('task_record_success_mode', NULL, 3, '#e6a23c', 'warning', 0, 1, 1, 20, '', @init_time, @init_time, 0),
       ('task_record_success_mode', NULL, 4, '#909399', 'info', 0, 1, 1, 10, '', @init_time, @init_time, 0),
       ('task_detail_record_mode', NULL, 1, '#67c23a', 'success', 1, 1, 1, 40, '', @init_time, @init_time, 0),
       ('task_detail_record_mode', NULL, 2, '#409eff', 'primary', 0, 1, 1, 30, '', @init_time, @init_time, 0),
       ('task_detail_record_mode', NULL, 3, '#e6a23c', 'warning', 0, 1, 1, 20, '', @init_time, @init_time, 0),
       ('task_detail_record_mode', NULL, 4, '#909399', 'info', 0, 1, 1, 10, '', @init_time, @init_time, 0)
ON DUPLICATE KEY UPDATE `updated_at` = VALUES(`updated_at`);

INSERT INTO `sys_config_i18n` (`config_id`, `locale`, `config_name`, `created_at`, `updated_at`)
SELECT `id`,
       'zh-CN',
       CASE
           WHEN `config_key` = 'auth.login_lock_enabled' THEN '登录失败锁定开关'
           WHEN `config_key` = 'auth.login_max_failures' THEN '登录失败锁定阈值'
           WHEN `config_key` = 'auth.login_lock_minutes' THEN '登录失败锁定时长（分钟）'
           WHEN `config_key` = 'task.cron_demo_enabled' THEN '演示定时任务开关'
           WHEN `config_key` = 'todo.reminder_enabled' THEN '待办到期提醒开关'
           WHEN `config_key` = 'todo.reminder_sms_enabled' THEN '待办短信提醒开关'
           WHEN `config_key` = 'todo.reminder_lead_minutes' THEN '待办提前提醒时间（分钟）'
           WHEN `config_key` = 'todo.reminder_catchup_minutes' THEN '待办逾期补偿窗口（分钟）'
           WHEN `config_key` = 'audit.sensitive_fields' THEN '数据脱敏配置'
           ELSE ''
           END,
       @init_time,
       @init_time
FROM `sys_config`
WHERE `deleted_at` = 0
  AND `config_key` IN ('auth.login_lock_enabled', 'auth.login_max_failures', 'auth.login_lock_minutes', 'task.cron_demo_enabled', 'todo.reminder_enabled', 'todo.reminder_sms_enabled', 'todo.reminder_lead_minutes', 'todo.reminder_catchup_minutes', 'audit.sensitive_fields')
ON DUPLICATE KEY UPDATE `config_name` = VALUES(`config_name`), `updated_at` = VALUES(`updated_at`);

INSERT INTO `sys_config_i18n` (`config_id`, `locale`, `config_name`, `created_at`, `updated_at`)
SELECT `id`,
       'en-US',
       CASE
           WHEN `config_key` = 'auth.login_lock_enabled' THEN 'Login Lock Enabled'
           WHEN `config_key` = 'auth.login_max_failures' THEN 'Login Lock Max Failures'
           WHEN `config_key` = 'auth.login_lock_minutes' THEN 'Login Lock Minutes'
           WHEN `config_key` = 'task.cron_demo_enabled' THEN 'Cron Demo Enabled'
           WHEN `config_key` = 'todo.reminder_enabled' THEN 'Todo Reminder Enabled'
           WHEN `config_key` = 'todo.reminder_sms_enabled' THEN 'Todo SMS Reminder Enabled'
           WHEN `config_key` = 'todo.reminder_lead_minutes' THEN 'Todo Reminder Lead Minutes'
           WHEN `config_key` = 'todo.reminder_catchup_minutes' THEN 'Todo Reminder Catch-up Minutes'
           WHEN `config_key` = 'audit.sensitive_fields' THEN 'Request Log Mask Config'
           ELSE ''
           END,
       @init_time,
       @init_time
FROM `sys_config`
WHERE `deleted_at` = 0
  AND `config_key` IN ('auth.login_lock_enabled', 'auth.login_max_failures', 'auth.login_lock_minutes', 'task.cron_demo_enabled', 'todo.reminder_enabled', 'todo.reminder_sms_enabled', 'todo.reminder_lead_minutes', 'todo.reminder_catchup_minutes', 'audit.sensitive_fields')
ON DUPLICATE KEY UPDATE `config_name` = VALUES(`config_name`), `updated_at` = VALUES(`updated_at`);

-- 单独追加登录安全翻译，保留已有配置翻译的自增 ID。
INSERT INTO `sys_config_i18n` (`config_id`, `locale`, `config_name`, `created_at`, `updated_at`)
SELECT `id`, 'zh-CN', '登录安全', @init_time, @init_time FROM `sys_config` WHERE `config_key` = 'auth.session_limits' AND `deleted_at` = 0
UNION ALL
SELECT `id`, 'en-US', 'Login security', @init_time, @init_time FROM `sys_config` WHERE `config_key` = 'auth.session_limits' AND `deleted_at` = 0
ON DUPLICATE KEY UPDATE `config_name` = VALUES(`config_name`), `updated_at` = VALUES(`updated_at`);

INSERT INTO `sys_dict_type_i18n` (`dict_type_id`, `locale`, `type_name`, `created_at`, `updated_at`)
SELECT `id`,
       'zh-CN',
       CASE
           WHEN `type_code` = 'common_status' THEN '通用状态'
           WHEN `type_code` = 'yes_no' THEN '是否选项'
           WHEN `type_code` = 'menu_type' THEN '菜单类型'
           WHEN `type_code` = 'api_auth_mode' THEN '接口鉴权模式'
           WHEN `type_code` = 'http_method' THEN 'HTTP 方法'
           WHEN `type_code` = 'task_kind' THEN '任务类型'
           WHEN `type_code` = 'task_source' THEN '任务来源'
           WHEN `type_code` = 'task_run_status' THEN '任务执行状态'
           WHEN `type_code` = 'task_record_success_mode' THEN '任务成功明细记录策略'
           WHEN `type_code` = 'task_detail_record_mode' THEN '任务明细记录模式'
           ELSE ''
           END,
       @init_time,
       @init_time
FROM `sys_dict_type`
WHERE `deleted_at` = 0
  AND `type_code` IN ('common_status', 'yes_no', 'menu_type', 'api_auth_mode', 'http_method', 'task_kind', 'task_source', 'task_run_status', 'task_record_success_mode', 'task_detail_record_mode')
ON DUPLICATE KEY UPDATE `type_name` = VALUES(`type_name`), `updated_at` = VALUES(`updated_at`);

INSERT INTO `sys_dict_type_i18n` (`dict_type_id`, `locale`, `type_name`, `created_at`, `updated_at`)
SELECT `id`,
       'en-US',
       CASE
           WHEN `type_code` = 'common_status' THEN 'Common Status'
           WHEN `type_code` = 'yes_no' THEN 'Yes/No'
           WHEN `type_code` = 'menu_type' THEN 'Menu Type'
           WHEN `type_code` = 'api_auth_mode' THEN 'API Auth Mode'
           WHEN `type_code` = 'http_method' THEN 'HTTP Method'
           WHEN `type_code` = 'task_kind' THEN 'Task Kind'
           WHEN `type_code` = 'task_source' THEN 'Task Source'
           WHEN `type_code` = 'task_run_status' THEN 'Task Run Status'
           WHEN `type_code` = 'task_record_success_mode' THEN 'Task Success Detail Policy'
           WHEN `type_code` = 'task_detail_record_mode' THEN 'Task Detail Record Mode'
           ELSE ''
           END,
       @init_time,
       @init_time
FROM `sys_dict_type`
WHERE `deleted_at` = 0
  AND `type_code` IN ('common_status', 'yes_no', 'menu_type', 'api_auth_mode', 'http_method', 'task_kind', 'task_source', 'task_run_status', 'task_record_success_mode', 'task_detail_record_mode')
ON DUPLICATE KEY UPDATE `type_name` = VALUES(`type_name`), `updated_at` = VALUES(`updated_at`);

INSERT INTO `sys_dict_item_i18n` (`dict_item_id`, `locale`, `label`, `created_at`, `updated_at`)
SELECT `id`,
       'zh-CN',
       CASE
           WHEN `type_code` = 'common_status' AND `number_value` = 0 THEN '禁用'
           WHEN `type_code` = 'common_status' AND `number_value` = 1 THEN '启用'
           WHEN `type_code` = 'yes_no' AND `number_value` = 0 THEN '否'
           WHEN `type_code` = 'yes_no' AND `number_value` = 1 THEN '是'
           WHEN `type_code` = 'menu_type' AND `number_value` = 1 THEN '目录'
           WHEN `type_code` = 'menu_type' AND `number_value` = 2 THEN '菜单'
           WHEN `type_code` = 'menu_type' AND `number_value` = 3 THEN '按钮'
           WHEN `type_code` = 'api_auth_mode' AND `number_value` = 0 THEN '不校验访问令牌'
           WHEN `type_code` = 'api_auth_mode' AND `number_value` = 1 THEN '仅校验访问令牌'
           WHEN `type_code` = 'api_auth_mode' AND `number_value` = 2 THEN '校验访问令牌及接口权限'
           WHEN `type_code` = 'http_method' THEN `value`
           WHEN `type_code` = 'task_kind' AND `number_value` = 1 THEN '异步'
           WHEN `type_code` = 'task_kind' AND `number_value` = 2 THEN '定时'
           WHEN `type_code` = 'task_source' AND `number_value` = 1 THEN '队列'
           WHEN `type_code` = 'task_source' AND `number_value` = 2 THEN '定时'
           WHEN `type_code` = 'task_source' AND `number_value` = 3 THEN '手动'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 1 THEN '等待中'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 2 THEN '执行中'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 3 THEN '成功'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 4 THEN '失败'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 5 THEN '已取消'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 6 THEN '重试中'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 7 THEN '超时'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 8 THEN '已中断'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 9 THEN '取消中'
           WHEN `type_code` = 'task_record_success_mode' AND `number_value` = 1 THEN '全部记录'
           WHEN `type_code` = 'task_record_success_mode' AND `number_value` = 2 THEN '按比例抽样'
           WHEN `type_code` = 'task_record_success_mode' AND `number_value` = 3 THEN '按间隔记录'
           WHEN `type_code` = 'task_record_success_mode' AND `number_value` = 4 THEN '不记录成功明细'
           WHEN `type_code` = 'task_detail_record_mode' AND `number_value` = 1 THEN '全部记录'
           WHEN `type_code` = 'task_detail_record_mode' AND `number_value` = 2 THEN '抽样记录'
           WHEN `type_code` = 'task_detail_record_mode' AND `number_value` = 3 THEN '强制记录'
           WHEN `type_code` = 'task_detail_record_mode' AND `number_value` = 4 THEN '未记录明细'
           ELSE ''
           END,
       @init_time,
       @init_time
FROM `sys_dict_item`
WHERE `deleted_at` = 0
  AND (
    (`type_code` = 'common_status' AND `number_value` IN (0, 1)) OR
    (`type_code` = 'yes_no' AND `number_value` IN (0, 1)) OR
    (`type_code` = 'menu_type' AND `number_value` IN (1, 2, 3)) OR
    (`type_code` = 'api_auth_mode' AND `number_value` IN (0, 1, 2)) OR
    (`type_code` = 'http_method' AND `value` IN ('GET', 'POST', 'PUT', 'DELETE', 'PATCH', 'OPTIONS', 'HEAD')) OR
    (`type_code` = 'task_kind' AND `number_value` IN (1, 2)) OR
    (`type_code` = 'task_source' AND `number_value` IN (1, 2, 3)) OR
    (`type_code` = 'task_run_status' AND `number_value` IN (1, 2, 3, 4, 5, 6, 7, 8, 9)) OR
    (`type_code` = 'task_record_success_mode' AND `number_value` IN (1, 2, 3, 4)) OR
    (`type_code` = 'task_detail_record_mode' AND `number_value` IN (1, 2, 3, 4))
    )
ON DUPLICATE KEY UPDATE `label` = VALUES(`label`), `updated_at` = VALUES(`updated_at`);

INSERT INTO `sys_dict_item_i18n` (`dict_item_id`, `locale`, `label`, `created_at`, `updated_at`)
SELECT `id`,
       'en-US',
       CASE
           WHEN `type_code` = 'common_status' AND `number_value` = 0 THEN 'Disabled'
           WHEN `type_code` = 'common_status' AND `number_value` = 1 THEN 'Enabled'
           WHEN `type_code` = 'yes_no' AND `number_value` = 0 THEN 'No'
           WHEN `type_code` = 'yes_no' AND `number_value` = 1 THEN 'Yes'
           WHEN `type_code` = 'menu_type' AND `number_value` = 1 THEN 'Directory'
           WHEN `type_code` = 'menu_type' AND `number_value` = 2 THEN 'Menu'
           WHEN `type_code` = 'menu_type' AND `number_value` = 3 THEN 'Button'
           WHEN `type_code` = 'api_auth_mode' AND `number_value` = 0 THEN 'No access token check'
           WHEN `type_code` = 'api_auth_mode' AND `number_value` = 1 THEN 'Access token only'
           WHEN `type_code` = 'api_auth_mode' AND `number_value` = 2 THEN 'Access token and API permission'
           WHEN `type_code` = 'http_method' THEN `value`
           WHEN `type_code` = 'task_kind' AND `number_value` = 1 THEN 'Async'
           WHEN `type_code` = 'task_kind' AND `number_value` = 2 THEN 'Cron'
           WHEN `type_code` = 'task_source' AND `number_value` = 1 THEN 'Queue'
           WHEN `type_code` = 'task_source' AND `number_value` = 2 THEN 'Cron'
           WHEN `type_code` = 'task_source' AND `number_value` = 3 THEN 'Manual'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 1 THEN 'Pending'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 2 THEN 'Running'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 3 THEN 'Success'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 4 THEN 'Failed'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 5 THEN 'Canceled'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 6 THEN 'Retrying'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 7 THEN 'Timeout'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 8 THEN 'Interrupted'
           WHEN `type_code` = 'task_run_status' AND `number_value` = 9 THEN 'Canceling'
           WHEN `type_code` = 'task_record_success_mode' AND `number_value` = 1 THEN 'Record All'
           WHEN `type_code` = 'task_record_success_mode' AND `number_value` = 2 THEN 'Sample'
           WHEN `type_code` = 'task_record_success_mode' AND `number_value` = 3 THEN 'Interval'
           WHEN `type_code` = 'task_record_success_mode' AND `number_value` = 4 THEN 'No Success Detail'
           WHEN `type_code` = 'task_detail_record_mode' AND `number_value` = 1 THEN 'All'
           WHEN `type_code` = 'task_detail_record_mode' AND `number_value` = 2 THEN 'Sampled'
           WHEN `type_code` = 'task_detail_record_mode' AND `number_value` = 3 THEN 'Forced'
           WHEN `type_code` = 'task_detail_record_mode' AND `number_value` = 4 THEN 'No Detail'
           ELSE ''
           END,
       @init_time,
       @init_time
FROM `sys_dict_item`
WHERE `deleted_at` = 0
  AND (
    (`type_code` = 'common_status' AND `number_value` IN (0, 1)) OR
    (`type_code` = 'yes_no' AND `number_value` IN (0, 1)) OR
    (`type_code` = 'menu_type' AND `number_value` IN (1, 2, 3)) OR
    (`type_code` = 'api_auth_mode' AND `number_value` IN (0, 1, 2)) OR
    (`type_code` = 'http_method' AND `value` IN ('GET', 'POST', 'PUT', 'DELETE', 'PATCH', 'OPTIONS', 'HEAD')) OR
    (`type_code` = 'task_kind' AND `number_value` IN (1, 2)) OR
    (`type_code` = 'task_source' AND `number_value` IN (1, 2, 3)) OR
    (`type_code` = 'task_run_status' AND `number_value` IN (1, 2, 3, 4, 5, 6, 7, 8, 9)) OR
    (`type_code` = 'task_record_success_mode' AND `number_value` IN (1, 2, 3, 4)) OR
    (`type_code` = 'task_detail_record_mode' AND `number_value` IN (1, 2, 3, 4))
    )
ON DUPLICATE KEY UPDATE `label` = VALUES(`label`), `updated_at` = VALUES(`updated_at`);

-- 组织映射由管理员配置；只有正式发布的流程可以发起。
INSERT INTO `workflow` (id, code, name, enabled, version, published_version_id, draft, created_at, updated_at) VALUES
    (1, 'leave', '请假申请', 0, 1, 0, '{"department_ids":[],"fields":[{"key":"leave_type","label":"假别","type":"select","required":true,"options":["事假","年假","病假","其他"]},{"key":"start_at","label":"开始时间","type":"datetime","required":true},{"key":"end_at","label":"结束时间","type":"datetime","required":true},{"key":"duration","label":"请假时长（小时）","type":"number","required":true},{"key":"reason","label":"请假事由","type":"textarea","required":true}],"nodes":[{"name":"申请部门主管审批","dept_mode":"applicant","assignee_mode":"position","dept_id":0,"user_id":0,"position_id":0}]}', @init_time, @init_time),
    (2, 'expense', '费用报销', 0, 1, 0, '{"department_ids":[],"fields":[{"key":"expense_type","label":"费用类别","type":"text","required":true},{"key":"items","label":"报销明细","type":"textarea","required":true},{"key":"amount","label":"报销金额","type":"money","required":true},{"key":"reason","label":"报销事由","type":"textarea","required":true}],"nodes":[{"name":"申请部门主管审批","dept_mode":"applicant","assignee_mode":"position","dept_id":0,"user_id":0,"position_id":0},{"name":"财务审核","dept_mode":"fixed","assignee_mode":"position","dept_id":0,"user_id":0,"position_id":0}]}', @init_time, @init_time),
    (3, 'purchase', '采购申请', 0, 1, 0, '{"department_ids":[],"fields":[{"key":"item","label":"采购事项","type":"text","required":true},{"key":"quantity","label":"采购数量","type":"number","required":true},{"key":"budget","label":"预算金额","type":"money","required":true},{"key":"purpose","label":"采购用途","type":"textarea","required":true}],"nodes":[{"name":"申请部门主管审批","dept_mode":"applicant","assignee_mode":"position","dept_id":0,"user_id":0,"position_id":0},{"name":"采购部门确认","dept_mode":"fixed","assignee_mode":"department","dept_id":0,"user_id":0,"position_id":0}]}', @init_time, @init_time),
    (4, 'collaboration', '通用协作', 0, 1, 0, '{"department_ids":[],"fields":[{"key":"description","label":"协作说明","type":"textarea","required":true}],"nodes":[{"name":"受理部门办理","dept_mode":"fixed","assignee_mode":"department","dept_id":0,"user_id":0,"position_id":0}]}', @init_time, @init_time)
ON DUPLICATE KEY UPDATE id = `workflow`.id;

COMMIT;
