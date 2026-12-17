-- 回滚：删除录像计划保存天数字段（达梦方言）。
ALTER TABLE "gb_recording_plan" DROP COLUMN "retention_days";
