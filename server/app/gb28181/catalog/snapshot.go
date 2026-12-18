package catalog

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/utils/authoritytx"
)

// ReconcileChannels withdraws channels missing from a verified full response.
// An empty keep list is authoritative here. Callers must verify the query and
// completeness first, and serialize ingestion and reconciliation for the device.
// Records and mounts remain available for history and later reappearance.
func (p *Pipeline) ReconcileChannels(ctx context.Context, sender Sender, keepCodes []string) (int, error) {
	return p.IngestSnapshot(ctx, sender, nil, keepCodes)
}

// IngestSnapshot 原子保存已核实的完整目录，返回提交后撤销的通道数。
// 调用方须持有设备锁并合并较新的 NOTIFY；keepCodes 包含通知保留项，空集表示全部撤销。
func (p *Pipeline) IngestSnapshot(ctx context.Context, sender Sender, items []CatalogItem, keepCodes []string) (int, error) {
	sender.SourceDeviceID = strings.TrimSpace(sender.SourceDeviceID)
	if sender.SourceDeviceID == "" {
		return 0, fmt.Errorf("%w: sourceDeviceId is empty", ErrOwnerDeptRequired)
	}
	ctx, release, err := p.acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer release()
	if sender.OwnerDeptID == 0 {
		sender.OwnerDeptID = p.resolveOwnerDeptID(ctx, sender)
	}
	if sender.OwnerDeptID == 0 {
		return 0, fmt.Errorf("%w: sourceDeviceId=%s", ErrOwnerDeptRequired, sender.SourceDeviceID)
	}
	ordered, parents := orderCatalogItems(items)
	// 在事务外整理保留集合，避免大目录超过 SQL 参数上限。
	keep := make(map[string]struct{}, len(keepCodes))
	for _, code := range keepCodes {
		keep[code] = struct{}{}
	}
	var withdrawn int
	err = p.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := authoritytx.Acquire(ctx, tx); err != nil {
			return err
		}
		civilNodeCache := make(map[string]*gbmodels.GbCatalogNode)
		for _, it := range ordered {
			if err := ingestOne(ctx, tx, sender, it, parents[it.DeviceID], civilNodeCache); err != nil {
				return err
			}
		}
		var err error
		withdrawn, err = reconcileChannels(tx, sender, keep)
		return err
	})
	if err != nil {
		return 0, err
	}
	return withdrawn, nil
}

func reconcileChannels(tx *gorm.DB, sender Sender, keep map[string]struct{}) (int, error) {
	var current []gbmodels.GbChannel
	if err := tx.Select("id, channel_id").
		Where("device_id = ? AND owner_dept_id = ?", sender.SourceDeviceID, sender.OwnerDeptID).
		Find(&current).Error; err != nil {
		return 0, err
	}
	stale := make([]uint, 0)
	for _, ch := range current {
		if _, present := keep[ch.ChannelID]; !present {
			stale = append(stale, ch.ID)
		}
	}
	withdrawn := len(stale)
	for start := 0; start < len(stale); start += ingestTransactionBatchSize {
		batch := stale[start:min(start+ingestTransactionBatchSize, len(stale))]
		for _, id := range batch {
			if err := revokeChannelShare(tx, id, "catalog_channel_withdrawn"); err != nil {
				return 0, err
			}
		}
		if err := tx.Model(&gbmodels.GbChannel{}).Where("id IN ?", batch).
			Updates(map[string]any{"catalog_present": false, "status": gbmodels.ChannelStatusOffline, "status_event": ""}).Error; err != nil {
			return 0, err
		}
	}
	// keepCodes 包含完整目录和查询期间新到的通知。只撤销该来源的上报目录，
	// 不碰部门共享行政区、人工节点及其他平台的同码目录。
	var areas []gbmodels.GbCatalogNode
	if err := tx.Select("id, code").Where("owner_dept_id = ? AND source_device_id = ? AND source = ? AND node_type = ?",
		sender.OwnerDeptID, sender.SourceDeviceID, gbmodels.NodeSourceCatalog, gbmodels.NodeTypeReportedArea).Find(&areas).Error; err != nil {
		return 0, err
	}
	stale = stale[:0]
	for _, area := range areas {
		if _, present := keep[area.Code]; !present {
			stale = append(stale, area.ID)
		}
	}
	for start := 0; start < len(stale); start += ingestTransactionBatchSize {
		batch := stale[start:min(start+ingestTransactionBatchSize, len(stale))]
		if err := tx.Where("id IN ?", batch).Delete(&gbmodels.GbCatalogNode{}).Error; err != nil {
			return 0, err
		}
	}
	return withdrawn, nil
}
