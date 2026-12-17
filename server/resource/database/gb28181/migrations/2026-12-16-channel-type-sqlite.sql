-- 报警/语音通道并入 gb_channel 后新增「通道类型码」列（SQLite 方言）。
-- 全新安装库由基线建表（已含该列），runner 通过列探测跳过本迁移。
ALTER TABLE "gb_channel" ADD COLUMN "channel_type" TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS "idx_channel_type" ON "gb_channel" ("channel_type");
