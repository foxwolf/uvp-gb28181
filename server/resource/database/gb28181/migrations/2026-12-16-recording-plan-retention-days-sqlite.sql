-- 录像计划：新增「录像文件保存天数」字段（SQLite 方言）
-- Migration: 2026-12-16-recording-plan-retention-days
--
-- retention_days = 0 表示未单独设置，沿用国标服务配置里的「云端录像默认保留天数」；
-- 1-365 表示覆盖全局默认（该计划下通道的录像台账按它算到期时间）。
--
-- ⚠️ SQLite 没有 ADD COLUMN IF NOT EXISTS；迁移账本保证本文件只执行一次。
--    全新安装库由基线建表（已含该列），runner 通过列探测跳过本迁移。
ALTER TABLE "gb_recording_plan"
  ADD COLUMN "retention_days" INTEGER NOT NULL DEFAULT 0;
