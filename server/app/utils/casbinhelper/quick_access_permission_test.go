package casbinhelper

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/global/consts"
)

func TestQuickAccessPermissionReusesCreateWithoutGrantingOtherRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousConfig, previousLog := app.ConfigYml, app.ZapLog
	defer func() { app.ConfigYml, app.ZapLog = previousConfig, previousLog }()
	app.ConfigYml = staticCasbinConfig{}
	app.ZapLog = zap.NewNop()
	for _, policy := range []struct {
		method string
		want   int
	}{{http.MethodPost, http.StatusOK}, {http.MethodGet, http.StatusForbidden}} {
		helper := setupTestCasbin(t)
		require.NoError(t, helper.AddPolicyForRole(1, "/api/gb28181/cascade/platforms", policy.method))
		require.NoError(t, helper.AddRolesForUserByID(7, []uint{1}, ""))
		router := gin.New()
		router.Use(func(ctx *gin.Context) {
			ctx.Set(consts.BindContextKeyName, &app.Claims{ClaimsUser: app.ClaimsUser{UserID: 7}})
			ctx.Next()
		})
		router.Use(helper.CasbinMiddleware())
		for _, path := range []string{"/api/gb28181/cascade/quick-access/resolve", "/api/gb28181/cascade/quick-access/other"} {
			router.POST(path, func(ctx *gin.Context) { ctx.Status(http.StatusOK) })
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/gb28181/cascade/quick-access/resolve", nil))
		require.Equal(t, policy.want, recorder.Code)
		recorder = httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/gb28181/cascade/quick-access/other", nil))
		require.Equal(t, http.StatusForbidden, recorder.Code)
	}
}
