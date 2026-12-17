-- 报警/语音通道并入 gb_channel 后新增「通道类型码」列（达梦方言）。
ALTER TABLE "gb_channel" ADD "channel_type" VARCHAR(3) DEFAULT '' NOT NULL;
CREATE INDEX "idx_channel_type" ON "gb_channel" ("channel_type");
