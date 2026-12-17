package directory

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"
	gbconfig "uvplatform.com/uvp-gb28181/app/gb28181/config"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

type AreaChannel struct {
	ID        uint
	DeviceID  string
	CivilCode string
	Status    int8
}

// 下级平台上报的是一棵按来源隔离的树。只合并字典能确认的省市县，
// 其余目录必须沿上报的父节点连接，不能按编码前缀或同名推断归属。
func mergeReportedAreas(ctx context.Context, db *gorm.DB, dept uint, lookup CivilCodeLookup, tree []DirectoryNodeVO) ([]DirectoryNodeVO, error) {
	var areas []gbmodels.GbCatalogNode
	if err := db.WithContext(ctx).Where("owner_dept_id = ? AND node_type = ? AND source = ?", dept, gbmodels.NodeTypeReportedArea, gbmodels.NodeSourceCatalog).Order("sort_order, id").Find(&areas).Error; err != nil || len(areas) == 0 {
		return tree, err
	}
	// 先按 key 建索引，再一次性展开，避免乱序、跨平台同码及重复的省市县。
	nodes := map[string]*DirectoryNodeVO{}
	children := map[string][]string{}
	sources := map[string]DirectoryNodeVO{}
	placement := map[string]string{}
	add := func(parent string, n DirectoryNodeVO) {
		if nodes[n.Key] != nil {
			return
		}
		nodes[n.Key] = &n
		children[parent] = append(children[parent], n.Key)
	}
	var index func(string, []DirectoryNodeVO)
	index = func(parent string, items []DirectoryNodeVO) {
		for _, n := range items {
			if n.Device != nil {
				sources[n.Code] = n
				placement[n.Code] = parent
				continue
			}
			sub := n.Children
			n.Children = nil
			add(parent, n)
			index(n.Key, sub)
		}
	}
	index("", tree)
	type identity struct{ source, code string }
	keys := map[identity]string{}
	byID := map[uint]identity{}
	platforms := map[string]bool{}
	for _, a := range areas {
		if _, ok := sources[a.SourceDeviceID]; !ok {
			continue
		}
		id := identity{a.SourceDeviceID, a.Code}
		byID[a.ID] = id
		platforms[id.source] = true
		key := fmt.Sprintf("administrative:catalog:%d", a.ID)
		if p := ProjectCivilCode(a.Code, a.Name, lookup); len(a.Code) <= 6 && p.Reason == "" {
			parent := ""
			for _, part := range projectionChain(p.Code, lookup) {
				key = "administrative:area:" + part.Code
				add(parent, DirectoryNodeVO{Key: key, Code: part.Code, Name: part.Name, Type: "area", ReadOnly: true})
				parent = key
			}
		}
		keys[id] = key
	}
	for _, a := range areas {
		id, ok := byID[a.ID]
		if !ok {
			continue
		}
		key := keys[id]
		if nodes[key] != nil {
			nodes[key].Meta = map[string]string{"reported": "true"}
			continue
		}
		parent := placement[id.source]
		if a.ParentID != nil {
			if p, ok := byID[*a.ParentID]; ok && p.source == id.source {
				parent = keys[p]
			}
		}
		add(parent, DirectoryNodeVO{Key: key, Type: string(a.NodeType), Name: a.Name, Code: a.Code, ReadOnly: true, Meta: map[string]string{"reported": "true", "sourceName": sources[id.source].Name, "sourceDeviceId": id.source}})
	}
	codes := make([]string, 0, len(platforms))
	for code := range platforms {
		codes = append(codes, code)
	}
	if len(codes) == 0 {
		return tree, nil
	}
	var channels []AreaChannel
	q := db.WithContext(ctx).Model(&gbmodels.GbChannel{}).Select("id,device_id,civil_code,status").Where("owner_dept_id = ? AND device_id IN ?", dept, codes)
	if dropped := gbconfig.ChannelTypeFilter(); len(dropped) > 0 {
		q = q.Where("channel_type NOT IN ?", dropped)
	}
	if err := q.Find(&channels).Error; err != nil {
		return nil, err
	}
	// 不可达的目录（例如循环引用）不能吞掉通道。
	reachable := map[string]bool{}
	var visit func(string)
	visit = func(key string) {
		if reachable[key] {
			return
		}
		reachable[key] = true
		for _, child := range children[key] {
			visit(child)
		}
	}
	visit("")
	unmatched := map[string][]AreaChannel{}
	matched := map[string]bool{}
	for _, ch := range channels {
		key := keys[identity{ch.DeviceID, ch.CivilCode}]
		if key == "" || !reachable[key] {
			unmatched[ch.DeviceID] = append(unmatched[ch.DeviceID], ch)
			continue
		}
		matched[ch.DeviceID] = true
		nodes[key].DirectChannels = append(nodes[key].DirectChannels, ch)
	}
	var devices func([]DirectoryNodeVO)
	devices = func(items []DirectoryNodeVO) {
		for _, n := range items {
			if n.Device == nil {
				devices(n.Children)
				continue
			}
			if matched[n.Code] {
				if len(unmatched[n.Code]) == 0 {
					continue
				}
				// 仅让未归属的通道留在来源下，避免展开设备再次出现整个平台。
				n.Key = fmt.Sprintf("administrative:unassigned:%d", n.Device.ID)
				n.Device = nil
				n.Type = string(gbmodels.NodeTypeReportedArea)
				n.Meta = map[string]string{"reported": "true", "sourceName": n.Name, "sourceDeviceId": n.Code}
				n.Name += "（未归属）"
				n.DirectChannels = unmatched[n.Code]
			}
			add(placement[n.Code], n)
		}
	}
	devices(tree)
	var build func(string, int) []DirectoryNodeVO
	build = func(parent string, depth int) []DirectoryNodeVO {
		var result []DirectoryNodeVO
		for _, key := range children[parent] {
			n := *nodes[key]
			n.Depth = depth
			if n.Device == nil {
				n.Children = build(key, depth+1)
				n.Count = 0
				n.OnlineCount = 0
				if len(n.DirectChannels) > 0 {
					n.Meta["directKey"] = strings.Replace(key, "administrative:", "administrative:direct:", 1)
				}
				for _, ch := range n.DirectChannels {
					n.Count++
					if ch.Status == gbmodels.ChannelStatusOnline {
						n.OnlineCount++
					}
				}
				for _, child := range n.Children {
					if child.Device != nil {
						n.Count++
						if child.Device.Online {
							n.OnlineCount++
						}
					} else {
						n.Count += child.Count
						n.OnlineCount += child.OnlineCount
					}
					if child.Meta["reported"] == "true" && n.Meta == nil {
						n.Meta = map[string]string{"reported": "true"}
					}
				}
				if len(n.Children) == 0 && n.Meta == nil {
					continue
				}
			}
			result = append(result, n)
		}
		return result
	}
	return build("", 0), nil
}

// 合并各可见部门后再对同名目录消歧。混合分支按通道数汇总，用设备叶子回填后的计数。
func FinalizeReportedAreas(tree []DirectoryNodeVO) (total, online int) {
	names := map[string]int{}
	sources := map[[2]string]int{}
	for _, n := range tree {
		names[n.Name]++
		sources[[2]string{n.Name, n.Meta["sourceName"]}]++
	}
	for i := range tree {
		n := &tree[i]
		if n.Device != nil {
			total += n.Count
			online += n.OnlineCount
			continue
		}
		if n.Type == string(gbmodels.NodeTypeReportedArea) && names[n.Name] > 1 {
			source := n.Meta["sourceName"]
			if sources[[2]string{n.Name, source}] > 1 {
				source += " / " + n.Meta["sourceDeviceId"]
			}
			n.Name += "（" + source + "）"
		}
		channels, active := FinalizeReportedAreas(n.Children)
		channels += len(n.DirectChannels)
		for _, ch := range n.DirectChannels {
			if ch.Status == gbmodels.ChannelStatusOnline {
				active++
			}
		}
		// 普通分支原样显示设备数，向上级的混合区划回传实际通道数。
		if n.Meta["reported"] == "true" {
			n.Count, n.OnlineCount = channels, active
		}
		total += channels
		online += active
	}
	return total, online
}
