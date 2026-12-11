package controller

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"uvplatform.com/uvp-gb28181/app/gb28181/cascade/service"
	"uvplatform.com/uvp-gb28181/app/middleware"
	"uvplatform.com/uvp-gb28181/app/utils/response"
)

// ResolveQuickAccess only imports parameters; Create remains the single save/register path.
func (c *ManagementController) ResolveQuickAccess(ctx *gin.Context) {
	middleware.MarkSensitiveOperation(ctx, map[string]any{"resource": "cascade_quick_access", "operation": "resolve"})
	ctx.Header("Cache-Control", "no-store")
	var request struct {
		Link string `json:"link"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(ctx.Writer, ctx.Request.Body, 8192))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		response.SetBusinessResult(ctx, http.StatusBadRequest, false)
		ctx.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "message": "请填写有效的完整接入链接"})
		return
	}
	payload, failure := service.ResolveQuickAccess(ctx.Request.Context(), request.Link)
	if failure != nil {
		response.SetBusinessResult(ctx, failure.Status, false)
		ctx.JSON(failure.Status, gin.H{"code": failure.Status, "message": failure.Message})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 0, "data": payload})
}
