package play

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"uvplatform.com/uvp-gb28181/app/gb28181/uac"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm"
)

func startFixedForRecheck(t *testing.T, client ZLM, z *mockZLM) (*Service, *mockInviter, *Result, *fakeChannels) {
	t.Helper()
	withFixedAddressPlaybackSettings(t, true, true)
	inv := &mockInviter{outcome: uac.InviteOutcome{
		RequestID: "test", RequestSent: true, FinalStatus: 200, AckSucceeded: true,
		AnswerSDP: answerSDPWithMedia(onlineDevice().IP, 30000, "passive"),
	}}
	channel := aChannel()
	channel.StreamTransport = "TCP-Active"
	s, n, channels := newFixedSvc(t, client, inv, onlineDevice(), channel)
	inv.onInvite = func(sess *uac.Session) { z.online.Store(true); n.Publish(sess.StreamID) }
	first, err := s.Start(context.Background(), channel.DeviceID, channel.ChannelID)
	require.NoError(t, err)
	return s, inv, first, channels
}

func TestFixedReadyRebuildsOnceAfterMissedOfflineHook(t *testing.T) {
	z := &mockZLM{}
	s, inv, first, channels := startFixedForRecheck(t, z, z)
	z.online.Store(false)
	inv.byeErr = errors.New("481 session no longer exists")
	const count = 12
	results := make([]*Result, count)
	errs := make([]error, count)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := Request{DeviceID: onlineDevice().DeviceID, ChannelID: aChannel().ChannelID, Trigger: "explicit"}
			if i%2 == 0 {
				req.Trigger = "on_stream_not_found"
				req.RequiredNode = 1
			}
			results[i], errs[i] = s.EnsureLive(context.Background(), req)
		}()
	}
	wg.Wait()
	for i, r := range results {
		require.NoError(t, errs[i])
		require.Equal(t, first.StreamID, r.StreamID)
		require.NotEqual(t, first.Generation, r.Generation)
		require.NotEqual(t, first.SSRC, r.SSRC)
		require.Equal(t, results[0].Generation, r.Generation)
	}
	require.Equal(t, results[0].SSRC, channels.c.CurrentSSRC)
	require.EqualValues(t, 2, inv.inviteCalls.Load())
	require.EqualValues(t, 1, z.closeCalls.Load())
}

// 生产客户端经单端口适配器包装，不能丢掉严格的全协议探测能力。
type fixedProbeClient struct {
	sharedMockZLM
	probe func(zlm.MediaFilter) ([]zlm.MediaInfo, error)
}

func (z *fixedProbeClient) GetMediaListFiltered(_ context.Context, filter zlm.MediaFilter) ([]zlm.MediaInfo, error) {
	return z.probe(filter)
}

func TestFixedReadyProbeFailurePreservesSession(t *testing.T) {
	z := &fixedProbeClient{}
	s, inv, first, channels := startFixedForRecheck(t, z, &z.mockZLM)
	z.online.Store(false)
	probeErr := errors.New("node unreachable")
	z.probe = func(filter zlm.MediaFilter) ([]zlm.MediaInfo, error) {
		require.Equal(t, zlm.MediaFilter{VHost: "__defaultVhost__", App: "rtp", Stream: first.StreamID}, filter)
		return nil, probeErr
	}
	_, err := s.Start(context.Background(), onlineDevice().DeviceID, aChannel().ChannelID)
	require.ErrorIs(t, err, probeErr)
	z.probe = func(zlm.MediaFilter) ([]zlm.MediaInfo, error) {
		return []zlm.MediaInfo{{Schema: "rtmp", Stream: first.StreamID}}, nil
	}
	next, err := s.Start(context.Background(), onlineDevice().DeviceID, aChannel().ChannelID)
	require.NoError(t, err)
	require.Equal(t, first.Generation, next.Generation)
	require.Equal(t, first.SSRC, channels.c.CurrentSSRC)
	require.Zero(t, z.closeCalls.Load())
	require.EqualValues(t, 1, inv.inviteCalls.Load())
}

func TestFixedOfflineHookClearsOnlyConfirmedDeadOwner(t *testing.T) {
	z := &mockZLM{}
	s, inv, first, channels := startFixedForRecheck(t, z, z)
	ref := resultLiveRef(first)
	ctx := context.Background()
	stopped, err := s.StopIfOffline(ctx, ref)
	require.NoError(t, err)
	require.False(t, stopped)
	z.online.Store(false)
	z.onlineErr = errors.New("probe failed")
	_, err = s.StopIfOffline(ctx, ref)
	require.ErrorIs(t, err, z.onlineErr)
	z.onlineErr = nil
	other := ref
	other.NodeID++
	stopped, err = s.StopIfOffline(ctx, other)
	require.NoError(t, err)
	require.False(t, stopped)
	require.Zero(t, inv.byeCalls.Load())
	require.Equal(t, ref.SSRC, channels.c.CurrentSSRC)
	stopped, err = s.StopIfOffline(ctx, ref)
	require.NoError(t, err)
	require.True(t, stopped)
	require.Empty(t, channels.c.CurrentSSRC)
	require.Empty(t, channels.c.StreamID)
	_, ok := s.CurrentLiveRef(ref.StreamID)
	require.False(t, ok)
	require.EqualValues(t, 1, z.closeCalls.Load())
}

func TestFixedOfflineLateProbeCannotStopReplacement(t *testing.T) {
	z := &fixedProbeClient{}
	s, inv, first, channels := startFixedForRecheck(t, z, &z.mockZLM)
	ctx := context.Background()
	z.probe = func(zlm.MediaFilter) ([]zlm.MediaInfo, error) {
		require.NoError(t, s.StopCurrent(ctx, first.StreamID))
		z.online.Store(false)
		next, err := s.Start(ctx, onlineDevice().DeviceID, aChannel().ChannelID)
		require.NoError(t, err)
		require.NotEqual(t, first.Generation, next.Generation)
		return nil, nil
	}
	_, err := s.StopIfOffline(ctx, resultLiveRef(first))
	require.NoError(t, err)
	ref, ok := s.CurrentLiveRef(first.StreamID)
	require.True(t, ok)
	require.NotEqual(t, first.Generation, ref.Generation)
	require.Equal(t, ref.SSRC, channels.c.CurrentSSRC)
	require.EqualValues(t, 1, z.closeCalls.Load())
	require.EqualValues(t, 2, inv.inviteCalls.Load())
}
