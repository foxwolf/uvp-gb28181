-- 告警绑定改指向 gb_channel（1.2.1，提交 5e545bef）：
-- `alarm_resource_id`（指向已废弃的 gb_alarm_resource）被 `alarm_channel_id`（gb_channel.id，
-- channel_type=134 的报警输入）替代。老库升级必须补新列、删旧列，否则：
--   1. 写绑定记录会因缺 alarm_channel_id 报 1054；
--   2. 旧列 alarm_resource_id 是 NOT NULL 且无默认值，插入不提供它会被拒绝。
-- 旧绑定数据无对应通道映射，alarm_channel_id 统一置 0（不再匹配任何报警输入），绑定行保留。
-- 全新库已由全量脚本建好，runner 探测到 alarm_channel_id 存在时自动跳过本迁移。

SET @ddl := IF(
  (SELECT COUNT(*) FROM information_schema.COLUMNS
   WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_alarm_binding' AND COLUMN_NAME = 'alarm_channel_id') = 0,
  'ALTER TABLE `gb_alarm_binding` ADD COLUMN `alarm_channel_id` bigint unsigned NOT NULL DEFAULT 0 COMMENT ''指向 gb_channel.id(channel_type=134 的报警输入)'' AFTER `channel_code`',
  'SELECT 1'
);
PREPARE alarm_binding_channel_col_stmt FROM @ddl;
EXECUTE alarm_binding_channel_col_stmt;
DEALLOCATE PREPARE alarm_binding_channel_col_stmt;

SET @ddl := IF(
  (SELECT COUNT(*) FROM information_schema.STATISTICS
   WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_alarm_binding' AND INDEX_NAME = 'idx_alarm_binding_channel') = 0,
  'ALTER TABLE `gb_alarm_binding` ADD KEY `idx_alarm_binding_channel` (`alarm_channel_id`)',
  'SELECT 1'
);
PREPARE alarm_binding_channel_idx_stmt FROM @ddl;
EXECUTE alarm_binding_channel_idx_stmt;
DEALLOCATE PREPARE alarm_binding_channel_idx_stmt;

SET @ddl := IF(
  (SELECT COUNT(*) FROM information_schema.STATISTICS
   WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_alarm_binding' AND INDEX_NAME = 'idx_alarm_binding_resource') > 0,
  'ALTER TABLE `gb_alarm_binding` DROP INDEX `idx_alarm_binding_resource`',
  'SELECT 1'
);
PREPARE alarm_binding_resource_idx_drop_stmt FROM @ddl;
EXECUTE alarm_binding_resource_idx_drop_stmt;
DEALLOCATE PREPARE alarm_binding_resource_idx_drop_stmt;

SET @ddl := IF(
  (SELECT COUNT(*) FROM information_schema.COLUMNS
   WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_alarm_binding' AND COLUMN_NAME = 'alarm_resource_id') > 0,
  'ALTER TABLE `gb_alarm_binding` DROP COLUMN `alarm_resource_id`',
  'SELECT 1'
);
PREPARE alarm_binding_resource_col_drop_stmt FROM @ddl;
EXECUTE alarm_binding_resource_col_drop_stmt;
DEALLOCATE PREPARE alarm_binding_resource_col_drop_stmt;
