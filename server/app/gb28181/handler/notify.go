package handler

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emiago/sipgo/sip"

	"uvplatform.com/uvp-gb28181/app/gb28181/manscdp"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/subscribe"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/utils/logging"

	"go.uber.org/zap"
)

type SubscriptionNotifier interface {
	OnNotify(context.Context, subscribe.Notification) error
}

type NotifyHandler struct {
	register             *RegisterHandler
	mu                   sync.RWMutex
	notifier             SubscriptionNotifier
	zeroPositionWarnings map[string]time.Time
}

func NewNotifyHandler(notifier SubscriptionNotifier) *NotifyHandler {
	return &NotifyHandler{notifier: notifier}
}

// SetNotifier installs the subscription service before the SIP server starts.
func (h *NotifyHandler) SetNotifier(notifier SubscriptionNotifier) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.notifier = notifier
	h.mu.Unlock()
}

func headerValue(req *sip.Request, name string) string {
	if headers := req.GetHeaders(name); len(headers) > 0 {
		return headers[0].Value()
	}
	return ""
}

func parseSubscriptionState(value string) (state string, expires int) {
	parts := strings.Split(value, ";")
	state = strings.TrimSpace(parts[0])
	for _, part := range parts[1:] {
		key, val, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.EqualFold(key, "expires") {
			expires, _ = strconv.Atoi(val)
		}
	}
	return state, expires
}

// 只有已验证订阅和设备归属的位置通知才会触发该限频。表满时优先保留告警。
func (h *NotifyHandler) warnZeroPosition(deviceID string, now time.Time) bool {
	const maxDevices = 4096
	h.mu.Lock()
	defer h.mu.Unlock()
	if now.Before(h.zeroPositionWarnings[deviceID]) {
		return false
	}
	if h.zeroPositionWarnings == nil {
		h.zeroPositionWarnings = make(map[string]time.Time)
	}
	if len(h.zeroPositionWarnings) >= maxDevices {
		for id, until := range h.zeroPositionWarnings {
			if !now.Before(until) {
				delete(h.zeroPositionWarnings, id)
			}
		}
	}
	if len(h.zeroPositionWarnings) < maxDevices {
		h.zeroPositionWarnings[deviceID] = now.Add(10 * time.Minute)
	}
	return true
}

// Handle acknowledges malformed NOTIFY requests to prevent device retransmit storms.
func (h *NotifyHandler) Handle(req *sip.Request, tx sip.ServerTransaction) {
	ctx := context.Background()
	callID, cseq := sipPairKey(req)
	logger := app.Log(ctx).Named("gb28181.notify")
	status, reason := 200, "OK"
	responseSent := false
	defer func() {
		if !responseSent {
			_ = tx.Respond(sip.NewResponseFromRequest(req, status, reason, nil))
		}
	}()
	if h == nil {
		return
	}
	h.mu.RLock()
	notifier := h.notifier
	h.mu.RUnlock()
	head, err := manscdp.ParseHead(req.Body())
	if err != nil {
		// INFO：与 `gb28181.message.parse_failed` 同一判据 —— 对方发来的报文格式不合法，
		// 我们丢弃它，无可执行动作。注意**下面那支 `subscription_unsupported` 不降级**：
		// 那是"设备要了一个平台不支持的能力"，属能力缺口，是要人看的。
		logger.Info("GB28181 NOTIFY 解析失败",
			zap.String("event", "gb28181.notify.parse_failed"),
			zap.String("call_id", callID), zap.String("cseq", cseq), logging.Error(err))
		return
	}
	if notifier == nil {
		if head.CmdType == manscdp.CmdCatalog {
			status, reason = 503, "Notifier unavailable"
		}
		return
	}
	event := strings.ToLower(strings.TrimSpace(strings.Split(headerValue(req, "Event"), ";")[0]))
	state, expires := parseSubscriptionState(headerValue(req, "Subscription-State"))
	n := subscribe.Notification{
		DeviceCode: head.DeviceID, CallID: callID, CSeq: cseq, Body: req.Body(),
		SubscriptionState: state, Expires: expires, Source: req.Source(),
	}
	// 部分设备在续订后通过 NOTIFY 发送 Response 确认，不能把确认当作业务数据。
	if head.CmdType == manscdp.CmdCatalog || head.XMLName.Local != "Notify" {
		n.Sender, n.Source, n.Transport = ptzDeviceCode(req, ""), req.MessageData.Source(), strings.ToUpper(req.MessageData.Transport())
		switch {
		case strings.TrimSpace(callID) == "" || len(req.GetHeaders("Event")) > 1:
			err = subscribe.ErrCatalogPayload
		case head.XMLName.Local != "Notify":
			n.Kind, err = manscdp.ResolveSubscriptionKind(event, n.Body)
			if err != nil || !manscdp.IsSubscriptionConfirmation(n.Body) {
				err = subscribe.ErrCatalogPayload
			} else {
				n.Confirmation = true
				err = notifier.OnNotify(ctx, n)
			}
		case req.GetHeader("Event") == nil:
			n.Kind = gbmodels.SubscriptionKindCatalog
			err = h.pushCatalogStatus(ctx, notifier, req, tx, n)
		case event == "catalog" || event == "presence":
			n.Kind = gbmodels.SubscriptionKindCatalog
			err = notifier.OnNotify(ctx, n)
		default:
			err = subscribe.ErrCatalogPayload
		}
		if err == nil {
			return
		}
		code := "storage_unavailable"
		status, reason = 503, "Subscription unavailable"
		switch {
		case errors.Is(err, subscribe.ErrCatalogSource):
			status, reason, code = 403, "Forbidden", "registration_mismatch"
		case errors.Is(err, subscribe.ErrCatalogDialog):
			status, reason, code = 481, "Dialog Does Not Exist", "subscription_mismatch"
		case errors.Is(err, subscribe.ErrCatalogPayload):
			// 保留目录的严格拒绝语义，其他畸形报文仍应答 200 避免设备反复重传。
			if head.CmdType == manscdp.CmdCatalog {
				status, reason, code = 400, "Invalid Catalog NOTIFY", "invalid_catalog_notify"
			} else {
				status, reason, code = 200, "OK", "invalid_subscription_response"
			}
		}
		logger = logger.With(zap.String("reason_code", code), zap.Int("sip_status", status),
			zap.String("device_id", head.DeviceID), zap.String("call_id", callID), zap.String("cseq", cseq), zap.String("error_class", logging.ErrorClass(err)))
		if head.CmdType == manscdp.CmdCatalog {
			logger.Warn("GB28181 目录通知未接收", zap.String("event", "gb28181.notify.catalog_rejected"))
		} else {
			logger.Warn("GB28181 订阅应答未接收", zap.String("event", "gb28181.notify.response_rejected"))
		}
		return
	}
	if head.CmdType == manscdp.CmdPTZPrecisePosition || head.CmdType == manscdp.CmdPTZPosition ||
		strings.Contains(event, "ptzprecise") || strings.Contains(event, "ptzposition") {
		_ = tx.Respond(sip.NewResponseFromRequest(req, 200, "OK", nil))
		responseSent = true
		n.Kind = gbmodels.SubscriptionKindPTZPrecisePosition
		if err := notifier.OnNotify(ctx, n); err != nil {
			logger.Warn("GB28181 PTZ 精准订阅通知处理失败",
				zap.String("event", "gb28181.notify.ptz_failed"),
				zap.String("device_id", head.DeviceID), zap.String("call_id", callID), zap.String("cseq", cseq),
				logging.Error(err))
		}
		return
	}
	kind, err := manscdp.ResolveSubscriptionKind(headerValue(req, "Event"), req.Body())
	if err != nil {
		logger.Warn("GB28181 NOTIFY 订阅类型不支持",
			zap.String("event", "gb28181.notify.subscription_unsupported"),
			zap.String("device_id", head.DeviceID), zap.String("call_id", callID), zap.String("cseq", cseq),
			logging.Error(err))
		return
	}
	n.Kind = kind
	if err := notifier.OnNotify(ctx, n); err != nil {
		if errors.Is(err, subscribe.ErrZeroPosition) && !h.warnZeroPosition(head.DeviceID, time.Now()) {
			return
		}
		logger.Warn("GB28181 NOTIFY 业务处理失败",
			zap.String("event", "gb28181.notify.process_failed"),
			zap.String("device_id", head.DeviceID), zap.String("call_id", callID), zap.String("cseq", cseq),
			logging.Error(err))
		if kind == gbmodels.SubscriptionKindAlarm && errors.Is(err, subscribe.ErrAlarmNotAccepted) {
			status, reason = 503, "Alarm storage unavailable"
		}
	}
}
