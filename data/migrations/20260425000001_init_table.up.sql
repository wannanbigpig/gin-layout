BEGIN;

-- 创建管理员表
CREATE TABLE IF NOT EXISTS `admin_user`
(
    `id`                int unsigned                                                 NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `nickname`          varchar(30)                                                  NOT NULL DEFAULT '' COMMENT '昵称',
    `username`          varchar(30)                                                  NOT NULL DEFAULT '' COMMENT '用户名',
    `password`          varchar(255)                                                 NOT NULL DEFAULT '' COMMENT '登录密码的哈希值',
    `phone_number`      varchar(15) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci NOT NULL DEFAULT '' COMMENT '手机号',
    `full_phone_number` varchar(20) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci NOT NULL DEFAULT '' COMMENT '带区号的手机号',
    `country_code`      varchar(10) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci NOT NULL DEFAULT '' COMMENT '国际区号',
    `email`             varchar(120)                                                 NOT NULL DEFAULT '' COMMENT '邮箱',
    `avatar`            varchar(255)                                                 NOT NULL DEFAULT '' COMMENT '头像',
    `status`            tinyint(1)                                                   NOT NULL DEFAULT '1' COMMENT '账号状态，0=禁用，1=启用',
    `is_super_admin`    tinyint(1)                                                   NOT NULL DEFAULT '0' COMMENT '超级管理员标记，0=否，1=是',
    `last_login`        datetime                                                              DEFAULT NULL COMMENT '最后登录时间',
    `last_ip`           varchar(45) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci NOT NULL DEFAULT '' COMMENT '最后登录IP',
    `created_at`        datetime                                                              DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`        datetime                                                              DEFAULT NULL COMMENT '最近更新时间',
    `deleted_at`        int unsigned                                                 NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    `active_full_phone_number` varchar(20) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci GENERATED ALWAYS AS (CASE WHEN `deleted_at` = 0 AND `full_phone_number` <> '' THEN `full_phone_number` ELSE NULL END) STORED COMMENT '未删除账号的唯一登录手机号',
    `active_unique_guard` tinyint unsigned GENERATED ALWAYS AS (CASE WHEN `deleted_at` = 0 THEN 1 ELSE NULL END) STORED COMMENT '未删除时为 1，已删除时为 NULL，使唯一约束仅作用于未删除记录',
    PRIMARY KEY (`id`),
    UNIQUE KEY `adu_phone_active_u` (`active_full_phone_number`),
    KEY `idx_status_deleted_at` (`status`, `deleted_at`),
    KEY `idx_full_phone_number_deleted_at` (`full_phone_number`, `deleted_at`),
    KEY `idx_email_deleted_at` (`email`, `deleted_at`),
    KEY `idx_created_at_deleted_at` (`created_at`, `deleted_at`),
    UNIQUE KEY `adu_username_active_u` (`username`, `active_unique_guard`)
) ENGINE = InnoDB
  AUTO_INCREMENT = 10000
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_0900_ai_ci COMMENT ='后台管理员账号及登录身份';

-- 创建权限分组表
CREATE TABLE IF NOT EXISTS `api_group`
(
    `id`         int unsigned                                          NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `pid`        int unsigned                                          NOT NULL DEFAULT '0' COMMENT '父接口分组 ID，0=顶级分组',
    `code`       varchar(30) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '供接口引用的分组编码',
    `name`       varchar(60) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '分组名称',
    `created_at` datetime                                                       DEFAULT NULL COMMENT '记录创建时间',
    `updated_at` datetime                                                       DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`) USING BTREE,
    UNIQUE KEY `ag_code` (`code`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_bin
  ROW_FORMAT = DYNAMIC COMMENT ='用于归类接口权限的一项分组';

-- 创建权限表
CREATE TABLE IF NOT EXISTS `api`
(
    `id`           int unsigned                                           NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `code`         varchar(32) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT '' COMMENT '权限唯一code码',
    `group_code`   varchar(36) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT '' COMMENT '分组唯一code码',
    `name`         varchar(60) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT '' COMMENT '权限名称',
    `name_i18n`    varchar(512) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '内置权限名称多语言快照',
    `description`  varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '描述',
    `description_i18n` varchar(2048) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '内置权限描述多语言快照',
    `method`       varchar(10) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT '' COMMENT '接口请求方法',
    `route`        varchar(160) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '接口路由',
    `func`         varchar(80) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT '' COMMENT '接口方法',
    `func_path`    varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '接口方法路径',
    `is_auth`      tinyint unsigned                                       NOT NULL DEFAULT '1' COMMENT '路由安全策略的投影，0=不使用访问令牌（可另验刷新 Cookie 或 WebSocket 票据），1=验证访问令牌，2=验证访问令牌并校验接口权限',
    `is_effective` tinyint unsigned                                       NOT NULL DEFAULT '1' COMMENT '路由有效标记，0=失效，1=有效',
    `sort`         int unsigned                                           NOT NULL DEFAULT '0' COMMENT '展示顺序，默认按值从大到小排列',
    `created_at`   datetime                                                        DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`   datetime                                                        DEFAULT NULL COMMENT '最近更新时间',
    `deleted_at`   int unsigned                                           NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    `active_unique_guard` tinyint unsigned GENERATED ALWAYS AS (CASE WHEN `deleted_at` = 0 THEN 1 ELSE NULL END) STORED COMMENT '未删除时为 1，已删除时为 NULL，使唯一约束仅作用于未删除记录',
    PRIMARY KEY (`id`) USING BTREE,
    KEY `api_idx_route_method_deleted_at` (`route`, `method`, `deleted_at`) USING BTREE,
    KEY `idx_group_code_deleted_at_sort` (`group_code`, `deleted_at`, `sort`) USING BTREE,
    KEY `idx_is_auth_deleted_at` (`is_auth`, `deleted_at`) USING BTREE,
    KEY `idx_updated_at` (`updated_at`) USING BTREE,
    UNIQUE KEY `api_uniq_code_active` (`code`, `active_unique_guard`) USING BTREE
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_bin
  ROW_FORMAT = DYNAMIC COMMENT ='一条接口路由的方法、路径和鉴权元数据';

-- 创建菜单表
CREATE TABLE IF NOT EXISTS `menu`
(
    `id`                int                                                    NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `icon`              varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '图标',
    `code`              varchar(120) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '前端权限标识',
    `path`              varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '前端路由路径',
    `full_path`         varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '完整前端路由路径',
    `redirect`          varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '重定向路由名称',
    `name`              varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '前端路由名称',
    `component_key`     varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '前端组件标识',
    `animate_enter`     varchar(60) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT '' COMMENT '进入动画，动画类参考https://animate.style/',
    `animate_leave`     varchar(60) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT '' COMMENT '离开动画，动画类参考https://animate.style/',
    `animate_duration`  decimal(10,2)                                          NOT NULL DEFAULT '0.00' COMMENT '动画持续时间',
    `is_show`           tinyint                                                NOT NULL DEFAULT '0' COMMENT '显示标记，0=隐藏，1=显示',
    `status`            tinyint                                                NOT NULL DEFAULT '0' COMMENT '菜单状态，0=禁用，1=启用',
    `is_auth`           tinyint                                                NOT NULL DEFAULT '0' COMMENT '菜单授权要求，0=登录可见的基础节点，1=需授权节点',
    `is_external_links` tinyint                                                NOT NULL DEFAULT '0' COMMENT '外链标记，0=站内路由，1=外部链接',
    `is_new_window`     tinyint                                                NOT NULL DEFAULT '0' COMMENT '新窗口标记，0=否，1=是',
    `sort`              int                                                    NOT NULL DEFAULT '0' COMMENT '展示顺序，默认按值从大到小排列',
    `type`              tinyint                                                NOT NULL DEFAULT '1' COMMENT '菜单节点类型，1=目录，2=菜单，3=按钮',
    `pid`               int                                                    NOT NULL DEFAULT '0' COMMENT '上级菜单id',
    `level`             tinyint                                                NOT NULL DEFAULT '0' COMMENT '层级',
    `pids`              varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '层级序列，多个用英文逗号隔开',
    `children_num`      int                                                    NOT NULL DEFAULT '0' COMMENT '子集数量',
    `description`       varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '描述',
    `created_at`        datetime                                                        DEFAULT NULL COMMENT '创建时间',
    `updated_at`        datetime                                                        DEFAULT NULL COMMENT '更新时间',
    `deleted_at`        int unsigned                                           NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    `active_code_unique` varchar(120) GENERATED ALWAYS AS (CASE WHEN `deleted_at` = 0 AND `code` <> '' THEN `code` ELSE NULL END) STORED COMMENT '未删除且权限标识非空时使用 code 参与唯一约束，其余为 NULL',
    `active_name_unique` varchar(255) GENERATED ALWAYS AS (CASE WHEN `deleted_at` = 0 AND `name` <> '' THEN `name` ELSE NULL END) STORED COMMENT '未删除且路由名称非空时使用 name 参与唯一约束，其余为 NULL',
    `active_full_path_unique` varchar(255) GENERATED ALWAYS AS (CASE WHEN `deleted_at` = 0 AND `full_path` <> '' THEN `full_path` ELSE NULL END) STORED COMMENT '未删除且完整路径非空时使用 full_path 参与唯一约束，其余为 NULL',
    PRIMARY KEY (`id`) USING BTREE,
    KEY `uniq_code_del` (`code`, `deleted_at`) USING BTREE,
    KEY `idx_name_del` (`name`, `deleted_at`) USING BTREE,
    KEY `idx_path_del` (`path`, `deleted_at`) USING BTREE,
    KEY `idx_is_auth_del` (`is_auth`, `deleted_at`) USING BTREE,
    KEY `idx_status_del` (`status`, `deleted_at`) USING BTREE,
    KEY `idx_pid_deleted_at_sort_id` (`pid`, `deleted_at`, `sort`, `id`) USING BTREE,
    KEY `idx_pids_deleted_at` (`pids`, `deleted_at`) USING BTREE,
    UNIQUE KEY `uniq_menu_code_active` (`active_code_unique`),
    UNIQUE KEY `uniq_menu_name_active` (`active_name_unique`),
    UNIQUE KEY `uniq_menu_full_path_active` (`active_full_path_unique`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_bin
  ROW_FORMAT = DYNAMIC COMMENT ='管理端菜单树中的目录、页面或按钮节点';

-- 创建菜单多语言标题表
CREATE TABLE IF NOT EXISTS `menu_i18n`
(
    `id`         int unsigned                                           NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `menu_id`    int unsigned                                           NOT NULL DEFAULT '0' COMMENT '菜单ID',
    `locale`     varchar(10) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT '' COMMENT '语言代码，如 zh-CN、en-US',
    `title`      varchar(60) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT '' COMMENT '菜单标题',
    `created_at` datetime                                                        DEFAULT NULL COMMENT '记录创建时间',
    `updated_at` datetime                                                        DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`) USING BTREE,
    UNIQUE KEY `uniq_menu_id_locale` (`menu_id`, `locale`) USING BTREE,
    KEY `idx_locale_menu_id` (`locale`, `menu_id`) USING BTREE
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_bin
  ROW_FORMAT = DYNAMIC COMMENT ='一个菜单节点在一种语言下的标题';

-- 创建组织表
CREATE TABLE IF NOT EXISTS `department`
(
    `id`          int unsigned                                           NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `code`        varchar(60) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT '' COMMENT '部门业务编码',
    `is_system`   tinyint                                                NOT NULL DEFAULT '0' COMMENT '系统内置标记，0=否，1=是',
    `pid`         int unsigned                                           NOT NULL DEFAULT '0' COMMENT '上级部门id',
    `pids`        varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '从根到直接上级的部门 ID，用逗号分隔，根部门为 0',
    `name`        varchar(60) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT '' COMMENT '部门名称',
    `description` varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '描述',
    `level`       tinyint                                                NOT NULL DEFAULT '1' COMMENT '层级',
    `sort`        int                                                    NOT NULL DEFAULT '0' COMMENT '展示顺序，默认按值从大到小排列',
    `children_num` int                                                   NOT NULL DEFAULT '0' COMMENT '子集数量',
    `user_number` int                                                    NOT NULL DEFAULT '0' COMMENT '部门用户数量',
    `created_at`  datetime                                                        DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`  datetime                                                        DEFAULT NULL COMMENT '最近更新时间',
    `deleted_at`  int unsigned                                           NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    `active_unique_guard` tinyint unsigned GENERATED ALWAYS AS (CASE WHEN `deleted_at` = 0 THEN 1 ELSE NULL END) STORED COMMENT '未删除时为 1，已删除时为 NULL，使唯一约束仅作用于未删除记录',
    PRIMARY KEY (`id`) USING BTREE,
    KEY `idx_name_deleted_at` (`name`, `deleted_at`),
    KEY `idx_is_system_deleted_at` (`is_system`, `deleted_at`),
    KEY `idx_pid_deleted_at_sort_id` (`pid`, `deleted_at`, `sort`, `id`),
    KEY `idx_pids_deleted_at` (`pids`, `deleted_at`),
    UNIQUE KEY `uniq_code_active` (`code`, `active_unique_guard`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_bin
  ROW_FORMAT = DYNAMIC COMMENT ='组织树中的一个部门及其上级关系';

-- 创建角色表
CREATE TABLE IF NOT EXISTS `role`
(
    `id`          int unsigned                                           NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `code`        varchar(60) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT '' COMMENT '角色业务编码',
    `is_system`   tinyint                                                NOT NULL DEFAULT '0' COMMENT '系统内置标记，0=否，1=是',
    `name`        varchar(60) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT '' COMMENT '角色名称',
    `description` varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '描述',
    `sort`        mediumint                                              NOT NULL DEFAULT '0' COMMENT '展示顺序，默认按值从大到小排列',
    `status`      tinyint                                                NOT NULL DEFAULT '0' COMMENT '启用状态，0=停用，1=启用',
    `data_scope`  tinyint unsigned                                       NOT NULL DEFAULT '3' COMMENT '角色数据权限，1=全部，2=本部门及下级，3=本部门，4=仅本人，5=自定义部门',
    `created_at`  datetime                                                        DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`  datetime                                                        DEFAULT NULL COMMENT '最近更新时间',
    `deleted_at`  int unsigned                                           NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    `active_unique_guard` tinyint unsigned GENERATED ALWAYS AS (CASE WHEN `deleted_at` = 0 THEN 1 ELSE NULL END) STORED COMMENT '未删除时为 1，已删除时为 NULL，使唯一约束仅作用于未删除记录',
    PRIMARY KEY (`id`) USING BTREE,
    KEY `idx_name_deleted_at` (`name`, `deleted_at`),
    KEY `idx_is_system_deleted_at` (`is_system`, `deleted_at`),
    KEY `idx_status_deleted_at` (`status`, `deleted_at`),
    KEY `idx_deleted_at_sort_id` (`deleted_at`, `sort`, `id`),
    UNIQUE KEY `uniq_code_active` (`code`, `active_unique_guard`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_bin
  ROW_FORMAT = DYNAMIC COMMENT ='可授予管理员、部门或岗位的角色及其数据权限范围';

-- 新建角色自定义数据权限部门关联表
CREATE TABLE IF NOT EXISTS `role_data_scope_dept`
(
    `id`         int unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `role_id`    int unsigned NOT NULL DEFAULT '0' COMMENT '角色ID',
    `dept_id`    int unsigned NOT NULL DEFAULT '0' COMMENT '部门ID',
    `created_at` datetime              DEFAULT NULL COMMENT '记录创建时间',
    `updated_at` datetime              DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`) USING BTREE,
    UNIQUE KEY `uniq_role_dept` (`role_id`, `dept_id`),
    KEY `idx_dept_id` (`dept_id`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_bin
  ROW_FORMAT = DYNAMIC COMMENT ='自定义数据权限角色获准访问的一个部门';

-- 创建用户部门映射表
CREATE TABLE IF NOT EXISTS `admin_user_department_map`
(
    `id`         int unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `uid`        int unsigned NOT NULL DEFAULT '0' COMMENT 'admin_users表id',
    `dept_id`    int unsigned NOT NULL DEFAULT '0' COMMENT '部门id，department表id',
    `is_admin`   tinyint      NOT NULL DEFAULT '0' COMMENT '部门成员身份，0=普通成员，1=部门管理员',
    `created_at` datetime              DEFAULT NULL COMMENT '记录创建时间',
    `updated_at` datetime              DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`) USING BTREE,
    UNIQUE KEY `idx_uid_dept_id` (`uid`, `dept_id`),
    KEY `idx_dept_id_uid` (`dept_id`, `uid`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_bin
  ROW_FORMAT = DYNAMIC COMMENT ='一名管理员在一个部门的成员身份及管理标记';

-- 创建菜单权限映射表
CREATE TABLE IF NOT EXISTS `menu_api_map`
(
    `id`         int unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `menu_id`    int unsigned NOT NULL DEFAULT '0' COMMENT '菜单id,对应menu表id',
    `api_id`     int unsigned NOT NULL DEFAULT '0' COMMENT '接口id,对应api表id',
    `is_default` tinyint      NOT NULL DEFAULT '0' COMMENT '绑定来源，0=人工绑定，1=系统默认绑定',
    `created_at` datetime              DEFAULT NULL COMMENT '记录创建时间',
    `updated_at` datetime              DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`) USING BTREE,
    UNIQUE KEY `idx_menu_id_api_id` (`menu_id`, `api_id`),
    KEY `idx_is_default` (`is_default`),
    KEY `idx_api_id_menu_id` (`api_id`, `menu_id`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_bin
  ROW_FORMAT = DYNAMIC COMMENT ='一个菜单节点与一个接口权限的绑定';

-- menu_api_map 维护菜单与 API 的静态关系。
-- api 表由 `go-layout command api-route` 或 `init-system` 写入后，
-- 默认菜单与 API 的初始绑定由 Go 初始化逻辑幂等补齐。

-- 创建角色菜单映射表
CREATE TABLE IF NOT EXISTS `role_menu_map`
(
    `id`         int unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `role_id`    int unsigned NOT NULL DEFAULT '0' COMMENT '角色id,对应roles表id',
    `menu_id`    int unsigned NOT NULL DEFAULT '0' COMMENT '菜单id,对应menu表id',
    `created_at` datetime              DEFAULT NULL COMMENT '记录创建时间',
    `updated_at` datetime              DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`) USING BTREE,
    UNIQUE KEY `idx_role_id_menu_id` (`role_id`, `menu_id`),
    KEY `idx_menu_id_role_id` (`menu_id`, `role_id`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_bin
  ROW_FORMAT = DYNAMIC COMMENT ='一个角色直接获授的菜单节点';

-- 创建用户菜单映射表
CREATE TABLE IF NOT EXISTS `admin_user_menu_map`
(
    `id`         int unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `uid`        int unsigned NOT NULL DEFAULT '0' COMMENT 'uid,admin_users表id',
    `menu_id`    int unsigned NOT NULL DEFAULT '0' COMMENT '菜单id',
    `created_at` datetime              DEFAULT NULL COMMENT '记录创建时间',
    `updated_at` datetime              DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`) USING BTREE,
    UNIQUE KEY `idx_uid_menu_id` (`uid`, `menu_id`),
    KEY `idx_menu_id_uid` (`menu_id`, `uid`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_bin
  ROW_FORMAT = DYNAMIC COMMENT ='一名管理员直接绑定的菜单节点';

-- 创建部门角色映射表
CREATE TABLE IF NOT EXISTS `department_role_map`
(
    `id`         int unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `dept_id`    int unsigned NOT NULL DEFAULT '0' COMMENT '部门id,对应department表id',
    `role_id`    int unsigned NOT NULL DEFAULT '0' COMMENT '角色id,对应roles表id',
    `created_at` datetime              DEFAULT NULL COMMENT '记录创建时间',
    `updated_at` datetime              DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`) USING BTREE,
    UNIQUE KEY `idx_dept_id_role_id` (`dept_id`, `role_id`),
    KEY `idx_role_id_dept_id` (`role_id`, `dept_id`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_bin
  ROW_FORMAT = DYNAMIC COMMENT ='一个部门直接绑定的角色';

-- 创建用户角色映射表
CREATE TABLE IF NOT EXISTS `admin_user_role_map`
(
    `id`         int unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `uid`        int unsigned NOT NULL DEFAULT '0' COMMENT 'uid,admin_users表id',
    `role_id`    int unsigned NOT NULL DEFAULT '0' COMMENT '角色id',
    `created_at` datetime              DEFAULT NULL COMMENT '记录创建时间',
    `updated_at` datetime              DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`) USING BTREE,
    UNIQUE KEY `idx_uid_role_id` (`uid`, `role_id`),
    KEY `idx_role_id_uid` (`role_id`, `uid`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_bin
  ROW_FORMAT = DYNAMIC COMMENT ='一名管理员直接绑定的角色';

-- 创建产品表（示例：演示数据权限接入）
CREATE TABLE IF NOT EXISTS `product`
(
    `id`          int unsigned     NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `name`        varchar(200)     NOT NULL DEFAULT '' COMMENT '产品名称',
    `description` text COMMENT '产品描述',
    `price`       bigint           NOT NULL DEFAULT '0' COMMENT '价格(分)',
    `status`      tinyint unsigned NOT NULL DEFAULT '1' COMMENT '启用状态，0=停用，1=启用',
    `dept_id`     int unsigned     NOT NULL DEFAULT '0' COMMENT '归属部门ID',
    `created_by`  int unsigned     NOT NULL DEFAULT '0' COMMENT '创建者UID',
    `created_at`  datetime                 DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`  datetime                 DEFAULT NULL COMMENT '最近更新时间',
    `deleted_at`  int unsigned     NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    PRIMARY KEY (`id`),
    KEY `idx_dept_id` (`dept_id`),
    KEY `idx_created_by` (`created_by`),
    KEY `idx_status_deleted_at` (`status`, `deleted_at`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_bin
  ROW_FORMAT = DYNAMIC COMMENT ='数据权限示例中由管理员及部门归属的一项产品';

-- 创建管理员登录日志表
CREATE TABLE IF NOT EXISTS `admin_login_logs`
(
    `id`                 bigint unsigned  NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `uid`                int unsigned     NOT NULL DEFAULT '0' COMMENT '用户ID（登录失败时为0）',
    `username`           varchar(50)      NOT NULL DEFAULT '' COMMENT '登录账号',
    `jwt_id`             char(36)         NOT NULL DEFAULT '' COMMENT 'JWT唯一标识(jti claim)',
    `access_token`       text                      DEFAULT NULL COMMENT '访问令牌（加密保存）',
    `refresh_token`      text                      DEFAULT NULL COMMENT '刷新令牌（加密保存）',
    `token_hash`         char(64)         NOT NULL DEFAULT '' COMMENT 'Token的SHA256哈希值',
    `refresh_token_hash` char(64)         NOT NULL DEFAULT '' COMMENT 'Refresh Token的哈希值',
    `ip`                 varchar(45)      NOT NULL DEFAULT '' COMMENT '登录IP(支持IPv6)',
    `user_agent`         varchar(1024)    NOT NULL DEFAULT '' COMMENT '用户代理（浏览器/设备信息）',
    `os`                 varchar(50)      NOT NULL DEFAULT '' COMMENT '操作系统',
    `browser`            varchar(50)      NOT NULL DEFAULT '' COMMENT '浏览器',
    `execution_time`     int(11)          NOT NULL DEFAULT '0' COMMENT '登录耗时（毫秒）',
    `login_status`       tinyint(1)       NOT NULL DEFAULT '1' COMMENT '登录状态：1=成功, 0=失败',
    `login_fail_reason`  varchar(255)     NOT NULL DEFAULT '' COMMENT '登录失败原因',
    `type`               tinyint(1)       NOT NULL DEFAULT '1' COMMENT '登录操作，1=密码登录，2=刷新令牌，3=短信验证码登录',
    `is_revoked`         tinyint(1)       NOT NULL DEFAULT '0' COMMENT '是否被撤销：0=否, 1=是',
    `revoked_code`       tinyint(1)       NOT NULL DEFAULT '0' COMMENT '会话撤销原因，0=未记录，1=主动登出，2=系统强制下线，3=刷新令牌，4=禁用设备会话，5=其他，6=本人修改密码或换绑手机号，7=管理员修改密码',
    `revoked_reason`     varchar(255)     NOT NULL DEFAULT '' COMMENT '撤销原因',
    `revoked_at`         datetime                  DEFAULT NULL COMMENT '撤销时间',
    `token_expires`      datetime                  DEFAULT NULL COMMENT 'Token过期时间',
    `refresh_expires`    datetime                  DEFAULT NULL COMMENT 'Refresh Token过期时间',
    `created_at`         datetime                  DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`         datetime                  DEFAULT NULL COMMENT '最近更新时间',
    `deleted_at`         int unsigned     NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    `session_id`         char(36)         NOT NULL DEFAULT '' COMMENT '同一设备登录期间跨令牌刷新保持不变的会话 ID，空表示未关联成功会话',
    `idle_expires_at`    bigint           NOT NULL DEFAULT '0' COMMENT '闲置截止 Unix 秒，0=未记录',
    `session_expires_at` bigint           NOT NULL DEFAULT '0' COMMENT '首次登录决定的绝对截止 Unix 秒，0=未记录',
    `access_seconds`     int unsigned     NOT NULL DEFAULT '0' COMMENT '登录时确定的访问令牌及闲置时长（秒）',
    `refresh_seconds`    int unsigned     NOT NULL DEFAULT '0' COMMENT '登录时确定的刷新令牌时长（秒）',
    `warning_seconds`    int unsigned     NOT NULL DEFAULT '0' COMMENT '退出前提醒提前量（秒），0=不提醒',
    PRIMARY KEY (`id`),
    KEY `aall_created_at` (`created_at`),
    KEY `aall_deleted_at_created_at` (`deleted_at`, `created_at`),
    KEY `aall_login_status_deleted_at_created_at` (`login_status`, `deleted_at`, `created_at`),
    KEY `aall_deleted_at_is_revoked_revoked_at` (`deleted_at`, `is_revoked`, `revoked_at`),
    KEY `aall_uid_deleted_at_is_revoked_login_status_token_expires` (`uid`, `deleted_at`, `is_revoked`, `login_status`, `token_expires`),
    KEY `aall_jwt_id_deleted_at_is_revoked` (`jwt_id`, `deleted_at`, `is_revoked`),
    KEY `idx_refresh_session` (`refresh_token_hash`, `deleted_at`, `is_revoked`, `login_status`),
    KEY `aall_session_list` (`deleted_at`, `login_status`, `is_revoked`, `created_at`, `id`),
    KEY `aall_uid_session_id` (`uid`, `session_id`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一次管理员登录或令牌刷新记录，成功签发的会话同时记录撤销状态';

-- 创建登录安全状态表
CREATE TABLE IF NOT EXISTS `login_security_state`
(
    `id`             int unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `username`       varchar(50)  NOT NULL DEFAULT '' COMMENT '登录账号',
    `fail_count`     int unsigned NOT NULL DEFAULT '0' COMMENT '连续失败次数',
    `lock_until`     datetime              DEFAULT NULL COMMENT '锁定截止时间',
    `last_failed_at` datetime              DEFAULT NULL COMMENT '最近失败时间',
    `created_at`     datetime              DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`     datetime              DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`),
    UNIQUE KEY `lss_username` (`username`),
    KEY `lss_lock_until` (`lock_until`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一个登录账号的连续失败次数与临时锁定期限';

-- 创建请求日志表
CREATE TABLE IF NOT EXISTS `request_logs`
(
    `id`              bigint(20)   NOT NULL AUTO_INCREMENT COMMENT '日志ID',
    `request_id`      varchar(64)  NOT NULL DEFAULT '' COMMENT '请求唯一标识',
    `jwt_id`          varchar(36)  NOT NULL DEFAULT '' COMMENT '请求授权的jwtId',
    `operator_id`     bigint(20) unsigned NOT NULL DEFAULT '0' COMMENT '操作ID（用户ID）',
    `ip`              varchar(45)  NOT NULL DEFAULT '' COMMENT '客户端IP地址',
    `user_agent`      varchar(1024) NOT NULL DEFAULT '' COMMENT '用户代理（浏览器/设备信息）',
    `os`             varchar(50)  NOT NULL DEFAULT '' COMMENT '操作系统',
    `browser`        varchar(50)  NOT NULL DEFAULT '' COMMENT '浏览器',
    `request_kind` tinyint unsigned NOT NULL DEFAULT 1 COMMENT '请求类型：1=HTTP，2=WebSocket',
    `method`          varchar(10)  NOT NULL DEFAULT '' COMMENT 'HTTP请求方法（GET/POST等）',
    `base_url`        varchar(160) NOT NULL DEFAULT '' COMMENT '请求基础URL',
    `operation_name`  varchar(255) NOT NULL DEFAULT '' COMMENT '操作名称',
    `operation_status` int(11) NOT NULL DEFAULT '0' COMMENT '操作结果，0=成功；统一响应记录业务码，未包装的 HTTP 4xx/5xx 响应记录 HTTP 状态码',
    `is_high_risk`    tinyint(1)    NOT NULL DEFAULT '0' COMMENT '是否高危操作，0=否，1=是',
    `operator_account` varchar(50) NOT NULL DEFAULT '' COMMENT '操作账号',
    `operator_name`   varchar(50)  NOT NULL DEFAULT '' COMMENT '操作人员',
    `request_headers` text                  DEFAULT NULL COMMENT '请求头（JSON格式）',
    `request_query`   text                  DEFAULT NULL COMMENT '请求参数',
    `request_body`    text                  DEFAULT NULL COMMENT '请求体',
    `change_diff`     longtext              DEFAULT NULL COMMENT '关键变更前后差异（JSON）',
    `response_status` int(11)      NOT NULL DEFAULT '0' COMMENT '响应状态码',
    `response_body`   text                  DEFAULT NULL COMMENT '响应体',
    `response_header` text                  DEFAULT NULL COMMENT '响应头',
    `execution_time_us` bigint NOT NULL DEFAULT '0' COMMENT '执行时间（微秒，统一单位）',
    `execution_time_scope` tinyint unsigned NOT NULL DEFAULT 1 COMMENT '耗时口径：1=请求，2=连接，3=无有效计时',
    `created_at`      datetime              DEFAULT NULL COMMENT '创建时间',
    `updated_at`      datetime              DEFAULT NULL COMMENT '更新时间',
    PRIMARY KEY (`id`),
    UNIQUE KEY `rl_request_id` (`request_id`),
    KEY `rl_operator_id_created_at` (`operator_id`, `created_at`),
    KEY `rl_base_url_method_created_at` (`base_url`, `method`, `created_at`),
    KEY `rl_operation_status_created_at` (`operation_status`, `created_at`),
    KEY `rl_created_at` (`created_at`),
    KEY `rl_is_high_risk_created_at` (`is_high_risk`, `created_at`),
    KEY `rl_execution_time_scope_created_at` (`execution_time_scope`, `created_at`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一次 HTTP 请求或 WebSocket 连接的审计记录';


CREATE TABLE IF NOT EXISTS `casbin_rule`
(
    `id`    bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `ptype` varchar(100) DEFAULT NULL COMMENT '当前模型的规则类型，p=接口访问策略，g=角色关系',
    `v0`    varchar(100) DEFAULT NULL COMMENT '规则第一项，p 为权限主体，g 为关系主体',
    `v1`    varchar(100) DEFAULT NULL COMMENT '规则第二项，p 为接口路由，g 为授予的角色',
    `v2`    varchar(100) DEFAULT NULL COMMENT '规则第三项，p 为 HTTP 方法，当前 g 规则不使用',
    `v3`    varchar(100) DEFAULT NULL COMMENT '第四个策略参数，当前模型未使用',
    `v4`    varchar(100) DEFAULT NULL COMMENT '第五个策略参数，当前模型未使用',
    `v5`    varchar(100) DEFAULT NULL COMMENT '第六个策略参数，当前模型未使用',
    PRIMARY KEY (`id`),
    UNIQUE KEY `idx_casbin_rule` (`ptype`, `v0`, `v1`, `v2`, `v3`, `v4`, `v5`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_0900_ai_ci COMMENT ='Casbin 模型中的一条策略或角色关系';

CREATE TABLE IF NOT EXISTS `permission_policy_versions`
(
    `id`         tinyint unsigned NOT NULL COMMENT '全局版本记录，固定为 1',
    `version`    bigint unsigned NOT NULL DEFAULT '1' COMMENT '授权变更事务提交后各实例可见的策略版本号',
    `updated_at` datetime        NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '最近更新时间',
    PRIMARY KEY (`id`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='供各服务实例核对授权快照的全局版本，固定一行';

CREATE TABLE IF NOT EXISTS `upload_files`
(
    `id`          int unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `file_object_id` int unsigned NOT NULL DEFAULT '0' COMMENT '物理对象ID',
    `uid`         int unsigned NOT NULL DEFAULT '0' COMMENT '用户ID',
    `folder_id`   int unsigned NOT NULL DEFAULT '0' COMMENT '逻辑目录ID',
    `logical_path` varchar(1024) NOT NULL DEFAULT '/' COMMENT '逻辑路径快照',
    `display_name` varchar(255) NOT NULL DEFAULT '' COMMENT '展示名称',
    `origin_name` varchar(255) NOT NULL DEFAULT '' COMMENT '文件源名称',
    `name`        varchar(255) NOT NULL DEFAULT '' COMMENT '文件名称（UUID+扩展名）',
    `path`        varchar(255) NOT NULL DEFAULT '' COMMENT '文件相对路径（相对于storage/public或storage/private）',
    `size`        bigint unsigned NOT NULL DEFAULT '0' COMMENT '文件大小（字节）',
    `ext`         varchar(20)  NOT NULL DEFAULT '' COMMENT '文件扩展名',
    `hash`        varchar(64)  NOT NULL DEFAULT '' COMMENT '文件SHA256哈希值（用于去重）',
    `uuid`        varchar(32)  NOT NULL DEFAULT '' COMMENT '文件UUID（用于URL访问，32位十六进制字符串，不带连字符）',
    `mime_type`   varchar(100) NOT NULL DEFAULT '' COMMENT 'MIME类型（如：image/jpeg, application/pdf）',
    `file_type` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '文件类别：0=未指定，1=图片，2=PDF，3=Word，4=Excel，5=PPT，6=压缩包，7=文本，8=音频，9=视频，10=其他',
    `is_public`   tinyint      NOT NULL DEFAULT '0' COMMENT '公开访问标记，0=私有，1=公开',
    `storage_driver` varchar(20)  NOT NULL DEFAULT 'local' COMMENT '存储驱动注册名，内置 local=本地存储，aliyun_oss=阿里云 OSS',
    `storage_base` varchar(512) NOT NULL DEFAULT '' COMMENT '存储基础位置',
    `bucket`      varchar(128) NOT NULL DEFAULT '' COMMENT '存储桶',
    `storage_path` varchar(512) NOT NULL DEFAULT '' COMMENT '实际存储路径',
    `object_key`  varchar(512) NOT NULL DEFAULT '' COMMENT '对象key',
    `etag`        varchar(128) NOT NULL DEFAULT '' COMMENT '对象ETag',
    `storage_status` tinyint unsigned NOT NULL DEFAULT 3 COMMENT '关联物理对象时保存的状态，2=上传中，3=已存储，4=删除失败，11=对象缺失',
    `upload_source` tinyint unsigned NOT NULL DEFAULT 1 COMMENT '文件来源，1=经后端上传，2=客户端直传（含普通和分片），3=系统生成',
    `upload_scene` varchar(60) NOT NULL DEFAULT '' COMMENT '调用方提供的业务场景编码，例如 export 表示导出文件',
    `upload_status` tinyint unsigned NOT NULL DEFAULT 3 COMMENT '逻辑文件上传状态，1=待上传，3=已上传，4=失败。现有上传完成后才创建逻辑文件，写入 3',
    `expires_at`  datetime              DEFAULT NULL COMMENT '过期删除时间',
    `last_accessed_at` datetime DEFAULT NULL COMMENT '最后访问时间',
    `deleted_by`  int unsigned NOT NULL DEFAULT '0' COMMENT '删除人',
    `deleted_reason` varchar(255) NOT NULL DEFAULT '' COMMENT '删除原因',
    `created_at`  datetime              DEFAULT NULL COMMENT '创建时间',
    `updated_at`  datetime              DEFAULT NULL COMMENT '更新时间',
    `deleted_at`  int unsigned NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    `active_unique_guard` tinyint unsigned GENERATED ALWAYS AS (CASE WHEN `deleted_at` = 0 THEN 1 ELSE NULL END) STORED COMMENT '未删除时为 1，已删除时为 NULL，使唯一约束仅作用于未删除记录',
    PRIMARY KEY (`id`),
    KEY `idx_file_object_id` (`file_object_id`),
    KEY `idx_hash_is_public` (`hash`, `is_public`),
    KEY `idx_storage_driver_status` (`storage_driver`, `storage_status`),
    KEY `idx_deleted_at_created_at` (`deleted_at`, `created_at`),
    UNIQUE KEY `idx_uuid` (`uuid`),
    KEY `idx_is_public_uuid` (`is_public`, `uuid`),
    UNIQUE KEY `uniq_folder_name_active` (`folder_id`, `origin_name`, `active_unique_guard`),
    KEY `idx_uid_deleted_created_at` (`uid`, `deleted_at`, `created_at`, `id`),
    KEY `idx_folder_deleted_created_at` (`folder_id`, `deleted_at`, `created_at`, `id`),
    KEY `idx_file_type_deleted_created_at` (`file_type`, `deleted_at`, `created_at`, `id`),
    KEY `idx_expires_at_id` (`expires_at`, `id`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一次业务上传或生成的逻辑文件，可与其他文件共用物理对象';

CREATE TABLE IF NOT EXISTS `upload_file_folders`
(
    `id`           int unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `parent_id`    int unsigned NOT NULL DEFAULT '0' COMMENT '父目录ID',
    `name`         varchar(120) NOT NULL DEFAULT '' COMMENT '目录名称',
    `logical_path` varchar(1024) NOT NULL DEFAULT '/' COMMENT '逻辑路径',
    `sort`         int NOT NULL DEFAULT '0' COMMENT '同级文件目录按 sort 降序，同值按 ID 升序',
    `is_hidden`    tinyint unsigned NOT NULL DEFAULT '0' COMMENT '目录是否隐藏，0=否，1=是',
    `created_by`   int unsigned NOT NULL DEFAULT '0' COMMENT '创建人',
    `updated_by`   int unsigned NOT NULL DEFAULT '0' COMMENT '更新人',
    `created_at`   datetime DEFAULT NULL COMMENT '创建时间',
    `updated_at`   datetime DEFAULT NULL COMMENT '更新时间',
    `deleted_at`   int unsigned NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    `active_unique_guard` tinyint unsigned GENERATED ALWAYS AS (CASE WHEN `deleted_at` = 0 THEN 1 ELSE NULL END) STORED COMMENT '未删除时为 1，已删除时为 NULL，使唯一约束仅作用于未删除记录',
    PRIMARY KEY (`id`),
    KEY `idx_parent_sort` (`parent_id`, `sort`, `id`),
    KEY `idx_logical_path` (`logical_path`(191)),
    UNIQUE KEY `uniq_parent_name_active` (`parent_id`, `name`, `active_unique_guard`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='文件管理器中的一个逻辑目录';

CREATE TABLE IF NOT EXISTS `upload_file_references`
(
    `id`          int unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `file_id`     int unsigned NOT NULL DEFAULT '0' COMMENT 'upload_files.id',
    `uuid`        varchar(32)  NOT NULL DEFAULT '' COMMENT '文件UUID',
    `owner_type`  varchar(60)  NOT NULL DEFAULT '' COMMENT '引用对象类型',
    `owner_id`    int unsigned NOT NULL DEFAULT '0' COMMENT '引用对象ID',
    `owner_field` varchar(60)  NOT NULL DEFAULT '' COMMENT '引用字段',
    `created_at`  datetime DEFAULT NULL COMMENT '创建时间',
    `updated_at`  datetime DEFAULT NULL COMMENT '更新时间',
    PRIMARY KEY (`id`),
    UNIQUE KEY `uniq_owner_file_field` (`owner_type`, `owner_id`, `owner_field`, `file_id`),
    KEY `idx_file_id` (`file_id`),
    KEY `idx_uuid` (`uuid`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一个业务对象的一个字段对逻辑文件的引用';

CREATE TABLE IF NOT EXISTS `sys_config`
(
    `id`           int unsigned                                           NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `config_key`   varchar(100) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '参数键名',
    `config_value` text                                                            DEFAULT NULL COMMENT '参数值',
    `value_type` tinyint unsigned NOT NULL DEFAULT 1 COMMENT '配置值类型：1=字符串，2=数字，3=布尔，4=JSON',
    `group_code`   varchar(60) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT 'default' COMMENT '参数分组',
    `is_system`    tinyint unsigned                                       NOT NULL DEFAULT '0' COMMENT '系统内置标记，0=否，1=是',
    `is_sensitive` tinyint unsigned                                       NOT NULL DEFAULT '0' COMMENT '是否敏感配置，0=否，1=是',
    `is_visible`   tinyint unsigned                                       NOT NULL DEFAULT '1' COMMENT '是否在系统参数页展示，0=否，1=是',
    `manage_tab`   varchar(60)                                            NOT NULL DEFAULT '' COMMENT '专属配置Tab',
    `status`       tinyint unsigned                                       NOT NULL DEFAULT '1' COMMENT '启用状态，0=停用，1=启用',
    `sort`         int unsigned                                           NOT NULL DEFAULT '0' COMMENT '展示顺序，默认按值从大到小排列',
    `remark`       varchar(255)                                           NOT NULL DEFAULT '' COMMENT '备注',
    `created_at`   datetime                                                        DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`   datetime                                                        DEFAULT NULL COMMENT '最近更新时间',
    `deleted_at`   int unsigned                                           NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    `active_unique_guard` tinyint unsigned GENERATED ALWAYS AS (CASE WHEN `deleted_at` = 0 THEN 1 ELSE NULL END) STORED COMMENT '未删除时为 1，已删除时为 NULL，使唯一约束仅作用于未删除记录',
    PRIMARY KEY (`id`) USING BTREE,
    KEY `idx_group_status_deleted_at_sort` (`group_code`, `status`, `deleted_at`, `sort`) USING BTREE,
    KEY `idx_visible_deleted_at_sort` (`is_visible`, `deleted_at`, `sort`) USING BTREE,
    KEY `idx_status_deleted_at` (`status`, `deleted_at`) USING BTREE,
    UNIQUE KEY `uniq_config_key_active` (`config_key`, `active_unique_guard`) USING BTREE
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='由配置键标识的一项系统参数及其值';

CREATE TABLE IF NOT EXISTS `sys_dict_type`
(
    `id`          int unsigned                                           NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `type_code`   varchar(100) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '字典类型编码',
    `is_system`   tinyint unsigned                                       NOT NULL DEFAULT '0' COMMENT '系统内置标记，0=否，1=是',
    `status`      tinyint unsigned                                       NOT NULL DEFAULT '1' COMMENT '启用状态，0=停用，1=启用',
    `sort`        int unsigned                                           NOT NULL DEFAULT '0' COMMENT '展示顺序，默认按值从大到小排列',
    `remark`      varchar(255)                                           NOT NULL DEFAULT '' COMMENT '备注',
    `created_at`  datetime                                                        DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`  datetime                                                        DEFAULT NULL COMMENT '最近更新时间',
    `deleted_at`  int unsigned                                           NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    `active_unique_guard` tinyint unsigned GENERATED ALWAYS AS (CASE WHEN `deleted_at` = 0 THEN 1 ELSE NULL END) STORED COMMENT '未删除时为 1，已删除时为 NULL，使唯一约束仅作用于未删除记录',
    PRIMARY KEY (`id`) USING BTREE,
    KEY `idx_status_deleted_at_sort` (`status`, `deleted_at`, `sort`) USING BTREE,
    UNIQUE KEY `uniq_type_code_active` (`type_code`, `active_unique_guard`) USING BTREE
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一组字典项所属的字典类型';

CREATE TABLE IF NOT EXISTS `sys_dict_item`
(
    `id`         int unsigned                                           NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `type_code`  varchar(100) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT '' COMMENT '字典类型编码',
    `value`      varchar(100) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin DEFAULT NULL COMMENT '自定义字典和 HTTP 方法的文本值，数字字典为 NULL',
    `number_value` tinyint unsigned DEFAULT NULL COMMENT '内置数字字典的实际编号，文本字典为 NULL',
    `color`      varchar(30)                                            NOT NULL DEFAULT '' COMMENT '展示颜色',
    `tag_type`   varchar(30)                                            NOT NULL DEFAULT '' COMMENT '前端标签类型',
    `is_default` tinyint unsigned                                       NOT NULL DEFAULT '0' COMMENT '是否为默认选项，0=否，1=是',
    `is_system`  tinyint unsigned                                       NOT NULL DEFAULT '0' COMMENT '系统内置标记，0=否，1=是',
    `status`     tinyint unsigned                                       NOT NULL DEFAULT '1' COMMENT '启用状态，0=停用，1=启用',
    `sort`       int unsigned                                           NOT NULL DEFAULT '0' COMMENT '展示顺序，默认按值从大到小排列',
    `remark`     varchar(255)                                           NOT NULL DEFAULT '' COMMENT '备注',
    `created_at` datetime                                                        DEFAULT NULL COMMENT '记录创建时间',
    `updated_at` datetime                                                        DEFAULT NULL COMMENT '最近更新时间',
    `deleted_at` int unsigned                                           NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    `active_unique_guard` tinyint unsigned GENERATED ALWAYS AS (CASE WHEN `deleted_at` = 0 THEN 1 ELSE NULL END) STORED COMMENT '未删除时为 1，已删除时为 NULL，使唯一约束仅作用于未删除记录',
    PRIMARY KEY (`id`) USING BTREE,
    KEY `idx_type_status_deleted_at_sort` (`type_code`, `status`, `deleted_at`, `sort`) USING BTREE,
    KEY `idx_status_deleted_at` (`status`, `deleted_at`) USING BTREE,
    UNIQUE KEY `uniq_type_value_active` (`type_code`, `value`, `active_unique_guard`) USING BTREE,
    UNIQUE KEY `uniq_type_number_value_active` (`type_code`, `number_value`, `active_unique_guard`) USING BTREE,
    CONSTRAINT `chk_dict_item_value` CHECK ((`value` IS NULL) <> (`number_value` IS NULL))
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一种字典类型中的一个文本或数值选项';

CREATE TABLE IF NOT EXISTS `sys_config_i18n`
(
    `id`          int unsigned                                           NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `config_id`   int unsigned                                           NOT NULL DEFAULT '0' COMMENT '系统参数ID',
    `locale`      varchar(20) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT '' COMMENT '语言编码',
    `config_name` varchar(100)                                           NOT NULL DEFAULT '' COMMENT '参数名称',
    `created_at`  datetime                                                        DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`  datetime                                                        DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`) USING BTREE,
    UNIQUE KEY `uniq_config_id_locale` (`config_id`, `locale`) USING BTREE,
    KEY `idx_locale_config_name` (`locale`, `config_name`) USING BTREE
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一项系统参数在一种语言下的名称';

CREATE TABLE IF NOT EXISTS `sys_dict_type_i18n`
(
    `id`           int unsigned                                           NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `dict_type_id` int unsigned                                           NOT NULL DEFAULT '0' COMMENT '字典类型ID',
    `locale`       varchar(20) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT '' COMMENT '语言编码',
    `type_name`    varchar(100)                                           NOT NULL DEFAULT '' COMMENT '字典类型名称',
    `created_at`   datetime                                                        DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`   datetime                                                        DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`) USING BTREE,
    UNIQUE KEY `uniq_dict_type_id_locale` (`dict_type_id`, `locale`) USING BTREE,
    KEY `idx_locale_type_name` (`locale`, `type_name`) USING BTREE
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一种字典类型在一种语言下的名称';

CREATE TABLE IF NOT EXISTS `sys_dict_item_i18n`
(
    `id`           int unsigned                                           NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `dict_item_id` int unsigned                                           NOT NULL DEFAULT '0' COMMENT '字典项ID',
    `locale`       varchar(20) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin  NOT NULL DEFAULT '' COMMENT '语言编码',
    `label`        varchar(100)                                           NOT NULL DEFAULT '' COMMENT '字典标签',
    `created_at`   datetime                                                        DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`   datetime                                                        DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`) USING BTREE,
    UNIQUE KEY `uniq_dict_item_id_locale` (`dict_item_id`, `locale`) USING BTREE,
    KEY `idx_locale_label` (`locale`, `label`) USING BTREE
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一个字典项在一种语言下的展示标签';

CREATE TABLE IF NOT EXISTS `task_definitions`
(
    `id`             int unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `code`           varchar(120) NOT NULL DEFAULT '' COMMENT '任务唯一编码',
    `name`           varchar(120) NOT NULL DEFAULT '' COMMENT '任务名称',
    `kind` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '任务类型：0=未指定，1=异步，2=定时',
    `queue`          varchar(60)  NOT NULL DEFAULT '' COMMENT '队列名称',
    `cron_spec`      varchar(120) NOT NULL DEFAULT '' COMMENT 'Cron 表达式',
    `handler`        varchar(255) NOT NULL DEFAULT '' COMMENT '处理器标识',
    `status`         tinyint(1)   NOT NULL DEFAULT '1' COMMENT '启用状态，0=停用，1=启用',
    `allow_manual`   tinyint(1)   NOT NULL DEFAULT '0' COMMENT '手动触发开关，0=禁止，1=允许',
    `allow_retry`    tinyint(1)   NOT NULL DEFAULT '1' COMMENT '手动重试开关，0=禁止，1=允许',
    `is_high_risk`   tinyint(1)   NOT NULL DEFAULT '0' COMMENT '是否高危任务，0=否，1=是',
    `record_success_mode` tinyint unsigned NOT NULL DEFAULT 1 COMMENT '成功明细记录策略：1=全量，2=比例采样，3=按间隔，4=不记录',
    `record_success_rate` tinyint unsigned NOT NULL DEFAULT '100' COMMENT '成功明细采样百分比，0 至 100，仅比例采样模式使用',
    `record_success_interval_seconds` int unsigned NOT NULL DEFAULT '0' COMMENT '成功明细最小记录间隔秒',
    `record_detail_on_manual` tinyint(1) NOT NULL DEFAULT '1' COMMENT '手动触发时是否强制保留明细，0=否，1=是',
    `record_detail_on_failure` tinyint(1) NOT NULL DEFAULT '1' COMMENT '失败类结果是否强制保留明细，0=否，1=是',
    `remark`         varchar(255) NOT NULL DEFAULT '' COMMENT '备注',
    `created_at`     datetime             DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`     datetime             DEFAULT NULL COMMENT '最近更新时间',
    `deleted_at`     int unsigned NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    `active_unique_guard` tinyint unsigned GENERATED ALWAYS AS (CASE WHEN `deleted_at` = 0 THEN 1 ELSE NULL END) STORED COMMENT '未删除时为 1，已删除时为 NULL，使唯一约束仅作用于未删除记录',
    PRIMARY KEY (`id`),
    KEY `td_kind_status_deleted_at` (`kind`, `status`, `deleted_at`),
    UNIQUE KEY `td_code_active` (`code`, `active_unique_guard`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一项异步或定时任务的配置及执行明细保留策略';

CREATE TABLE IF NOT EXISTS `task_runs`
(
    `id`              bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `task_code`       varchar(120)    NOT NULL DEFAULT '' COMMENT '任务唯一编码',
    `kind` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '任务类型：0=未指定，1=异步，2=定时',
    `source` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '任务来源：0=未指定，1=队列，2=定时，3=手动',
    `source_id`       varchar(120)    NOT NULL DEFAULT '' COMMENT '来源任务ID，如 Asynq task id',
    `queue`           varchar(60)     NOT NULL DEFAULT '' COMMENT '队列名称',
    `trigger_user_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '触发人ID',
    `trigger_account` varchar(60)     NOT NULL DEFAULT '' COMMENT '触发人账号',
    `status` tinyint unsigned NOT NULL DEFAULT 1 COMMENT '执行状态：1=等待，2=执行中，3=成功，4=失败，5=取消，6=等待重试，7=超时，8=中断，9=取消中',
    `attempt`         int             NOT NULL DEFAULT '0' COMMENT '当前尝试次数',
    `max_retry`       int             NOT NULL DEFAULT '0' COMMENT '最大重试次数',
    `retry_of_run_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '直接重试来源执行记录ID',
    `retry_root_run_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '重试链路根执行记录ID',
    `retry_seq`       int unsigned    NOT NULL DEFAULT '0' COMMENT '重试链路内人工重试序号',
    `payload`         mediumtext               DEFAULT NULL COMMENT '任务 payload',
    `error_message`   text                     DEFAULT NULL COMMENT '失败原因',
    `started_at`      datetime                 DEFAULT NULL COMMENT '开始时间',
    `finished_at`     datetime                 DEFAULT NULL COMMENT '结束时间',
    `cancel_requested_at` datetime            DEFAULT NULL COMMENT '执行中首次请求取消时间，NULL 表示未申请异步取消',
    `duration_ms`     decimal(18,4)   NOT NULL DEFAULT '0.0000' COMMENT '执行耗时毫秒',
    `detail_record_mode` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '明细保留方式：0=尚未判定，1=全量，2=采样命中，3=强制，4=不保留',
    `created_at`      datetime                 DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`      datetime                 DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`),
    KEY `tr_task_code_created_at` (`task_code`, `created_at`),
    KEY `tr_status_created_at` (`status`, `created_at`),
    KEY `tr_retry_of_run_id` (`retry_of_run_id`),
    KEY `tr_retry_root_seq` (`retry_root_run_id`, `retry_seq`),
    KEY `tr_finished_at` (`finished_at`),
    KEY `tr_created_at_id` (`created_at`, `id`),
    KEY `tr_source_id` (`source_id`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一次任务运行及其执行结果';

CREATE TABLE IF NOT EXISTS `task_run_events`
(
    `id`         bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `run_id`     bigint unsigned NOT NULL DEFAULT '0' COMMENT '任务执行记录ID',
    `event_type` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '执行事件，0=未指定，1=入队，2=开始，3=成功，4=失败，5=取消，6=重试，7=超时，8=中断，9=请求取消，10=导出产物事件，可与同次运行的成功事件并存',
    `message`    text                    DEFAULT NULL COMMENT '事件说明',
    `meta`       text                    DEFAULT NULL COMMENT '事件元数据 JSON',
    `created_at` datetime                DEFAULT NULL COMMENT '记录创建时间',
    `updated_at` datetime                DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`),
    KEY `tre_run_id_created_at` (`run_id`, `created_at`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一次任务运行中的一条生命周期或导出结果事件';

CREATE TABLE IF NOT EXISTS `task_outbox`
(
    `id`              bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '投递记录主键',
    `run_id`          bigint unsigned NOT NULL COMMENT '关联的任务运行 ID',
    `kind`            varchar(16)     NOT NULL COMMENT '投递类型：publish=任务入队，resolved=取消结果通知',
    `dedupe_key`      varbinary(64)   NOT NULL COMMENT '同一类型内的幂等键，按字节区分',
    `payload`         mediumtext      NOT NULL COMMENT '执行投递所需的最小快照',
    `status`          varchar(16)     NOT NULL DEFAULT 'pending' COMMENT '投递状态：pending=待投递或已认领，sent=已确认，failed=重试耗尽，stopped=已停止',
    `attempts`        int unsigned    NOT NULL DEFAULT 0 COMMENT '已认领次数，0 表示尚未尝试',
    `next_attempt_at` datetime                 DEFAULT NULL COMMENT '下次允许投递时间，NULL 表示无退避限制',
    `lease_until`     datetime                 DEFAULT NULL COMMENT '认领截止时间，NULL 表示未被认领',
    `last_error`      varchar(160)    NOT NULL DEFAULT '' COMMENT '最近一次失败的脱敏原因',
    `created_at`      datetime                 DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`      datetime                 DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`),
    UNIQUE KEY `task_outbox_dedupe` (`kind`, `dedupe_key`),
    KEY `task_outbox_run` (`run_id`, `kind`, `status`),
    KEY `task_outbox_due` (`status`, `next_attempt_at`, `id`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='每条记录代表一次任务入队或一个订阅者的取消结果通知';

CREATE TABLE IF NOT EXISTS `cron_task_states`
(
    `id`               bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `task_code`        varchar(120)    NOT NULL DEFAULT '' COMMENT '任务唯一编码',
    `cron_spec`        varchar(120)    NOT NULL DEFAULT '' COMMENT 'Cron 表达式',
    `active_status` tinyint(1) NOT NULL DEFAULT '0' COMMENT '调度实例的实际生效状态，0=停用，1=启用',
    `active_cron_spec` varchar(120) NOT NULL DEFAULT '' COMMENT '当前调度进程实际生效的 Cron 表达式',
    `last_sync_at` datetime DEFAULT NULL COMMENT '最近调度同步时间',
    `last_sync_status` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '本实例最近同步结果：0=尚未同步，3=成功，4=失败',
    `last_sync_error` text DEFAULT NULL COMMENT '最近调度同步错误',
    `scheduler_instance` varchar(120) NOT NULL DEFAULT '' COMMENT '调度进程实例标识',
    `last_run_id`      bigint unsigned NOT NULL DEFAULT '0' COMMENT '最近执行记录ID',
    `last_status` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '最近执行状态，0=尚未执行，1=等待，2=执行中，3=成功，4=失败，5=取消，6=等待重试，7=超时，8=中断。入队和等待重试不刷新此快照',
    `last_started_at`  datetime                 DEFAULT NULL COMMENT '最近开始时间',
    `last_finished_at` datetime                 DEFAULT NULL COMMENT '最近结束时间',
    `next_run_at`      datetime                 DEFAULT NULL COMMENT '下次执行时间',
    `last_success_at`  datetime                 DEFAULT NULL COMMENT '最近成功时间',
    `last_failed_at`   datetime                 DEFAULT NULL COMMENT '最近失败时间',
    `last_stats_window_start` datetime          DEFAULT NULL COMMENT '最近统计窗口开始时间',
    `last_error`       text                     DEFAULT NULL COMMENT '最近失败原因',
    `created_at`       datetime                 DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`       datetime                 DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`),
    UNIQUE KEY `cts_task_code` (`task_code`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='按任务编码记录定时任务最近的调度同步与执行结果';

CREATE TABLE IF NOT EXISTS `task_run_stats`
(
    `id`                    bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `task_code`             varchar(120)    NOT NULL DEFAULT '' COMMENT '任务唯一编码',
    `kind` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '任务类型：0=未指定，1=异步，2=定时',
    `source` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '任务来源：0=未指定，1=队列，2=定时，3=手动',
    `window_start`          datetime        NOT NULL COMMENT '统计窗口开始时间',
    `window_size` tinyint unsigned NOT NULL DEFAULT 1 COMMENT '统计窗口：1=小时，2=天',
    `total_count`           bigint unsigned NOT NULL DEFAULT '0' COMMENT '总执行次数',
    `success_count`         bigint unsigned NOT NULL DEFAULT '0' COMMENT '成功次数',
    `failed_count`          bigint unsigned NOT NULL DEFAULT '0' COMMENT '失败次数',
    `canceled_count`        bigint unsigned NOT NULL DEFAULT '0' COMMENT '取消次数',
    `timeout_count`         bigint unsigned NOT NULL DEFAULT '0' COMMENT '超时次数',
    `interrupted_count`     bigint unsigned NOT NULL DEFAULT '0' COMMENT '中断次数',
    `sampled_success_count` bigint unsigned NOT NULL DEFAULT '0' COMMENT '成功明细记录次数',
    `duration_total_ms`     decimal(18, 4)  NOT NULL DEFAULT '0.0000' COMMENT '总耗时毫秒',
    `duration_max_ms`       decimal(18, 4)  NOT NULL DEFAULT '0.0000' COMMENT '最大耗时毫秒',
    `created_at`            datetime                 DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`            datetime                 DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`),
    UNIQUE KEY `trs_task_window` (`task_code`, `kind`, `source`, `window_start`, `window_size`),
    KEY `trs_window_start` (`window_start`),
    KEY `trs_task_code_window_start` (`task_code`, `window_start`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一种任务及触发来源在一个小时或一天窗口内的汇总';

CREATE TABLE IF NOT EXISTS `upload_file_objects`
(
    `id`             int unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `storage_driver` varchar(20)  NOT NULL DEFAULT 'local' COMMENT '存储驱动注册名，内置 local=本地存储，aliyun_oss=阿里云 OSS',
    `storage_base`   varchar(512) NOT NULL DEFAULT '' COMMENT '存储基础位置',
    `bucket`         varchar(128) NOT NULL DEFAULT '' COMMENT '存储桶',
    `storage_path`   varchar(512) NOT NULL DEFAULT '' COMMENT '实际存储路径',
    `object_key`     varchar(512) NOT NULL DEFAULT '' COMMENT '对象key',
    `owner_uid`      int unsigned NOT NULL DEFAULT '0' COMMENT '私有对象所属用户ID，公开对象为0',
    `is_public`      tinyint unsigned NOT NULL DEFAULT '0' COMMENT '公开访问标记，0=私有，1=公开',
    `size`           bigint unsigned NOT NULL DEFAULT '0' COMMENT '文件大小（字节）',
    `hash`           varchar(64)  NOT NULL DEFAULT '' COMMENT '文件SHA256哈希值',
    `mime_type`      varchar(100) NOT NULL DEFAULT '' COMMENT 'MIME类型',
    `etag`           varchar(128) NOT NULL DEFAULT '' COMMENT '对象ETag',
    `status` tinyint unsigned NOT NULL DEFAULT 3 COMMENT '物理存储状态：2=上传中，3=已存储，4=删除失败，11=对象缺失',
    `created_at`     datetime DEFAULT NULL COMMENT '创建时间',
    `updated_at`     datetime DEFAULT NULL COMMENT '更新时间',
    PRIMARY KEY (`id`),
    UNIQUE KEY `uniq_driver_bucket_hash_owner_scope` (`storage_driver`, `bucket`, `hash`, `owner_uid`, `is_public`),
    KEY `idx_owner_uid_created_at` (`owner_uid`, `created_at`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='存储驱动上的一个物理对象及其状态';

CREATE TABLE IF NOT EXISTS `file_object_deletions`
(
    `id` bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `storage_driver` varchar(20) NOT NULL COMMENT '存储驱动注册名，内置 local=本地存储，aliyun_oss=阿里云 OSS',
    `storage_base` varchar(512) NOT NULL DEFAULT '' COMMENT '待清理对象所用的存储基础位置',
    `bucket` varchar(128) NOT NULL DEFAULT '' COMMENT '待清理对象所在的存储桶',
    `object_key` varchar(512) NOT NULL COMMENT '交给驱动执行删除的对象键',
    `not_before` datetime DEFAULT NULL COMMENT '最早允许删除对象的时间，NULL 表示可立即删除',
    `created_at` datetime DEFAULT NULL COMMENT '记录创建时间',
    `updated_at` datetime DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一个待从存储驱动删除的物理对象及其定位信息';

CREATE TABLE IF NOT EXISTS `upload_sessions`
(
    `id`                  int unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `complete_token_hash` char(64)     NOT NULL DEFAULT '' COMMENT '完成令牌SHA256哈希',
    `upload_type` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '上传会话类型，0=未指定，2=普通直传，3=分片，4=复用。现有入口创建 2 或 3，完成时按实际内容复用对象',
    `status` tinyint unsigned NOT NULL DEFAULT 1 COMMENT '会话状态：1=待完成，2=完成中，3=已完成，9=过期',
    `storage_driver`      varchar(20)  NOT NULL DEFAULT 'local' COMMENT '存储驱动注册名，内置 local=本地存储，aliyun_oss=阿里云 OSS',
    `storage_base`        varchar(512) NOT NULL DEFAULT '' COMMENT '存储基础位置',
    `bucket`              varchar(128) NOT NULL DEFAULT '' COMMENT '存储桶',
    `storage_path`        varchar(512) NOT NULL DEFAULT '' COMMENT '实际存储路径',
    `object_key`          varchar(512) NOT NULL DEFAULT '' COMMENT '对象key',
    `upload_id`           varchar(255) NOT NULL DEFAULT '' COMMENT '分片上传ID',
    `file_object_id`      int unsigned NOT NULL DEFAULT '0' COMMENT '复用的物理对象ID',
    `file_id`             int unsigned NOT NULL DEFAULT '0' COMMENT '完成生成的文件ID',
    `owner_uid`           int unsigned NOT NULL DEFAULT '0' COMMENT '发起用户ID',
    `folder_id`           int unsigned NOT NULL DEFAULT '0' COMMENT '目标目录ID',
    `origin_name`         varchar(255) NOT NULL DEFAULT '' COMMENT '原始文件名',
    `size`                bigint unsigned NOT NULL DEFAULT '0' COMMENT '文件大小（字节）',
    `hash`                varchar(64)  NOT NULL DEFAULT '' COMMENT '文件SHA256哈希值',
    `mime_type`           varchar(100) NOT NULL DEFAULT '' COMMENT 'MIME类型',
    `etag`                varchar(128) NOT NULL DEFAULT '' COMMENT '对象ETag',
    `is_public`           tinyint unsigned NOT NULL DEFAULT '0' COMMENT '公开访问标记，0=私有，1=公开',
    `upload_scene`        varchar(60) NOT NULL DEFAULT '' COMMENT '调用方提供的业务场景编码，例如 export 表示导出文件',
    `expires_at`          datetime DEFAULT NULL COMMENT '令牌过期时间',
    `completed_at`        datetime DEFAULT NULL COMMENT '完成时间',
    `created_at`          datetime DEFAULT NULL COMMENT '创建时间',
    `updated_at`          datetime DEFAULT NULL COMMENT '更新时间',
    PRIMARY KEY (`id`),
    UNIQUE KEY `uniq_complete_token_hash` (`complete_token_hash`),
    KEY `idx_owner_status_expires` (`owner_uid`, `status`, `expires_at`),
    KEY `idx_upload_id` (`upload_id`),
    KEY `idx_status_expires_id` (`status`, `expires_at`, `id`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一次客户端上传或复用文件的会话及其完成凭证';

-- 执行状态与关联的 task_runs 共用编号。可下载、已过期由响应层按产物和期限计算。
CREATE TABLE IF NOT EXISTS `sys_export_records`
(
    `id`              bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `public_id`       char(36)        NOT NULL COMMENT '面向用户的随机导出编号',
    `scene` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '导出场景：0=未指定，1=请求日志，2=文件列表',
    `task_run_id`     bigint unsigned NOT NULL DEFAULT '0' COMMENT '任务执行记录ID',
    `trigger_user_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '触发人ID',
    `status` tinyint unsigned NOT NULL DEFAULT 1 COMMENT '导出状态：1=等待，2=生成中，3=成功，4=失败，5=取消，6=等待重试，7=超时，8=中断',
    `queue`           varchar(60)     NOT NULL DEFAULT '' COMMENT '队列名称',
    `execution_token` varchar(160)    NOT NULL DEFAULT '' COMMENT '执行尝试令牌，等待重试时保留已关闭的令牌，防止迟到领取',
    `progress`        tinyint unsigned NOT NULL DEFAULT '0' COMMENT '进度 0-100',
    `total_count`     bigint unsigned NOT NULL DEFAULT '0' COMMENT '本次导出总记录数',
    `processed_count` bigint unsigned NOT NULL DEFAULT '0' COMMENT '本次导出已处理记录数',
    `file_id`         bigint unsigned NOT NULL DEFAULT '0' COMMENT '导出文件ID',
    `file_uuid`       varchar(64)     NOT NULL DEFAULT '' COMMENT '导出文件UUID',
    `file_name`       varchar(255)    NOT NULL DEFAULT '' COMMENT '导出文件名',
    `file_size`       bigint unsigned NOT NULL DEFAULT '0' COMMENT '导出产物大小，单位为字节',
    `file_expires_at` datetime                  DEFAULT NULL COMMENT '导出文件过期时间快照',
    `format` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '导出文件格式：0=未指定，1=CSV',
    `error_message`   text                     DEFAULT NULL COMMENT '错误信息',
    `started_at`      datetime                 DEFAULT NULL COMMENT '开始时间',
    `finished_at`     datetime                 DEFAULT NULL COMMENT '结束时间',
    `created_at`      datetime                 DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`      datetime                 DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`),
    UNIQUE KEY `ser_public_id` (`public_id`),
    UNIQUE KEY `ser_task_run_id` (`task_run_id`),
    KEY `ser_scene_created_at` (`scene`, `created_at`),
    KEY `ser_status_created_at` (`status`, `created_at`),
    KEY `ser_trigger_user_id_created_at` (`trigger_user_id`, `created_at`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一次导出任务的进度、执行结果与产物信息';

CREATE TABLE IF NOT EXISTS `sys_messages`
(
    `id`               bigint unsigned  NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `user_id`          bigint unsigned  NOT NULL DEFAULT '0' COMMENT '接收人用户ID',
    `sender_id`        bigint unsigned  NOT NULL DEFAULT '0' COMMENT '发送人管理员ID',
    `batch_id`         varchar(64)      NOT NULL DEFAULT '' COMMENT '发送批次ID',
    `category`         varchar(60)      NOT NULL DEFAULT '' COMMENT '消息分类编码，内置 export=导出，system=系统，todo=待办',
    `topic` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '消息主题：0=未指定，1=导出结束，2=导出进度，3=手动通知，4=待办即将到期，5=待办逾期，6=工单流转',
    `title`            varchar(255)     NOT NULL DEFAULT '' COMMENT '消息标题',
    `content`          text                      DEFAULT NULL COMMENT '消息内容',
    `payload`          text                      DEFAULT NULL COMMENT '附加数据 JSON',
    `action_url`       varchar(500)     NOT NULL DEFAULT '' COMMENT '操作跳转链接',
    `action_label`     varchar(255)     NOT NULL DEFAULT '' COMMENT '操作按钮文案',
    `recipient_type` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '接收范围：0=未指定，1=所有用户，2=指定用户',
    `recipient_ids`    text                      DEFAULT NULL COMMENT '接收人ID列表 JSON',
    `send_immediately` tinyint unsigned NOT NULL DEFAULT '1' COMMENT '发送方式，0=按计划发送，1=立即发送',
    `send_at`          datetime                  DEFAULT NULL COMMENT '计划发送时间',
    `sent_at`          datetime                  DEFAULT NULL COMMENT '实际发送时间',
    `is_read`          tinyint unsigned NOT NULL DEFAULT '0' COMMENT '接收人的阅读状态，0=未读，1=已读',
    `read_at`          datetime                  DEFAULT NULL COMMENT '已读时间',
    `deleted_at` int unsigned NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    `created_at`       datetime                  DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`       datetime                  DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`),
    UNIQUE KEY `sm_user_id_batch_id` (`user_id`, `batch_id`),
    KEY `sm_user_id_is_read_created_at` (`user_id`, `is_read`, `created_at`),
    KEY `sm_user_deleted_id` (`user_id`, `deleted_at`, `id`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一个接收人的一条站内消息及其阅读状态';

CREATE TABLE IF NOT EXISTS `user_todo_groups`
(
    `id`         bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `user_id`    bigint unsigned NOT NULL DEFAULT 0 COMMENT '所属用户ID',
    `name`       varchar(40)     NOT NULL COMMENT '分组名称',
    `created_at` datetime                 DEFAULT NULL COMMENT '记录创建时间',
    `updated_at` datetime                 DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`),
    UNIQUE KEY `utg_user_name` (`user_id`, `name`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一名用户用于归类个人待办的分组';

CREATE TABLE IF NOT EXISTS `user_todos`
(
    `id`           bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `assignee_id`  bigint unsigned NOT NULL DEFAULT '0' COMMENT '待办所属用户ID',
    `creator_id`   bigint unsigned NOT NULL DEFAULT '0' COMMENT '创建人或业务触发人ID，系统可为0',
    `group_id` bigint unsigned NOT NULL DEFAULT 0 COMMENT '个人分组ID，0为未分组',
    `source_type`  varchar(40)     NOT NULL DEFAULT 'manual' COMMENT '待办来源编码，manual=手工创建，product_activation=产品启用，其他业务可自定义',
    `source_key`   varchar(128)    NOT NULL DEFAULT '' COMMENT '来源内幂等键',
    `title`        varchar(255)    NOT NULL DEFAULT '' COMMENT '待办标题',
    `description`  text                     DEFAULT NULL COMMENT '待办说明',
    `priority` tinyint unsigned NOT NULL DEFAULT 2 COMMENT '优先级：1=低，2=普通，3=高，4=紧急',
    `status` tinyint unsigned NOT NULL DEFAULT 1 COMMENT '待办状态：1=待处理，2=处理中，3=已完成，5=已取消',
    `action_url`   varchar(500)    NOT NULL DEFAULT '' COMMENT '业务操作页面',
    `due_at`       datetime                 DEFAULT NULL COMMENT '截止时间',
    `completed_at` datetime                 DEFAULT NULL COMMENT '完成时间',
    `canceled_at`  datetime                 DEFAULT NULL COMMENT '取消时间',
    `created_at`   datetime                 DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`   datetime                 DEFAULT NULL COMMENT '最近更新时间',
    `deleted_at`   int unsigned    NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    `active_source_key` varchar(128) GENERATED ALWAYS AS (IF(`deleted_at` = 0 AND `status` IN (1, 2), `source_key`, NULL)) STORED COMMENT '仅未结束待办参与幂等约束',
    PRIMARY KEY (`id`),
    UNIQUE KEY `ut_assignee_source_key_active` (`assignee_id`, `source_type`, `active_source_key`),
    KEY `ut_assignee_deleted_status_due` (`assignee_id`, `deleted_at`, `status`, `due_at`),
    KEY `ut_deleted_status_due_id` (`deleted_at`, `status`, `due_at`, `id`),
    KEY `ut_assignee_deleted_priority` (`assignee_id`, `deleted_at`, `priority`),
    KEY `ut_assignee_group_deleted` (`assignee_id`, `group_id`, `deleted_at`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一名经办人的一条个人或业务待办';

CREATE TABLE IF NOT EXISTS `notification_preferences`
(
    `id`             bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `user_id`        bigint unsigned NOT NULL DEFAULT '0' COMMENT '用户ID',
    `scene` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '用户可配置的通知场景，0=未指定，2=待办到期提醒',
    `in_app_enabled` tinyint unsigned NOT NULL DEFAULT '1' COMMENT '站内通知开关，0=关闭，1=开启',
    `sms_enabled`    tinyint unsigned NOT NULL DEFAULT '0' COMMENT '短信通知开关，0=关闭，1=开启',
    `lead_minutes` smallint unsigned NOT NULL DEFAULT 1440 COMMENT '个人待办提前提醒分钟数，0表示到期时提醒',
    `created_at`     datetime                  DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`     datetime                  DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`),
    UNIQUE KEY `np_user_scene` (`user_id`, `scene`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一个用户在一个提醒场景下的通知渠道与提前量';

CREATE TABLE IF NOT EXISTS `sms_deliveries`
(
    `id`                    bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `idempotency_key`       varchar(160)     NOT NULL DEFAULT '' COMMENT '业务发送幂等键',
    `scene` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '进入投递队列的短信场景，0=未指定，2=待办到期提醒，登录验证码直接发送',
    `user_id`               bigint unsigned NOT NULL DEFAULT '0' COMMENT '接收用户ID',
    `business_type` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '关联业务：0=未指定，1=个人待办',
    `business_id`           bigint unsigned NOT NULL DEFAULT '0' COMMENT '业务ID',
    `business_version`      varchar(80)      NOT NULL DEFAULT '' COMMENT '业务周期版本',
    `variables`             text                      DEFAULT NULL COMMENT '模板变量 JSON',
    `recipient_masked`      varchar(32)      NOT NULL DEFAULT '' COMMENT '脱敏接收号码',
    `status` tinyint unsigned NOT NULL DEFAULT 1 COMMENT '投递状态：1=待发送，2=发送中，3=供应商已受理，4=失败，5=取消，6=等待重试，10=结果未知',
    `attempt_count`         int unsigned     NOT NULL DEFAULT '0' COMMENT '已尝试次数',
    `max_attempts`          int unsigned     NOT NULL DEFAULT '3' COMMENT '最大尝试次数',
    `next_attempt_at`       datetime                  DEFAULT NULL COMMENT '下次尝试时间',
    `last_attempt_at`       datetime                  DEFAULT NULL COMMENT '最后尝试时间',
    `accepted_at`           datetime                  DEFAULT NULL COMMENT '供应商接受时间',
    `provider`              varchar(40)      NOT NULL DEFAULT '' COMMENT '供应商',
    `provider_request_id`   varchar(128)     NOT NULL DEFAULT '' COMMENT '供应商请求ID',
    `provider_message_id`   varchar(128)     NOT NULL DEFAULT '' COMMENT '供应商短信ID',
    `provider_code`         varchar(80)      NOT NULL DEFAULT '' COMMENT '供应商结果码',
    `last_error`            varchar(500)     NOT NULL DEFAULT '' COMMENT '脱敏后的最后错误',
    `created_at`            datetime                  DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`            datetime                  DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`),
    UNIQUE KEY `smsd_idempotency_key` (`idempotency_key`),
    KEY `smsd_due` (`status`, `next_attempt_at`, `id`),
    KEY `smsd_user_created` (`user_id`, `created_at`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一个业务幂等键对应的短信投递及其重试状态';

CREATE TABLE IF NOT EXISTS `daily_request_stats`
(
    `id`                      bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `date`                    date            NOT NULL COMMENT '统计日期',
    `total_requests`          bigint unsigned NOT NULL DEFAULT '0' COMMENT '总请求数',
    `error_requests`          bigint unsigned NOT NULL DEFAULT '0' COMMENT '错误请求数',
    `duration_lt_100ms`       bigint unsigned NOT NULL DEFAULT '0' COMMENT '耗时<100ms',
    `duration_100_300ms`      bigint unsigned NOT NULL DEFAULT '0' COMMENT '耗时100-300ms',
    `duration_300_1000ms`     bigint unsigned NOT NULL DEFAULT '0' COMMENT '耗时300-1000ms',
    `duration_1s_3s`          bigint unsigned NOT NULL DEFAULT '0' COMMENT '耗时1s-3s',
    `duration_gt_3s`          bigint unsigned NOT NULL DEFAULT '0' COMMENT '耗时>3s',
    `total_duration_ms`       bigint unsigned NOT NULL DEFAULT '0' COMMENT '总耗时毫秒',
    `http_status_distribution` text                     DEFAULT NULL COMMENT 'HTTP状态码分布 JSON',
    `biz_status_distribution` text                     DEFAULT NULL COMMENT '业务状态码分布 JSON',
    `created_at`              datetime        DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`              datetime        DEFAULT NULL COMMENT '最近更新时间',
    PRIMARY KEY (`id`),
    UNIQUE KEY `drs_date` (`date`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='一个统计日的请求总量、耗时及状态分布';

CREATE TABLE IF NOT EXISTS `sys_storage_config`
(
    `id`                     bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `active_driver`          varchar(32)     NOT NULL DEFAULT 'local' COMMENT '当前使用的存储驱动注册名，内置 local=本地存储，aliyun_oss=阿里云 OSS',
    `config`                 mediumtext               DEFAULT NULL COMMENT '各驱动配置及凭证密文 JSON',
    `signed_url_ttl_seconds` int unsigned    NOT NULL DEFAULT '300' COMMENT '签名URL有效期秒数',
    `max_file_size_mb`       int unsigned    NOT NULL DEFAULT '10' COMMENT '最大上传大小MB',
    `allowed_mime_types`     text                     DEFAULT NULL COMMENT '允许的MIME类型 JSON',
    `created_at`             datetime                 DEFAULT NULL COMMENT '记录创建时间',
    `updated_at`             datetime                 DEFAULT NULL COMMENT '最近更新时间',
    `deleted_at`             int unsigned    NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    PRIMARY KEY (`id`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='系统使用的存储驱动、驱动配置及上传限制';

CREATE TABLE IF NOT EXISTS `sys_sms_config`
(
    `id`         bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '记录主键',
    `enabled`    tinyint(1)      NOT NULL DEFAULT '0' COMMENT '是否启用短信服务: 0=否, 1=是',
    `providers`  mediumtext               DEFAULT NULL COMMENT '供应商凭证与配置 JSON（密文保存）',
    `templates`  text                     DEFAULT NULL COMMENT '模板配置 JSON，按供应商和模板别名索引',
    `routes`     text                     DEFAULT NULL COMMENT '场景路由 JSON，键为场景编号：1=登录验证码，2=待办到期',
    `otp_config` text                     DEFAULT NULL COMMENT '验证码与防刷限制 JSON',
    `created_at` datetime                 DEFAULT NULL COMMENT '记录创建时间',
    `updated_at` datetime                 DEFAULT NULL COMMENT '最近更新时间',
    `deleted_at` int unsigned    NOT NULL DEFAULT '0' COMMENT '软删除时间（Unix 秒），0=未删除',
    PRIMARY KEY (`id`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_unicode_ci COMMENT ='系统使用的短信供应商、路由、模板及验证码限额';

CREATE TABLE IF NOT EXISTS `position` (
    id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '记录主键',
    code VARCHAR(60) NOT NULL COMMENT '岗位编码，在未删除岗位内唯一',
    name VARCHAR(60) NOT NULL COMMENT '岗位名称',
    status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '启用状态，0=停用，1=启用',
    sort MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '展示顺序，默认按值从大到小排列',
    remark VARCHAR(255) NOT NULL DEFAULT '' COMMENT '岗位说明',
    created_at DATETIME COMMENT '记录创建时间',
    updated_at DATETIME COMMENT '最近更新时间',
    deleted_at INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '软删除时间（Unix 秒），0=未删除',
    active_unique_guard TINYINT GENERATED ALWAYS AS (IF(deleted_at = 0, 1, NULL)) STORED COMMENT '未删除时为 1，已删除时为 NULL，使唯一约束仅作用于未删除记录',
    UNIQUE KEY uniq_position_code (code, active_unique_guard),
    KEY idx_position_listing (deleted_at, status, sort, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='可在部门内分配给管理员的一个岗位';

CREATE TABLE IF NOT EXISTS position_role_map (
    id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '记录主键',
    position_id INT UNSIGNED NOT NULL COMMENT '授予角色的岗位 ID',
    role_id INT UNSIGNED NOT NULL COMMENT '该岗位授予的角色 ID',
    created_at DATETIME COMMENT '记录创建时间',
    updated_at DATETIME COMMENT '最近更新时间',
    UNIQUE KEY uniq_position_role (position_id, role_id),
    KEY idx_role_position (role_id, position_id)
) ENGINE=InnoDB COMMENT='一个岗位授予任岗管理员的一项角色';

CREATE TABLE IF NOT EXISTS admin_user_position_map (
    id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '记录主键',
    uid INT UNSIGNED NOT NULL COMMENT '任岗管理员 ID',
    dept_id INT UNSIGNED NOT NULL COMMENT '管理员担任此岗位的部门 ID',
    position_id INT UNSIGNED NOT NULL COMMENT '所任岗位 ID',
    created_at DATETIME COMMENT '记录创建时间',
    updated_at DATETIME COMMENT '最近更新时间',
    UNIQUE KEY uniq_user_dept_position (uid, dept_id, position_id),
    KEY idx_position_user (position_id, uid),
    CONSTRAINT fk_position_membership FOREIGN KEY (uid, dept_id)
        REFERENCES admin_user_department_map (uid, dept_id) ON DELETE CASCADE
) ENGINE=InnoDB COMMENT='一名管理员在一个所属部门担任的岗位，随该部门成员关系解除';

CREATE TABLE IF NOT EXISTS `tag` (
    id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '记录主键',
    business_type VARCHAR(40) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '标签所属的业务编码，可扩展，article=文章',
    name VARCHAR(100) NOT NULL COMMENT '业务内的标签名称',
    status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '启用状态，0=停用，1=启用',
    sort MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '展示顺序，默认按值从大到小排列',
    created_at DATETIME COMMENT '记录创建时间',
    updated_at DATETIME COMMENT '最近更新时间',
    deleted_at INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '软删除时间（Unix 秒），0=未删除',
    active_unique_guard TINYINT GENERATED ALWAYS AS (IF(deleted_at = 0, 1, NULL)) STORED COMMENT '未删除时为 1，已删除时为 NULL，使唯一约束仅作用于未删除记录',
    UNIQUE KEY uniq_tag_business_name (business_type, name, active_unique_guard),
    KEY idx_tag_listing (business_type, deleted_at, status, sort, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='一种业务类型下可复用的标签';

CREATE TABLE IF NOT EXISTS article_category (
    id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '记录主键',
    name VARCHAR(100) NOT NULL COMMENT '文章类目名称',
    status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '启用状态，0=停用，1=启用',
    sort MEDIUMINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '展示顺序，默认按值从大到小排列',
    created_at DATETIME COMMENT '记录创建时间',
    updated_at DATETIME COMMENT '最近更新时间',
    deleted_at INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '软删除时间（Unix 秒），0=未删除',
    active_unique_guard TINYINT GENERATED ALWAYS AS (IF(deleted_at = 0, 1, NULL)) STORED COMMENT '未删除时为 1，已删除时为 NULL，使唯一约束仅作用于未删除记录',
    UNIQUE KEY uniq_article_category_name (name, active_unique_guard),
    KEY idx_article_category_listing (deleted_at, status, sort, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='文章可选择的一个一级类目';

CREATE TABLE IF NOT EXISTS article (
    id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '记录主键',
    dept_id INT UNSIGNED NOT NULL COMMENT '文章归属部门 ID',
    created_by INT UNSIGNED NOT NULL COMMENT '创建文章的管理员 ID',
    editor_type TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '创建时选定的编辑器，1=Markdown，2=富文本；保存后固定',
    current_revision_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '当前工作版本 ID，0=尚未写入首份修订',
    published_revision_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '当前读者可见的版本 ID，0=尚未发布或已下架',
    version INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '并发修改校验版本，每次成功的编辑或流转都会递增',
    created_at DATETIME COMMENT '记录创建时间',
    updated_at DATETIME COMMENT '最近更新时间',
    KEY idx_article_dept_owner (dept_id, created_by, id),
    KEY idx_article_owner (created_by, id),
    KEY idx_article_published (published_revision_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='一篇文章的固定归属、当前工作版本和对读者生效的版本';

CREATE TABLE IF NOT EXISTS article_revision (
    id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '记录主键',
    article_id INT UNSIGNED NOT NULL COMMENT '该修订所属的文章 ID',
    title VARCHAR(200) NOT NULL COMMENT '本次保存的文章标题',
    summary VARCHAR(1000) NOT NULL DEFAULT '' COMMENT '本次保存的文章摘要',
    category_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=未关联类目或历史文本',
    category VARCHAR(100) NOT NULL DEFAULT '' COMMENT '本修订的类目名称快照',
    tags JSON DEFAULT NULL COMMENT '本修订有序标签快照，每项含 id 和 name',
    content MEDIUMTEXT NOT NULL COMMENT '本次保存的文章正文',
    visibility TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '阅读范围，1=公开，2=文章归属部门，3=指定部门',
    status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '修订状态，1=草稿，2=待审核，3=已通过，4=已发布，5=已退回，6=已下架',
    edited_by INT UNSIGNED NOT NULL COMMENT '创建本次内容快照的管理员 ID',
    submitted_by INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '提交本版本审核的管理员 ID，0=尚未提交',
    published_at DATETIME NULL COMMENT '本版本的发布时间，NULL=尚未发布',
    created_at DATETIME COMMENT '记录创建时间',
    updated_at DATETIME COMMENT '最近更新时间',
    KEY idx_article_revision_category (category_id, article_id),
    KEY idx_article_revision_history (article_id, id),
    KEY idx_article_revision_published (visibility, published_at, id),
    FOREIGN KEY (article_id) REFERENCES article (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='一篇文章在一次保存时的内容、可见范围快照及该版本的审核状态';

CREATE TABLE IF NOT EXISTS article_revision_department (
    id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '记录主键',
    revision_id INT UNSIGNED NOT NULL COMMENT '限定阅读部门的文章修订 ID',
    dept_id INT UNSIGNED NOT NULL COMMENT '获准阅读此版本的部门 ID',
    created_at DATETIME COMMENT '记录创建时间',
    updated_at DATETIME COMMENT '最近更新时间',
    UNIQUE KEY uniq_article_reader_dept (revision_id, dept_id),
    KEY idx_article_reader_revisions (dept_id, revision_id),
    FOREIGN KEY (revision_id) REFERENCES article_revision (id)
) ENGINE=InnoDB COMMENT='可阅读指定文章修订的一个部门';

CREATE TABLE IF NOT EXISTS article_event (
    id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '记录主键',
    article_id INT UNSIGNED NOT NULL COMMENT '本次操作所属的文章 ID',
    revision_id INT UNSIGNED NOT NULL COMMENT '本次操作实际影响的修订 ID',
    action TINYINT UNSIGNED NOT NULL COMMENT '修订动作，1=创建，2=编辑，3=提交审核，4=审核通过，5=退回，6=部门范围发布，7=公开发布，8=下架，9=立即发布',
    actor_id INT UNSIGNED NOT NULL COMMENT '执行操作的管理员 ID',
    reason VARCHAR(1000) NOT NULL DEFAULT '' COMMENT '操作说明，退回审核时必须填写原因',
    created_at DATETIME COMMENT '记录创建时间',
    updated_at DATETIME COMMENT '最近更新时间',
    KEY idx_article_events (article_id, id),
    FOREIGN KEY (revision_id) REFERENCES article_revision (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='文章的某一修订经历的一次编辑、审批或发布操作';

CREATE TABLE IF NOT EXISTS `workflow` (
    id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '记录主键',
    code VARCHAR(60) NOT NULL COMMENT '稳定且唯一的流程编码',
    name VARCHAR(100) NOT NULL COMMENT '编辑稿显示名称',
    enabled TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0=待配置或已停用，1=允许启动新申请',
    version INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '乐观版本，每次修改递增',
    published_version_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '最近发布的流程版本，0=尚未发布',
    draft JSON NOT NULL COMMENT '适用部门、表单字段和顺序节点的编辑稿',
    created_at DATETIME COMMENT '创建时间',
    updated_at DATETIME COMMENT '修改时间',
    deleted_at INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '软删除 Unix 秒时间戳，0=未删除',
    KEY idx_workflow_deleted_at (deleted_at),
    UNIQUE KEY uniq_workflow_code (code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='可编辑流程模板及最近发布版本';

CREATE TABLE IF NOT EXISTS `workflow_version` (
    id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '记录主键',
    workflow_id INT UNSIGNED NOT NULL COMMENT '所属模板 ID',
    number INT UNSIGNED NOT NULL COMMENT '此模板的发布序号，从 1 开始',
    name VARCHAR(100) NOT NULL COMMENT '发布时的模板名称',
    definition JSON NOT NULL COMMENT '发布时的部门范围、表单和节点快照',
    created_at DATETIME COMMENT '创建时间',
    updated_at DATETIME COMMENT '修改时间',
    UNIQUE KEY uniq_workflow_number (workflow_id, number),
    CONSTRAINT fk_workflow_version_template FOREIGN KEY (workflow_id) REFERENCES `workflow` (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='一次不可变的流程发布快照';

CREATE TABLE IF NOT EXISTS `work_order` (
    id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '记录主键',
    template_id INT UNSIGNED NOT NULL COMMENT '发起时选择的流程模板 ID',
    template_version_id INT UNSIGNED NOT NULL COMMENT '提交时固定的不可变流程版本 ID',
    applicant_id INT UNSIGNED NOT NULL COMMENT '申请人 ID',
    dept_id INT UNSIGNED NOT NULL COMMENT '申请部门 ID',
    title VARCHAR(200) NOT NULL COMMENT '当前申请标题',
    form_data JSON NOT NULL COMMENT '当前轮次的申请表单',
    round INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '提交轮次，从 1 开始',
    step_no INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '当前轮次的节点序号，从 1 开始',
    current_step_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '当前节点实例 ID，0=尚未激活',
    status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '1=流转中，2=退回补充，3=通过，4=驳回',
    version INT UNSIGNED NOT NULL DEFAULT 1 COMMENT '并发控制版本，从 1 开始',
    created_at DATETIME COMMENT '创建时间',
    updated_at DATETIME COMMENT '修改时间',
    responsible_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '当前申请侧责任人 ID，0=沿用原申请人',
    KEY idx_work_order_applicant (applicant_id, id),
    KEY idx_work_order_dept (dept_id, status, id),
    CONSTRAINT fk_work_order_template FOREIGN KEY (template_id) REFERENCES `workflow` (id),
    CONSTRAINT fk_work_order_version FOREIGN KEY (template_version_id) REFERENCES `workflow_version` (id),
    KEY idx_work_order_responsible (responsible_id, status, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='一份员工申请及其当前办理进度';

CREATE TABLE IF NOT EXISTS `work_order_step` (
    id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '记录主键',
    order_id INT UNSIGNED NOT NULL COMMENT '所属工单 ID',
    round INT UNSIGNED NOT NULL COMMENT '所属申请轮次',
    step_no INT UNSIGNED NOT NULL COMMENT '本轮节点序号，从 1 开始',
    name VARCHAR(100) NOT NULL COMMENT '流程定义中的节点名称',
    dept_id INT UNSIGNED NOT NULL COMMENT '实际受理部门 ID',
    target_type TINYINT UNSIGNED NOT NULL COMMENT '1=部门队列，2=部门岗位，3=指定人员',
    target_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '指定岗位或人员 ID，部门队列为 0',
    backup_position_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '固定审批人失去资格后可认领的同部门备用岗位，0=没有替补',
    assignee_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '当前经办人 ID，0=待认领',
    status TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '1=办理中，2=通过，3=驳回，4=退回',
    created_at DATETIME COMMENT '创建时间',
    updated_at DATETIME COMMENT '修改时间',
    UNIQUE KEY uniq_work_order_step (order_id, round, step_no),
    KEY idx_work_step_dept (dept_id, status, order_id),
    KEY idx_work_step_assignee (assignee_id, status, order_id),
    CONSTRAINT fk_work_step_order FOREIGN KEY (order_id) REFERENCES `work_order` (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='某轮申请中实际激活的一个办理节点';

CREATE TABLE IF NOT EXISTS `work_order_event` (
    id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '记录主键',
    order_id INT UNSIGNED NOT NULL COMMENT '关联工单 ID',
    step_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '关联的节点实例 ID，首次提交可为 0',
    round INT UNSIGNED NOT NULL COMMENT '申请轮次',
    action VARCHAR(20) NOT NULL COMMENT 'submit=提交，resubmit=重新提交，claim=认领，assign=指派或转派，approve=通过，reject=驳回，return=退回，release=释放失效任职，transfer=移交申请责任',
    actor_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '实际操作人 ID，系统事件为 0',
    actor_name VARCHAR(100) NOT NULL DEFAULT '' COMMENT '发生时的操作人名称',
    assignee_id INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '本次动作涉及的经办人 ID，未指定为 0',
    reason VARCHAR(1000) NOT NULL DEFAULT '' COMMENT '流转意见',
    form_data JSON DEFAULT NULL COMMENT '提交或重新提交时的表单快照，其他事件可为空',
    title VARCHAR(200) NOT NULL DEFAULT '' COMMENT '提交时的标题快照',
    created_at DATETIME COMMENT '创建时间',
    updated_at DATETIME COMMENT '修改时间',
    KEY idx_work_event_order (order_id, round, id),
    KEY idx_work_event_actor (actor_id, order_id),
    CONSTRAINT fk_work_event_order FOREIGN KEY (order_id) REFERENCES `work_order` (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='一次工单流转，包括重新提交时的表单和附件版本';

CREATE TABLE IF NOT EXISTS ai_provider (
    id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '供应商配置 ID',
    name VARCHAR(100) NOT NULL COMMENT '后台显示名称',
    protocol TINYINT UNSIGNED NOT NULL COMMENT '协议：1=OpenAI 兼容 Chat Completions，2=Anthropic Messages',
    base_url VARCHAR(500) NOT NULL COMMENT 'HTTPS API 根地址，包含部署所需的版本路径',
    model VARCHAR(200) NOT NULL COMMENT '调用供应商时使用的模型标识',
    api_key_ciphertext TEXT NOT NULL COMMENT '使用部署主密钥按 AI 供应商用途派生密钥后加密的 API 凭据',
    enabled TINYINT UNSIGNED NOT NULL DEFAULT 1 COMMENT '启用状态：0=停用，1=启用',
    created_at DATETIME COMMENT '创建时间',
    updated_at DATETIME COMMENT '修改时间'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='一组供后台写作助手调用的 AI 供应商配置';

CREATE TABLE IF NOT EXISTS ai_provider_default (
    id INT UNSIGNED NOT NULL PRIMARY KEY COMMENT '全局默认设置的固定单行 ID，值为 1',
    provider_id INT UNSIGNED NOT NULL COMMENT '当前默认 AI 供应商 ID',
    CONSTRAINT chk_ai_provider_default_slot CHECK (id = 1),
    CONSTRAINT fk_ai_provider_default FOREIGN KEY (provider_id) REFERENCES ai_provider(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='当前全局默认 AI 供应商指向；未指定默认时没有记录';

COMMIT;
