-- 录像计划：新增「录像文件保存天数」字段（SQL Server 方言）。
IF COL_LENGTH(N'dbo.gb_recording_plan', N'retention_days') IS NULL
  ALTER TABLE [dbo].[gb_recording_plan]
    ADD [retention_days] INT NOT NULL CONSTRAINT [df_gb_recording_plan_retention_days] DEFAULT 0;
