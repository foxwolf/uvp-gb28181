-- 回滚：告警绑定恢复 alarm_resource_id 列（SQLite 方言，重建表）。
DROP INDEX IF EXISTS "idx_alarm_binding_channel";
DROP TABLE IF EXISTS "gb_alarm_binding_old";
CREATE TABLE "gb_alarm_binding_old" (
  "id" INTEGER PRIMARY KEY AUTOINCREMENT CHECK ("id" IS NULL OR (typeof("id") = 'integer' AND "id" >= 0)),
  "device_id" INTEGER NOT NULL CHECK ("device_id" IS NULL OR (typeof("device_id") = 'integer' AND "device_id" >= 0)),
  "channel_code" TEXT NOT NULL CHECK ("channel_code" IS NULL OR length("channel_code") <= 20),
  "alarm_resource_id" INTEGER NOT NULL CHECK ("alarm_resource_id" IS NULL OR (typeof("alarm_resource_id") = 'integer' AND "alarm_resource_id" >= 0)),
  "source" TEXT NOT NULL CHECK ("source" IS NULL OR length("source") <= 16) DEFAULT 'manual',
  "created_at" DATETIME NOT NULL,
  "updated_at" DATETIME NOT NULL
);
INSERT INTO "gb_alarm_binding_old" ("id", "device_id", "channel_code", "alarm_resource_id", "source", "created_at", "updated_at")
SELECT "id", "device_id", "channel_code", 0, "source", "created_at", "updated_at" FROM "gb_alarm_binding";
DROP TABLE "gb_alarm_binding";
ALTER TABLE "gb_alarm_binding_old" RENAME TO "gb_alarm_binding";
CREATE UNIQUE INDEX IF NOT EXISTS "uk_alarm_binding_channel" ON "gb_alarm_binding" ("device_id", "channel_code");
CREATE INDEX IF NOT EXISTS "idx_alarm_binding_device" ON "gb_alarm_binding" ("device_id");
CREATE INDEX IF NOT EXISTS "idx_alarm_binding_resource" ON "gb_alarm_binding" ("alarm_resource_id");
