-- 回滚：SQL Server 方言。
IF EXISTS (SELECT 1 FROM sys.indexes WHERE name = N'idx_channel_type' AND object_id = OBJECT_ID(N'dbo.gb_channel'))
  DROP INDEX [idx_channel_type] ON [dbo].[gb_channel];
IF COL_LENGTH(N'dbo.gb_channel', N'channel_type') IS NOT NULL
BEGIN
  IF EXISTS (SELECT 1 FROM sys.default_constraints WHERE name = N'df_gb_channel_channel_type')
    ALTER TABLE [dbo].[gb_channel] DROP CONSTRAINT [df_gb_channel_channel_type];
  ALTER TABLE [dbo].[gb_channel] DROP COLUMN [channel_type];
END;
