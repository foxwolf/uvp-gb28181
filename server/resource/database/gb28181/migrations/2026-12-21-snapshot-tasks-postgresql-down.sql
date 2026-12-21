DELETE FROM sys_casbin_rule WHERE v1 IN ('/api/gb28181/device-mgmt/snapshot-tasks','/api/gb28181/device-mgmt/snapshot-tasks/:sessionId') AND v2='GET';
DELETE FROM sys_menu_api WHERE api_id IN (SELECT id FROM sys_api WHERE path IN ('/api/gb28181/device-mgmt/snapshot-tasks','/api/gb28181/device-mgmt/snapshot-tasks/:sessionId') AND method='GET');
DELETE FROM sys_api WHERE path IN ('/api/gb28181/device-mgmt/snapshot-tasks','/api/gb28181/device-mgmt/snapshot-tasks/:sessionId') AND method='GET';
DROP TABLE IF EXISTS gb_snapshot_task;
