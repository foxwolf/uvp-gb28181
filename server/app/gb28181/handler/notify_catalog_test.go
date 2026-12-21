package handler

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/emiago/sipgo/sip"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"
	"uvplatform.com/uvp-gb28181/app/gb28181/catalog"
	"uvplatform.com/uvp-gb28181/app/gb28181/device"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/subscribe"
	"uvplatform.com/uvp-gb28181/app/global/app"
)

type catalogStreamTx struct {
	captureServerTransaction
	conn *sip.TCPConnection
}

func (tx *catalogStreamTx) Connection() sip.Connection { return tx.conn }

const pushedChannel = "34020000001310000001"

func newCatalogPushTest(t *testing.T) (*gorm.DB, *NotifyHandler, *sip.TCPConnection) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	raw, err := db.DB()
	require.NoError(t, err)
	raw.SetMaxOpenConns(1)
	t.Cleanup(func() { raw.Close() })
	require.NoError(t, db.AutoMigrate(&gbmodels.GbDevice{}, &gbmodels.GbDeviceSubscription{}, &gbmodels.GbChannel{}))
	reg := NewRegisterHandler(securityTestCfg())
	reg.SetSecurity(&fakeRegisterSecurity{})
	reg.handleRegister = func(_ context.Context, info device.RegisterInfo, _ int) (bool, error) {
		at := time.Now().Add(-time.Second)
		exp := at.Add(time.Hour)
		return false, db.Create(&gbmodels.GbDevice{DeviceID: info.DeviceID, IP: info.IP, Port: info.Port, Transport: info.Transport, RegisterTime: &at, RegisterExpireAt: &exp, Status: gbmodels.DeviceStatusOnline, OwnerDeptID: 1}).Error
	}
	req := authorizedRegisterRequest(t, "catalog-nonce", securityTestPassword)
	req.SetTransport("TCP")
	conn := &sip.TCPConnection{}
	tx := &catalogStreamTx{conn: conn}
	reg.Handle(req, tx)
	require.Equal(t, 200, tx.response.StatusCode)
	require.NoError(t, db.Create(&gbmodels.GbChannel{DeviceID: securityTestDeviceID, ChannelID: pushedChannel, OwnerDeptID: 1}).Error)
	svc := subscribe.NewService(db, nil, time.Now)
	svc.SetProcessor(gbmodels.SubscriptionKindCatalog, subscribe.NewCatalogProcessor(catalog.New(db)))
	h := NewNotifyHandler(svc)
	h.SetRegisterHandler(reg)
	return db, h, conn
}

func catalogPushRequest(seq uint32, event string) *sip.Request {
	req := sip.NewRequest(sip.NOTIFY, sip.Uri{User: securityTestServerID, Host: "3402000000"})
	prepareNotifyRequest(req)
	req.From().Address.User = securityTestDeviceID
	req.To().Address.User = securityTestServerID
	req.SetTransport("TCP")
	req.SetSource("198.51.100.23:5060")
	id := sip.CallIDHeader("new-call")
	req.AppendHeader(&id)
	req.AppendHeader(&sip.CSeqHeader{SeqNo: seq, MethodName: sip.NOTIFY})
	req.SetBody([]byte(fmt.Sprintf(`<Notify><CmdType>Catalog</CmdType><SN>218</SN><DeviceID>%s</DeviceID><SumNum>1</SumNum><DeviceList Num="1"><Item><DeviceID>%s</DeviceID><Event>%s</Event></Item></DeviceList></Notify>`, securityTestDeviceID, pushedChannel, event)))
	return req
}

func sendCatalogPush(h *NotifyHandler, conn *sip.TCPConnection, req *sip.Request) int {
	tx := &catalogStreamTx{conn: conn}
	h.Handle(req, tx)
	return tx.response.StatusCode
}

func TestRegisteredCatalogStatus(t *testing.T) {
	db, h, conn := newCatalogPushTest(t)
	var updates int
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register("count-status", func(tx *gorm.DB) {
		if tx.Statement.Table == "gb_channel" {
			updates++
		}
	}))
	for _, seq := range []uint32{11, 11, 11} {
		require.Equal(t, 200, sendCatalogPush(h, conn, catalogPushRequest(seq, "ON")))
	}
	var channel gbmodels.GbChannel
	require.NoError(t, db.First(&channel).Error)
	require.Equal(t, gbmodels.ChannelStatusOnline, channel.Status)
	require.Equal(t, 1, updates)
	require.Equal(t, 200, sendCatalogPush(h, conn, catalogPushRequest(12, "OFF")))
	require.Equal(t, 200, sendCatalogPush(h, conn, catalogPushRequest(11, "ON")))
	require.NoError(t, db.First(&channel).Error)
	require.Equal(t, gbmodels.ChannelStatusOffline, channel.Status)
	require.Equal(t, 2, updates)
	var count int64
	require.NoError(t, db.Model(&gbmodels.GbDeviceSubscription{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestCatalogStatusRejectsUnboundOrUnsafePush(t *testing.T) {
	db, h, conn := newCatalogPushTest(t)
	require.Equal(t, 403, sendCatalogPush(h, &sip.TCPConnection{}, catalogPushRequest(1, "ON")), "a new connection at the same address is not authenticated")
	for name, change := range map[string]func(*sip.Request){
		"via-only":         func(r *sip.Request) { r.SetSource("") },
		"different source": func(r *sip.Request) { r.SetSource("198.51.100.24:5060") },
		"other transport":  func(r *sip.Request) { r.SetTransport("UDP") },
		"different sender": func(r *sip.Request) { r.From().Address.User = pushedChannel },
		"other receiver":   func(r *sip.Request) { r.To().Address.User = pushedChannel },
		"terminate":        func(r *sip.Request) { r.AppendHeader(sip.NewHeader("Subscription-State", "terminated")) },
		"missing call":     func(r *sip.Request) { r.RemoveHeader("Call-ID") },
		"wrong root": func(r *sip.Request) {
			r.SetBody([]byte(`<Response><CmdType>Catalog</CmdType><DeviceID>` + securityTestDeviceID + `</DeviceID></Response>`))
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := catalogPushRequest(1, "ON")
			change(r)
			require.GreaterOrEqual(t, sendCatalogPush(h, conn, r), 400)
		})
	}
	for _, event := range []string{"DEL", "UPDATE", "ADD", ""} {
		require.GreaterOrEqual(t, sendCatalogPush(h, conn, catalogPushRequest(1, event)), 400)
	}
	require.NoError(t, db.Model(&gbmodels.GbDevice{}).Where("device_id = ?", securityTestDeviceID).Update("register_expire_at", time.Now().Add(-time.Second)).Error)
	require.Equal(t, 403, sendCatalogPush(h, conn, catalogPushRequest(1, "ON")))
	var channel gbmodels.GbChannel
	require.NoError(t, db.First(&channel).Error)
	require.Zero(t, channel.Status)
}

func TestCatalogStatusStorageRetry(t *testing.T) {
	db, h, conn := newCatalogPushTest(t)
	require.NoError(t, db.Exec(`CREATE TRIGGER fail_status BEFORE UPDATE ON gb_channel BEGIN SELECT RAISE(ABORT, 'retry'); END`).Error)
	require.Equal(t, 503, sendCatalogPush(h, conn, catalogPushRequest(1, "ON")))
	require.NoError(t, db.Exec(`DROP TRIGGER fail_status`).Error)
	require.Equal(t, 200, sendCatalogPush(h, conn, catalogPushRequest(1, "ON")))
	var channel gbmodels.GbChannel
	require.NoError(t, db.First(&channel).Error)
	require.Equal(t, gbmodels.ChannelStatusOnline, channel.Status)
}

func TestCatalogStatusDisabledAndReconnected(t *testing.T) {
	db, h, conn := newCatalogPushTest(t)
	var d gbmodels.GbDevice
	require.NoError(t, db.First(&d).Error)
	sub := gbmodels.GbDeviceSubscription{DeviceID: d.ID, Kind: gbmodels.SubscriptionKindCatalog, Event: "Catalog", Enabled: false}
	require.NoError(t, db.Create(&sub).Error)
	require.Equal(t, 481, sendCatalogPush(h, conn, catalogPushRequest(1, "ON")))
	require.NoError(t, db.Delete(&sub).Error)
	replacement := &sip.TCPConnection{}
	h.register.streams.bind(d.DeviceID, replacement, time.Now(), 60)
	require.Equal(t, 403, sendCatalogPush(h, conn, catalogPushRequest(1, "ON")))
	require.Equal(t, 200, sendCatalogPush(h, replacement, catalogPushRequest(1, "ON")))
	h.register.streams.bind(d.DeviceID, nil, time.Now(), 0)
	require.Equal(t, 403, sendCatalogPush(h, replacement, catalogPushRequest(2, "OFF")))
	var channel gbmodels.GbChannel
	require.NoError(t, db.First(&channel).Error)
	require.Equal(t, gbmodels.ChannelStatusOnline, channel.Status)
}

func TestCatalogStatusConcurrentRetransmissions(t *testing.T) {
	db, h, conn := newCatalogPushTest(t)
	require.NoError(t, db.Exec(`CREATE TABLE observed(id INTEGER)`).Error)
	require.NoError(t, db.Exec(`CREATE TRIGGER count_status AFTER UPDATE ON gb_channel BEGIN INSERT INTO observed VALUES (new.id); END`).Error)
	results := make(chan int, 16)
	for range cap(results) {
		go func() { results <- sendCatalogPush(h, conn, catalogPushRequest(1, "ON")) }()
	}
	for range cap(results) {
		require.Equal(t, 200, <-results)
	}
	var count int64
	require.NoError(t, db.Table("observed").Count(&count).Error)
	require.EqualValues(t, 1, count)
}

func TestCatalogDialogRequiresRegisteredSender(t *testing.T) {
	db, h, conn := newCatalogPushTest(t)
	var d gbmodels.GbDevice
	require.NoError(t, db.First(&d).Error)
	until := time.Now().Add(time.Hour)
	sub := gbmodels.GbDeviceSubscription{DeviceID: d.ID, Kind: gbmodels.SubscriptionKindCatalog, Event: "Catalog", Enabled: true, Status: gbmodels.SubscriptionStatusActive, CallID: "new-call", ExpiresAt: &until}
	require.NoError(t, db.Create(&sub).Error)
	req := catalogPushRequest(1, "ON")
	req.AppendHeader(sip.NewHeader("Event", "Catalog"))
	req.SetSource("192.0.2.100:5060")
	require.Equal(t, 403, sendCatalogPush(h, conn, req))
	req.SetSource("198.51.100.23:5060")
	req.SetTransport("UDP")
	require.Equal(t, 403, sendCatalogPush(h, conn, req))
	req.SetTransport("TCP")
	require.Equal(t, 200, sendCatalogPush(h, conn, req))
	require.NoError(t, db.First(&sub).Error)
	require.NotNil(t, sub.LastNotifyAt)
	require.NoError(t, db.Model(&sub).Update("status", gbmodels.SubscriptionStatusExpired).Error)
	require.Equal(t, 481, sendCatalogPush(h, conn, req))
}

func TestCatalogStatusCannotUpdateWithdrawnOrForeignChannel(t *testing.T) {
	for _, change := range []map[string]any{{"catalog_present": false}, {"owner_dept_id": 2}, {"device_id": "34020000002000000011"}, {"deleted_at": time.Now()}} {
		db, h, conn := newCatalogPushTest(t)
		require.NoError(t, db.Model(&gbmodels.GbChannel{}).Where("channel_id = ?", pushedChannel).Updates(change).Error)
		require.Equal(t, 403, sendCatalogPush(h, conn, catalogPushRequest(11, "ON")))
		var channel gbmodels.GbChannel
		require.NoError(t, db.Unscoped().First(&channel).Error)
		require.Zero(t, channel.Status)
	}
}

func TestCatalogStatusPushDoesNotJoinSubscriptionPages(t *testing.T) {
	db, h, conn := newCatalogPushTest(t)
	var d gbmodels.GbDevice
	require.NoError(t, db.First(&d).Error)
	until := time.Now().Add(time.Hour)
	sub := gbmodels.GbDeviceSubscription{DeviceID: d.ID, Kind: gbmodels.SubscriptionKindCatalog, Event: "Catalog", Enabled: true, Status: gbmodels.SubscriptionStatusActive, CallID: "new-call", ExpiresAt: &until}
	require.NoError(t, db.Create(&sub).Error)
	first := catalogPushRequest(1, "OFF")
	first.AppendHeader(sip.NewHeader("Event", "Catalog"))
	first.SetBody([]byte(fmt.Sprintf(`<Notify><CmdType>Catalog</CmdType><SN>218</SN><DeviceID>%s</DeviceID><SumNum>3</SumNum><DeviceList Num="1"><Item><DeviceID>%s</DeviceID><Event>OFF</Event></Item></DeviceList></Notify>`, securityTestDeviceID, pushedChannel)))
	require.Equal(t, 200, sendCatalogPush(h, conn, first))
	require.Equal(t, 200, sendCatalogPush(h, conn, catalogPushRequest(2, "ON")))
	var channel gbmodels.GbChannel
	require.NoError(t, db.First(&channel).Error)
	require.Equal(t, gbmodels.ChannelStatusOnline, channel.Status, "主动上报的单通道状态不能被同 SN 的订阅分包吞掉")
}

func TestCatalogDialogAcceptsOnlyOwnedChannelTarget(t *testing.T) {
	db, h, conn := newCatalogPushTest(t)
	var d gbmodels.GbDevice
	require.NoError(t, db.First(&d).Error)
	until := time.Now().Add(time.Hour)
	sub := gbmodels.GbDeviceSubscription{DeviceID: d.ID, Kind: gbmodels.SubscriptionKindCatalog, Event: "Catalog", Enabled: true, Status: gbmodels.SubscriptionStatusActive, CallID: "new-call", ExpiresAt: &until}
	require.NoError(t, db.Create(&sub).Error)
	req := catalogPushRequest(1, "ON")
	req.AppendHeader(sip.NewHeader("Event", "Catalog"))
	req.SetBody([]byte(fmt.Sprintf(`<Notify><CmdType>Catalog</CmdType><SN>218</SN><DeviceID>%s</DeviceID><SumNum>1</SumNum><DeviceList Num="1"><Item><DeviceID>%s</DeviceID><Event>ON</Event></Item></DeviceList></Notify>`, pushedChannel, pushedChannel)))
	require.Equal(t, 200, sendCatalogPush(h, conn, req))
	var channel gbmodels.GbChannel
	require.NoError(t, db.First(&channel).Error)
	require.Equal(t, gbmodels.ChannelStatusOnline, channel.Status)
	require.NoError(t, db.Model(&channel).Update("owner_dept_id", 2).Error)
	require.Equal(t, 403, sendCatalogPush(h, conn, req))
}

func TestCatalogStatusUnavailableNotifierOnlyChangesCatalog(t *testing.T) {
	h := NewNotifyHandler(nil)
	req := catalogPushRequest(1, "ON")
	require.Equal(t, 503, sendCatalogPush(h, nil, req))
	req.SetBody([]byte(`<Notify><CmdType>PTZPosition</CmdType><DeviceID>D</DeviceID></Notify>`))
	require.Equal(t, 200, sendCatalogPush(h, nil, req))
}

func TestNotifySubscriptionConfirmation(t *testing.T) {
	db, h, conn := newCatalogPushTest(t)
	var device gbmodels.GbDevice
	require.NoError(t, db.First(&device).Error)
	until := time.Now().Add(time.Hour)
	svc := subscribe.NewService(db, nil, time.Now)
	h.SetNotifier(svc)
	for _, tc := range []struct {
		cmd, event string
		kind       gbmodels.SubscriptionKind
	}{
		{"Catalog", "Catalog;id=1", gbmodels.SubscriptionKindCatalog},
		{"Alarm", "presence", gbmodels.SubscriptionKindAlarm},
		{"MobilePosition", "presence", gbmodels.SubscriptionKindMobilePosition},
		{"PTZPosition", "PTZPosition", gbmodels.SubscriptionKindPTZPrecisePosition},
	} {
		t.Run(tc.cmd, func(t *testing.T) {
			sub := gbmodels.GbDeviceSubscription{DeviceID: device.ID, Kind: tc.kind, Enabled: true, Event: tc.event,
				Status: gbmodels.SubscriptionStatusActive, CallID: "new-call", ExpiresAt: &until}
			require.NoError(t, db.Create(&sub).Error)
			svc.SetProcessor(tc.kind, subscribe.ProcessorFunc(func(context.Context, *gbmodels.GbDevice, subscribe.Notification) error {
				t.Fatal("订阅确认不应进入业务处理器")
				return nil
			}))
			req := catalogPushRequest(1, "ON")
			req.AppendHeader(sip.NewHeader("Event", tc.event))
			req.AppendHeader(sip.NewHeader("Subscription-State", "active;expires=120"))
			req.SetBody([]byte(fmt.Sprintf(`<?xml version="1.0" encoding="GB2312"?><Response><CmdType>%s</CmdType><SN>384</SN><DeviceID>%s</DeviceID><Result>OK</Result></Response>`, tc.cmd, device.DeviceID)))
			require.Equal(t, 200, sendCatalogPush(h, conn, req))
			require.NoError(t, db.First(&sub).Error)
			require.Nil(t, sub.LastNotifyAt)
			require.WithinDuration(t, until, *sub.ExpiresAt, time.Millisecond)
			req.SetSource("192.0.2.100:5060")
			require.Equal(t, 403, sendCatalogPush(h, conn, req))
			req.SetSource("198.51.100.23:5060")
			req.RemoveHeader("Subscription-State")
			req.AppendHeader(sip.NewHeader("Subscription-State", "terminated;reason=timeout"))
			require.Equal(t, 200, sendCatalogPush(h, conn, req))
			require.NoError(t, db.First(&sub).Error)
			require.Equal(t, gbmodels.SubscriptionStatusExpired, sub.Status)
			require.Nil(t, sub.LastNotifyAt)
			require.Equal(t, 481, sendCatalogPush(h, conn, req))
		})
	}
}

func TestNotifyZeroCoordinateWarningPerDevice(t *testing.T) {
	db, h, conn := newCatalogPushTest(t)
	require.NoError(t, db.AutoMigrate(&gbmodels.GbMobilePositionLatest{}))
	var d gbmodels.GbDevice
	require.NoError(t, db.First(&d).Error)
	require.NoError(t, db.Create(&gbmodels.GbDeviceSubscription{DeviceID: d.ID, Kind: gbmodels.SubscriptionKindMobilePosition, Enabled: true, Status: gbmodels.SubscriptionStatusActive, Event: "presence", CallID: "new-call"}).Error)
	svc := subscribe.NewService(db, nil, time.Now)
	svc.SetProcessor(gbmodels.SubscriptionKindMobilePosition, subscribe.NewPositionProcessor(db, time.Now, func() bool { return false }))
	h.SetNotifier(svc)
	core, logs := observer.New(zap.WarnLevel)
	old := app.ZapLog
	app.ZapLog = zap.New(core)
	t.Cleanup(func() { app.ZapLog = old })
	for i, code := range []string{d.DeviceID, d.DeviceID, pushedChannel} {
		req := catalogPushRequest(uint32(i+1), "ON")
		req.AppendHeader(sip.NewHeader("Event", "presence"))
		req.SetBody([]byte(`<Notify><CmdType>MobilePosition</CmdType><SN>1</SN><DeviceID>` + code + `</DeviceID><SumNum>1</SumNum><DeviceList Num="1"><Item><DeviceID>` + code + `</DeviceID><Longitude>0</Longitude><Latitude>0</Latitude></Item></DeviceList></Notify>`))
		require.Equal(t, 200, sendCatalogPush(h, conn, req))
	}
	require.Equal(t, 2, logs.FilterMessage("GB28181 NOTIFY 业务处理失败").Len())
	var count int64
	require.NoError(t, db.Model(&gbmodels.GbMobilePositionLatest{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestZeroPositionWarningWindow(t *testing.T) {
	h := NewNotifyHandler(nil)
	now := time.Now()
	require.True(t, h.warnZeroPosition("D", now))
	require.False(t, h.warnZeroPosition("D", now.Add(9*time.Minute)))
	require.True(t, h.warnZeroPosition("D", now.Add(10*time.Minute)))
}
