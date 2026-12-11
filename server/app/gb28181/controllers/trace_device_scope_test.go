package controllers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTraceControllerDeviceScopeRequiresDeviceAndRejectsMixedScopes(t *testing.T) {
	service := &fakeTraceQueryService{}
	r := newTraceControllerRouter(service, fakeTraceAccess{allowed: true})
	base := "/messages?from=2026-07-19T00:00:00Z&to=2026-07-19T01:00:00Z"
	for _, query := range []string{"&includeChannels=true", "&deviceId=device-a&includeChannels=invalid", "&deviceId=device-a&includeChannels=true&deviceIds=device-b"} {
		response := httptest.NewRecorder()
		r.ServeHTTP(response, httptest.NewRequest(http.MethodGet, base+query, nil))
		require.Equal(t, http.StatusBadRequest, response.Code, query)
	}
	response := httptest.NewRecorder()
	r.ServeHTTP(response, httptest.NewRequest(http.MethodGet, base+"&deviceId=device-a&includeChannels=true", nil))
	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, "device-a", service.lastMessageFilter.OwnerDeviceID)
	require.Empty(t, service.lastMessageFilter.DeviceID)
}
