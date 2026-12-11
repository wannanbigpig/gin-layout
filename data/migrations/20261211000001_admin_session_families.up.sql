ALTER TABLE `admin_login_logs`
    ADD COLUMN `session_id` CHAR(36) NOT NULL DEFAULT '' COMMENT '同一设备登录期间跨令牌刷新保持不变的会话 ID，空表示未关联成功会话',
    ADD KEY `aall_uid_session_id` (`uid`, `session_id`);

-- 历史版本未记录刷新链；每条已有会话以自身 JWT ID 作为此后轮换的起点。
UPDATE `admin_login_logs`
SET `session_id` = `jwt_id`
WHERE `login_status` = 1 AND `jwt_id` <> '';
