package handler

import (
	"context"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/emiago/sipgo/sip"
	"uvplatform.com/uvp-gb28181/app/gb28181/subscribe"
)

// 只有通过 REGISTER 的原连接可以发送无订阅对话的状态。不能用 Via、IP 或
// 同地址重连后的新连接代替。弱引用不延长底层连接的生命周期。
type catalogStreams struct {
	mu        sync.Mutex
	byDevice  map[string]*catalogStream
	nextSweep time.Time
}
type catalogStream struct {
	conn    weak.Pointer[sip.TCPConnection]
	expires time.Time
	mu      sync.Mutex
	recent  []catalogSequence
}
type catalogSequence struct {
	call string
	seq  uint32
}

func requestStream(tx sip.ServerTransaction) *sip.TCPConnection {
	if p, ok := tx.(interface{ Connection() sip.Connection }); ok {
		conn, _ := p.Connection().(*sip.TCPConnection)
		return conn
	}
	return nil
}
func (s *catalogStreams) bind(id string, conn *sip.TCPConnection, now time.Time, expires int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !now.Before(s.nextSweep) {
		for key, b := range s.byDevice {
			if !now.Before(b.expires) || b.conn.Value() == nil {
				delete(s.byDevice, key)
			}
		}
		s.nextSweep = now.Add(time.Minute)
	}
	if conn == nil || expires <= 0 {
		delete(s.byDevice, id)
		return
	}
	if s.byDevice == nil {
		s.byDevice = make(map[string]*catalogStream)
	}
	b := s.byDevice[id]
	if b == nil || b.conn.Value() != conn || !now.Before(b.expires) {
		b = &catalogStream{conn: weak.Make(conn)}
		s.byDevice[id] = b
	}
	b.expires = now.Add(time.Duration(expires) * time.Second)
}

// SetRegisterHandler 在开始收包前注入同一个 SIP 实例的注册记录。
func (h *NotifyHandler) SetRegisterHandler(reg *RegisterHandler) { h.register = reg }

func (h *NotifyHandler) pushCatalogStatus(ctx context.Context, notifier SubscriptionNotifier, req *sip.Request, tx sip.ServerTransaction, n subscribe.Notification) error {
	reg := h.register
	conn := requestStream(tx)
	if reg == nil || conn == nil || (n.Transport != "TCP" && n.Transport != "TLS") ||
		n.Source == "" || n.Sender != n.DeviceCode || req.To() == nil || req.To().Address.User != reg.cfg.SIP.ServerID || req.Recipient.User != reg.cfg.SIP.ServerID {
		return subscribe.ErrCatalogSource
	}
	if strings.TrimSpace(n.CallID) == "" || len(n.CallID) > 255 || req.CSeq() == nil || req.CSeq().MethodName != sip.NOTIFY ||
		req.CSeq().SeqNo == 0 || req.GetHeader("Subscription-State") != nil || req.To().Params.Has("tag") {
		return subscribe.ErrCatalogPayload
	}
	streams := &reg.streams
	streams.mu.Lock()
	b := streams.byDevice[n.DeviceCode]
	streams.mu.Unlock()
	if b == nil || b.conn.Value() != conn {
		return subscribe.ErrCatalogSource
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	streams.mu.Lock()
	valid := streams.byDevice[n.DeviceCode] == b && reg.now().Before(b.expires)
	streams.mu.Unlock()
	if !valid {
		return subscribe.ErrCatalogSource
	}
	// 设备可能为每次主动上报更换 Call-ID。仅在同一 Call-ID 内比较序号；
	// 有界保存近期对话，让迟到的重传不会把刚写入的 OFF 改回 ON。
	seq := req.CSeq().SeqNo
	for _, prev := range b.recent {
		if prev.call == n.CallID && seq <= prev.seq {
			return nil
		}
	}
	sink, ok := notifier.(interface {
		OnRegisteredCatalogStatus(context.Context, subscribe.Notification) error
	})
	if !ok {
		return subscribe.ErrCatalogSource
	}
	if err := sink.OnRegisteredCatalogStatus(ctx, n); err != nil {
		return err
	}
	if len(b.recent) == 64 {
		copy(b.recent, b.recent[1:])
		b.recent = b.recent[:63]
	}
	b.recent = append(b.recent, catalogSequence{n.CallID, seq})
	return nil
}
