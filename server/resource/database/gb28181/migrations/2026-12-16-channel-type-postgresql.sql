-- 报警/语音通道并入 gb_channel 后新增「通道类型码」列（PostgreSQL 方言）。
ALTER TABLE "gb_channel" ADD COLUMN IF NOT EXISTS "channel_type" VARCHAR(3) NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS "idx_channel_type" ON "gb_channel" ("channel_type");
