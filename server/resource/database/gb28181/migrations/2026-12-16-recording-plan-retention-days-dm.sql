-- 录像计划：新增「录像文件保存天数」字段（达梦方言）。
ALTER TABLE "gb_recording_plan"
  ADD "retention_days" INT DEFAULT 0 NOT NULL;
