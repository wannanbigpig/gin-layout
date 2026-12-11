ALTER TABLE `file_object_deletions`
    ADD COLUMN `not_before` datetime DEFAULT NULL COMMENT '最早允许删除对象的时间，NULL 表示可立即删除' AFTER `object_key`;
