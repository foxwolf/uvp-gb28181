package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const quickToken = "abcdefghijklmnopqrstuv"
const quickPayload = `{"serverId":"34020000002000000001","domain":"3402000000","ip":"192.168.1.10","port":5060,"transport":"udp","password":"private-password"}`

func TestQuickAccessResolveExchangesOnlyWithFixedEndpointAndTokenBody(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/api/gb28181/sip/qr/exchange", r.URL.String())
		require.Empty(t, r.Header.Get("Authorization"))
		var body map[string]string
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		require.Equal(t, map[string]string{"token": quickToken}, body)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"code":0,"data":`+quickPayload+`}`)
	}))
	defer upstream.Close()
	// An environment proxy must never receive this bearer token.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	value, failure := ResolveQuickAccess(context.Background(), " “"+upstream.URL+"/gb28181/qr?from=pc#t="+quickToken+"”\n")
	require.Nil(t, failure)
	require.Equal(t, "34020000002000000001", value.ServerID)
	require.Equal(t, "private-password", value.Password)
	require.Equal(t, "UDP", value.Transport)
	require.Equal(t, int32(1), calls.Load())
}

func TestQuickAccessRejectsInvalidLinksBeforeCallingUpstream(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer upstream.Close()
	for _, link := range []string{
		"", quickToken, upstream.URL, upstream.URL + "/gb28181/qr?t=" + quickToken,
		upstream.URL + "/arbitrary#t=" + quickToken, upstream.URL + "/gb28181/qr#t=short",
		"http://example.com:/gb28181/qr#t=" + quickToken,
		upstream.URL + "/gb28181/qr#t=" + quickToken + "&t=" + quickToken,
		"ftp://example.com/gb28181/qr#t=" + quickToken,
		"http://user:secret@example.com/gb28181/qr#t=" + quickToken,
		"http://example.com:0/gb28181/qr#t=" + quickToken,
		"http://example.com:65536/gb28181/qr#t=" + quickToken,
		"http://0.0.0.0/gb28181/qr#t=" + quickToken,
		"http://169.254.169.254/gb28181/qr#t=" + quickToken,
		"http://100.100.100.200/gb28181/qr#t=" + quickToken,
		"http://[fe80::1]/gb28181/qr#t=" + quickToken,
		"http://[::ffff:169.254.169.254]/gb28181/qr#t=" + quickToken,
	} {
		t.Run(link, func(t *testing.T) {
			value, failure := ResolveQuickAccess(context.Background(), link)
			require.Nil(t, value)
			require.NotNil(t, failure)
			require.Equal(t, http.StatusBadRequest, failure.Status)
			require.NotContains(t, failure.Message, quickToken)
			require.NotContains(t, failure.Message, "secret")
		})
	}
	require.Zero(t, calls.Load())
}

func TestQuickAccessDoesNotFollowRedirect(t *testing.T) {
	var leaked atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Add(1) }))
	defer destination.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	value, failure := ResolveQuickAccess(context.Background(), redirect.URL+"/gb28181/qr#t="+quickToken)
	require.Nil(t, value)
	require.NotNil(t, failure)
	require.Equal(t, http.StatusBadGateway, failure.Status)
	require.Zero(t, leaked.Load())
}

func TestQuickAccessClassifiesRemoteFailureWithoutReflectingSecrets(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body       string
		wantStatus int
		text       string
	}{
		{410, `{"message":"password=private-password"}`, 410, "已失效"},
		{429, `{"message":"token=` + quickToken + `"}`, 429, "频繁"},
		{500, `{"message":"private-password"}`, 502, "失败"},
		{200, `<html>private-password</html>`, 502, "不兼容"},
		{200, `{"code":0}`, 502, "不完整"},
		{200, `{"code":0,"data":` + strings.Replace(quickPayload, `,"password":"private-password"`, "", 1) + `}`, 502, "不完整"},
		{200, `{"code":0,"data":` + strings.Replace(quickPayload, `"password":"private-password"`, `"password":null`, 1) + `}`, 502, "不完整"},
		{200, `{"data":` + quickPayload + `}`, 502, "不兼容"},
		{200, `{"code":1,"message":"private-password"}`, 502, "失败"},
		{200, `{"code":0,"data":` + strings.Replace(quickPayload, `"port":5060`, `"port":0`, 1) + `}`, 502, "不完整"},
		{200, `{"code":0,"data":` + strings.Replace(quickPayload, `"transport":"udp"`, `"transport":"tls"`, 1) + `}`, 502, "不完整"},
		{200, `{"code":0,"data":` + strings.Replace(quickPayload, `"ip":"192.168.1.10"`, `"ip":"0.0.0.0"`, 1) + `}`, 502, "不完整"},
		{200, `{"code":0,"data":` + strings.Replace(quickPayload, `"serverId":"34020000002000000001"`, `"serverId":"123"`, 1) + `}`, 502, "不完整"},
		{200, `{"code":0,"data":` + strings.Replace(quickPayload, `"domain":"3402000000"`, `"domain":"bad"`, 1) + `}`, 502, "不完整"},
		{200, `{"code":0,"data":` + quickPayload + `} extra`, 502, "不兼容"},
		{200, strings.Repeat("x", 65537), 502, "过大"},
	} {
		t.Run(fmt.Sprintf("%d-%s", tc.status, tc.text), func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.body) }))
			defer upstream.Close()
			value, failure := ResolveQuickAccess(context.Background(), upstream.URL+"/gb28181/qr#t="+quickToken)
			require.Nil(t, value)
			require.NotNil(t, failure)
			require.Equal(t, tc.wantStatus, failure.Status)
			require.Contains(t, failure.Message, tc.text)
			require.NotContains(t, failure.Message, "private-password")
			require.NotContains(t, failure.Message, quickToken)
		})
	}
}

func TestQuickAccessKeepsCertificateValidationAndHonorsCancellation(t *testing.T) {
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"code":0,"data":`+quickPayload+`}`) }))
	defer tlsServer.Close()
	value, failure := ResolveQuickAccess(context.Background(), tlsServer.URL+"/gb28181/qr#t="+quickToken)
	require.Nil(t, value)
	require.NotNil(t, failure)
	require.Contains(t, failure.Message, "证书")
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer upstream.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	value, failure = ResolveQuickAccess(ctx, upstream.URL+"/gb28181/qr#t="+quickToken)
	require.Nil(t, value)
	require.NotNil(t, failure)
	require.Contains(t, failure.Message, "超时")
}

func TestQuickAccessDialPolicyAllowsLANButRejectsMetadataAndLinkLocal(t *testing.T) {
	for _, address := range []string{"192.168.1.10", "10.0.0.2", "127.0.0.1", "::1", "2001:db8::1", "8.8.8.8"} {
		require.True(t, quickAccessAllowedIP(net.ParseIP(address)), address)
	}
	for _, address := range []string{"0.0.0.0", "::", "169.254.169.254", "fe80::1", "ff02::1", "224.0.0.1", "100.100.100.200", "::ffff:100.100.100.200", "fd00:ec2::254"} {
		require.False(t, quickAccessAllowedIP(net.ParseIP(address)), address)
	}
}

func TestQuickAccessDialRejectsBlockedAddressAtConnectionTime(t *testing.T) {
	for _, address := range []string{"169.254.169.254:80", "100.100.100.200:80", "[::ffff:169.254.169.254]:80", "[fe80::1]:80", "[fd00:ec2::254]:80"} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		conn, err := quickAccessDialContext(ctx, "tcp", address)
		cancel()
		require.Nil(t, conn)
		require.ErrorContains(t, err, "not allowed")
	}
}
