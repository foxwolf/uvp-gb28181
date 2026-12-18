package sip

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"uvplatform.com/uvp-gb28181/app/gb28181/catalog"
	"uvplatform.com/uvp-gb28181/app/gb28181/catalogprogress"
	"uvplatform.com/uvp-gb28181/app/gb28181/handler"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/security"
	"uvplatform.com/uvp-gb28181/app/utils/authoritytx"
)

// Exercise the actual UA parser, transaction responses and SQLite snapshot, not just XML unmarshalling.
func TestLargeCatalogOverTCP(t *testing.T) {
	const source = "34020000002000000002"
	const total = 1059
	dsn := filepath.Join(t.TempDir(), "catalog.db") + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{SkipDefaultTransaction: true})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	defer pool.Close()
	pool.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&authoritytx.Gate{}, &gbmodels.GbChannelVideoShare{}, &gbmodels.GbDevice{}, &gbmodels.GbChannel{}, &gbmodels.GbCatalogNode{}, &gbmodels.GbChannelMount{}, &gbmodels.GbAnomalyRecord{}))
	require.NoError(t, db.Create(&authoritytx.Gate{ID: 1}).Error)
	require.NoError(t, db.Create(&gbmodels.GbDevice{DeviceID: source, OwnerDeptID: 1}).Error)
	handler.SetCatalogPipeline(catalog.New(db))
	defer handler.SetCatalogPipeline(nil)
	prev := catalogprogress.Default
	tracker := catalogprogress.NewTracker(2*time.Minute, time.Minute)
	catalogprogress.Default = tracker
	defer func() { catalogprogress.Default = prev }()
	id := tracker.Start(source).Snapshot.OperationID
	tracker.BeginQuery(source, 42, id)
	p := security.DefaultPolicy()
	p.Mode = security.ModeObserve
	p.MaxPacketBytes = 65536
	a := security.NewAdmission(p, nil, nil, nil)
	srv, err := NewServer(testConfig(), WithSecurityAdmission(a))
	require.NoError(t, err)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		require.NoError(t, srv.Shutdown(ctx))
	}()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	go func() { _ = srv.srv.ServeTCP(ln) }()
	client, err := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
	require.NoError(t, err)
	defer client.Close()
	reader := bufio.NewReader(client)
	// First send the channels, including a retransmitted batch. The directory arrives last.
	const area = "34020000980030000001"
	for seq, start := range []int{1, 1, 101, 201, 301, 401, 501, 601, 701, 801, 901, 1001, 0} {
		var items strings.Builder
		n := min(100, total-start)
		if start == 0 {
			n = 1
			fmt.Fprintf(&items, "<Item><DeviceID>%s</DeviceID><Name>Area</Name><CatalogType>0</CatalogType><ParentID>%s</ParentID></Item>", area, source)
		} else {
			for i := start; i < start+n; i++ {
				fmt.Fprintf(&items, "<Item><DeviceID>3402000000131%07d</DeviceID><Name>Camera%d</Name><CivilCode>%s</CivilCode><CatalogType>1</CatalogType><ParentID>%s</ParentID><Status>ON</Status>%s</Item>", i, i, area, source, strings.Repeat(" ", 600))
			}
		}
		body := fmt.Sprintf(`<Response><CmdType>Catalog</CmdType><SN>42</SN><DeviceID>%s</DeviceID><SumNum>%d</SumNum><DeviceList Num="%d">%s</DeviceList></Response>`, source, total, n, items.String())
		if n == 100 {
			require.Greater(t, len(body), 65536)
		}
		require.NoError(t, client.SetDeadline(time.Now().Add(3*time.Second)))
		_, err = fmt.Fprintf(client, "MESSAGE sip:platform@127.0.0.1 SIP/2.0\r\nVia: SIP/2.0/TCP %s;branch=z9hG4bK-cat-%d\r\nFrom: <sip:%s@localhost>;tag=source\r\nTo: <sip:platform@localhost>\r\nCall-ID: cat-%d\r\nCSeq: %d MESSAGE\r\nContent-Type: Application/MANSCDP+xml\r\nContent-Length: %d\r\n\r\n%s", client.LocalAddr(), seq, source, seq, seq+1, len(body), body)
		require.NoError(t, err)
		line, err := reader.ReadString('\n')
		require.NoError(t, err, "batch %d dropped=%d", seq, a.Dropped())
		require.Contains(t, line, "200 OK")
		for line != "\r\n" {
			line, err = reader.ReadString('\n')
			require.NoError(t, err)
		}
	}
	require.Eventually(t, func() bool {
		s, _ := tracker.Get(id)
		return s.Status == catalogprogress.StatusCompleted || s.Status == catalogprogress.StatusFailed
	}, catalog.IngestBatchTimeout+5*time.Second, 10*time.Millisecond)
	s, _ := tracker.Get(id)
	require.Equal(t, catalogprogress.StatusCompleted, s.Status, s.ErrorMessage)
	require.Equal(t, total, s.ReceivedCount)
	require.Equal(t, total, *s.TotalCount)
	var count int64
	require.NoError(t, db.Model(&gbmodels.GbChannel{}).Where("civil_code = ?", area).Count(&count).Error)
	require.EqualValues(t, total-1, count)
	require.NoError(t, db.Model(&gbmodels.GbCatalogNode{}).Where("node_type = ? AND code = ?", "reported_area", area).Count(&count).Error)
	require.EqualValues(t, 1, count)
}
