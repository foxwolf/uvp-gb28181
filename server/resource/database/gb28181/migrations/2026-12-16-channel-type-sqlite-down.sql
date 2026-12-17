-- 回滚：删除通道类型码列（SQLite 方言）。
DROP INDEX IF EXISTS "idx_channel_type";
ALTER TABLE "gb_channel" DROP COLUMN "channel_type";
