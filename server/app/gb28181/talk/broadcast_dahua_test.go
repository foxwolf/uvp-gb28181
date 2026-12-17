package talk

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/sdp"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/node"
)

type recordingBroadcastMedia struct {
	*fakeActivationMedia
	request zlm.BroadcastSendRtpRequest
}

func (f *recordingBroadcastMedia) StartBroadcastSendRtp(ctx context.Context, in zlm.BroadcastSendRtpRequest) (*zlm.StartBroadcastSendRtpResult, error) {
	f.request = in
	return f.fakeActivationMedia.StartBroadcastSendRtp(ctx, in)
}

func TestPrepareBroadcastInviteDahuaCapture(t *testing.T) {
	ctx := context.Background()
	base := &fakeActivationMedia{info: pcmaTalkInfo(), localPort: 31000}
	service, repo, session, _, _ := newBroadcastActivationService(t, base)
	media := &recordingBroadcastMedia{fakeActivationMedia: base}
	service.activation.deps.ClientFor = func(*node.Node) TalkMediaClient { return media }
	service.activation.deps.Platform.ServerID = "34020000002000000002"
	require.NoError(t, repo.db.Model(&models.GbTalkSession{}).Where("session_id = ?", session.SessionID).
		Updates(map[string]any{
			"device_id": "37010301021320000018", "target_id": "37010301021320000006", "state": models.TalkSessionInviting,
		}).Error)
	offer, err := os.ReadFile("../sdp/testdata/dahua-broadcast-offer.sdp")
	require.NoError(t, err)
	invite := BroadcastInvite{
		PeerID: "37010301021320000018", TargetID: "34020000002000000002",
		CallID: "e9f37cbed37edf78bbd3e531c47fbcf4", CSeq: 1, SDP: string(offer),
	}
	prepared, err := service.PrepareBroadcastInvite(ctx, invite)
	require.NoError(t, err)
	require.Equal(t, session.SessionID, prepared.SessionID)
	require.Contains(t, prepared.AnswerSDP, "m=audio 31000 RTP/AVP 8\r\n")
	require.Contains(t, prepared.AnswerSDP, "a=sendonly")
	// 应答与 RTP 的 SSRC 必须回显设备 offer 的 y=（大华用它对这路广播流做标识/过滤）。
	require.Contains(t, prepared.AnswerSDP, "y=0013903603\r\n")
	require.NotContains(t, prepared.AnswerSDP, session.SSRC)
	require.NotContains(t, prepared.AnswerSDP, "PS/90000")
	require.NotContains(t, prepared.AnswerSDP, "a=setup:")
	wantPT := 8
	require.Equal(t, zlm.BroadcastSendRtpRequest{
		VHost: defaultTalkVHost, App: session.App, SourceStream: session.SourceStream,
		SSRC: "0013903603", RemoteIP: "192.168.10.204", RemotePort: 9732, IsUDP: true, PayloadType: &wantPT,
	}, media.request)
	repeated, err := service.PrepareBroadcastInvite(ctx, invite)
	require.NoError(t, err)
	require.Equal(t, prepared, repeated)
	require.Equal(t, 1, base.starts)
	require.NoError(t, service.OnBroadcastAck(ctx, invite.CallID))
	stored, err := repo.FindBySession(ctx, session.SessionID)
	require.NoError(t, err)
	require.Equal(t, models.TalkSessionActive, stored.State)
	require.Equal(t, "0013903603", stored.SSRC, "协商后的 SSRC 必须落库，清理时 StopSendRtp 才找得到发送器")
	require.NotNil(t, stored.SSRCKey)
	require.Equal(t, "0013903603", *stored.SSRCKey)
	require.Equal(t, "udp", stored.SenderMode)
	require.Equal(t, "192.168.10.204", stored.RemoteMediaIP)
	require.Equal(t, 9732, stored.RemoteMediaPort)
}

// 现场抓包：大华 NVR DH-PN4216-M 广播 INVITE 用 TCP 主动（setup:active）+ y=0271963231。
// 平台应答必须是 setup:passive/sendonly，并把设备 offer 的 y= 原样回显给应答和 ZLM 发流；
// 清理时也必须用这个 SSRC 去停 ZLM 发送器。
func TestPrepareBroadcastInviteDahuaTCPActiveEchoesOfferSSRC(t *testing.T) {
	ctx := context.Background()
	base := &fakeActivationMedia{info: pcmaTalkInfo(), localPort: 51038}
	service, repo, session, _, _ := newBroadcastActivationService(t, base)
	service.activation.deps.Platform.ServerID = "37010000002000000001"
	require.NoError(t, repo.db.Model(&models.GbTalkSession{}).Where("session_id = ?", session.SessionID).
		Updates(map[string]any{
			"device_id": "35020000001110000001", "target_id": "34020000002000000002",
		}).Error)
	offer := "v=0\r\no=35020000001110000001 0 0 IN IP4 192.168.1.80\r\ns=Play\r\n" +
		"i=VCam BroadCast Session\r\nc=IN IP4 192.168.1.80\r\nt=0 0\r\n" +
		"m=audio 10036 TCP/RTP/AVP 8 96\r\na=recvonly\r\n" +
		"a=rtpmap:8 PCMA/8000/1\r\na=rtpmap:96 PS/90000\r\na=y:0271963231\r\n" +
		"a=f:v/0/0/0/0/0a/1/8/1\r\na=setup:active\r\na=connection:new\r\n" +
		"y=0271963231\r\nf=v/0/0/0/0/0a/1/8/1\r\n"
	invite := BroadcastInvite{
		PeerID: "35020000001110000001", TargetID: "34020000002000000002",
		CallID: "dahua-tcp-active", CSeq: 1, SDP: offer,
	}
	prepared, err := service.PrepareBroadcastInvite(ctx, invite)
	require.NoError(t, err)
	require.Contains(t, prepared.AnswerSDP, "s=Play\r\n")
	require.Contains(t, prepared.AnswerSDP, "m=audio 51038 TCP/RTP/AVP 8\r\n")
	require.Contains(t, prepared.AnswerSDP, "a=rtpmap:8 PCMA/8000/1\r\n")
	require.Contains(t, prepared.AnswerSDP, "a=sendonly\r\n")
	require.Contains(t, prepared.AnswerSDP, "a=connection:new\r\na=setup:passive\r\n")
	require.Contains(t, prepared.AnswerSDP, "y=0271963231\r\n")
	require.Contains(t, prepared.AnswerSDP, "f=v/////a/1/8/1\r\n")
	require.Equal(t, 1, base.starts)
	require.Equal(t, "0271963231", base.passiveRequest.SSRC)
	require.Equal(t, "recv-1", base.passiveRequest.RecvStreamID)

	require.NoError(t, service.OnBroadcastAck(ctx, invite.CallID))
	stored, err := repo.FindBySession(ctx, session.SessionID)
	require.NoError(t, err)
	require.Equal(t, "0271963231", stored.SSRC)
	require.Equal(t, "tcp_passive", stored.SenderMode)

	require.NoError(t, service.Cleanup(ctx, session.SessionID, models.TalkSessionEnded, "device sent Broadcast BYE"))
	require.Equal(t, "0271963231", base.stopSSRC, "StopSendRtp 必须用协商后的 SSRC")
}

// 设备 offer 没带 y= 或值不合法时，回退到会话创建时的 SSRC，不能把空/坏值发给 ZLM。
func TestPrepareBroadcastInviteFallsBackToSessionSSRCWhenOfferMissingSSRC(t *testing.T) {
	ctx := context.Background()
	base := &fakeActivationMedia{info: pcmaTalkInfo(), localPort: 31000}
	service, repo, session, _, _ := newBroadcastActivationService(t, base)
	offer := "v=0\r\no=device 0 0 IN IP4 192.0.2.20\r\ns=Play\r\nc=IN IP4 192.0.2.20\r\nt=0 0\r\n" +
		"m=audio 30000 TCP/RTP/AVP 8\r\na=setup:active\r\na=recvonly\r\na=rtpmap:8 PCMA/8000\r\n"
	prepared, err := service.PrepareBroadcastInvite(ctx, BroadcastInvite{
		PeerID: "device-1", TargetID: "channel-1", CallID: "broadcast-no-ssrc", CSeq: 1, SDP: offer,
	})
	require.NoError(t, err)
	require.Contains(t, prepared.AnswerSDP, "y="+session.SSRC+"\r\n")
	require.Equal(t, session.SSRC, base.passiveRequest.SSRC)
	stored, err := repo.FindBySession(ctx, session.SessionID)
	require.NoError(t, err)
	require.Equal(t, session.SSRC, stored.SSRC)
}

// 设备在 NAT 后面时，SDP c= 仍写自己的局域网地址（现场抓包 192.168.1.80），
// 平台往这个地址发 UDP RTP 必然不可达。UDP/TCP 主动发流应改用 INVITE 的实际
// 来源公网 IP，端口仍用 SDP 声明的媒体端口；局域网直连（来源也是私网）时保持原样。
func TestPrepareBroadcastInviteUDPSendsToPeerPublicIPWhenOfferAddressIsPrivate(t *testing.T) {
	ctx := context.Background()
	base := &fakeActivationMedia{info: pcmaTalkInfo(), localPort: 31000}
	service, repo, session, _, _ := newBroadcastActivationService(t, base)
	media := &recordingBroadcastMedia{fakeActivationMedia: base}
	service.activation.deps.ClientFor = func(*node.Node) TalkMediaClient { return media }
	service.activation.deps.Platform.ServerID = "37010000002000000001"
	require.NoError(t, repo.db.Model(&models.GbTalkSession{}).Where("session_id = ?", session.SessionID).
		Updates(map[string]any{
			"device_id": "35020000001110000001", "target_id": "35020000001320000001",
		}).Error)
	offer := "v=0\r\no=35020000001110000001 0 0 IN IP4 192.168.1.80\r\ns=Play\r\n" +
		"i=VCam BroadCast Session\r\nc=IN IP4 192.168.1.80\r\nt=0 0\r\n" +
		"m=audio 10008 RTP/AVP 8 96\r\na=recvonly\r\n" +
		"a=rtpmap:8 PCMA/8000/1\r\na=rtpmap:96 PS/90000\r\n" +
		"a=y:0271963231\r\na=f:v/0/0/0/0/0a/1/8/1\r\n" +
		"y=0271963231\r\nf=v/0/0/0/0/0a/1/8/1\r\n"
	invite := BroadcastInvite{
		PeerID: "35020000001110000001", TargetID: "35020000001320000001",
		CallID: "dahua-udp-nat", CSeq: 1, SDP: offer, PeerIP: "211.97.132.202",
	}
	prepared, err := service.PrepareBroadcastInvite(ctx, invite)
	require.NoError(t, err)
	require.Contains(t, prepared.AnswerSDP, "m=audio 31000 RTP/AVP 8\r\n")
	require.Contains(t, prepared.AnswerSDP, "a=sendonly\r\n")
	require.Contains(t, prepared.AnswerSDP, "y=0271963231\r\n")
	require.NotContains(t, prepared.AnswerSDP, "a=setup:")
	require.Equal(t, "211.97.132.202", media.request.RemoteIP)
	require.Equal(t, 10008, media.request.RemotePort)
	require.True(t, media.request.IsUDP)
	stored, err := repo.FindBySession(ctx, session.SessionID)
	require.NoError(t, err)
	require.Equal(t, "211.97.132.202", stored.RemoteMediaIP)
	require.Equal(t, 10008, stored.RemoteMediaPort)
}

func TestBroadcastMediaRemoteIP(t *testing.T) {
	udp := sdp.BroadcastMedia{RemoteIP: "192.168.1.80", SenderMode: sdp.BroadcastSenderUDP}
	require.Equal(t, "211.97.132.202", broadcastMediaRemoteIP(udp, "211.97.132.202"), "私网 c= + 公网来源 → 用来源地址")
	require.Equal(t, "192.168.1.80", broadcastMediaRemoteIP(udp, "192.168.1.90"), "局域网直连保持 SDP 地址")
	require.Equal(t, "192.168.1.80", broadcastMediaRemoteIP(udp, ""), "没有来源地址时保持 SDP 地址")
	require.Equal(t, "203.0.113.9", broadcastMediaRemoteIP(sdp.BroadcastMedia{RemoteIP: "203.0.113.9", SenderMode: sdp.BroadcastSenderUDP}, "211.97.132.202"), "SDP 已是公网地址时不覆盖")
	require.Equal(t, "192.168.1.80", broadcastMediaRemoteIP(sdp.BroadcastMedia{RemoteIP: "192.168.1.80", SenderMode: sdp.BroadcastSenderTCPPassive}, "211.97.132.202"), "TCP 被动由设备连入，不改远端地址")
	require.Equal(t, "211.97.132.202", broadcastMediaRemoteIP(sdp.BroadcastMedia{RemoteIP: "192.168.1.80", SenderMode: sdp.BroadcastSenderTCPActive}, "211.97.132.202"), "TCP 主动也改用可达来源地址")
}
