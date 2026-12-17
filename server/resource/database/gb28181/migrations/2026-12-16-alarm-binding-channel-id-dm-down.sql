-- 回滚：告警绑定恢复 alarm_resource_id 列（达梦方言）。
ALTER TABLE "gb_alarm_binding" ADD "alarm_resource_id" BIGINT DEFAULT 0 NOT NULL;
CREATE INDEX "idx_alarm_binding_resource" ON "gb_alarm_binding" ("alarm_resource_id");
ALTER TABLE "gb_alarm_binding" DROP COLUMN "alarm_channel_id";
