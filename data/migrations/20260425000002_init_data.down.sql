BEGIN;

-- 回滚系统数据

-- 活跃任岗仍可能产生有效权限。回退前先在管理端解除任岗。
CREATE TEMPORARY TABLE position_rollback_guard (
    assignment_count BIGINT NOT NULL COMMENT '仍保留的管理员任岗数' CHECK (assignment_count = 0)
) COMMENT='本次回滚的任岗总数，非零时终止回滚';
INSERT INTO position_rollback_guard SELECT COUNT(*) FROM admin_user_position_map;
DROP TEMPORARY TABLE position_rollback_guard;

-- 锁定实际待删的种子节点；菜单挂接子节点时也会先锁同一父节点。
-- 保留历史空号。140–152 在较早的开发基准中可能属于自定义菜单，须同时匹配权限码。
CREATE TEMPORARY TABLE rollback_seed_menus (
    id INT PRIMARY KEY COMMENT '本次回滚移除的种子菜单 ID'
) COMMENT='供子菜单保护和所有菜单关联清理共用的种子节点';
INSERT INTO rollback_seed_menus
SELECT id FROM menu WHERE (id BETWEEN 1 AND 139 AND id NOT IN (6, 28, 41, 69, 89, 102))
    OR (id, code) IN ((140, 'articleTag'), (141, 'articleTag:list'), (142, 'articleTag:create'), (143, 'articleTag:update'), (144, 'articleTag:delete'))
    OR (id, code) IN ((145, 'aiProvider'), (146, 'aiProvider:list'), (147, 'aiProvider:create'), (148, 'aiProvider:update'), (149, 'aiProvider:delete'), (150, 'aiProvider:setDefault'), (151, 'article:aiAssist'))
    OR (id, code) = (152, 'workFlow:delete')
FOR UPDATE;

-- 自定义子节点引用的父 ID 与待删 ID 必须互斥；主键冲突会在删除任何数据前指出对应父 ID。
CREATE TEMPORARY TABLE custom_menu_parent_guard (
    menu_id INT PRIMARY KEY COMMENT '自定义子节点的父菜单 ID 或待删菜单 ID'
) COMMENT='检查现有自定义子菜单的父节点是否会被种子回滚移除';
INSERT INTO custom_menu_parent_guard
SELECT DISTINCT pid FROM menu WHERE deleted_at = 0 AND pid <> 0 AND id NOT IN (SELECT id FROM rollback_seed_menus);
INSERT INTO custom_menu_parent_guard SELECT id FROM rollback_seed_menus;
DROP TEMPORARY TABLE custom_menu_parent_guard;

-- 删除系统参数/字典初始化数据
DELETE FROM `sys_dict_item_i18n`
WHERE `dict_item_id` IN (
    SELECT `id`
    FROM `sys_dict_item`
    WHERE `type_code` IN ('common_status', 'yes_no', 'menu_type', 'api_auth_mode', 'http_method', 'task_kind', 'task_source', 'task_run_status', 'task_record_success_mode', 'task_detail_record_mode')
      AND `is_system` = 1
      AND `deleted_at` = 0
);
DELETE FROM `sys_dict_type_i18n`
WHERE `dict_type_id` IN (
    SELECT `id`
    FROM `sys_dict_type`
    WHERE `type_code` IN ('common_status', 'yes_no', 'menu_type', 'api_auth_mode', 'http_method', 'task_kind', 'task_source', 'task_run_status', 'task_record_success_mode', 'task_detail_record_mode')
      AND `deleted_at` = 0
);
DELETE i FROM `sys_config_i18n` i JOIN `sys_config` c ON i.`config_id` = c.`id`
WHERE c.`config_key` = 'auth.session_limits' AND c.`is_system` = 1;
DELETE FROM `sys_config_i18n`
WHERE `config_id` IN (
    SELECT `id`
    FROM `sys_config`
    WHERE `config_key` IN ('auth.login_lock_enabled', 'auth.login_max_failures', 'auth.login_lock_minutes', 'task.cron_demo_enabled', 'todo.reminder_enabled', 'todo.reminder_sms_enabled', 'todo.reminder_lead_minutes', 'todo.reminder_catchup_minutes', 'audit.sensitive_fields')
      AND `deleted_at` = 0
);
DELETE FROM `sys_dict_item`
WHERE `type_code` IN ('common_status', 'yes_no', 'menu_type', 'api_auth_mode', 'http_method', 'task_kind', 'task_source', 'task_run_status', 'task_record_success_mode', 'task_detail_record_mode')
  AND `is_system` = 1
  AND `deleted_at` = 0;
DELETE FROM `sys_dict_type`
WHERE `type_code` IN ('common_status', 'yes_no', 'menu_type', 'api_auth_mode', 'http_method', 'task_kind', 'task_source', 'task_run_status', 'task_record_success_mode', 'task_detail_record_mode')
  AND `deleted_at` = 0;
DELETE FROM `sys_config` WHERE `config_key` = 'auth.session_limits' AND `is_system` = 1;
DELETE FROM `sys_config`
WHERE `config_key` IN ('auth.login_lock_enabled', 'auth.login_max_failures', 'auth.login_lock_minutes', 'task.cron_demo_enabled', 'todo.reminder_enabled', 'todo.reminder_sms_enabled', 'todo.reminder_lead_minutes', 'todo.reminder_catchup_minutes', 'audit.sensitive_fields')
  AND `deleted_at` = 0;
DELETE FROM `sys_sms_config` WHERE `id` = 1;
DELETE FROM `sys_storage_config` WHERE `id` = 1;

-- 已编辑或发布过的模板可能关联在途工单，保留其业务数据。
DELETE FROM workflow WHERE (id, code) IN ((1, 'leave'), (2, 'expense'), (3, 'purchase'), (4, 'collaboration')) AND version=1 AND published_version_id=0;

-- 删除初始菜单及其映射和翻译
DELETE FROM `menu_api_map` WHERE menu_id IN (SELECT id FROM rollback_seed_menus);
DELETE FROM `admin_user_menu_map` WHERE menu_id IN (SELECT id FROM rollback_seed_menus);
DELETE FROM `role_menu_map` WHERE menu_id IN (SELECT id FROM rollback_seed_menus);
DELETE FROM `menu_i18n` WHERE menu_id IN (SELECT id FROM rollback_seed_menus);
DELETE FROM `menu` WHERE id IN (SELECT id FROM rollback_seed_menus);
DROP TEMPORARY TABLE rollback_seed_menus;

-- 删除权限分组与权限版本
DELETE FROM `api_group` WHERE (`id` BETWEEN 1 AND 35 AND `id` <> 31) OR (`id`, `code`) IN ((36, 'article_tag'), (37, 'ai_provider'));
DELETE FROM `permission_policy_versions` WHERE `id` = 1;

-- 删除默认管理员的待办提醒偏好和所属部门
DELETE FROM `notification_preferences` WHERE `user_id` = 1 AND `scene` = 2;
DELETE FROM `admin_user_department_map` WHERE `uid` = 1 AND `dept_id` = 1;

-- 删除默认部门
DELETE FROM `department` WHERE `id` = 1;

-- 删除管理员用户数据
DELETE FROM `admin_user` WHERE `id` = 1;

COMMIT;
