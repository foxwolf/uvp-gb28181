-- 侧边栏「接入信息」改名为「国标平台接入信息」。
--
-- 只改 title，path / name / component / permission 一律不动：
--   `gb28181-sip-platform` 这个 route name、`/gb28181/sip/platform` 这个路径
--   以及按路径挂的权限点都在它们身上，改了老书签和权限会一起断。
--
-- ⚠️ 两种旧名都要认：全量脚本与种子里是「SIP 接入信息」，
--    而开发库早年被人手工改成了「接入信息」（所以老板看到的是后者）。
--    只认一个值的话，另一边就会静默不改。
UPDATE sys_menu SET title='国标平台接入信息', updated_at=CURRENT_TIMESTAMP
WHERE path='/gb28181/sip/platform' AND title IN ('接入信息', 'SIP 接入信息') AND deleted_at IS NULL;
