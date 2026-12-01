package controller

import (
	"context"
	"net/http"
	"time"

	"github.com/ForceMind/MyAPI/service"
	"github.com/gin-gonic/gin"
)

var liveMonitorSlot = make(chan struct{}, 1)

func GetLiveMonitorSnapshot(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	select {
	case liveMonitorSlot <- struct{}{}:
		defer func() { <-liveMonitorSlot }()
	default:
		c.JSON(http.StatusTooManyRequests, gin.H{"success": false})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	sample, err := service.ReadLiveMonitor(ctx, c.GetInt("id"))
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": sample})
}
