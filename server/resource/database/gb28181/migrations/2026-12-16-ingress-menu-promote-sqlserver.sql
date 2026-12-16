-- 侧边栏「推拉流管理」从「流媒体管理」下独立为顶级菜单，排在「流媒体管理」正上方。
--
-- 只动菜单树的归属 / 标题 / 图标 / 排序 / 显示，path / name / component 一律不动：
--   `/media/ingress` 这个路径、`media-ingress` 这个 route name、
--   以及按菜单 id 140428 挂的 sys_menu_api / sys_role_menu 权限都挂在它们身上，
--   改了老书签、路由身份和权限会一起断。
--
-- 旧种子行 hide=1（在流媒体管理下时被当作隐藏项），独立成顶级菜单后必须设回 0，
-- 否则侧边栏根本看不到这一项。
UPDATE sys_menu SET parent_id=0, title='推拉流管理', icon='lucide:ArrowDownUp', sort=155, hide=0, updated_at=CURRENT_TIMESTAMP
WHERE path='/media/ingress' AND deleted_at IS NULL;
