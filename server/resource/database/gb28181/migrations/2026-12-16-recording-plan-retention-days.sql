-- 录像计划：新增「录像文件保存天数」字段
-- Migration: 2026-12-16-recording-plan-retention-days
--
-- retention_days = 0 表示未单独设置，沿用国标服务配置里的「云端录像默认保留天数」；
-- 1-365 表示覆盖全局默认（该计划下通道的录像台账按它算到期时间）。
--
-- ⚠️ 只用于补进**已有的开发库**；全新环境由全量脚本建库（schema.ir.json 已同步）。
-- 幂等：MySQL 8 不支持 ADD COLUMN IF NOT EXISTS，用 information_schema 判断后动态执行。

SET @ddl := (
  SELECT IF(
    COUNT(*) = 0,
    'ALTER TABLE `gb_recording_plan` ADD COLUMN `retention_days` int NOT NULL DEFAULT 0 AFTER `description`',
    'SELECT 1'
  )
  FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_recording_plan' AND COLUMN_NAME = 'retention_days'
);
PREPARE stmt FROM @ddl; EXECUTE stmt; DEALLOCATE PREPARE stmt;
