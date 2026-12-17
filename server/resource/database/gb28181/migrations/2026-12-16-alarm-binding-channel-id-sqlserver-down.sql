-- 回滚：告警绑定恢复 alarm_resource_id 列（SQL Server 方言）。
IF COL_LENGTH(N'dbo.gb_alarm_binding', N'alarm_resource_id') IS NULL
  ALTER TABLE [dbo].[gb_alarm_binding]
    ADD [alarm_resource_id] BIGINT NOT NULL CONSTRAINT [df_gb_alarm_binding_alarm_resource_id] DEFAULT 0;
IF EXISTS (SELECT 1 FROM sys.indexes WHERE name = N'idx_alarm_binding_channel' AND object_id = OBJECT_ID(N'dbo.gb_alarm_binding'))
  DROP INDEX [idx_alarm_binding_channel] ON [dbo].[gb_alarm_binding];
IF COL_LENGTH(N'dbo.gb_alarm_binding', N'alarm_channel_id') IS NOT NULL
  ALTER TABLE [dbo].[gb_alarm_binding] DROP COLUMN [alarm_channel_id];
IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = N'idx_alarm_binding_resource' AND object_id = OBJECT_ID(N'dbo.gb_alarm_binding'))
  CREATE INDEX [idx_alarm_binding_resource] ON [dbo].[gb_alarm_binding] ([alarm_resource_id]);
