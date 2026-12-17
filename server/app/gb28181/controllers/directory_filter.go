package controllers

import (
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"uvplatform.com/uvp-gb28181/app/gb28181/civilcode"
	gbdirectory "uvplatform.com/uvp-gb28181/app/gb28181/directory"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	basemodels "uvplatform.com/uvp-gb28181/app/models"
)

type directoryDeviceScope struct {
	IDs        []uint
	Codes      []string
	ChannelIDs []uint
}

func resolveDirectoryDeviceScope(c *gin.Context, db *gorm.DB) (*directoryDeviceScope, error) {
	filter, err := gbdirectory.ParseFilter(c.Query("directoryView"), c.Query("directoryKey"), "")
	if err != nil || filter == nil {
		return nil, err
	}
	var ids []uint
	if filter.Kind == gbdirectory.FilterReportedArea {
		if strings.HasPrefix(filter.Key, "administrative:direct:catalog:") {
			return resolveDirectCatalogScope(c, db, filter.NodeID)
		}
		return resolveAdministrativeScope(c, db, filter.Key)
	}
	if filter.View == "administrative" && (filter.Kind == gbdirectory.FilterNationalArea || filter.Kind == gbdirectory.FilterNationalUnknown) {
		var active []uint
		if err := db.WithContext(c.Request.Context()).Model(&gbmodels.GbCatalogNode{}).Scopes(ownerDeptScope(c)).Where("node_type = ?", gbmodels.NodeTypeReportedArea).Limit(1).Pluck("id", &active).Error; err != nil {
			return nil, err
		}
		if len(active) > 0 {
			return resolveAdministrativeScope(c, db, filter.Key)
		}
	}
	switch filter.Kind {
	case gbdirectory.FilterDepartment:
		departments, _, err := visibleDirectoryDepartments(c, db)
		if err != nil {
			return nil, err
		}
		deptIDs, exists := gbdirectory.CollectDepartmentSubtreeIDs(departments, filter.DepartmentID)
		if !exists {
			return nil, gbdirectory.ErrDepartmentNotFound
		}
		if err := db.WithContext(c.Request.Context()).Model(&gbmodels.GbDevice{}).
			Scopes(ownerDeptScope(c)).Where("owner_dept_id IN ?", deptIDs).Pluck("id", &ids).Error; err != nil {
			return nil, err
		}
	case gbdirectory.FilterDepartmentEmpty:
		departmentExists := db.WithContext(c.Request.Context()).Model(&basemodels.SysDepartment{}).
			Select("1").Where("sys_department.id = gb_device.owner_dept_id")
		query := db.WithContext(c.Request.Context()).Model(&gbmodels.GbDevice{}).
			Scopes(ownerDeptScope(c)).Where("owner_dept_id = 0 OR NOT EXISTS (?)", departmentExists)
		result := &directoryDeviceScope{IDs: []uint{}, Codes: []string{}}
		if err := query.Pluck("id", &result.IDs).Error; err != nil {
			return nil, err
		}
		if len(result.IDs) > 0 {
			if err := query.Session(&gorm.Session{}).Where("id IN ?", result.IDs).Distinct().Pluck("device_id", &result.Codes).Error; err != nil {
				return nil, err
			}
		}
		return result, nil
	case gbdirectory.FilterBusinessEmpty:
		return &directoryDeviceScope{IDs: []uint{}, Codes: []string{}, ChannelIDs: []uint{}}, nil
	case gbdirectory.FilterCustomGroup:
		var group gbmodels.GbCustomGroup
		result := db.WithContext(c.Request.Context()).Scopes(ownerDeptScope(c)).Where("id = ?", filter.GroupID).Limit(1).Find(&group)
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected == 0 {
			return nil, gbdirectory.ErrGroupNotFound
		}
		var groupIDs []uint
		if err := db.WithContext(c.Request.Context()).Model(&gbmodels.GbCustomGroup{}).Scopes(ownerDeptScope(c)).Where("path LIKE ?", group.Path+"%").Pluck("id", &groupIDs).Error; err != nil {
			return nil, err
		}
		if err := db.WithContext(c.Request.Context()).Model(&gbmodels.GbCustomGroupDevice{}).Distinct("device_id").Where("group_id IN ?", groupIDs).Pluck("device_id", &ids).Error; err != nil {
			return nil, err
		}
	case gbdirectory.FilterCustomUngrouped:
		query := db.WithContext(c.Request.Context()).Model(&gbmodels.GbDevice{}).Scopes(ownerDeptScope(c))
		if filter.OwnerDeptScoped {
			query = query.Where("owner_dept_id = ?", filter.OwnerDeptID)
		}
		if err := query.Where("NOT EXISTS (?)", db.Model(&gbmodels.GbCustomGroupDevice{}).Select("1").Where("gb_custom_group_device.device_id = gb_device.id")).Pluck("id", &ids).Error; err != nil {
			return nil, err
		}
	case gbdirectory.FilterNationalCatalog:
		var root gbmodels.GbCatalogNode
		result := db.WithContext(c.Request.Context()).Scopes(ownerDeptScope(c)).Where("id = ?", filter.NodeID).Limit(1).Find(&root)
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected == 0 {
			return nil, fmt.Errorf("catalog node not found")
		}
		if err := db.WithContext(c.Request.Context()).Model(&gbmodels.GbCatalogNode{}).Scopes(ownerDeptScope(c)).Distinct("device_id").Where("path LIKE ? AND device_id IS NOT NULL", root.Path+"%").Pluck("device_id", &ids).Error; err != nil {
			return nil, err
		}
	case gbdirectory.FilterBusinessCatalog:
		var root gbmodels.GbCatalogNode
		result := db.WithContext(c.Request.Context()).Scopes(ownerDeptScope(c)).Where("id = ?", filter.NodeID).Limit(1).Find(&root)
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected == 0 || (!gbdirectory.IsBusinessContainerType(root.NodeType) && root.NodeType != gbmodels.NodeTypeChannel) {
			return nil, fmt.Errorf("business catalog node not found")
		}
		channelIDs, err := gbdirectory.CollectBusinessLeafChannelIDs(c.Request.Context(), db, ownerDeptScope(c), root)
		if err != nil {
			return nil, err
		}
		resultScope := &directoryDeviceScope{ChannelIDs: channelIDs}
		if len(channelIDs) > 0 {
			var channelCodes []string
			if err := db.WithContext(c.Request.Context()).Model(&gbmodels.GbChannel{}).
				Scopes(visibleScope(c)).Where("id IN ?", channelIDs).Distinct().Pluck("device_id", &channelCodes).Error; err != nil {
				return nil, err
			}
			resultScope.Codes = channelCodes
			if len(channelCodes) > 0 {
				if err := db.WithContext(c.Request.Context()).Model(&gbmodels.GbDevice{}).
					Scopes(visibleScope(c)).Where("device_id IN ?", channelCodes).Pluck("id", &resultScope.IDs).Error; err != nil {
					return nil, err
				}
			}
		}
		return resultScope, nil
	// FilterDevice 与旧的 FilterBusinessDevice 语义相同：都只收窄到一台设备。
	// 区别只在 key 来自哪棵目录树，筛选口径必须一致，否则地图与列表会分叉。
	case gbdirectory.FilterBusinessDevice, gbdirectory.FilterDevice:
		var device gbmodels.GbDevice
		result := db.WithContext(c.Request.Context()).Scopes(ownerDeptScope(c)).Where("id = ?", filter.NodeID).Limit(1).Find(&device)
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected == 1 {
			ids = []uint{device.ID}
		}
	default:
		deptIDs, err := visibleDirectoryDeptIDs(c, db)
		if err != nil {
			return nil, err
		}
		lookup := civilcode.NewService(db)
		if err := lookup.WarmCache(c.Request.Context()); err != nil {
			return nil, err
		}
		for _, deptID := range deptIDs {
			placements, err := gbdirectory.ResolveNationalPlacements(c.Request.Context(), db, deptID, lookup)
			if err != nil {
				return nil, err
			}
			for id, placement := range placements {
				if filter.Kind == gbdirectory.FilterNationalUnknown && placement.ResolvedCode == "" || filter.Kind == gbdirectory.FilterNationalArea && areaContains(filter.Code, placement.ResolvedCode) {
					ids = append(ids, id)
				}
			}
		}
	}
	var codes []string
	if len(ids) > 0 {
		if err := db.WithContext(c.Request.Context()).Model(&gbmodels.GbDevice{}).Scopes(ownerDeptScope(c)).Where("id IN ?", ids).Pluck("device_id", &codes).Error; err != nil {
			return nil, err
		}
	}
	return &directoryDeviceScope{IDs: ids, Codes: codes}, nil
}

func areaContains(area, resolved string) bool {
	if len(area) == 8 {
		return area == resolved
	}
	if len(area) != 6 || len(resolved) < 6 {
		return false
	}
	switch {
	case strings.HasSuffix(area, "0000"):
		return area[:2] == resolved[:2]
	case strings.HasSuffix(area, "00"):
		return area[:4] == resolved[:4]
	default:
		return area == resolved[:6]
	}
}

// 多屏每次展开或刷新只读该目录的直属通道，避免为每一页重建整棵行政区划树。
func resolveDirectCatalogScope(c *gin.Context, db *gorm.DB, id uint) (*directoryDeviceScope, error) {
	db = db.WithContext(c.Request.Context())
	result := &directoryDeviceScope{ChannelIDs: []uint{}}
	var root gbmodels.GbCatalogNode
	q := db.Scopes(ownerDeptScope(c)).Where("id = ? AND node_type = ? AND source = ?", id, gbmodels.NodeTypeReportedArea, gbmodels.NodeSourceCatalog).Limit(1).Find(&root)
	if q.Error != nil || q.RowsAffected == 0 {
		return result, q.Error
	}
	if err := db.Model(&gbmodels.GbDevice{}).Where("owner_dept_id = ? AND device_id = ?", root.OwnerDeptID, root.SourceDeviceID).Pluck("id", &result.IDs).Error; err != nil {
		return nil, err
	}
	if len(result.IDs) == 0 {
		return result, nil
	}
	err := db.Model(&gbmodels.GbChannel{}).Where("owner_dept_id = ? AND device_id = ? AND civil_code = ?", root.OwnerDeptID, root.SourceDeviceID, root.Code).Pluck("id", &result.ChannelIDs).Error
	if len(result.ChannelIDs) == 0 {
		result.IDs = nil
	} else {
		result.Codes = []string{root.SourceDeviceID}
	}
	return result, err
}

// 行政区划可以同时包含普通设备、多个上报平台以及各自的直属通道。
// 复用同一份可见树，防止按设备反查时把同平台的兄弟社区整体带入。
func resolveAdministrativeScope(c *gin.Context, db *gorm.DB, key string) (*directoryDeviceScope, error) {
	ctx := c.Request.Context()
	depts, err := visibleDirectoryDeptIDs(c, db)
	if err != nil {
		return nil, err
	}
	lookup := civilcode.NewService(db)
	if err = lookup.WarmCache(ctx); err != nil {
		return nil, err
	}
	result := &directoryDeviceScope{ChannelIDs: []uint{}}
	devices := map[string]bool{}
	var ordinary []string
	var visit func([]gbdirectory.DirectoryNodeVO, bool)
	visit = func(nodes []gbdirectory.DirectoryNodeVO, inside bool) {
		for _, n := range nodes {
			selected := inside || n.Key == key
			if selected && n.Device != nil {
				ordinary = append(ordinary, n.Device.DeviceID)
				devices[n.Device.DeviceID] = true
			}
			if selected || n.Meta["directKey"] == key {
				for _, ch := range n.DirectChannels {
					result.ChannelIDs = append(result.ChannelIDs, ch.ID)
					devices[ch.DeviceID] = true
				}
			}
			visit(n.Children, selected)
		}
	}
	for _, dept := range depts {
		part, e := gbdirectory.BuildAdministrativeTree(ctx, db, dept, lookup)
		if e != nil {
			return nil, e
		}
		visit(part, false)
	}
	if len(ordinary) > 0 {
		var chIDs []uint
		if err := db.WithContext(ctx).Model(&gbmodels.GbChannel{}).Scopes(ownerDeptScope(c)).Where("device_id IN ?", ordinary).Pluck("id", &chIDs).Error; err != nil {
			return nil, err
		}
		result.ChannelIDs = append(result.ChannelIDs, chIDs...)
	}
	for device := range devices {
		result.Codes = append(result.Codes, device)
	}
	if len(result.Codes) > 0 {
		if err := db.WithContext(ctx).Model(&gbmodels.GbDevice{}).Scopes(ownerDeptScope(c)).Where("device_id IN ?", result.Codes).Order("id").Pluck("id", &result.IDs).Error; err != nil {
			return nil, err
		}
	}
	return result, nil
}
