package subscribe

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"uvplatform.com/uvp-gb28181/app/gb28181/catalog"
	"uvplatform.com/uvp-gb28181/app/gb28181/catalogprogress"
	gbconfig "uvplatform.com/uvp-gb28181/app/gb28181/config"
	"uvplatform.com/uvp-gb28181/app/gb28181/manscdp"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

var (
	ErrCatalogSource  = errors.New("目录通知来源与有效注册不匹配")
	ErrCatalogDialog  = errors.New("未匹配到有效目录订阅")
	ErrCatalogPayload = errors.New("目录通知内容无效")
)

func (n Notification) matchesRegistration(d *gbmodels.GbDevice, now time.Time, strictPort bool) bool {
	peer, err := netip.ParseAddrPort(n.Source)
	ip, ipErr := netip.ParseAddr(d.IP)
	if err != nil || ipErr != nil || peer.Addr().IsUnspecified() || peer.Port() == 0 || peer.Addr().Unmap() != ip.Unmap() ||
		n.Sender != d.DeviceID || !strings.EqualFold(n.Transport, d.Transport) || d.Status != gbmodels.DeviceStatusOnline ||
		d.RegisterTime == nil || d.RegisterTime.IsZero() || d.RegisterTime.After(now) || d.RegisterExpireAt == nil || !d.RegisterExpireAt.After(now) {
		return false
	}
	switch n.Transport {
	case "UDP":
		return int(peer.Port()) == d.Port
	case "TCP", "TLS":
		return !strictPort || int(peer.Port()) == d.Port
	}
	return false
}

// 仅允许已鉴权的注册流报告一个已知通道的状态，不借用或续期任何订阅。
func (s *Service) OnRegisteredCatalogStatus(ctx context.Context, n Notification) error {
	if s == nil || s.db == nil || n.Kind != gbmodels.SubscriptionKindCatalog || n.CallID == "" || (n.Transport != "TCP" && n.Transport != "TLS") {
		return ErrCatalogSource
	}
	parsed, err := manscdp.ParseCatalogNotify(n.Body)
	if err != nil || parsed.DeviceID != n.DeviceCode || parsed.SumNum != 1 || parsed.DeviceList.Num != 1 || len(parsed.DeviceList.Items) != 1 || n.SubscriptionState != "" || n.Expires != 0 {
		return ErrCatalogPayload
	}
	item := parsed.DeviceList.Items[0]
	action := strings.ToUpper(strings.TrimSpace(item.Event))
	switch action {
	case "ON", "OFF", "VLOST", "DEFECT":
	default:
		return ErrCatalogPayload
	}
	if item.DeviceID == "" || (item.CatalogType != "" && item.CatalogType != "1") {
		return ErrCatalogPayload
	}
	// 同订阅分包隔离。先取目录锁再开短事务，避开与完整快照相反的锁序。
	unlock := catalogprogress.Default.LockDevice(n.DeviceCode)
	defer unlock()
	ignore := isNegativeChannelStatusEvent(action) && gbconfig.IgnoreChannelOfflineStatusNotify()
	var change catalogprogress.ChannelStatusNotification
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var d gbmodels.GbDevice
		lock := clause.Locking{Strength: "UPDATE"}
		result := tx.Clauses(lock).Where("device_id = ?", n.DeviceCode).Limit(1).Find(&d)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 || !n.matchesRegistration(&d, s.now(), true) || d.OwnerDeptID == 0 {
			return ErrCatalogSource
		}
		var sub gbmodels.GbDeviceSubscription
		result = tx.Clauses(lock).Select("enabled").Where("device_id = ? AND kind = ?", d.ID, n.Kind).Limit(1).Find(&sub)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 0 && !sub.Enabled {
			return ErrCatalogDialog
		}
		var ch gbmodels.GbChannel
		result = tx.Clauses(lock).Select("id").Where("device_id = ? AND owner_dept_id = ? AND channel_id = ? AND deleted_at IS NULL", d.DeviceID, d.OwnerDeptID, item.DeviceID).Limit(1).Find(&ch)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrCatalogSource
		}
		if ignore {
			return nil
		}
		sender := catalog.Sender{SourceDeviceID: d.DeviceID, OwnerDeptID: d.OwnerDeptID}
		var writeErr error
		change, writeErr = catalog.WriteChannelStatus(ctx, tx, sender, item.DeviceID, action)
		return writeErr
	})
	if err == nil && !ignore {
		catalogprogress.Default.RecordStatusNotification(n.DeviceCode, item.DeviceID, change)
	}
	return err
}
