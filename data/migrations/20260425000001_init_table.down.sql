BEGIN;

-- 清理 AI 默认项再删除供应商配置。
DROP TABLE IF EXISTS `ai_provider_default`;
DROP TABLE IF EXISTS `ai_provider`;

-- 先移除流转实例，再移除不可变版本及流程模板。
DROP TABLE IF EXISTS `work_order_event`;
DROP TABLE IF EXISTS `work_order_step`;
DROP TABLE IF EXISTS `work_order`;
DROP TABLE IF EXISTS `workflow_version`;
DROP TABLE IF EXISTS `workflow`;

-- 先删除依赖文章、岗位与部门成员关系的表
DROP TABLE IF EXISTS `article_event`;
DROP TABLE IF EXISTS `article_revision_department`;
DROP TABLE IF EXISTS `article_revision`;
DROP TABLE IF EXISTS `article`;
DROP TABLE IF EXISTS `article_category`;
DROP TABLE IF EXISTS `tag`;
DROP TABLE IF EXISTS `admin_user_position_map`;
DROP TABLE IF EXISTS `position_role_map`;
DROP TABLE IF EXISTS `position`;

-- 删除系统参数与字典相关表
DROP TABLE IF EXISTS `sys_dict_item_i18n`;
DROP TABLE IF EXISTS `sys_dict_type_i18n`;
DROP TABLE IF EXISTS `sys_config_i18n`;
DROP TABLE IF EXISTS `sys_dict_item`;
DROP TABLE IF EXISTS `sys_dict_type`;
DROP TABLE IF EXISTS `sys_config`;
DROP TABLE IF EXISTS `sys_sms_config`;
DROP TABLE IF EXISTS `sys_storage_config`;
-- 删除每日统计与消息与导出记录表
DROP TABLE IF EXISTS `daily_request_stats`;
DROP TABLE IF EXISTS `sms_deliveries`;
DROP TABLE IF EXISTS `notification_preferences`;
DROP TABLE IF EXISTS `user_todos`;
DROP TABLE IF EXISTS `user_todo_groups`;
DROP TABLE IF EXISTS `sys_messages`;
DROP TABLE IF EXISTS `sys_export_records`;
-- 删除任务中心相关表
DROP TABLE IF EXISTS `task_run_stats`;
DROP TABLE IF EXISTS `cron_task_states`;
DROP TABLE IF EXISTS `task_outbox`;
DROP TABLE IF EXISTS `task_run_events`;
DROP TABLE IF EXISTS `task_runs`;
DROP TABLE IF EXISTS `task_definitions`;
-- 删除产品示例表
DROP TABLE IF EXISTS `product`;
-- 删除管理员表
DROP TABLE IF EXISTS `admin_user`;
-- 删除路由表
DROP TABLE IF EXISTS `api`;
-- 删除路由分组表
DROP TABLE IF EXISTS `api_group`;
-- 删除菜单多语言标题表
DROP TABLE IF EXISTS `menu_i18n`;
-- 删除菜单表
DROP TABLE IF EXISTS `menu`;
-- 删除部门表
DROP TABLE IF EXISTS `department`;
-- 删除角色自定义数据权限部门关联表
DROP TABLE IF EXISTS `role_data_scope_dept`;
-- 删除角色表
DROP TABLE IF EXISTS `role`;
-- 删除用户部门映射表
DROP TABLE IF EXISTS `admin_user_department_map`;
-- 删除部门角色映射表
DROP TABLE IF EXISTS `department_role_map`;
-- 删除用户菜单映射表
DROP TABLE IF EXISTS `admin_user_menu_map`;
-- 删除菜单权限映射表
DROP TABLE IF EXISTS `menu_api_map`;
-- 删除角色菜单映射表
DROP TABLE IF EXISTS `role_menu_map`;
-- 删除用户角色映射表
DROP TABLE IF EXISTS `admin_user_role_map`;
-- 删除请求日志表
DROP TABLE IF EXISTS `request_logs`;
-- 删除登录安全状态表
DROP TABLE IF EXISTS `login_security_state`;
-- 删除管理员登录日志表
DROP TABLE IF EXISTS `admin_login_logs`;
-- 删除casbin规则表
DROP TABLE IF EXISTS `casbin_rule`;
DROP TABLE IF EXISTS `permission_policy_versions`;
-- 删除文件上传表
DROP TABLE IF EXISTS `upload_file_references`;
DROP TABLE IF EXISTS `upload_file_folders`;
DROP TABLE IF EXISTS `upload_files`;
DROP TABLE IF EXISTS `upload_sessions`;
DROP TABLE IF EXISTS `upload_file_objects`;
DROP TABLE IF EXISTS `file_object_deletions`;

COMMIT;
