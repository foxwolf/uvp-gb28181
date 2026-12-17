-- 录像计划：新增「录像文件保存天数」字段（PostgreSQL 方言）
ALTER TABLE "gb_recording_plan"
  ADD COLUMN IF NOT EXISTS "retention_days" INTEGER NOT NULL DEFAULT 0;
