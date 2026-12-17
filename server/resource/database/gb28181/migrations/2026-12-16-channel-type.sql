-- 报警/语音通道并入 gb_channel 后新增「通道类型码」列（1.2.1，提交 5e545bef）。
-- 老库（1.2.0 及之前）升级必须补列：模型已带 channel_type，缺列时写通道记录会报 1054。
-- 全新库已由全量脚本建出该列，runner 探测到列存在时自动跳过本迁移。
SET @ddl := IF(
  (SELECT COUNT(*) FROM information_schema.COLUMNS
   WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_channel' AND COLUMN_NAME = 'channel_type') = 0,
  'ALTER TABLE `gb_channel` ADD COLUMN `channel_type` varchar(3) NOT NULL DEFAULT '''' COMMENT ''国标类型码 131/132 视频,134/135/140 报警,136/137 语音'' AFTER `id`',
  'SELECT 1'
);
PREPARE channel_type_stmt FROM @ddl;
EXECUTE channel_type_stmt;
DEALLOCATE PREPARE channel_type_stmt;

SET @ddl := IF(
  (SELECT COUNT(*) FROM information_schema.STATISTICS
   WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_channel' AND INDEX_NAME = 'idx_channel_type') = 0,
  'ALTER TABLE `gb_channel` ADD KEY `idx_channel_type` (`channel_type`)',
  'SELECT 1'
);
PREPARE channel_type_idx_stmt FROM @ddl;
EXECUTE channel_type_idx_stmt;
DEALLOCATE PREPARE channel_type_idx_stmt;
