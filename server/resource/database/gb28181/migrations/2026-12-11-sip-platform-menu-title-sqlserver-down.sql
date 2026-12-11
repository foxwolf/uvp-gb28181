-- 回滚：菜单名改回全量脚本里的「SIP 接入信息」（开发库先前那个「接入信息」
-- 是历史手工改动，不在仓库口径里，回滚不还原它）。
-- 只认自己写进去的那个值（title='国标平台接入信息'），管理员后来改过的名字不会被覆盖。
UPDATE sys_menu SET title='SIP 接入信息', updated_at=CURRENT_TIMESTAMP
WHERE path='/gb28181/sip/platform' AND title='国标平台接入信息' AND deleted_at IS NULL;
