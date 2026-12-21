IF OBJECT_ID('gb_snapshot_task','U') IS NULL CREATE TABLE gb_snapshot_task (
 session_id VARCHAR(36) PRIMARY KEY,
 registry_session_id VARCHAR(36) NOT NULL,
 source VARCHAR(16) NOT NULL,
 client_id BIGINT NOT NULL, user_id BIGINT NOT NULL,
 device_id BIGINT NOT NULL, channel_id BIGINT NOT NULL,
 device_code VARCHAR(20) NOT NULL, channel_code VARCHAR(20) NOT NULL,
 operation_id VARCHAR(64) NOT NULL,
 snap_num INT NOT NULL, interval_seconds INT NOT NULL,
 state VARCHAR(24) NOT NULL, received_count INT NOT NULL, notified_count INT NOT NULL,
 notified_ids NVARCHAR(MAX) NOT NULL, token_digest VARCHAR(64) NOT NULL,
 failure_reason NVARCHAR(256) NOT NULL,
 created_at DATETIME2 NOT NULL, updated_at DATETIME2 NOT NULL,
 deadline_at DATETIME2 NULL, completed_at DATETIME2 NULL
);
IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name='idx_snap_task_registry' AND object_id=OBJECT_ID('gb_snapshot_task')) CREATE INDEX idx_snap_task_registry ON gb_snapshot_task (registry_session_id);
IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name='idx_snap_task_client' AND object_id=OBJECT_ID('gb_snapshot_task')) CREATE INDEX idx_snap_task_client ON gb_snapshot_task (client_id,created_at);
IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name='idx_snap_task_channel' AND object_id=OBJECT_ID('gb_snapshot_task')) CREATE INDEX idx_snap_task_channel ON gb_snapshot_task (channel_id,created_at);
IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name='idx_snap_task_deadline' AND object_id=OBJECT_ID('gb_snapshot_task')) CREATE INDEX idx_snap_task_deadline ON gb_snapshot_task (state,deadline_at);
IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name='idx_snap_task_token' AND object_id=OBJECT_ID('gb_snapshot_task')) CREATE INDEX idx_snap_task_token ON gb_snapshot_task (token_digest);

-- Existing image rows keep the device-facing session key. Missing notifications
-- cannot be inferred from the number of files on disk.
INSERT INTO gb_snapshot_task (session_id,registry_session_id,source,client_id,user_id,device_id,channel_id,
 device_code,channel_code,operation_id,snap_num,interval_seconds,state,received_count,notified_count,
 notified_ids,token_digest,failure_reason,created_at,updated_at)
SELECT r.session_id,r.registry_session_id,'openapi',r.client_id,0,r.internal_device_id,r.internal_channel_id,
 r.device_id,r.channel_id,r.operation_id,r.snap_num,r.interval_seconds,
 CASE WHEN r.state='failed' THEN 'failed' ELSE 'unknown' END,
 (SELECT COUNT(*) FROM gb_channel_snapshot s WHERE s.session_id=r.registry_session_id AND s.channel_id=r.internal_channel_id AND s.device_id=r.internal_device_id AND s.source='device' AND s.deleted_at IS NULL),
 0,'[]','','',r.created_at,r.updated_at
FROM sys_openapi_device_capture_session r
WHERE NOT EXISTS (SELECT 1 FROM gb_snapshot_task t WHERE t.session_id=r.session_id);

INSERT INTO sys_api (title,path,method,api_group,created_at,updated_at,created_by)
SELECT v.title,v.path,'GET',N'图像库',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1
FROM (
 SELECT N'抓拍任务列表' title,'/api/gb28181/device-mgmt/snapshot-tasks' path
 UNION ALL SELECT N'抓拍任务详情','/api/gb28181/device-mgmt/snapshot-tasks/:sessionId'
) v
WHERE NOT EXISTS (SELECT 1 FROM sys_api a WHERE a.path=v.path AND a.method='GET');

INSERT INTO sys_menu_api (menu_id,api_id)
SELECT m.id,a.id FROM sys_menu m CROSS JOIN sys_api a
WHERE m.permission='gb28181:snapshot:view' AND a.method='GET' AND a.path IN ('/api/gb28181/device-mgmt/snapshot-tasks','/api/gb28181/device-mgmt/snapshot-tasks/:sessionId')
AND NOT EXISTS (SELECT 1 FROM sys_menu_api ma WHERE ma.menu_id=m.id AND ma.api_id=a.id);

INSERT INTO sys_casbin_rule (ptype,v0,v1,v2,v3,v4,v5)
SELECT p.ptype,p.v0,a.path,p.v2,p.v3,p.v4,p.v5
FROM sys_casbin_rule p CROSS JOIN sys_api a
WHERE p.ptype='p' AND p.v1='/api/gb28181/device-mgmt/snapshots' AND p.v2='GET'
 AND a.path IN ('/api/gb28181/device-mgmt/snapshot-tasks','/api/gb28181/device-mgmt/snapshot-tasks/:sessionId') AND a.method='GET'
 AND NOT EXISTS (SELECT 1 FROM sys_casbin_rule r WHERE r.ptype=p.ptype AND r.v0=p.v0 AND r.v1=a.path AND r.v2=p.v2 AND r.v3=p.v3);
