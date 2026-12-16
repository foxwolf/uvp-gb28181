package play

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	gbplay "uvplatform.com/uvp-gb28181/app/gb28181/play"
	"uvplatform.com/uvp-gb28181/app/gb28181/playauth"
	"uvplatform.com/uvp-gb28181/app/openapi/auth"
	"uvplatform.com/uvp-gb28181/app/openapi/models"
)

type liveStartFixture struct {
	stopLiveService
	now     time.Time
	wait    time.Duration
	grantID string
}

func (s *liveStartFixture) StartAuthorized(_ context.Context, request gbplay.AuthorizedRequest) (*gbplay.Result, error) {
	s.grantID = request.OpenAPIGrantID
	s.now = s.now.Add(s.wait)
	return &gbplay.Result{Node: &gbplay.ResultNode{MediaServerUUID: "node-a"}, App: "rtp", StreamID: "stream-a", Generation: 9, Protocol: "http-flv", AuthorizationCorrelationID: "issued", AuthorizationExpiresAt: quotaNow.Add(157 * time.Second).Unix()}, nil
}

func (*liveStartFixture) ResolveOpenAPIRuntimeIdentity(context.Context, string) (string, error) {
	return "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil
}
func (*liveStartFixture) SnapshotViewerRuntime(context.Context, ViewerRuntimeTarget) (ViewerRuntimeSnapshot, error) {
	return ViewerRuntimeSnapshot{}, nil
}

func liveStartDB(t *testing.T) (*Dispatcher, *liveStartFixture, auth.PlayRequest) {
	t.Helper()
	db, _, req := liveReadDB(t)
	require.NoError(t, db.AutoMigrate(&gbmodels.GbChannel{}))
	service := &liveStartFixture{now: quotaNow}
	d := NewDispatcher(db, service, service)
	d.quota.now = func() time.Time { return service.now }
	return d, service, req
}

func liveAdmission(id string) (playauth.Claims, playauth.OpenAPIViewerBinding) {
	return playauth.Claims{DeviceID: stopDeviceCode, ChannelID: stopChannelCode, DeviceEpoch: 3, OpenAPIClientID: 1, OpenAPIGrantID: id, MediaServerID: "node-a", App: "rtp", Stream: "stream-a", MediaGeneration: 9}, playauth.OpenAPIViewerBinding{NodeUUID: "node-a", BootNonce: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Identifier: "viewer-a", Schema: "hls", Protocol: "hls", VHost: "__defaultVhost__", App: "rtp", Stream: "stream-a", MediaGeneration: 9}
}

func TestLiveStartDelayedFirstPlayAndActiveReads(t *testing.T) {
	ctx := context.Background()
	d, s, req := liveStartDB(t)
	result, err := d.Start(ctx, req)
	require.NoError(t, err)
	s.now = quotaNow.Add(100 * time.Second)
	data, err := d.Read(ctx, req)
	require.NoError(t, err)
	view := data.(LiveView)
	require.Equal(t, "issued", view.AuthorizationState)
	require.Equal(t, result.(*gbplay.Result).AuthorizationExpiresAt, view.ExpiresAt.Unix())
	require.Empty(t, view.ViewerState)
	claims, binding := liveAdmission(s.grantID)
	wrong := binding
	wrong.BootNonce = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	require.ErrorIs(t, d.BindViewer(ctx, claims, wrong), ErrQuotaDenied)
	require.NoError(t, d.BindViewer(ctx, claims, binding))
	s.now = quotaNow.Add(190 * time.Second)
	data, err = d.Read(ctx, req)
	require.NoError(t, err)
	view = data.(LiveView)
	require.Equal(t, "bound", view.AuthorizationState)
	require.Equal(t, "hls", view.Protocol)
	require.Equal(t, "active", view.ViewerState)
	require.Equal(t, result.(*gbplay.Result).AuthorizationExpiresAt, view.ExpiresAt.Unix())
	data, err = d.List(ctx, auth.PlayListRequest{PlayRequest: req})
	require.NoError(t, err)
	require.Equal(t, []LiveView{view}, data.(LivePage).Items)
	require.NoError(t, d.CloseViewer(ctx, playauth.OpenAPIFlowReport{Player: true, NodeUUID: binding.NodeUUID, BootNonce: binding.BootNonce, Identifier: binding.Identifier, Protocol: binding.Protocol, Schema: binding.Schema, VHost: binding.VHost, App: binding.App, Stream: binding.Stream}))
	_, err = d.Read(ctx, req)
	require.ErrorIs(t, err, auth.ErrPlayNotFound)
}

func TestLiveStartUnusedQuotaFollowsAuthorization(t *testing.T) {
	ctx := context.Background()
	d, s, req := liveStartDB(t)
	require.NoError(t, d.db.Model(&models.Client{}).Where("id = 1").Update("viewer_quota", 1).Error)
	_, err := d.Start(ctx, req)
	require.NoError(t, err)
	claims, binding := liveAdmission(s.grantID)
	s.now = quotaNow.Add(31 * time.Second)
	_, err = d.Start(ctx, req)
	require.ErrorIs(t, err, auth.ErrPlayQuotaExceeded)
	s.now = quotaNow.Add(157 * time.Second)
	require.ErrorIs(t, d.BindViewer(ctx, claims, binding), ErrQuotaDenied)
	_, err = d.quota.Reserve(ctx, ReservationRequest{ClientID: 1, DeviceID: req.DeviceID, ChannelID: req.ChannelID})
	require.NoError(t, err)
}

func TestLiveStartDoesNotReturnExpiredReservation(t *testing.T) {
	d, s, req := liveStartDB(t)
	s.wait = pendingReservationTTL
	result, err := d.Start(context.Background(), req)
	require.ErrorIs(t, err, auth.ErrPlayUnavailable)
	require.Nil(t, result)
	var g models.PlayGrant
	require.NoError(t, d.db.Where("grant_id = ?", s.grantID).Take(&g).Error)
	require.Equal(t, models.GrantStateFailed, g.State)
	require.Empty(t, s.stopped)
}

func TestLiveStopUnusedAuthorizationOnlyReleasesQuota(t *testing.T) {
	d, s, req := liveStartDB(t)
	ctx := context.Background()
	_, err := d.Start(ctx, req)
	require.NoError(t, err)
	_, err = d.Stop(ctx, req)
	require.NoError(t, err)
	require.Empty(t, s.stopped)
	claims, binding := liveAdmission(s.grantID)
	require.ErrorIs(t, d.BindViewer(ctx, claims, binding), ErrQuotaDenied)
}

func TestLiveReadExpiredBoundRequiresMatchingActiveViewer(t *testing.T) {
	db, d, req := liveReadDB(t)
	g := liveGrant(1)
	g.State = models.GrantStateBound
	g.ExpiresAt = quotaNow
	require.NoError(t, db.Create(&g).Error)
	viewer := models.Viewer{GrantID: g.GrantID, NodeUUID: *g.NodeUUID, BootNonce: *g.BootNonce, Identifier: "viewer-1", Schema: *g.Schema, VHost: *g.VHost, App: *g.App, Stream: *g.Stream, MediaGeneration: *g.MediaGeneration, State: models.ViewerStateActive}
	require.NoError(t, db.Create(&viewer).Error)
	ctx := context.Background()
	_, err := d.Read(ctx, req)
	require.NoError(t, err)
	require.NoError(t, db.Model(&viewer).Update("stream", "other").Error)
	_, err = d.Read(ctx, req)
	require.ErrorIs(t, err, auth.ErrPlayNotFound)
}

func TestLivePendingReservationCannotAdmitViewer(t *testing.T) {
	quota := NewViewerQuota(quotaDB(t, 1), func() time.Time { return quotaNow })
	ctx := context.Background()
	res, err := quota.Reserve(ctx, ReservationRequest{ClientID: 1, DeviceID: stopDeviceCode, ChannelID: stopChannelCode})
	require.NoError(t, err)
	claims, binding := liveAdmission(res.GrantID)
	require.ErrorIs(t, quota.BindViewer(ctx, claims, binding), ErrQuotaDenied)
}

func TestLiveExpiredUnusedGrantDoesNotMaskActiveStop(t *testing.T) {
	d, s, req := liveStartDB(t)
	ctx := context.Background()
	_, err := d.Start(ctx, req)
	require.NoError(t, err)
	claims, binding := liveAdmission(s.grantID)
	require.NoError(t, d.BindViewer(ctx, claims, binding))
	s.now = s.now.Add(10 * time.Second)
	_, err = d.Start(ctx, req)
	require.NoError(t, err)
	s.now = quotaNow.Add(180 * time.Second)
	_, err = d.Stop(ctx, req)
	require.NoError(t, err)
	require.Equal(t, []string{"stream-a"}, s.stopped)
}

func TestLiveReapplyAfterDisconnectUsesFreshGrant(t *testing.T) {
	d, s, req := liveStartDB(t)
	ctx := context.Background()
	require.NoError(t, d.db.Model(&models.Client{}).Where("id = 1").Update("viewer_quota", 1).Error)
	_, err := d.Start(ctx, req)
	require.NoError(t, err)
	claims, binding := liveAdmission(s.grantID)
	require.NoError(t, d.BindViewer(ctx, claims, binding))
	s.now = s.now.Add(40 * time.Second)
	require.NoError(t, d.CloseViewer(ctx, playauth.OpenAPIFlowReport{Player: true, NodeUUID: binding.NodeUUID, BootNonce: binding.BootNonce, Identifier: binding.Identifier, Protocol: binding.Protocol, Schema: binding.Schema, VHost: binding.VHost, App: binding.App, Stream: binding.Stream}))
	_, err = d.Stop(ctx, req)
	require.ErrorIs(t, err, auth.ErrPlayNotFound, "a closed viewer cannot authorize stopping the shared stream")
	require.Empty(t, s.stopped)
	_, err = d.Start(ctx, req)
	require.NoError(t, err)
	require.NotEqual(t, claims.OpenAPIGrantID, s.grantID)
	binding.Identifier = "reconnected"
	require.ErrorIs(t, d.BindViewer(ctx, claims, binding), ErrQuotaDenied)
	claims.OpenAPIGrantID = s.grantID
	require.NoError(t, d.BindViewer(ctx, claims, binding))
}
