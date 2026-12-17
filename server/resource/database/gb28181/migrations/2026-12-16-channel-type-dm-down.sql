-- 回滚：删除通道类型码列（达梦方言）。
DROP INDEX "idx_channel_type";
ALTER TABLE "gb_channel" DROP COLUMN "channel_type";
