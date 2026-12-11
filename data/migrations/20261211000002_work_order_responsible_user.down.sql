ALTER TABLE `work_order_event`
    MODIFY COLUMN `action` VARCHAR(20) NOT NULL COMMENT 'submit=提交，resubmit=重新提交，claim=认领，assign=指派或转派，approve=通过，reject=驳回，return=退回，release=释放失效任职';

ALTER TABLE `work_order`
    DROP KEY `idx_work_order_responsible`,
    DROP COLUMN `responsible_id`;
