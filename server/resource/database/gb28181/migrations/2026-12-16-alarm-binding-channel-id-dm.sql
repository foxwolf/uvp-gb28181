-- 告警绑定改指向 gb_channel（达梦方言）。
ALTER TABLE "gb_alarm_binding" ADD "alarm_channel_id" BIGINT DEFAULT 0 NOT NULL;
CREATE INDEX "idx_alarm_binding_channel" ON "gb_alarm_binding" ("alarm_channel_id");
ALTER TABLE "gb_alarm_binding" DROP COLUMN "alarm_resource_id";
