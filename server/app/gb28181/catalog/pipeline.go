// Package catalog pipeline 编排入库(全量 + 增量)
package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"uvplatform.com/uvp-gb28181/app/gb28181/catalogprogress"
	gbconfig "uvplatform.com/uvp-gb28181/app/gb28181/config"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/utils/authoritytx"
)

// Pipeline 入库管道(plan §3 / A3 核心)
//
// 责任:
// - IngestSnapshot — 已确认完整的目录入库与对账，整份快照原子提交
// - Ingest — 普通批量入库，单项失败不影响其他项
// - IngestDelta — Subscribe NOTIFY 单条事件入库(Add / Update / Del / 状态变化)
//
// 实现策略:
// - 仅普通入库按短事务分组，单条失败回滚到 savepoint
// - 节点未找到时 find-or-create(物化路径回填)
// - 多挂载通过 gb_channel_mount 表
// - anomaly 编码 -> 兜底 virtual_org + 写审计
type Pipeline struct {
	db *gorm.DB

	// slots 是入库并发闸门，容量 = defaultIngestConcurrency。
	//
	// ingest 内部按短批次使用事务，每批独占一条 DB 连接。
	// 实测 2026-11-09 万级压测：128 台设备同时回目录，把 maxopenconns=128
	// 的连接池瞬间打满，128 条事务悬挂在 gb_catalog_node 上不提交不释放
	// ⇒ 全平台 DB 饥饿（注册/云台/后台任务全部 context deadline exceeded），
	// 而且**永不恢复**，只能 KILL 连接或重启服务。
	// 闸门把同时在跑的事务批次数压到 16，连接占用恒 ≤ 16，留足余量。
	slots    chan struct{}
	slotsOne sync.Once
}

// defaultIngestConcurrency 同时运行的入库批次上限。
//
// 取值依据：单批最坏 ~60 条通道 × 单条 ~30ms ≈ 2s，16 并发下 128 批
// 约 8 轮 ≈ 16s 消化完，既不会拖垮连接池，也不会让目录同步慢到超时。
const defaultIngestConcurrency = 16

// 两条目录项是万级场景每台设备的常见应答；短批次减少提交次数，
// 同时避免大型目录应答长期持有事务锁。
const ingestTransactionBatchSize = 4

// IngestBatchTimeout 单批入库的总预算。
//
// ⛔⛔ 必须显式给 deadline：上游 ctx 来自 SIP 消息处理，**没有超时**。
// 没有 deadline 就意味着任何一次卡住都没有东西能把它拉回来 ——
// 实测那次悬挂了 8 分钟以上，中间所有 DB 操作跟着一起死。
const IngestBatchTimeout = 60 * time.Second

// ingestSlotWaitTimeout 排队等入库槽位的上限。
//
// 闸门满载时如果只是傻等，而上游 ctx 又没有 deadline，就会退化成
// 无限堆积。超过这个时间直接放弃本次入库（上层记 Warn），
// 让 SIP 处理协程尽快释放 —— 宁可这一轮目录没同步上，也不能把消息通道堵死。
const ingestSlotWaitTimeout = 30 * time.Second

var ErrOwnerDeptRequired = errors.New("catalog: owner dept required")

// New 构造 Pipeline
func New(db *gorm.DB) *Pipeline {
	return &Pipeline{db: db, slots: make(chan struct{}, defaultIngestConcurrency)}
}

// gate 返回并发闸门；兼容用结构体字面量构造的 Pipeline（测试/历史代码）。
func (p *Pipeline) gate() chan struct{} {
	p.slotsOne.Do(func() {
		if p.slots == nil {
			p.slots = make(chan struct{}, defaultIngestConcurrency)
		}
	})
	return p.slots
}

// acquire 抢占一个入库槽位，并派生出带 deadline 的 ctx。
// 返回的 release 必须调用（通常 defer）。
func (p *Pipeline) acquire(ctx context.Context) (context.Context, func(), error) {
	gate := p.gate()
	waitCtx, cancelWait := context.WithTimeout(ctx, ingestSlotWaitTimeout)
	defer cancelWait()
	select {
	case gate <- struct{}{}:
	case <-waitCtx.Done():
		return ctx, func() {}, fmt.Errorf("catalog: 入库并发闸门排队超时: %w", waitCtx.Err())
	}
	bounded, cancel := context.WithTimeout(ctx, IngestBatchTimeout)
	release := func() {
		cancel()
		<-gate
	}
	return bounded, release, nil
}

// Ingest 全量入库一批 CatalogItem(manscdp 解析后调用)
//
// sender:来源元数据(归属部门 + 上报设备国标编码)
// items:本批通道/设备列表
//
// 错误返回:第一个失败的 item 错误;不全部停下(失败的跳过,继续后续)
// 这种设计让 anomaly 单条不阻塞整批入库
func (p *Pipeline) Ingest(ctx context.Context, sender Sender, items []CatalogItem) error {
	if len(items) == 0 {
		return nil
	}
	// 过闸门 + 兜底 deadline：见 slots / IngestBatchTimeout 的注释。
	ctx, release, acquireErr := p.acquire(ctx)
	if acquireErr != nil {
		return acquireErr
	}
	defer release()
	if sender.OwnerDeptID == 0 {
		sender.OwnerDeptID = p.resolveOwnerDeptID(ctx, sender)
	}
	if sender.OwnerDeptID == 0 {
		return fmt.Errorf("%w: sourceDeviceId=%s", ErrOwnerDeptRequired, sender.SourceDeviceID)
	}

	var firstErr error
	civilNodeCache := make(map[string]*gbmodels.GbCatalogNode)
	ordered, parents := orderCatalogItems(items, nil)
	for start := 0; start < len(ordered); start += ingestTransactionBatchSize {
		end := start + ingestTransactionBatchSize
		if end > len(ordered) {
			end = len(ordered)
		}
		err := p.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := authoritytx.Acquire(ctx, tx); err != nil {
				return err
			}
			for _, it := range ordered[start:end] {
				if it.DeviceID == "" {
					continue
				}
				err := tx.Transaction(func(itemTx *gorm.DB) error {
					return ingestOne(ctx, itemTx, sender, it, parents[it.DeviceID], civilNodeCache)
				})
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
					// The failed item may have cached nodes rolled back to its savepoint.
					clear(civilNodeCache)
				}
			}
			return ctx.Err()
		})
		if err != nil {
			clear(civilNodeCache)
			return err
		}
	}
	return firstErr
}

// IngestNotification 接收未带 Event 的通知。通知可能只包含同码资源中的一种。
func (p *Pipeline) IngestNotification(ctx context.Context, sender Sender, items []CatalogItem) error {
	batch := append([]CatalogItem(nil), items...)
	for i := range batch {
		batch[i].notification = true
	}
	return p.Ingest(ctx, sender, batch)
}

func ingestOne(ctx context.Context, tx *gorm.DB, sender Sender, it CatalogItem, hasChildren bool, civilNodeCache map[string]*gbmodels.GbCatalogNode) error {
	// 稀疏 UPDATE 可能只有编码和名称，先恢复来源内的目录身份，避免按编码误判成通道。
	if it.preserveIdentity && (it.CatalogType == "" || it.CatalogType == "0") {
		area, err := findSourceNode(tx, sender, gbmodels.NodeTypeReportedArea, it.DeviceID)
		if err != nil {
			return err
		}
		if area != nil {
			it.CatalogType = "0"
			if strings.TrimSpace(it.ParentID) == "" {
				if name := strings.TrimSpace(it.Name); name != "" && name != area.Name {
					return tx.Model(area).Update("name", name).Error
				}
				return nil
			}
		}
	}
	if it.CatalogType == "0" {
		return upsertReportedArea(tx, sender, it)
	}
	cls, err := classifyCatalogItem(tx, sender, it, hasChildren)
	if err != nil {
		return err
	}
	// 全局过滤通道类型：命中就直接丢弃，连行政区链与目录节点都不建。
	// 判据只认类型码（不是 node_type），这样 200/215/216 这类非通道类型也能过滤。
	if gbconfig.ChannelTypeDropped(cls.TypeCode) {
		return nil
	}
	// UPDATE 缺省关系字段时由 resolveBusinessParent 复用原挂载，不能补物理父节点。
	if !it.preserveIdentity && it.CatalogType == "1" && cls.NodeType == gbmodels.NodeTypeChannel && it.ParentID == "" {
		it.ParentID = sender.SourceDeviceID
	}

	// 1. 行政区链(优先 item.CivilCode,没有则回退 classify 结果)
	var civilNode *gbmodels.GbCatalogNode
	if it.CivilCode != "" {
		n, err := findOrCreateCivilCodeChain(tx, sender.OwnerDeptID, it.CivilCode, civilNodeCache)
		if err != nil {
			return err
		}
		civilNode = n
	} else if cls.CivilCode != "" {
		n, err := findOrCreateCivilCodeChain(tx, sender.OwnerDeptID, cls.CivilCode, civilNodeCache)
		if err != nil {
			return err
		}
		civilNode = n
	}

	parentNode, err := resolveBusinessParent(tx, sender, it, cls, civilNode)
	if err != nil {
		return err
	}
	if err := reconcileCatalogIdentity(tx, sender, it, cls, parentNode); err != nil {
		return err
	}
	return ingestByType(ctx, tx, sender, it, cls, parentNode)
}

// resolveBusinessParent 选择业务父节点。2022 ParentID 可为 A/B;目录树只能
// 选择一个展示父节点,完整关系由资源关系表保留
func resolveBusinessParent(tx *gorm.DB, sender Sender, it CatalogItem, cls Classification, civilNode *gbmodels.GbCatalogNode) (*gbmodels.GbCatalogNode, error) {
	parentNode := civilNode
	classification := cls
	// NOTIFY 的状态 UPDATE 常常只带 DeviceID/Status。此时不能把已有通道
	// 从业务目录挪回行政区节点，先沿同一来源复用它当前的父节点。
	if gbmodels.IsChannelLikeNodeType(classification.NodeType) &&
		strings.TrimSpace(it.ParentID) == "" && strings.TrimSpace(it.BusinessGroupID) == "" {
		var current gbmodels.GbCatalogNode
		q := tx.Where("owner_dept_id = ? AND node_type = ? AND code = ?", sender.OwnerDeptID, classification.NodeType, it.DeviceID).
			Where("(source = ? OR source = ?)", gbmodels.NodeSourceCatalog, "").
			Where("source_device_id = ?", strings.TrimSpace(sender.SourceDeviceID)).
			Order("id").Limit(1)
		if result := q.Find(&current); result.Error != nil {
			return nil, result.Error
		} else if result.RowsAffected == 1 && current.ParentID != nil {
			var existingParent gbmodels.GbCatalogNode
			parentResult := tx.Where("id = ? AND owner_dept_id = ?", *current.ParentID, sender.OwnerDeptID).Limit(1).Find(&existingParent)
			if parentResult.Error != nil {
				return nil, parentResult.Error
			}
			if parentResult.RowsAffected == 1 {
				return &existingParent, nil
			}
		}
	}
	// 通道同时上报 ParentID(物理设备) 与 BusinessGroupID(业务组织) 时，
	// 若 ParentID 明确指向虚拟组织，保留该 216 层级；否则由 BusinessGroupID
	// 建业务挂载，而设备/组织节点仍优先沿 ParentID 建物理层级。
	parentCodes := SplitParentIDs(it.ParentID)
	if cls.NodeType == gbmodels.NodeTypeChannel {
		virtualParents := make([]string, 0, len(parentCodes))
		otherParents := make([]string, 0, len(parentCodes))
		for _, code := range parentCodes {
			if Classify(code).NodeType == gbmodels.NodeTypeVirtualOrg {
				virtualParents = append(virtualParents, code)
			} else {
				otherParents = append(otherParents, code)
			}
		}
		parentCodes = append(virtualParents, SplitParentIDs(it.BusinessGroupID)...)
		parentCodes = append(parentCodes, otherParents...)
	} else {
		parentCodes = append(parentCodes, SplitParentIDs(it.BusinessGroupID)...)
	}
	seenParents := map[string]struct{}{}
parentSearch:
	for _, parentCode := range parentCodes {
		if _, seen := seenParents[parentCode]; seen {
			continue
		}
		seenParents[parentCode] = struct{}{}
		if parentCode == it.DeviceID {
			continue
		}
		var existingParent *gbmodels.GbCatalogNode
		pCls := Classify(parentCode)
		// 仅在本次快照确认存在同码异类型时额外查询上报目录，
		// 避免为常规目录的每个 ParentID 增加 SQLite 查询。
		if it.identities[parentCode].both() {
			areaParent, areaErr := findSourceNode(tx, sender, gbmodels.NodeTypeReportedArea, parentCode)
			if areaErr != nil {
				return nil, areaErr
			}
			if areaParent != nil {
				parentNode = areaParent
				break
			}
		}
		if pCls.NodeType == gbmodels.NodeTypeCivilCode {
			var civilParent gbmodels.GbCatalogNode
			found := tx.Where("owner_dept_id = ? AND node_type = ? AND code = ?", sender.OwnerDeptID, gbmodels.NodeTypeCivilCode, parentCode).
				Where("(source = ? OR source = ?)", gbmodels.NodeSourceCatalog, "").
				Where("source_device_id = ?", "").Order("id").Limit(1).Find(&civilParent)
			if found.Error != nil {
				return nil, found.Error
			}
			if found.RowsAffected == 1 {
				existingParent = &civilParent
			}
		} else {
			parent, foundErr := findSourceNode(tx, sender, pCls.NodeType, parentCode)
			if foundErr != nil {
				return nil, foundErr
			}
			existingParent = parent
		}
		if existingParent != nil {
			parentNode = existingParent
			break
		}
		if parentCode == sender.SourceDeviceID {
			pCls.NodeType = gbmodels.NodeTypeDevice
		}
		switch pCls.NodeType {
		case gbmodels.NodeTypeBizGroup, gbmodels.NodeTypeVirtualOrg:
			pn, err := findOrCreateSourceNode(
				tx, sender.OwnerDeptID, sender.SourceDeviceID, pCls.NodeType, parentCode,
				civilNodeID(civilNode), civilNodePath(civilNode), parentCode,
			)
			if err != nil {
				return nil, err
			}
			parentNode = pn
			// 业务容器是通道在业务树中的展示父节点。即使同一条
			// ParentID 还携带物理父设备，也不能让后者覆盖已选中的
			// 215/216；完整的物理关系仍由设备节点和通道自身字段保留。
			break parentSearch
		case gbmodels.NodeTypeDevice:
			pn, err := findOrCreateSourceNode(
				tx, sender.OwnerDeptID, sender.SourceDeviceID, pCls.NodeType, parentCode,
				civilNodeID(civilNode), civilNodePath(civilNode), parentCode,
			)
			if err != nil {
				return nil, err
			}
			parentNode = pn
			break parentSearch
		}
	}
	return parentNode, nil
}

// ingestByType 根据节点类型走对应的 upsert 路径
func ingestByType(ctx context.Context, tx *gorm.DB, sender Sender, it CatalogItem, cls Classification, parentNode *gbmodels.GbCatalogNode) error {
	switch {
	// 视频通道 / 报警输入输出 / 语音输入输出共用一张 gb_channel 表。
	// 差异只落在 channel_type，目录节点仍保留各自的 node_type 供树形展示。
	case gbmodels.IsChannelLikeNodeType(cls.NodeType):
		node, _, err := upsertChannel(ctx, tx, sender.OwnerDeptID, sender.SourceDeviceID, it, cls, parentNode, cls.NodeType)
		if err != nil {
			return err
		}
		if cls.Anomaly {
			return recordAnomaly(ctx, tx, sender.OwnerDeptID, node, cls, lookupSourceDeviceID(tx, sender))
		}
		if it.CatalogType == "1" && cls.NodeType == gbmodels.NodeTypeChannel {
			return resolveReportedAnomaly(tx, node, cls.NodeType)
		}
	case cls.NodeType == gbmodels.NodeTypeDevice:
		node, _, err := upsertDevice(ctx, tx, sender.OwnerDeptID, sender.SourceDeviceID, it, cls, parentNode)
		if err != nil {
			return err
		}
		if cls.Anomaly {
			return recordAnomaly(ctx, tx, sender.OwnerDeptID, node, cls, lookupSourceDeviceID(tx, sender))
		}
	case cls.NodeType == gbmodels.NodeTypeBizGroup || cls.NodeType == gbmodels.NodeTypeVirtualOrg:
		node, err := findOrCreateSourceNode(
			tx, sender.OwnerDeptID, sender.SourceDeviceID, cls.NodeType, it.DeviceID,
			civilNodeID(parentNode), civilNodePath(parentNode), fallbackName(it.Name, it.DeviceID),
		)
		if err != nil {
			return err
		}
		if cls.Anomaly {
			return recordAnomaly(ctx, tx, sender.OwnerDeptID, node, cls, lookupSourceDeviceID(tx, sender))
		}
	case cls.NodeType == gbmodels.NodeTypeCivilCode:
		// 已在第 1 步处理;跳过
	default:
		return errors.New("catalog: unknown node type")
	}
	return nil
}

// PruneChannels 保留既有的显式目录删除接口，清理节点及关联挂载。
// 完整查询对账使用 ReconcileChannels，仅撤销目录有效性并保留通道历史。
// 本接口沿用非空 keepCodes 守卫和 Event=DEL 的删除处理。
func (p *Pipeline) PruneChannels(ctx context.Context, sender Sender, keepCodes []string) (int, error) {
	if sender.SourceDeviceID == "" {
		return 0, fmt.Errorf("%w: sourceDeviceId is empty", ErrOwnerDeptRequired)
	}
	if len(keepCodes) == 0 {
		return 0, nil
	}
	if sender.OwnerDeptID == 0 {
		sender.OwnerDeptID = p.resolveOwnerDeptID(ctx, sender)
	}
	if sender.OwnerDeptID == 0 {
		return 0, fmt.Errorf("%w: sourceDeviceId=%s", ErrOwnerDeptRequired, sender.SourceDeviceID)
	}

	var stale []string
	query := p.db.WithContext(ctx).Model(&gbmodels.GbCatalogNode{}).
		Where("owner_dept_id = ? AND node_type = ? AND source_device_id = ?",
			sender.OwnerDeptID, gbmodels.NodeTypeChannel, strings.TrimSpace(sender.SourceDeviceID)).
		Where("(source = ? OR source = ?)", gbmodels.NodeSourceCatalog, "").
		Where("code NOT IN ?", keepCodes)
	if err := query.Distinct().Pluck("code", &stale).Error; err != nil {
		return 0, err
	}

	pruned := 0
	var firstErr error
	for _, code := range stale {
		if strings.TrimSpace(code) == "" {
			continue
		}
		if err := p.softDelete(ctx, sender, code, "1"); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		pruned++
	}
	return pruned, firstErr
}

// IngestDelta Subscribe NOTIFY 单条增量入库(G1 task 调用入口)
//
// action:add / update / del / on / off / vlost / defect
// del:软删(deleted_at),不真删
func (p *Pipeline) IngestDelta(ctx context.Context, sender Sender, action string, it CatalogItem) error {
	unlock := catalogprogress.Default.LockDevice(sender.SourceDeviceID)
	defer unlock()
	if sender.OwnerDeptID == 0 {
		sender.OwnerDeptID = p.resolveOwnerDeptID(ctx, sender)
	}
	if sender.OwnerDeptID == 0 {
		return fmt.Errorf("%w: sourceDeviceId=%s", ErrOwnerDeptRequired, sender.SourceDeviceID)
	}

	action = strings.ToUpper(strings.TrimSpace(action))
	it.CatalogType = strings.TrimSpace(it.CatalogType)
	var err error
	switch action {
	case "ADD", "UPDATE":
		it.preserveIdentity = action == "UPDATE"
		it.notification = true
		err = p.Ingest(ctx, sender, []CatalogItem{it})
	case "DEL", "DELETE":
		err = p.softDelete(ctx, sender, it.DeviceID, it.CatalogType)
	case "ON", "OFF", "VLOST", "DEFECT":
		if it.CatalogType == "0" {
			return nil
		}
		change, err := WriteChannelStatus(ctx, p.db, sender, it.DeviceID, action)
		if err != nil {
			return err
		}
		catalogprogress.Default.RecordStatusNotification(sender.SourceDeviceID, it.DeviceID, change)
		return nil
	default:
		return errors.New("catalog: unknown delta action: " + action)
	}
	if err == nil {
		catalogprogress.Default.RecordTypedNotification(sender.SourceDeviceID, it.DeviceID, it.CatalogType, action != "DEL" && action != "DELETE")
	}
	return err
}

// WriteChannelStatus 只写当前归属的通道。调用方持有设备目录锁，事务成功后再登记快照覆盖值。
func WriteChannelStatus(ctx context.Context, db *gorm.DB, sender Sender, code, action string) (catalogprogress.ChannelStatusNotification, error) {
	var change catalogprogress.ChannelStatusNotification
	status := gbmodels.ChannelStatusOffline
	switch action {
	case "ON":
		status = gbmodels.ChannelStatusOnline
		change.Online = true
	case "OFF":
	case "VLOST", "DEFECT":
		change.Event = action
	default:
		return change, errors.New("catalog: invalid channel status")
	}
	if code == "" {
		return change, nil
	}
	err := db.WithContext(ctx).Model(&gbmodels.GbChannel{}).
		Where("owner_dept_id = ? AND device_id = ? AND channel_id = ?", sender.OwnerDeptID, sender.SourceDeviceID, code).
		Where("catalog_present = ? AND deleted_at IS NULL", true).
		Updates(map[string]any{"status": status, "status_event": change.Event}).Error
	return change, err
}

// softDelete 软删节点 + 关联(deleted_at)
func (p *Pipeline) softDelete(ctx context.Context, sender Sender, code, catalogType string) error {
	if code == "" {
		return nil
	}
	if sender.OwnerDeptID == 0 {
		return ErrOwnerDeptRequired
	}
	return p.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := authoritytx.Acquire(ctx, tx); err != nil {
			return err
		}
		var nodes []gbmodels.GbCatalogNode
		q := tx.Where("code = ? AND owner_dept_id = ?", code, sender.OwnerDeptID).
			Where("(source = ? OR source = ?)", gbmodels.NodeSourceCatalog, "").
			Where("source_device_id = ?", strings.TrimSpace(sender.SourceDeviceID))
		switch strings.TrimSpace(catalogType) {
		case "0":
			q = q.Where("node_type = ?", gbmodels.NodeTypeReportedArea)
		case "1":
			q = q.Where("node_type = ?", gbmodels.NodeTypeChannel)
		case "":
		default:
			q = q.Where("node_type <> ?", gbmodels.NodeTypeReportedArea)
		}
		if err := q.Find(&nodes).Error; err != nil {
			return err
		}
		if catalogType == "" && len(nodes) > 1 {
			for _, n := range nodes[1:] {
				if n.NodeType != nodes[0].NodeType {
					return fmt.Errorf("catalog: ambiguous DEL for %s without CatalogType", code)
				}
			}
		}
		for _, node := range nodes {
			if node.ChannelID != nil {
				mountQuery := tx.Where("channel_id = ? AND owner_dept_id = ?", *node.ChannelID, sender.OwnerDeptID)
				if node.ParentID != nil {
					mountQuery = mountQuery.Where("parent_node_id = ?", *node.ParentID)
				}
				if err := mountQuery.
					Where("mount_source = ? OR mount_source = ?", gbmodels.MountSourceCatalog, "").
					Delete(&gbmodels.GbChannelMount{}).Error; err != nil {
					return err
				}
				var remainingMounts int64
				if err := tx.Model(&gbmodels.GbChannelMount{}).
					Where("channel_id = ? AND owner_dept_id = ?", *node.ChannelID, sender.OwnerDeptID).
					Count(&remainingMounts).Error; err != nil {
					return err
				}
				if remainingMounts == 0 {
					if err := revokeChannelShare(tx, *node.ChannelID, "catalog_channel_deleted"); err != nil {
						return err
					}
					if err := tx.Where("id = ? AND owner_dept_id = ?", *node.ChannelID, sender.OwnerDeptID).
						Delete(&gbmodels.GbChannel{}).Error; err != nil {
						return err
					}
				}
			}
			// 报警输入/语音通道与视频通道共用 gb_channel，删除时已由上面的
			// ChannelID 分支统一处理；不再有独立的告警资源需要清理。
			if err := tx.Where("catalog_node_id = ? AND owner_dept_id = ?", node.ID, sender.OwnerDeptID).
				Delete(&gbmodels.GbAnomalyRecord{}).Error; err != nil {
				return err
			}
			if err := tx.Delete(&node).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func findSourceNode(tx *gorm.DB, sender Sender, nodeType gbmodels.NodeType, code string) (*gbmodels.GbCatalogNode, error) {
	var node gbmodels.GbCatalogNode
	result := tx.Where("owner_dept_id = ? AND node_type = ? AND code = ?", sender.OwnerDeptID, nodeType, code).
		Where("(source = ? OR source = ?)", gbmodels.NodeSourceCatalog, "").
		Where("source_device_id = ?", strings.TrimSpace(sender.SourceDeviceID)).
		Order("id").Limit(1).Find(&node)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, nil
	}
	return &node, nil
}

// civilNodeID 返回 *uint(handle nil)
func civilNodeID(n *gbmodels.GbCatalogNode) *uint {
	if n == nil {
		return nil
	}
	return &n.ID
}

// civilNodePath 返回 path(handle nil)
func civilNodePath(n *gbmodels.GbCatalogNode) string {
	if n == nil {
		return "/"
	}
	return n.Path
}

// lookupSourceDeviceID 解析 sender.SourceDeviceID(国标 20 位)对应的 gb_device.id(主键)
func lookupSourceDeviceID(tx *gorm.DB, sender Sender) *uint {
	if sender.SourceDeviceID == "" {
		return nil
	}
	var dev gbmodels.GbDevice
	res := tx.Where("device_id = ?", sender.SourceDeviceID).Limit(1).Find(&dev)
	if res.Error != nil || res.RowsAffected == 0 {
		return nil
	}
	id := dev.ID
	return &id
}

func (p *Pipeline) resolveOwnerDeptID(ctx context.Context, sender Sender) uint {
	if sender.SourceDeviceID == "" {
		return 0
	}
	var dev gbmodels.GbDevice
	res := p.db.WithContext(ctx).Where("device_id = ?", sender.SourceDeviceID).Limit(1).Find(&dev)
	if res.Error != nil || res.RowsAffected == 0 {
		return 0
	}
	return dev.OwnerDeptID
}
