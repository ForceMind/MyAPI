package router

import (
	"net/http"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/i18n"
	"github.com/ForceMind/MyAPI/relaykit/types"
	"github.com/ForceMind/MyAPI/service"
	"github.com/gin-gonic/gin"
)

func admitDuringMaintenance(admission *service.MaintenanceAdmission) gin.HandlerFunc {
	return func(c *gin.Context) {
		method, route := c.Request.Method, c.FullPath()
		if (method == http.MethodGet && route == "/api/status") ||
			((method == http.MethodGet || method == http.MethodPost) && route == "/api/operations/admission") {
			c.Next()
			return
		}
		if !admission.Admit() {
			c.Header("Retry-After", "1")
			c.Header("Cache-Control", "no-store")
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{
				"message": common.TranslateMessage(c, i18n.MsgMaintenancePaused),
				"type":    types.ErrorTypeMyAPIError,
				"code":    "maintenance_paused",
			}})
			return
		}
		defer admission.Finish()
		c.Next()
	}
}
