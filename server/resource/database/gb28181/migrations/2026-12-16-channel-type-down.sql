-- 回滚：删除通道类型码列（MySQL）。
SET @ddl := IF(
  (SELECT COUNT(*) FROM information_schema.COLUMNS
   WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_channel' AND COLUMN_NAME = 'channel_type') > 0,
  'ALTER TABLE `gb_channel` DROP COLUMN `channel_type`',
  'SELECT 1'
);
PREPARE channel_type_down_stmt FROM @ddl;
EXECUTE channel_type_down_stmt;
DEALLOCATE PREPARE channel_type_down_stmt;
