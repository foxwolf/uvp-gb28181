package handler

import "context"

type BroadcastInviteRequest struct {
	PeerID   string
	TargetID string
	CallID   string
	CSeq     uint
	SDP      string
	// PeerIP 是设备 INVITE 的实际来源 IP（NAT 后的公网地址）。设备在 SDP
	// c= 里往往填自己的私网地址，跨 NAT 时 UDP/TCP 主动发流要回到这个地址。
	PeerIP string
}

type BroadcastInviteResponse struct {
	SessionID string
	AnswerSDP string
}

type BroadcastInviteProcessor interface {
	PrepareBroadcastInvite(context.Context, BroadcastInviteRequest) (BroadcastInviteResponse, error)
	OnBroadcastAck(context.Context, string) error
	OnBroadcastBye(context.Context, string) error
}
