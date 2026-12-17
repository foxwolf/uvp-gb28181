-- 报警/语音通道并入 gb_channel 后新增「通道类型码」列（SQL Server 方言）。
IF COL_LENGTH(N'dbo.gb_channel', N'channel_type') IS NULL
  ALTER TABLE [dbo].[gb_channel]
    ADD [channel_type] NVARCHAR(3) NOT NULL CONSTRAINT [df_gb_channel_channel_type] DEFAULT N'';
IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = N'idx_channel_type' AND object_id = OBJECT_ID(N'dbo.gb_channel'))
  CREATE INDEX [idx_channel_type] ON [dbo].[gb_channel] ([channel_type]);
