package service

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	gbsetup "uvplatform.com/uvp-gb28181/app/gb28181/setup"
)

const quickAccessResponseLimit = 64 << 10

// QuickAccessError deliberately contains only local messages, never remote bodies or URLs.
type QuickAccessError struct {
	Status  int
	Message string
}

func quickAccessFailure(status int, message string) *QuickAccessError {
	return &QuickAccessError{Status: status, Message: message}
}

// ResolveQuickAccess consumes the existing upstream provision token, without saving or registering a cascade.
func ResolveQuickAccess(ctx context.Context, link string) (*gbsetup.QRPayload, *QuickAccessError) {
	endpoint, token, failure := parseQuickAccessLink(link)
	if failure != nil {
		return nil, failure
	}
	body, _ := json.Marshal(map[string]string{"token": token})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, quickAccessFailure(http.StatusBadRequest, "接入链接格式不正确")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           quickAccessDialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		DisableKeepAlives:     true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		Timeout:   10 * time.Second,
		// A 307/308 redirect would forward the one-time bearer token to a different endpoint.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	remote, err := client.Do(request)
	if err != nil {
		var certificateError *tls.CertificateVerificationError
		var networkError net.Error
		switch {
		case errors.As(err, &certificateError):
			return nil, quickAccessFailure(http.StatusBadGateway, "上级平台证书不受信任，请配置可信证书或重新复制可达的接入链接")
		case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &networkError) && networkError.Timeout()):
			return nil, quickAccessFailure(http.StatusGatewayTimeout, "连接上级平台超时，请检查地址与网络")
		default:
			return nil, quickAccessFailure(http.StatusBadGateway, "无法连接上级平台，请检查接入地址与网络")
		}
	}
	defer remote.Body.Close()
	switch remote.StatusCode {
	case http.StatusGone:
		return nil, quickAccessFailure(http.StatusGone, "接入码已失效，请在上级平台重新复制接入链接")
	case http.StatusTooManyRequests:
		return nil, quickAccessFailure(http.StatusTooManyRequests, "识别过于频繁，请稍后再试")
	case http.StatusOK:
	default:
		return nil, quickAccessFailure(http.StatusBadGateway, "上级平台接入信息兑换失败，请检查链接或稍后重试")
	}
	encoded, err := io.ReadAll(io.LimitReader(remote.Body, quickAccessResponseLimit+1))
	if err != nil {
		return nil, quickAccessFailure(http.StatusBadGateway, "读取上级平台响应失败，请重新复制接入链接后重试")
	}
	if len(encoded) > quickAccessResponseLimit {
		return nil, quickAccessFailure(http.StatusBadGateway, "上级平台响应过大，无法识别接入信息")
	}
	var envelope struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(encoded, &envelope) != nil || envelope.Code == nil {
		return nil, quickAccessFailure(http.StatusBadGateway, "上级平台响应不兼容，请使用本产品的接入链接")
	}
	if *envelope.Code != 0 {
		return nil, quickAccessFailure(http.StatusBadGateway, "上级平台接入信息兑换失败，请重新复制接入链接")
	}
	var payload *gbsetup.QRPayload
	var fields map[string]json.RawMessage
	complete := json.Unmarshal(envelope.Data, &payload) == nil && json.Unmarshal(envelope.Data, &fields) == nil
	for _, name := range []string{"serverId", "domain", "ip", "port", "transport", "password"} {
		raw, exists := fields[name]
		if !exists || string(raw) == "null" {
			complete = false
		}
	}
	if !complete || payload == nil || !quickAccessDigits(payload.ServerID, 20) || !quickAccessDigits(payload.Domain, 10) ||
		!quickAccessAllowedIP(net.ParseIP(payload.IP)) || payload.Port < 1 || payload.Port > 65535 ||
		(!strings.EqualFold(payload.Transport, "udp") && !strings.EqualFold(payload.Transport, "tcp")) {
		return nil, quickAccessFailure(http.StatusBadGateway, "上级平台接入参数不完整或不合法，请检查上级 SIP 配置")
	}
	payload.Transport = strings.ToUpper(payload.Transport)
	return payload, nil
}

func parseQuickAccessLink(link string) (string, string, *QuickAccessError) {
	invalid := quickAccessFailure(http.StatusBadRequest, "请粘贴上级平台生成的完整接入链接（包含有效接入码）")
	text := strings.Trim(link, " \t\r\n\"'`<>“”‘’\u200b\ufeff")
	if len(text) > 4096 {
		return "", "", invalid
	}
	parsed, err := url.Parse(text)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || strings.HasSuffix(parsed.Host, ":") || parsed.User != nil ||
		parsed.Path != "/gb28181/qr" || parsed.RawPath != "" || strings.Contains(parsed.Hostname(), "%") {
		return "", "", invalid
	}
	if port := parsed.Port(); port != "" {
		numeric, err := strconv.Atoi(port)
		if err != nil || numeric < 1 || numeric > 65535 {
			return "", "", invalid
		}
	}
	fragment, err := url.ParseQuery(parsed.Fragment)
	if err != nil || len(fragment) != 1 || len(fragment["t"]) != 1 {
		return "", "", invalid
	}
	token := fragment.Get("t")
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if len(token) != 22 || err != nil || len(decoded) != 16 {
		return "", "", invalid
	}
	if ip := net.ParseIP(parsed.Hostname()); ip != nil && !quickAccessAllowedIP(ip) {
		return "", "", quickAccessFailure(http.StatusBadRequest, "接入地址不可用，请使用上级平台的局域网或公网地址")
	}
	endpoint := &url.URL{Scheme: parsed.Scheme, Host: parsed.Host, Path: "/api/gb28181/sip/qr/exchange"}
	return endpoint.String(), token, nil
}

func quickAccessDigits(value string, length int) bool {
	if len(value) != length {
		return false
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func quickAccessAllowedIP(ip net.IP) bool {
	return ip != nil && (ip.IsGlobalUnicast() || ip.IsLoopback()) &&
		!ip.IsLinkLocalUnicast() && !ip.Equal(net.ParseIP("100.100.100.200")) &&
		!ip.Equal(net.ParseIP("fd00:ec2::254"))
}

// Resolve and validate at the actual dial, then dial an IP directly to avoid DNS rebinding.
// Private networks and loopback are intentional: cascades can be in a LAN or on one host.
func quickAccessDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	hostname, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addresses, err := net.DefaultResolver.LookupIPAddr(ctx, hostname)
	if err != nil {
		return nil, err
	}
	if len(addresses) == 0 {
		return nil, errors.New("no upstream address")
	}
	for _, address := range addresses {
		if address.Zone != "" || !quickAccessAllowedIP(address.IP) {
			return nil, errors.New("upstream address not allowed")
		}
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	for _, address := range addresses {
		var connection net.Conn
		connection, err = dialer.DialContext(ctx, network, net.JoinHostPort(address.IP.String(), port))
		if err == nil {
			return connection, nil
		}
	}
	return nil, err
}
