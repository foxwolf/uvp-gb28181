package controllers

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/plugin/dbresolver"
	"uvplatform.com/uvp-gb28181/app/gb28181/devicecapture"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/utils/response"
)

type snapshotTaskRow struct {
	devicecapture.Task
	DeviceName       string `json:"deviceName"`
	DeviceAlias      string `json:"deviceAlias"`
	ChannelName      string `json:"channelName"`
	ChannelAlias     string `json:"channelAlias"`
	ActorName        string `json:"actorName"`
	CommandStatus    string `json:"commandStatus"`
	CommandSipStatus int    `json:"commandSipStatus"`
	CommandResult    string `json:"commandResult"`
	CommandErrorCode string `json:"commandErrorCode"`
}

func (dc *DeviceMgmtController) snapshotTasks(c *gin.Context) *gorm.DB {
	db := dc.db().WithContext(c.Request.Context())
	if err := devicecapture.RefreshTasks(db, time.Now()); err != nil {
		dc.FailAndAbort(c, "更新抓拍任务失败", err)
		return nil
	}
	return db.Clauses(dbresolver.Write).Table("gb_snapshot_task AS t").
		Joins("JOIN gb_channel AS ch ON ch.id=t.channel_id AND ch.device_id=t.device_code AND ch.channel_id=t.channel_code").
		Joins("JOIN gb_device AS d ON d.id=t.device_id AND d.device_id=t.device_code").
		Joins("LEFT JOIN gb_ptz_operation AS op ON op.operation_id=t.operation_id").
		Joins("LEFT JOIN sys_openapi_client AS client ON client.id=t.client_id AND t.source='openapi'").
		Joins("LEFT JOIN sys_users AS u ON u.id=t.user_id AND t.source='console'").
		Scopes(aliasedChannelVisibleScope(c))
}

const taskSelect = `t.*, d.name AS device_name,d.alias AS device_alias,ch.name AS channel_name,ch.alias AS channel_alias,
 COALESCE(client.name,NULLIF(u.nick_name,''),u.username,'') AS actor_name, op.status AS command_status,
 op.sip_status AS command_sip_status,op.device_result AS command_result,op.error_code AS command_error_code`

func (dc *DeviceMgmtController) ListSnapshotTasks(c *gin.Context) {
	q := dc.snapshotTasks(c)
	if q == nil {
		return
	}
	page := parsePositiveInt(c.Query("page"), 1)
	size := min(200, parsePositiveInt(c.Query("pageSize"), 20))
	from, e1 := parseOptionalTime(c.Query("from"))
	to, e2 := parseOptionalTime(c.Query("to"))
	source, state := c.Query("source"), c.Query("state")
	if e1 != nil || e2 != nil || from != nil && to != nil && from.After(*to) || (source != "" && source != "openapi" && source != "console") || state != "" && !devicecapture.ValidState(state) || page-1 > int(^uint(0)>>1)/size {
		dc.FailAndAbort(c, "抓拍任务筛选参数不合法", nil)
		return
	}
	if from != nil {
		q = q.Where("t.created_at >= ?", from.UTC())
	}
	if to != nil {
		q = q.Where("t.created_at <= ?", to.UTC())
	}
	for column, value := range map[string]string{"t.device_code": c.Query("deviceCode"), "t.channel_code": c.Query("channelCode"), "t.source": source, "t.state": state} {
		if value != "" {
			q = q.Where(column+" = ?", value)
		}
	}
	if keyword := strings.TrimSpace(c.Query("keyword")); keyword != "" {
		like := "%" + EscapeLikePattern(keyword) + "%"
		q = q.Where("t.session_id LIKE ? ESCAPE '!' OR d.name LIKE ? ESCAPE '!' OR ch.name LIKE ? ESCAPE '!' OR ch.alias LIKE ? ESCAPE '!' OR d.alias LIKE ? ESCAPE '!' OR t.device_code LIKE ? ESCAPE '!' OR t.channel_code LIKE ? ESCAPE '!'", like, like, like, like, like, like, like)
	}
	var total int64
	var list []snapshotTaskRow
	if err := q.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		dc.FailAndAbort(c, "统计抓拍任务失败", err)
		return
	}
	if err := q.Select(taskSelect).Order("t.created_at DESC,t.session_id DESC").Offset((page - 1) * size).Limit(size).Find(&list).Error; err != nil {
		dc.FailAndAbort(c, "查询抓拍任务失败", err)
		return
	}
	dc.Success(c, gin.H{"list": list, "total": total, "page": page, "pageSize": size})
}

func (dc *DeviceMgmtController) GetSnapshotTask(c *gin.Context) {
	dc.readSnapshotTask(c, false)
}

func (dc *DeviceMgmtController) readSnapshotTask(c *gin.Context, own bool) {
	q := dc.snapshotTasks(c)
	if q == nil {
		return
	}
	if own {
		claims := dc.GetClaims(c)
		channelID, err := strconv.ParseUint(c.Param("id"), 10, 64)
		if claims == nil || claims.UserID == 0 || err != nil {
			snapshotMissing(c)
			return
		}
		q = q.Where("t.source = 'console' AND t.user_id = ? AND t.channel_id = ?", claims.UserID, channelID)
	}
	var row snapshotTaskRow
	res := q.Select(taskSelect).Where("t.session_id = ?", c.Param("sessionId")).Limit(1).Find(&row)
	if res.Error != nil {
		dc.FailAndAbort(c, "抓拍任务详情查询失败", res.Error)
		return
	}
	if res.RowsAffected != 1 {
		snapshotMissing(c)
		return
	}
	if !own {
		dc.Success(c, row)
		return
	}
	var images []gbmodels.GbChannelSnapshot
	if err := dc.db().WithContext(c.Request.Context()).Clauses(dbresolver.Write).Where("session_id = ? AND device_id = ? AND channel_id = ? AND source = ?", row.RegistrySessionID, row.DeviceID, row.ChannelID, gbmodels.SnapshotSourceDevice).Order("id ASC").Limit(10).Find(&images).Error; err != nil {
		dc.FailAndAbort(c, "抓拍图片查询失败", err)
		return
	}
	// Keep immediate previews available to the initiating capture operator.
	// After restart the library route performs its own permission check.
	var active devicecapture.Session
	if registry := dc.captureRuntime(); registry != nil {
		active, _ = registry.GetForOwner(row.SessionID, strconv.FormatUint(uint64(row.UserID), 10))
	}
	files := make([]gin.H, 0, len(images))
	for _, image := range images {
		path := snapshotContentURL(image.ID)
		for _, file := range active.Files {
			if file.Name == image.FileName {
				path = "/api/gb28181/device-snapshots/uploads/" + active.UploadToken + "/" + url.PathEscape(image.FileName)
				break
			}
		}
		files = append(files, gin.H{"name": image.FileName, "size": image.Size, "receivedAt": image.CreatedAt, "url": path})
	}
	dc.Success(c, gin.H{
		"sessionId": row.SessionID, "operationId": row.OperationID, "channelId": c.Param("id"),
		"channelCode": row.ChannelCode, "deviceCode": row.DeviceCode, "snapNum": row.SnapNum, "interval": row.Interval,
		"state": row.State, "error": row.Error, "receivedCount": row.ReceivedCount, "notifiedCount": row.NotifiedCount,
		"createdAt": row.CreatedAt, "updatedAt": row.UpdatedAt, "files": files,
	})
}
func snapshotMissing(c *gin.Context) {
	response.SetBusinessResult(c, 404, false)
	c.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "抓拍任务不存在"})
}
