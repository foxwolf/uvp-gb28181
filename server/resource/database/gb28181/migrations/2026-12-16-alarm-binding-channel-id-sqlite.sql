-- 告警绑定改指向 gb_channel（SQLite 方言）。
-- 旧列 alarm_resource_id 带 CHECK 约束，SQLite 不能直接 DROP COLUMN 删它 ⇒ 重建表。
-- 旧绑定无通道映射：alarm_channel_id 置 0，绑定行保留。
-- 全新安装库已由基线建表（已含新列），runner 通过列探测跳过本迁移。
DROP INDEX IF EXISTS "idx_alarm_binding_resource";
DROP TABLE IF EXISTS "gb_alarm_binding_new";
CREATE TABLE "gb_alarm_binding_new" (
  "id" INTEGER PRIMARY KEY AUTOINCREMENT CHECK ("id" IS NULL OR (typeof("id") = 'integer' AND "id" >= 0)),
  "device_id" INTEGER NOT NULL CHECK ("device_id" IS NULL OR (typeof("device_id") = 'integer' AND "device_id" >= 0)),
  "channel_code" TEXT NOT NULL CHECK ("channel_code" IS NULL OR length("channel_code") <= 20),
  "alarm_channel_id" INTEGER NOT NULL CHECK ("alarm_channel_id" IS NULL OR (typeof("alarm_channel_id") = 'integer' AND "alarm_channel_id" >= 0)),
  "source" TEXT NOT NULL CHECK ("source" IS NULL OR length("source") <= 16) DEFAULT 'manual',
  "created_at" DATETIME NOT NULL,
  "updated_at" DATETIME NOT NULL
);
INSERT INTO "gb_alarm_binding_new" ("id", "device_id", "channel_code", "alarm_channel_id", "source", "created_at", "updated_at")
SELECT "id", "device_id", "channel_code", 0, "source", "created_at", "updated_at" FROM "gb_alarm_binding";
DROP TABLE "gb_alarm_binding";
ALTER TABLE "gb_alarm_binding_new" RENAME TO "gb_alarm_binding";
CREATE UNIQUE INDEX IF NOT EXISTS "uk_alarm_binding_channel" ON "gb_alarm_binding" ("device_id", "channel_code");
CREATE INDEX IF NOT EXISTS "idx_alarm_binding_device" ON "gb_alarm_binding" ("device_id");
CREATE INDEX IF NOT EXISTS "idx_alarm_binding_channel" ON "gb_alarm_binding" ("alarm_channel_id");
