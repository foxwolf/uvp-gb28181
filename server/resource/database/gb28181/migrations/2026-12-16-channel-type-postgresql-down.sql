-- 回滚：PostgreSQL 方言。
DROP INDEX IF EXISTS "idx_channel_type";
ALTER TABLE "gb_channel" DROP COLUMN IF EXISTS "channel_type";
