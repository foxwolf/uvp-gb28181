-- 回滚：删除录像计划保存天数字段（SQL Server 方言）。
IF COL_LENGTH(N'dbo.gb_recording_plan', N'retention_days') IS NOT NULL
  ALTER TABLE [dbo].[gb_recording_plan]
    DROP CONSTRAINT [df_gb_recording_plan_retention_days];
IF COL_LENGTH(N'dbo.gb_recording_plan', N'retention_days') IS NOT NULL
  ALTER TABLE [dbo].[gb_recording_plan] DROP COLUMN [retention_days];
