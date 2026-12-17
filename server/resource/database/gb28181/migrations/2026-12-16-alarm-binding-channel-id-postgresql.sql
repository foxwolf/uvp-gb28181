-- 告警绑定改指向 gb_channel（PostgreSQL 方言）。
-- 旧列没有可迁移的通道映射：存量行 alarm_channel_id 置 0，绑定行保留；删旧列。
ALTER TABLE "gb_alarm_binding" ADD COLUMN IF NOT EXISTS "alarm_channel_id" BIGINT NOT NULL DEFAULT 0;
ALTER TABLE "gb_alarm_binding" DROP COLUMN IF EXISTS "alarm_resource_id";
ALTER TABLE "gb_alarm_binding" ALTER COLUMN "alarm_channel_id" DROP DEFAULT;
CREATE INDEX IF NOT EXISTS "idx_alarm_binding_channel" ON "gb_alarm_binding" ("alarm_channel_id");
