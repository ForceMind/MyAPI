package controller

import (
	"net/http"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/i18n"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/service"
	"github.com/gin-gonic/gin"
)

type maintenanceAdmissionRequest struct {
	Action      string  `json:"action"`
	Instance    string  `json:"instance"`
	Generation  *uint64 `json:"generation"`
	WaitSeconds int     `json:"wait_seconds"`
}

func GetMaintenanceAdmission(admission *service.MaintenanceAdmission) gin.HandlerFunc {
	return func(c *gin.Context) {
		common.ApiSuccess(c, gin.H{
			"admission":                 admission.Status(),
			"inflight_billing_sessions": model.QuotaWriterInflightSessions(),
		})
	}
}

func UpdateMaintenanceAdmission(admission *service.MaintenanceAdmission) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input maintenanceAdmissionRequest
		if err := c.ShouldBindJSON(&input); err != nil || input.Instance == "" || input.Generation == nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"success": false, "message": i18n.T(c, i18n.MsgInvalidParams)})
			return
		}
		var state service.MaintenanceAdmissionStatus
		var applied bool
		switch input.Action {
		case "pause":
			if input.WaitSeconds <= 0 || input.WaitSeconds > int(service.MaxMaintenanceWait/time.Second) {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"success": false, "message": i18n.T(c, i18n.MsgInvalidParams)})
				return
			}
			state, applied = admission.Pause(input.Instance, *input.Generation, time.Duration(input.WaitSeconds)*time.Second)
		case "resume":
			state, applied = admission.Resume(input.Instance, *input.Generation)
		case "seal":
			state = admission.Status()
			if state.Instance == input.Instance && state.Generation == *input.Generation &&
				state.Phase == service.MaintenanceDraining && state.ActiveRequests == 0 &&
				model.QuotaWriterInflightSessions() == 0 {
				report, err := model.ReadQuotaWriterDrainReport(model.DB.WithContext(c.Request.Context()))
				if err != nil {
					common.ApiErrorI18n(c, i18n.MsgDatabaseError)
					return
				}
				if !report.Complete || model.QuotaWriterInflightSessions() != 0 {
					c.JSON(http.StatusConflict, gin.H{
						"success": false, "code": "maintenance_billing_pending",
						"message": i18n.T(c, i18n.MsgMaintenanceBillingPending),
						"data":    gin.H{"admission": admission.Status(), "quota_drain": report},
					})
					return
				}
				state, applied = admission.Seal(input.Instance, *input.Generation)
			}
		default:
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"success": false, "message": i18n.T(c, i18n.MsgInvalidParams)})
			return
		}
		if !applied {
			c.JSON(http.StatusConflict, gin.H{
				"success": false, "code": "maintenance_admission_conflict",
				"message": i18n.T(c, i18n.MsgMaintenanceAdmissionConflict),
				"data":    gin.H{"admission": state},
			})
			return
		}
		common.ApiSuccess(c, gin.H{"admission": state})
	}
}
