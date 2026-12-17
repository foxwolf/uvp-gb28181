-- 回滚：告警绑定恢复 alarm_resource_id 列（PostgreSQL 方言）。
ALTER TABLE "gb_alarm_binding" ADD COLUMN IF NOT EXISTS "alarm_resource_id" BIGINT NOT NULL DEFAULT 0;
ALTER TABLE "gb_alarm_binding" DROP COLUMN IF EXISTS "alarm_channel_id";
ALTER TABLE "gb_alarm_binding" ALTER COLUMN "alarm_resource_id" DROP DEFAULT;
CREATE INDEX IF NOT EXISTS "idx_alarm_binding_resource" ON "gb_alarm_binding" ("alarm_resource_id");
