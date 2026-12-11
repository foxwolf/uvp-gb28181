package trace

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func liveBusinessRequest(body, callID string, cseq uint32) []byte {
	return []byte(fmt.Sprintf("MESSAGE sip:platform@local SIP/2.0\r\nFrom: <sip:device@local>;tag=1\r\nTo: <sip:platform@local>\r\nCall-ID: %s\r\nCSeq: %d MESSAGE\r\nContent-Type: Application/MANSCDP+xml\r\nContent-Length: %d\r\n\r\n%s", callID, cseq, len(body), body))
}

func liveBusinessResponse(callID string, cseq uint32) []byte {
	return []byte(fmt.Sprintf("SIP/2.0 200 OK\r\nFrom: <sip:device@local>;tag=1\r\nTo: <sip:platform@local>;tag=2\r\nCall-ID: %s\r\nCSeq: %d MESSAGE\r\nContent-Length: 0\r\n\r\n", callID, cseq))
}

func TestLiveBusinessCorrelatesBeforeSSEAcrossBatches(t *testing.T) {
	module := &Module{cipher: testPayloadCipher(), streamHub: NewStreamHub()}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	at := time.Now().UTC()
	request := Event{OccurredAt: at, Direction: DirectionInbound, LocalAddr: "platform:5060", RemoteAddr: "device:15060",
		Raw: liveBusinessRequest("<Notify><CmdType>Keepalive</CmdType></Notify>", "live-call", 10)}
	_, err := module.encryptBatch([]Event{request})
	require.NoError(t, err)
	// Opening the panel after the request must still classify its later response.
	sub := module.streamHub.Subscribe(ctx, StreamFilter{}, false)
	response := request
	response.OccurredAt = at.Add(time.Second)
	response.Direction = DirectionOutbound
	response.Raw = liveBusinessResponse("live-call", 10)
	stored, err := module.encryptBatch([]Event{response})
	require.NoError(t, err)
	require.Equal(t, BusinessKeepalive, stored[0].BusinessCode)
	select {
	case event := <-sub.Events:
		require.Equal(t, BusinessKeepalive, event.BusinessCode)
		require.Equal(t, "心跳保持", event.BusinessType)
	case <-time.After(time.Second):
		t.Fatal("no SSE response")
	}
}

func TestLiveBusinessDoesNotGuessMismatchedOrAmbiguousTransactions(t *testing.T) {
	for _, scenario := range []string{"endpoint", "cseq", "expired", "conflict", "direction", "device"} {
		t.Run(scenario, func(t *testing.T) {
			module := &Module{cipher: testPayloadCipher()}
			at := time.Now().UTC()
			request := Event{OccurredAt: at, Direction: DirectionInbound, LocalAddr: "platform:5060", RemoteAddr: "device:15060",
				Raw: liveBusinessRequest("<Notify><CmdType>Keepalive</CmdType></Notify>", "same-call", 10)}
			_, err := module.encryptBatch([]Event{request})
			require.NoError(t, err)
			response := request
			response.Direction, response.OccurredAt = DirectionOutbound, at.Add(time.Second)
			response.Raw = liveBusinessResponse("same-call", 10)
			switch scenario {
			case "endpoint":
				response.RemoteAddr = "another:15060"
			case "cseq":
				response.Raw = liveBusinessResponse("same-call", 11)
			case "expired":
				response.OccurredAt = at.Add(3 * time.Minute)
			case "direction":
				response.Direction = DirectionInbound
			case "device":
				response.Raw = []byte(strings.ReplaceAll(string(response.Raw), "sip:device@", "sip:other@"))
			case "conflict":
				request.Raw = liveBusinessRequest("<Query><CmdType>Catalog</CmdType></Query>", "same-call", 10)
				_, err = module.encryptBatch([]Event{request})
				require.NoError(t, err)
			}
			stored, err := module.encryptBatch([]Event{response})
			require.NoError(t, err)
			require.Equal(t, BusinessUnknown, stored[0].BusinessCode)
		})
	}
}

func TestLiveBusinessCacheIsBoundedAndExpires(t *testing.T) {
	var cache liveBusinessCache
	at := time.Now().UTC()
	event := Event{OccurredAt: at, Direction: DirectionInbound, LocalAddr: "platform:5060", RemoteAddr: "device:15060"}
	for i := 1; i <= maxLiveBusinessRequests+1; i++ {
		metadata := extractSIPMetadata(liveBusinessRequest("<Notify><CmdType>Keepalive</CmdType></Notify>", "bounded", uint32(i)), DirectionInbound)
		cache.correlate(event, &metadata)
	}
	require.Equal(t, maxLiveBusinessRequests, cache.order.Len())
	require.Len(t, cache.byKey, maxLiveBusinessRequests)
	response := event
	response.Direction = DirectionOutbound
	response.OccurredAt = at.Add(time.Second)
	evicted := extractSIPMetadata(liveBusinessResponse("bounded", 1), DirectionOutbound)
	cache.correlate(response, &evicted)
	require.Equal(t, BusinessUnknown, evicted.BusinessCode)
	retained := extractSIPMetadata(liveBusinessResponse("bounded", maxLiveBusinessRequests+1), DirectionOutbound)
	cache.correlate(response, &retained)
	require.Equal(t, BusinessKeepalive, retained.BusinessCode)
	response.OccurredAt = at.Add(3 * time.Minute)
	expired := extractSIPMetadata(liveBusinessResponse("bounded", maxLiveBusinessRequests+1), DirectionOutbound)
	cache.correlate(response, &expired)
	require.Equal(t, BusinessUnknown, expired.BusinessCode)
	require.Empty(t, cache.byKey)
	require.Zero(t, cache.order.Len())
}
