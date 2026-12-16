-- 回滚：放回「流媒体管理」（140355）下，恢复原名「接入管理」、原图标与排序。
--
-- 只认本迁移写进去的 parent_id=0 + title='推拉流管理'，管理员后来改过的名字不会被覆盖。
UPDATE sys_menu SET parent_id=140355, title='接入管理', icon='lucide:RadioTower', sort=30, updated_at=CURRENT_TIMESTAMP
WHERE path='/media/ingress' AND parent_id=0 AND title='推拉流管理' AND deleted_at IS NULL;
