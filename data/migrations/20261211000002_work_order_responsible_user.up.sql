ALTER TABLE `work_order`
    ADD COLUMN `responsible_id` INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '当前申请侧责任人 ID，0=沿用原申请人',
    ADD KEY `idx_work_order_responsible` (`responsible_id`, `status`, `id`);

UPDATE `work_order` SET `responsible_id` = `applicant_id` WHERE `responsible_id` = 0;

ALTER TABLE `work_order_event`
    MODIFY COLUMN `action` VARCHAR(20) NOT NULL COMMENT 'submit=提交，resubmit=重新提交，claim=认领，assign=指派或转派，approve=通过，reject=驳回，return=退回，release=释放失效任职，transfer=移交申请责任';
