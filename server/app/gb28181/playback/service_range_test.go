package playback

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type reverseScalePlaybackInviter struct {
	fakeInvite
	scale float64
}

func (f *reverseScalePlaybackInviter) Action(ctx context.Context, callID, action string, position, scale float64, duration time.Duration) (float64, float64, error) {
	f.scale = scale
	return f.fakeInvite.Action(ctx, callID, action, position, scale, duration)
}

type rangePlaybackInviter struct {
	fakeInvite
	value string
	err   error
}

type wholeSecondPlaybackInviter struct {
	fakeInvite
	position float64
}

func (f *wholeSecondPlaybackInviter) Action(_ context.Context, _, _ string, position, scale float64, _ time.Duration) (float64, float64, error) {
	f.position = position
	if position != math.Floor(position) {
		return 0, 0, errors.New("device rejected fractional seek")
	}
	return position, scale, nil
}

func TestPlaybackNumericSeekUsesWholeSecondsAndReportsActualPosition(t *testing.T) {
	for _, position := range []float64{0, 0.5, 120, 120.5, 180.125, 1199.999} {
		t.Run(time.Duration(position*float64(time.Second)).String(), func(t *testing.T) {
			invite := &wholeSecondPlaybackInviter{}
			s := NewService(NewRegistry(RegistryConfig{}), &fakeNodePicker{node: NodeInfo{ID: "1", RecvIP: "192.0.2.10", ServerID: "34020000002000000001"}}, &fakeRTP{}, invite, &fakeMedia{}, ServiceConfig{})
			request := validCreate(time.Now())
			request.SegmentEnd = request.SegmentStart.Add(20 * time.Minute)
			created, err := s.Create(context.Background(), request)
			require.NoError(t, err)
			updated, err := s.Action(context.Background(), created.Session.ID, "u1", ActionRequest{Action: "seek", PositionSeconds: position})
			require.NoError(t, err)
			require.Equal(t, math.Floor(position), invite.position)
			require.Equal(t, invite.position, updated.PositionSeconds)
		})
	}
}

func (f *rangePlaybackInviter) ActionRange(_ context.Context, _ string, value string, _ time.Duration) error {
	f.value = value
	return f.err
}

func TestPlaybackRangeReachesDeviceWithoutDroppingEnd(t *testing.T) {
	now := time.Unix(1700000000, 0)
	invite := &rangePlaybackInviter{}
	s := NewService(NewRegistry(RegistryConfig{}), &fakeNodePicker{node: NodeInfo{ID: "1", RecvIP: "192.0.2.10", ServerID: "34020000002000000001"}}, &fakeRTP{}, invite, &fakeMedia{}, ServiceConfig{})
	created, err := s.Create(context.Background(), validCreate(now))
	require.NoError(t, err)
	value := "smpte=0:00:12:15-0:00:30:00"
	updated, err := s.Action(context.Background(), created.Session.ID, "u1", ActionRequest{Action: "seek", RangeValue: value})
	require.NoError(t, err)
	require.Equal(t, value, invite.value)
	require.InDelta(t, 12.5, updated.PositionSeconds, 0.000001)
}

func TestPlaybackServiceAllowsRequiredReverseScale(t *testing.T) {
	now := time.Unix(1700000000, 0)
	invite := &reverseScalePlaybackInviter{}
	s := NewService(NewRegistry(RegistryConfig{}), &fakeNodePicker{node: NodeInfo{ID: "1", RecvIP: "192.0.2.10", ServerID: "34020000002000000001"}}, &fakeRTP{}, invite, &fakeMedia{}, ServiceConfig{})
	created, err := s.Create(context.Background(), validCreate(now))
	require.NoError(t, err)
	updated, err := s.Action(context.Background(), created.Session.ID, "u1", ActionRequest{Action: "scale", Scale: -1})
	require.NoError(t, err)
	require.Equal(t, int32(1), invite.actionCalls.Load())
	require.Equal(t, float64(-1), invite.scale)
	require.Equal(t, float64(2), updated.Scale, "the device action result remains authoritative")
}

func TestPlaybackRangeRejectsInvalidValuesBeforeDeviceAction(t *testing.T) {
	now := time.Unix(1700000000, 0)
	invite := &rangePlaybackInviter{}
	s := NewService(NewRegistry(RegistryConfig{}), &fakeNodePicker{node: NodeInfo{ID: "1", RecvIP: "192.0.2.10", ServerID: "34020000002000000001"}}, &fakeRTP{}, invite, &fakeMedia{}, ServiceConfig{})
	created, err := s.Create(context.Background(), validCreate(now))
	require.NoError(t, err)
	for _, request := range []ActionRequest{
		{Action: "seek", PositionSeconds: math.NaN()},
		{Action: "seek", PositionSeconds: -0.5},
		{Action: "seek", PositionSeconds: 60.125},
		{Action: "seek", RangeValue: "npt=10-61"},
		{Action: "seek", RangeValue: "npt=20-10"},
		{Action: "pause", RangeValue: "npt=10-20"},
	} {
		_, err = s.Action(context.Background(), created.Session.ID, "u1", request)
		require.Error(t, err, "%+v", request)
	}
	require.Empty(t, invite.value)
	require.Zero(t, invite.actionCalls.Load())
}

func TestPlaybackRangeOwnerDeviceFailureAndMissingCapability(t *testing.T) {
	now := time.Unix(1700000000, 0)
	invite := &rangePlaybackInviter{err: ErrRTPUnavailable}
	s := NewService(NewRegistry(RegistryConfig{}), &fakeNodePicker{node: NodeInfo{ID: "1", RecvIP: "192.0.2.10", ServerID: "34020000002000000001"}}, &fakeRTP{}, invite, &fakeMedia{}, ServiceConfig{})
	created, err := s.Create(context.Background(), validCreate(now))
	require.NoError(t, err)
	request := ActionRequest{Action: "seek", RangeValue: "npt=12-30"}
	_, err = s.Action(context.Background(), created.Session.ID, "wrong-owner", request)
	require.ErrorIs(t, err, ErrPlaybackNotFound)
	require.Empty(t, invite.value)
	_, err = s.Action(context.Background(), created.Session.ID, "u1", request)
	require.ErrorIs(t, err, ErrRTPUnavailable)
	actual, _ := s.registry.Get(created.Session.ID)
	require.Zero(t, actual.PositionSeconds, "device rejection must not change local position")
	s.inviter = &fakeInvite{}
	_, err = s.Action(context.Background(), created.Session.ID, "u1", request)
	require.ErrorIs(t, err, ErrPlaybackRangeUnsupported)
}
