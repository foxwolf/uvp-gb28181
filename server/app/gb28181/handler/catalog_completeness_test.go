package handler

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"uvplatform.com/uvp-gb28181/app/gb28181/manscdp"
)

func TestCatalogAggregationRequiresExplicitConsistentCompleteTotalsToReconcile(t *testing.T) {
	const device = "catalog-completeness-device"
	first := catalogResponseBody(1, 2, device, "37011200001310000001")
	second := catalogResponseBody(1, 2, device, "37011200001310000002")
	for _, test := range []struct {
		name          string
		bodies        [][]byte
		authoritative bool
	}{
		{"complete chunks", [][]byte{first, second}, true},
		{"duplicate chunks", [][]byte{first, first, second}, true},
		{"explicit empty", [][]byte{catalogResponseBody(1, 0, device)}, true},
		{"missing total", [][]byte{[]byte(strings.Replace(string(first), "<SumNum>2</SumNum>", "", 1))}, false},
		{"missing empty total", [][]byte{[]byte(strings.Replace(string(catalogResponseBody(1, 0, device)), "<SumNum>0</SumNum>", "", 1))}, false},
		{"conflicting total", [][]byte{first, catalogResponseBody(1, 1, device, "37011200001310000002")}, false},
		{"excess items", [][]byte{catalogResponseBody(1, 1, device, "37011200001310000001", "37011200001310000002")}, false},
		{"zero with items", [][]byte{catalogResponseBody(1, 0, device, "37011200001310000001")}, false},
		{"negative total", [][]byte{catalogResponseBody(1, -1, device)}, false},
		{"invalid chunk count", [][]byte{[]byte(strings.Replace(string(catalogResponseBody(1, 1, device, "37011200001310000001")), `Num="1"`, `Num="2"`, 1))}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			aggregator := &catalogAggregator{cache: make(map[catalogAggregateKey]*catalogBucket)}
			defer aggregator.reset()
			var done, authoritative bool
			for index, body := range test.bodies {
				resp, err := manscdp.ParseCatalogResponse(body)
				require.NoError(t, err)
				_, _, _, done, authoritative = aggregator.add(resp)
				if index < len(test.bodies)-1 {
					require.False(t, done)
				}
			}
			require.True(t, done, "compatibility ingestion must still finish")
			require.Equal(t, test.authoritative, authoritative)
		})
	}
}

func TestCatalogAggregationKeepsSameDeviceIDWhenCatalogTypeDiffers(t *testing.T) {
	const device = "catalog-typed-identity-device"
	const sharedCode = "51018400980010341201"
	bodies := [][]byte{
		[]byte(`<Response><CmdType>Catalog</CmdType><SN>2</SN><DeviceID>` + device + `</DeviceID><SumNum>2</SumNum><DeviceList Num="1"><Item><DeviceID>` + sharedCode + `</DeviceID><Name>目录</Name><CatalogType>0</CatalogType></Item></DeviceList></Response>`),
		[]byte(`<Response><CmdType>Catalog</CmdType><SN>2</SN><DeviceID>` + device + `</DeviceID><SumNum>2</SumNum><DeviceList Num="1"><Item><DeviceID>` + sharedCode + `</DeviceID><Name>通道</Name><CatalogType>1</CatalogType></Item></DeviceList></Response>`),
	}
	aggregator := &catalogAggregator{cache: make(map[catalogAggregateKey]*catalogBucket)}
	defer aggregator.reset()

	first, err := manscdp.ParseCatalogResponse(bodies[0])
	require.NoError(t, err)
	_, received, total, done, authoritative := aggregator.add(first)
	require.False(t, done)
	require.False(t, authoritative, "未收齐的非跟踪应答不能作全量对账")
	require.Equal(t, 1, received)
	require.Equal(t, 2, total)

	second, err := manscdp.ParseCatalogResponse(bodies[1])
	require.NoError(t, err)
	items, received, total, done, authoritative := aggregator.add(second)
	require.True(t, done)
	require.True(t, authoritative)
	require.Equal(t, 2, received)
	require.Equal(t, 2, total)
	require.Len(t, items, 2)
	require.Equal(t, "0", items[0].CatalogType)
	require.Equal(t, "1", items[1].CatalogType)
}
