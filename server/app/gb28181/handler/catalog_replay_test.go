package handler

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"uvplatform.com/uvp-gb28181/app/gb28181/catalogprogress"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

func replayTracker(t *testing.T) *catalogprogress.Tracker {
	t.Helper()
	previous := catalogprogress.Default
	tracker := catalogprogress.NewTracker(2*time.Minute, time.Minute)
	catalogprogress.Default = tracker
	catalogAgg.reset()
	t.Cleanup(func() {
		catalogAgg.reset()
		catalogprogress.Default = previous
	})
	return tracker
}

func TestCatalogReplayPartialSnapshots(t *testing.T) {
	// 用合成编码重放现场包序；400265 的首包连续出现三次。
	type chunk struct{ delayMS, first, count int }
	for sn, packets := range map[int][]chunk{
		400265: {{214, 0, 100}, {1056, 0, 100}, {2001, 0, 100}, {207, 100, 100}, {59880, 200, 100}, {55, 300, 59}},
		400264: {{0, 0, 100}, {0, 100, 35}, {60000, 135, 100}, {0, 235, 100}, {0, 335, 24}},
	} {
		t.Run(fmt.Sprint(sn), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tracker := replayTracker(t)
				id := tracker.Start("device").Snapshot.OperationID
				tracker.BeginQuery("device", sn, id)
				for _, p := range packets {
					time.Sleep(time.Duration(p.delayMS) * time.Millisecond)
					codes := make([]string, p.count)
					for i := range codes {
						codes[i] = fmt.Sprintf("3701120000131%07d", p.first+i)
					}
					HandleCatalogResponse(t.Context(), catalogResponseBody(sn, 1059, "device", codes...), "device", "replay", "1")
					progress, _ := tracker.Get(id)
					require.Equal(t, p.first+p.count, progress.ReceivedCount)
					require.Equal(t, 1059, *progress.TotalCount)
					require.Equal(t, catalogprogress.StatusReceiving, progress.Status)
				}
				time.Sleep(time.Minute)
				synctest.Wait()
				progress, _ := tracker.Get(id)
				require.Equal(t, catalogprogress.StatusTimeout, progress.Status)
				require.Equal(t, 359, progress.ReceivedCount)
				require.Zero(t, catalogAgg.active())
			})
		})
	}
}

func TestCatalogReplayRetainsRealItemsAcrossIdleGap(t *testing.T) {
	db, device, codes := newCatalogSnapshotFixture(t)
	synctest.Test(t, func(t *testing.T) {
		tracker := replayTracker(t)
		tracker.BeginQuery(device, 7, "") // automatic, no operation
		HandleCatalogResponse(t.Context(), catalogResponseBody(7, 3, device, codes[2], codes[0]), device, "auto", "1")
		HandleCatalogResponse(t.Context(), catalogResponseBody(7, 3, "legacy", codes[2]), "legacy", "compat", "1")
		time.Sleep(time.Minute)
		synctest.Wait()
		require.Equal(t, 1, catalogAgg.active(), "only the unsolicited batch should expire")
		HandleCatalogResponse(t.Context(), catalogResponseBody(7, 3, device, codes[0], codes[1]), device, "auto", "2")
		require.Zero(t, catalogAgg.active())
	})
	var got []string
	require.NoError(t, db.Model(&gbmodels.GbChannel{}).Order("channel_id").Pluck("channel_id", &got).Error)
	require.Equal(t, codes[:3], got)
}

func TestCatalogReplayReleasesOnTerminalAndRejectsLateChunks(t *testing.T) {
	tracker := replayTracker(t)
	id := tracker.Start("dev").Snapshot.OperationID
	tracker.BeginQuery("dev", 1, id)
	send := func(sn int) {
		HandleCatalogResponse(t.Context(), catalogResponseBody(sn, 5, "dev", "a"), "dev", "x", "1")
	}
	send(1)
	tracker.Fail(id, context.Canceled)
	require.Zero(t, catalogAgg.active())
	tracker.BeginQuery("dev", 2, "")
	send(2)
	tracker.BeginQuery("dev", 3, "")
	require.Zero(t, catalogAgg.active())
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Go(func() { send(i%3 + 1) })
	}
	wg.Wait()
	require.Equal(t, 1, catalogAgg.active())
	tracker.FailQuery("dev", 3, context.Canceled)
	require.Zero(t, catalogAgg.active())
}

func TestCatalogReplayRejectsUnsafeTotalsBeforeIngest(t *testing.T) {
	db, device, _ := newCatalogSnapshotFixture(t)
	tracker := catalogprogress.Default
	const code = "37011200001310000099"
	for i, variant := range []string{"missing", "negative", "zero", "excess", "smaller", "larger", "bad Num", "invalid number", "blank total", "duplicate total"} {
		sn := i + 2
		id := tracker.Start(device).Snapshot.OperationID
		tracker.BeginQuery(device, sn, id)
		body := string(catalogResponseBody(sn, 1, device, code))
		switch variant {
		case "missing":
			body = strings.Replace(body, "<SumNum>1</SumNum>", "", 1)
		case "negative":
			body = string(catalogResponseBody(sn, -1, device, code))
		case "zero":
			body = string(catalogResponseBody(sn, 0, device, code))
		case "excess":
			body = string(catalogResponseBody(sn, 1, device, code, "other"))
		case "smaller", "larger":
			HandleCatalogResponse(t.Context(), catalogResponseBody(sn, 2, device, "first"), device, "first", "1")
			if variant == "larger" {
				body = string(catalogResponseBody(sn, 3, device, code))
			}
		case "bad Num":
			body = strings.Replace(body, `Num="1"`, `Num="2"`, 1)
		case "blank total":
			body = strings.Replace(string(catalogResponseBody(sn, 0, device)), "<SumNum>0</SumNum>", "<SumNum/>", 1)
		case "duplicate total":
			body = strings.Replace(body, "<SumNum>", "<SumNum>100</SumNum><SumNum>", 1)
		case "invalid number":
			body = strings.Replace(body, "<SumNum>1", "<SumNum>oops", 1)
		}
		HandleCatalogResponse(t.Context(), []byte(body), device, "invalid", "1")
		progress, _ := tracker.Get(id)
		require.Equal(t, catalogprogress.StatusFailed, progress.Status, variant)
		require.NotEmpty(t, progress.ErrorMessage)
		HandleCatalogResponse(t.Context(), catalogResponseBody(sn, 1, device, code), device, "late", "2")
		assertCatalogChannelCount(t, db, 8)
		require.Zero(t, catalogAgg.active())
	}
}
