package talk

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync/atomic"

	"uvplatform.com/uvp-gb28181/app/gb28181/manscdp"
	"uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/sdp"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm"
)

var broadcastSN atomic.Uint32

type BroadcastInvite struct {
	PeerID   string
	TargetID string
	CallID   string
	CSeq     uint
	SDP      string
	// PeerIP 是 INVITE 的实际来源地址（NAT 后的公网 IP），用于把设备 SDP 里
	// 的私网 c= 地址替换成可达地址。
	PeerIP string
}

type PreparedBroadcastInvite struct {
	SessionID string
	AnswerSDP string
}

type BroadcastSIPError struct {
	Status int
	Reason string
}

func (e *BroadcastSIPError) Error() string  { return e.Reason }
func (e *BroadcastSIPError) SIPStatus() int { return e.Status }

type broadcastMediaClient interface {
	TalkMediaClient
	StartBroadcastSendRtp(context.Context, zlm.BroadcastSendRtpRequest) (*zlm.StartBroadcastSendRtpResult, error)
}

func nextBroadcastSN() uint {
	return uint(broadcastSN.Add(1)%999999 + 1)
}

func (s *Service) onBroadcastPublished(ctx context.Context, session *models.GbTalkSession) error {
	if !s.activation.begin(session.SessionID) {
		return nil
	}
	defer s.activation.end(session.SessionID)
	mediaNode, ok := s.nodes.Get(session.NodeID)
	if !ok || mediaNode == nil || !mediaNode.IsActive() {
		return s.failActivation(ctx, session, nil, "", false, ErrTalkNodeUnavailable)
	}
	if !mediaNode.HasUsableSDPIP() {
		return s.failActivation(ctx, session, nil, "", false, fmt.Errorf("%w: 媒体节点未配置 SDP 地址", ErrTalkNodeUnavailable))
	}
	channel, device, err := s.activation.deps.Targets.LoadTalkTarget(ctx, session.ChannelID, session.DeviceID)
	if err != nil || channel == nil || device == nil || channel.Status != models.ChannelStatusOnline || device.Status != models.DeviceStatusOnline {
		if err == nil {
			err = ErrTalkTargetOffline
		}
		return s.failActivation(ctx, session, nil, "", false, err)
	}
	client := s.activation.deps.ClientFor(mediaNode)
	if client == nil {
		return s.failActivation(ctx, session, nil, "", false, ErrTalkActivationUnavailable)
	}
	info, err := client.GetMediaInfo(ctx, "rtsp", defaultTalkVHost, session.App, session.SourceStream)
	if err != nil || info == nil || !info.Online {
		if err == nil {
			err = ErrTalkSourceUnavailable
		}
		return s.failActivation(ctx, session, client, "", false, err)
	}
	if !hasReadyAudio(info.Tracks, talkAudioCodec(session)) {
		return s.failActivation(ctx, session, client, "", false, ErrTalkCodecUnsupported)
	}
	sn := nextBroadcastSN()
	phase := models.TalkSignalPhaseNotifying
	_, _ = s.repo.UpdateBroadcastFacts(ctx, session.SessionID, BroadcastFactsPatch{SN: &sn, SignalPhase: &phase})
	body, err := manscdp.BuildBroadcastNotify(manscdp.BroadcastNotify{SN: int(sn), SourceID: s.activation.deps.Platform.ServerID, TargetID: channel.ChannelID})
	if err != nil {
		return s.failActivation(ctx, session, client, "", false, err)
	}
	destination := net.JoinHostPort(device.IP, strconv.Itoa(device.Port))
	if _, err = s.activation.deps.BroadcastSender.SendMessageTracked(ctx, device.DeviceID, destination, device.Transport, body); err != nil {
		return s.failActivation(ctx, session, client, "", false, err)
	}
	changed, err := s.repo.Transition(ctx, session.SessionID, models.TalkSessionPublishing, models.TalkSessionInviting, TransitionPatch{})
	if err != nil {
		return s.failActivation(ctx, session, client, "", false, err)
	}
	if !changed {
		current, findErr := s.repo.FindBySession(ctx, session.SessionID)
		if findErr != nil || current == nil || current.State != models.TalkSessionInviting {
			return findErr
		}
		if current.SignalPhase == models.TalkSignalPhaseWaitingAck || current.SignalPhase == models.TalkSignalPhaseActive {
			return nil
		}
	}
	phase = models.TalkSignalPhaseWaitingInvite
	_, err = s.repo.UpdateBroadcastFacts(ctx, session.SessionID, BroadcastFactsPatch{SignalPhase: &phase})
	return err
}

func (s *Service) OnBroadcastMessage(ctx context.Context, senderDeviceCode string, body []byte) error {
	response, err := manscdp.ParseBroadcastResponse(body)
	if err != nil {
		return err
	}
	peer := strings.TrimSpace(senderDeviceCode)
	if peer == "" {
		peer = response.DeviceID
	}
	session, err := s.repo.FindByBroadcastSN(ctx, uint(response.SN), peer, response.TargetID)
	if err != nil || session == nil {
		return err
	}
	status := "failed"
	if response.Success() {
		status = "success"
	}
	_, err = s.repo.UpdateBroadcastFacts(ctx, session.SessionID, BroadcastFactsPatch{ReplyStatus: &status})
	return err
}

func (s *Service) PrepareBroadcastInvite(ctx context.Context, invite BroadcastInvite) (PreparedBroadcastInvite, error) {
	if s == nil || s.activation == nil || s.activation.deps.ClientFor == nil {
		return PreparedBroadcastInvite{}, ErrTalkActivationUnavailable
	}
	candidates, err := s.repo.FindPendingBroadcast(ctx, strings.TrimSpace(invite.PeerID), strings.TrimSpace(invite.TargetID))
	if err != nil {
		return PreparedBroadcastInvite{}, err
	}
	if len(candidates) == 0 && strings.TrimSpace(invite.TargetID) != "" {
		candidates, err = s.repo.FindPendingBroadcast(ctx, "", strings.TrimSpace(invite.TargetID))
		if err != nil {
			return PreparedBroadcastInvite{}, err
		}
	}
	if len(candidates) == 0 && strings.TrimSpace(invite.PeerID) != "" {
		candidates, err = s.repo.FindPendingBroadcast(ctx, "", strings.TrimSpace(invite.PeerID))
		if err != nil {
			return PreparedBroadcastInvite{}, err
		}
	}
	// 部分设备的 Subject 只含平台 ID，From 为设备 ID，没有回显通道 ID。
	// 保留上面的通道格式兼容查询，再按设备匹配；多个候选仍由下方拒绝。
	if len(candidates) == 0 && strings.TrimSpace(invite.PeerID) != "" {
		candidates, err = s.repo.FindPendingBroadcast(ctx, strings.TrimSpace(invite.PeerID), "")
		if err != nil {
			return PreparedBroadcastInvite{}, err
		}
	}
	if len(candidates) == 0 {
		return PreparedBroadcastInvite{}, &BroadcastSIPError{Status: 403, Reason: "没有匹配的 Broadcast 会话"}
	}
	if len(candidates) != 1 {
		return PreparedBroadcastInvite{}, &BroadcastSIPError{Status: 486, Reason: "存在多个 Broadcast 候选会话"}
	}
	session := &candidates[0]
	media, err := sdp.ParseBroadcastOffer(invite.SDP)
	if err != nil {
		return PreparedBroadcastInvite{}, &BroadcastSIPError{Status: 488, Reason: err.Error()}
	}
	// 设备在 SDP c= 里通常填自己的局域网地址（如 192.168.1.80）；跨 NAT 时平台
	// 直接往私网地址发 RTP 必然不可达。UDP / TCP 主动发流的目的地址改用 INVITE
	// 的实际来源公网 IP，端口仍用 SDP 里声明的媒体端口。
	remoteIP := broadcastMediaRemoteIP(media, invite.PeerIP)
	// 平台只能发会话配置的那一种编码（ZLM 按 PT 打包、不转码），所以设备
	// offer 里必须真的包含它；否则回 488 并在 reason 里写清楚差在哪，
	// 现场照着改设备编码即可，不用再猜「为什么没声音」。
	codec := talkAudioCodec(session)
	if !media.Supports(codec) {
		return PreparedBroadcastInvite{}, &BroadcastSIPError{
			Status: 488,
			Reason: fmt.Sprintf("设备 offer 不含会话编码 %s（设备提供：%s）", codec.Label(), describeCodecs(media.Codecs)),
		}
	}
	// 广播的 SSRC 以设备 INVITE 的 y= 为准：设备用它标识这路广播流，应答 SDP 的 y=
	// 和 ZLM 发出的 RTP 头 SSRC 必须与之一致（WVP 等平台同样回显设备 offer 的 y=）。
	// 设备没带 y= 或值不合法时才回退到会话创建时的随机值。
	ssrc := broadcastNegotiatedSSRC(session.SSRC, media.SSRC)
	claimed, err := s.repo.ClaimBroadcastDialog(ctx, session.SessionID, invite.CallID, invite.CSeq)
	if err != nil {
		return PreparedBroadcastInvite{}, err
	}
	if !claimed {
		current, findErr := s.repo.FindBySession(ctx, session.SessionID)
		if findErr != nil {
			return PreparedBroadcastInvite{}, findErr
		}
		if current == nil || current.CallID != strings.TrimSpace(invite.CallID) || current.LocalPort <= 0 {
			return PreparedBroadcastInvite{}, &BroadcastSIPError{Status: 486, Reason: "Broadcast dialog 已被其他 INVITE 认领"}
		}
		answer, answerErr := sdp.BuildBroadcastAnswer(sdp.BroadcastAnswerParams{ServerID: s.activation.deps.Platform.ServerID, LocalIP: s.broadcastLocalIP(current.NodeID), LocalPort: current.LocalPort, SSRC: current.SSRC, SenderMode: sdp.BroadcastSenderMode(current.SenderMode), Codec: talkAudioCodec(current)})
		return PreparedBroadcastInvite{SessionID: current.SessionID, AnswerSDP: answer}, answerErr
	}
	mediaNode, ok := s.nodes.Get(session.NodeID)
	if !ok || mediaNode == nil || !mediaNode.IsActive() {
		return PreparedBroadcastInvite{}, ErrTalkNodeUnavailable
	}
	client := s.activation.deps.ClientFor(mediaNode)
	broadcastClient, ok := client.(broadcastMediaClient)
	if !ok || broadcastClient == nil {
		return PreparedBroadcastInvite{}, s.failActivation(ctx, session, client, "", false, ErrTalkActivationUnavailable)
	}
	info, err := client.GetMediaInfo(ctx, "rtsp", defaultTalkVHost, session.App, session.SourceStream)
	if err != nil || info == nil || !info.Online || !hasReadyAudio(info.Tracks, codec) {
		return PreparedBroadcastInvite{}, s.failActivation(ctx, session, client, "", false, ErrTalkSourceUnavailable)
	}
	pt := codec.PayloadType()
	localPort := 0
	if media.SenderMode == sdp.BroadcastSenderTCPPassive {
		result, startErr := client.StartSendRtpPassive(ctx, zlm.TalkSendRtpRequest{VHost: defaultTalkVHost, App: session.App, SourceStream: session.SourceStream, RecvStreamID: session.RecvStream, SSRC: ssrc, CloseDelayMS: defaultTalkCloseDelay, PayloadType: &pt})
		if startErr != nil {
			return PreparedBroadcastInvite{}, s.failActivation(ctx, session, client, "", false, startErr)
		}
		localPort = result.LocalPort
	} else {
		result, startErr := broadcastClient.StartBroadcastSendRtp(ctx, zlm.BroadcastSendRtpRequest{VHost: defaultTalkVHost, App: session.App, SourceStream: session.SourceStream, SSRC: ssrc, RemoteIP: remoteIP, RemotePort: media.RemotePort, IsUDP: media.SenderMode == sdp.BroadcastSenderUDP, PayloadType: &pt})
		if startErr != nil {
			return PreparedBroadcastInvite{}, s.failActivation(ctx, session, client, "", false, startErr)
		}
		localPort = result.LocalPort
	}
	if session.State == models.TalkSessionPublishing {
		// ⛔ 这里的 session.State 是本轮开头 FindPendingBroadcast 的**旧快照**，中间隔着
		// ParseBroadcastOffer / ClaimBroadcastDialog / GetMediaInfo / StartSendRtpPassive
		// 两次 ZLM HTTP 调用（实测 100ms+）。而 onBroadcastPublished（on_stream_changed
		// 触发）同样会做 publishing→inviting —— CAS 的 from 用旧值必然落空。
		// 落空**不等于失败**：状态已经前进到 inviting 正是我们要的结果，继续应答即可。
		changed, transitionErr := s.repo.Transition(ctx, session.SessionID, models.TalkSessionPublishing, models.TalkSessionInviting, TransitionPatch{})
		if transitionErr != nil {
			_ = client.StopSendRtp(ctx, defaultTalkVHost, session.App, session.SourceStream, ssrc)
			return PreparedBroadcastInvite{}, transitionErr
		}
		if !changed {
			latest, findErr := s.repo.FindBySession(ctx, session.SessionID)
			if findErr != nil {
				_ = client.StopSendRtp(ctx, defaultTalkVHost, session.App, session.SourceStream, ssrc)
				return PreparedBroadcastInvite{}, findErr
			}
			if latest == nil {
				_ = client.StopSendRtp(ctx, defaultTalkVHost, session.App, session.SourceStream, ssrc)
				return PreparedBroadcastInvite{}, ErrTalkSessionNotFound
			}
			if latest.State.IsTerminal() || latest.State == models.TalkSessionStopping {
				_ = client.StopSendRtp(ctx, defaultTalkVHost, session.App, session.SourceStream, ssrc)
				return PreparedBroadcastInvite{}, &BroadcastSIPError{Status: 480, Reason: "Broadcast 会话已结束"}
			}
			session = latest
		}
	}
	phase := models.TalkSignalPhaseWaitingAck
	transport := strings.ToLower(media.Transport)
	senderMode := string(media.SenderMode)
	changed, err := s.repo.UpdateBroadcastFacts(ctx, session.SessionID, BroadcastFactsPatch{SignalPhase: &phase, RemoteMediaIP: &remoteIP, RemotePort: &media.RemotePort, Transport: &transport, SenderMode: &senderMode, LocalPort: &localPort, SSRC: &ssrc})
	if err != nil {
		_ = client.StopSendRtp(ctx, defaultTalkVHost, session.App, session.SourceStream, ssrc)
		return PreparedBroadcastInvite{}, err
	}
	if !changed {
		// 媒体事实没落库 = 会话已离开可协商状态（被清理 / 租约回收）。
		// ⛔ 绝不能 `return PreparedBroadcastInvite{}, err`（此时 err 为 nil）：那会让 SIP 层
		// 回一个**没有 SDP 正文的 200 OK**，设备解析不出平台收流地址，只能 ACK 后立刻 BYE
		// （模拟器日志："语音广播编码不可接受(payloadTypes=null) → BYE"）。明确失败更好。
		_ = client.StopSendRtp(ctx, defaultTalkVHost, session.App, session.SourceStream, ssrc)
		return PreparedBroadcastInvite{}, &BroadcastSIPError{Status: 480, Reason: "Broadcast 会话状态已变化"}
	}
	answer, err := sdp.BuildBroadcastAnswer(sdp.BroadcastAnswerParams{ServerID: s.activation.deps.Platform.ServerID, LocalIP: mediaNode.EffectiveSDPIP(), LocalPort: localPort, SSRC: ssrc, SenderMode: media.SenderMode, Codec: codec})
	if err != nil {
		_ = client.StopSendRtp(ctx, defaultTalkVHost, session.App, session.SourceStream, ssrc)
		return PreparedBroadcastInvite{}, err
	}
	return PreparedBroadcastInvite{SessionID: session.SessionID, AnswerSDP: answer}, nil
}

// broadcastNegotiatedSSRC 选取广播会话真正使用的 SSRC（10 位以内十进制、非零、
// 落在 uint32 内）。设备 offer 的 y= 合法时必须原样回显，保证应答与 RTP 一致。
func broadcastNegotiatedSSRC(sessionSSRC, offerSSRC string) string {
	offerSSRC = strings.TrimSpace(offerSSRC)
	if isValidBroadcastSSRC(offerSSRC) {
		return offerSSRC
	}
	return strings.TrimSpace(sessionSSRC)
}

func isValidBroadcastSSRC(value string) bool {
	if len(value) == 0 || len(value) > 10 {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	parsed, err := strconv.ParseUint(value, 10, 32)
	return err == nil && parsed > 0
}

// broadcastMediaRemoteIP 决定平台往哪里发广播媒体。设备 SDP 的 c= 常常是它
// 自己的私网地址，而设备在公网/NAT 后面时只有 INVITE 来源地址可达；仅当
// SDP 地址是私网/不可路由且来源地址是公网单播时替换，避免误伤局域网直连。
func broadcastMediaRemoteIP(media sdp.BroadcastMedia, peerIP string) string {
	remote := strings.TrimSpace(media.RemoteIP)
	if media.SenderMode != sdp.BroadcastSenderUDP && media.SenderMode != sdp.BroadcastSenderTCPActive {
		return remote
	}
	peer := strings.TrimSpace(peerIP)
	if remote == "" || peer == "" {
		return remote
	}
	remoteAddr := net.ParseIP(remote)
	peerAddr := net.ParseIP(peer)
	if remoteAddr == nil || peerAddr == nil || peerAddr.To4() == nil {
		return remote
	}
	if !isRoutablePublicIP(peerAddr) {
		return remote
	}
	if !isRoutablePublicIP(remoteAddr) {
		return peerAddr.String()
	}
	return remote
}

func isRoutablePublicIP(ip net.IP) bool {
	if ip == nil || ip.To4() == nil {
		return false
	}
	return !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsUnspecified() && !ip.IsLinkLocalUnicast() && !ip.IsMulticast()
}

func (s *Service) broadcastLocalIP(nodeID int64) string {
	if s != nil && s.nodes != nil {
		if mediaNode, ok := s.nodes.Get(nodeID); ok && mediaNode != nil {
			return mediaNode.EffectiveSDPIP()
		}
	}
	return ""
}

func (s *Service) OnBroadcastAck(ctx context.Context, callID string) error {
	session, err := s.repo.FindByCallID(ctx, callID)
	if err != nil || session == nil || session.Mode != models.TalkSessionModeBroadcast || session.State.IsTerminal() {
		return err
	}
	if session.State == models.TalkSessionActive {
		return nil
	}
	now := s.now().UTC()
	expiresAt := now.Add(defaultTalkLease)
	changed, err := s.repo.Transition(ctx, session.SessionID, models.TalkSessionInviting, models.TalkSessionActive, TransitionPatch{StartedAt: &now, ExpiresAt: &expiresAt})
	if err != nil {
		return err
	}
	if !changed {
		return errors.New("broadcast ACK 状态已变化")
	}
	phase := models.TalkSignalPhaseActive
	_, err = s.repo.UpdateBroadcastFacts(ctx, session.SessionID, BroadcastFactsPatch{SignalPhase: &phase})
	return err
}

func (s *Service) OnBroadcastBye(ctx context.Context, callID string) error {
	session, err := s.repo.FindByCallID(ctx, callID)
	if err != nil || session == nil || session.Mode != models.TalkSessionModeBroadcast || session.State.IsTerminal() {
		return err
	}
	return s.Cleanup(ctx, session.SessionID, models.TalkSessionEnded, "device sent Broadcast BYE")
}
