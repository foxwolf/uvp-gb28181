package middleware

import (
	"github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/models"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestQuickAccessAuditExcludesLinkEvenBeforePermissionRejection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	defer conn.Close()
	require.NoError(t, db.AutoMigrate(&models.SysOperationLog{}))
	oldDB, oldConfig, oldLog := app.GormDbMysql, app.ConfigYml, app.ZapLog
	app.GormDbMysql, app.ConfigYml, app.ZapLog = db, loggingAuditConfig{}, zap.NewNop()
	defer func() { app.GormDbMysql, app.ConfigYml, app.ZapLog = oldDB, oldConfig, oldLog }()
	for _, status := range []int{http.StatusOK, http.StatusBadRequest, http.StatusForbidden} {
		body := &countingBody{reader: strings.NewReader(`{"link":"http://upstream/gb28181/qr#t=secret-token"}`)}
		router := gin.New()
		router.Use(OperationLogMiddleware())
		router.POST("/api/gb28181/cascade/quick-access/resolve", func(ctx *gin.Context) {
			metadata, marked := SensitiveOperationMetadata(ctx)
			require.True(t, marked)
			require.Equal(t, "cascade_quick_access", metadata["resource"])
			require.NotContains(t, operationLogRequestData(ctx, []byte(`{"link":"secret-token"}`)), "secret-token")
			ctx.String(status, "private-password")
			require.Empty(t, ctx.Writer.(*responseWriter).body.String())
			require.Equal(t, "no-store", ctx.Writer.Header().Get("Cache-Control"))
		})
		req := httptest.NewRequest(http.MethodPost, "/api/gb28181/cascade/quick-access/resolve", nil)
		req.Body = body
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		require.Equal(t, status, recorder.Code)
		require.Zero(t, body.reads)
	}
	require.Eventually(t, func() bool {
		var count int64
		return db.Model(&models.SysOperationLog{}).Count(&count).Error == nil && count == 3
	}, time.Second, 10*time.Millisecond)
	var records []models.SysOperationLog
	require.NoError(t, db.Find(&records).Error)
	for _, record := range records {
		require.Contains(t, record.RequestData, "cascade_quick_access")
		require.NotContains(t, record.RequestData, "secret-token")
		require.Empty(t, record.ResponseData)
	}

}
