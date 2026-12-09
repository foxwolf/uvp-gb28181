package playback

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"uvplatform.com/uvp-gb28181/app/gb28181/playauth"
	"uvplatform.com/uvp-gb28181/internal/authoritytest"
)

type timelineInvite struct {
	fakeInvite
	positions []float64
}

func (f *timelineInvite) Action(_ context.Context, _ string, action string, position, scale float64, _ time.Duration) (float64, float64, error) {
	if action == "seek" {
		f.positions = append(f.positions, position)
	}
	return position, scale, f.actionErr
}

func TestPlaybackMidSegmentStartKeepsOneOriginForEverySeek(t *testing.T) {
	for _, offset := range []time.Duration{0, 500 * time.Millisecond, 1509*time.Second + 750*time.Millisecond} {
		t.Run(offset.String(), func(t *testing.T) {
			start := time.Date(2026, 12, 9, 14, 20, 41, 0, time.FixedZone("CST", 8*3600))
			invite := &timelineInvite{}
			s := NewService(NewRegistry(RegistryConfig{}), &fakeNodePicker{node: NodeInfo{ID: "1", RecvIP: "192.0.2.10", ServerID: "34020000002000000001"}}, &fakeRTP{}, invite, &fakeMedia{}, ServiceConfig{})
			t.Cleanup(func() { require.NoError(t, s.Close(context.Background())) })
			request := validCreate(start)
			request.SegmentEnd = start.Add(2 * time.Hour)
			request.PlayFrom = start.Add(offset)
			created, err := s.Create(context.Background(), request)
			require.NoError(t, err)
			require.Contains(t, invite.last.SDP, fmt.Sprintf("\r\nt=%d %d\r\n", start.Unix(), request.SegmentEnd.Unix()))
			wantStart := float64(offset / time.Second)
			require.Equal(t, wantStart, created.Session.PositionSeconds)
			if wantStart > 0 {
				require.Equal(t, []float64{wantStart}, invite.positions)
			} else {
				require.Empty(t, invite.positions)
			}
			for _, position := range []float64{2214, 300, 2700} {
				updated, err := s.Action(context.Background(), created.Session.ID, request.OwnerID, ActionRequest{Action: "seek", PositionSeconds: position})
				require.NoError(t, err)
				require.Equal(t, position, invite.positions[len(invite.positions)-1])
				require.Equal(t, position, updated.PositionSeconds)
			}
		})
	}
}

func TestPlaybackInitialSeekFailureCleansUpInsteadOfPublishingWrongTime(t *testing.T) {
	invite := &timelineInvite{fakeInvite: fakeInvite{actionErr: errors.New("device rejected initial seek")}}
	rtp := &fakeRTP{}
	s := NewService(NewRegistry(RegistryConfig{}), &fakeNodePicker{node: NodeInfo{ID: "1", RecvIP: "192.0.2.10", ServerID: "34020000002000000001"}}, rtp, invite, &fakeMedia{}, ServiceConfig{})
	t.Cleanup(func() { require.NoError(t, s.Close(context.Background())) })
	request := validCreate(time.Now())
	request.PlayFrom = request.SegmentStart.Add(10 * time.Second)
	_, err := s.Create(context.Background(), request)
	require.Error(t, err)
	require.Positive(t, invite.teardown.Load())
	require.Positive(t, rtp.closeCalls.Load())
	invite.actionErr = nil
	_, err = s.Create(context.Background(), request)
	require.NoError(t, err, "failed initial seek must release the channel for retry")
}

type timelineIntentRTP struct{ parentTestRTP }

func (*timelineIntentRTP) Open(context.Context) (RTPAllocation, error) {
	return RTPAllocation{Port: 30000}, nil
}

type timelineIntentRTPFactory struct{ fakeRTP }

func (*timelineIntentRTPFactory) PrepareIntent(context.Context, *playauth.DeviceOperationIntentStore, playauth.DeviceOperationIntentIdentity, int64, NodeInfo, RTPRequest) (IntentRTPChild, error) {
	return &timelineIntentRTP{parentTestRTP{local: true}}, nil
}

type timelineIntentSIP struct {
	parentTestSIP
	command playauth.DeviceSIPINFOCommand
}

func (s *timelineIntentSIP) SendINFO(_ context.Context, command playauth.DeviceSIPINFOCommand) error {
	s.command = command
	return nil
}

type timelineIntentSIPFactory struct {
	fakeInvite
	child *timelineIntentSIP
	sdp   string
}

func (f *timelineIntentSIPFactory) PrepareIntent(_ context.Context, _ *playauth.DeviceOperationIntentStore, _ *playauth.DeviceOperationBarrier, _ playauth.DeviceOperationLease, _ playauth.DeviceOperationIntentIdentity, _ int64, _ string, invite UACInvite) (IntentSIPChild, error) {
	f.sdp = invite.SDP
	return f.child, nil
}

func TestPlaybackIntentInitialSeekDoesNotWaitOnItsOwnInitialization(t *testing.T) {
	if !authoritytest.InProcess(t) {
		return
	}
	db, barrier, request := playbackEpochFixture(t)
	require.NoError(t, db.Exec("CREATE TABLE gb_channel (id INTEGER PRIMARY KEY, device_id TEXT, channel_id TEXT, deleted_at DATETIME, catalog_present INTEGER NOT NULL DEFAULT 1)").Error)
	require.NoError(t, db.Exec("INSERT INTO gb_channel(id,device_id,channel_id) VALUES(2,?,?)", request.DeviceID, request.SIPChannelID).Error)
	require.NoError(t, db.Exec("ALTER TABLE gb_device_operation_intent ADD COLUMN rtp_steps_json TEXT NULL").Error)
	request.PlayFrom = request.SegmentStart.Add(12*time.Second + 500*time.Millisecond)
	child := &timelineIntentSIP{parentTestSIP: parentTestSIP{local: true}}
	invite := &timelineIntentSIPFactory{child: child}
	s := NewService(NewRegistry(RegistryConfig{}), &fakeNodePicker{node: NodeInfo{ID: "1", RecvIP: "192.0.2.10", ServerID: "34020000002000000001"}}, &timelineIntentRTPFactory{}, invite, &fakeMedia{}, ServiceConfig{DeviceOperations: barrier, Intents: newAuthorizedIntentTestStore(t, db)})
	t.Cleanup(func() { require.NoError(t, s.Close(context.Background())) })
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	created, err := s.Create(ctx, request)
	require.NoError(t, err)
	require.Contains(t, invite.sdp, fmt.Sprintf("\r\nt=%d %d\r\n", request.SegmentStart.Unix(), request.SegmentEnd.Unix()))
	require.Equal(t, "seek", child.command.Action)
	require.Equal(t, int64(12*time.Second), child.command.PositionNanos)
	require.Equal(t, float64(12), created.Session.PositionSeconds)
}
