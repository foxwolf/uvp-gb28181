package controller

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"uvplatform.com/uvp-gb28181/app/middleware"
)

func TestQuickAccessHTTPReturnsPayloadAndNeverNeedsCascadeRuntime(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) > 1 {
			w.WriteHeader(http.StatusGone)
			return
		}
		fmt.Fprint(w, `{"code":0,"data":{"serverId":"34020000002000000001","domain":"3402000000","ip":"192.168.1.10","port":5060,"transport":"tcp","password":"private-password"}}`)
	}))
	defer upstream.Close()
	ctrl := NewManagementController(nil, nil)
	router := gin.New()
	var metadata map[string]any
	router.POST("/resolve", func(ctx *gin.Context) {
		ctrl.ResolveQuickAccess(ctx)
		metadata, _ = middleware.SensitiveOperationMetadata(ctx)
	})
	body, _ := json.Marshal(map[string]string{"link": upstream.URL + "/gb28181/qr#t=abcdefghijklmnopqrstuv"})
	request := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/resolve", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(recorder, req)
		return recorder
	}
	first := request()
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	require.Equal(t, "no-store", first.Header().Get("Cache-Control"))
	var envelope struct {
		Code int `json:"code"`
		Data struct {
			Password  string `json:"password"`
			Transport string `json:"transport"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &envelope))
	require.Zero(t, envelope.Code)
	require.Equal(t, "private-password", envelope.Data.Password)
	require.Equal(t, "TCP", envelope.Data.Transport)
	require.Equal(t, "cascade_quick_access", metadata["resource"])
	require.NotContains(t, fmt.Sprint(metadata), "abcdefghijklmnopqrstuv")
	second := request()
	require.Equal(t, http.StatusGone, second.Code)
	require.Contains(t, second.Body.String(), "已失效")
	require.NotContains(t, second.Body.String(), "private-password")
}

func TestQuickAccessHTTPRejectsMalformedBodiesAndMarksAllResponsesSensitive(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := NewManagementController(nil, nil)
	router := gin.New()
	router.POST("/resolve", func(ctx *gin.Context) {
		ctrl.ResolveQuickAccess(ctx)
		_, marked := middleware.SensitiveOperationMetadata(ctx)
		require.True(t, marked)
	})
	for _, body := range []string{`{`, `{}`, `{"link":1}`, `{"link":"bad","unexpected":true}`, `{"link":"bad"} {}`, strings.Repeat("x", 8193)} {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/resolve", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(recorder, req)
		require.Equal(t, http.StatusBadRequest, recorder.Code, body[:min(25, len(body))])
		require.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
	}
}
