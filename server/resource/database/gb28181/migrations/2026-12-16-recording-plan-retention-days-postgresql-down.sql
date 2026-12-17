-- 回滚：删除录像计划保存天数字段（PostgreSQL 方言）。
ALTER TABLE "gb_recording_plan" DROP COLUMN IF EXISTS "retention_days";
