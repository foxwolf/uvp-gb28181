-- 回滚：告警绑定恢复旧的 alarm_resource_id 列（MySQL）。
SET @ddl := IF(
  (SELECT COUNT(*) FROM information_schema.COLUMNS
   WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_alarm_binding' AND COLUMN_NAME = 'alarm_resource_id') = 0,
  'ALTER TABLE `gb_alarm_binding` ADD COLUMN `alarm_resource_id` bigint unsigned NOT NULL DEFAULT 0 AFTER `channel_code`',
  'SELECT 1'
);
PREPARE alarm_binding_restore_col_stmt FROM @ddl;
EXECUTE alarm_binding_restore_col_stmt;
DEALLOCATE PREPARE alarm_binding_restore_col_stmt;

SET @ddl := IF(
  (SELECT COUNT(*) FROM information_schema.STATISTICS
   WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_alarm_binding' AND INDEX_NAME = 'idx_alarm_binding_resource') = 0,
  'ALTER TABLE `gb_alarm_binding` ADD KEY `idx_alarm_binding_resource` (`alarm_resource_id`)',
  'SELECT 1'
);
PREPARE alarm_binding_restore_idx_stmt FROM @ddl;
EXECUTE alarm_binding_restore_idx_stmt;
DEALLOCATE PREPARE alarm_binding_restore_idx_stmt;

SET @ddl := IF(
  (SELECT COUNT(*) FROM information_schema.STATISTICS
   WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_alarm_binding' AND INDEX_NAME = 'idx_alarm_binding_channel') > 0,
  'ALTER TABLE `gb_alarm_binding` DROP INDEX `idx_alarm_binding_channel`',
  'SELECT 1'
);
PREPARE alarm_binding_restore_chan_idx_drop_stmt FROM @ddl;
EXECUTE alarm_binding_restore_chan_idx_drop_stmt;
DEALLOCATE PREPARE alarm_binding_restore_chan_idx_drop_stmt;

SET @ddl := IF(
  (SELECT COUNT(*) FROM information_schema.COLUMNS
   WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_alarm_binding' AND COLUMN_NAME = 'alarm_channel_id') > 0,
  'ALTER TABLE `gb_alarm_binding` DROP COLUMN `alarm_channel_id`',
  'SELECT 1'
);
PREPARE alarm_binding_restore_chan_col_drop_stmt FROM @ddl;
EXECUTE alarm_binding_restore_chan_col_drop_stmt;
DEALLOCATE PREPARE alarm_binding_restore_chan_col_drop_stmt;
