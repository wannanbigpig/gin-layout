ALTER TABLE `admin_login_logs`
    DROP KEY `aall_uid_session_id`,
    DROP COLUMN `session_id`;
