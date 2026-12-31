package middleware

import (
	"context"
	"fmt"
	"net/http"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/logger"
	"github.com/ForceMind/MyAPI/relaykit/types"
	"github.com/gin-gonic/gin"
)

func abortWithOpenAiMessage(c *gin.Context, statusCode int, message string, code ...types.ErrorCode) {
	codeStr := ""
	if len(code) > 0 {
		codeStr = string(code[0])
	}
	writeOpenAIAbort(c, statusCode, message, codeStr)
	logger.LogError(c.Request.Context(), fmt.Sprintf("user %d | %s", c.GetInt("id"), message))
}

// Only the incoming request can establish a client cancellation. A canceled
// database subquery on a live request is a selection failure. This guard is
// confined to the distributor, before control passes to the relay.
func abortIfRequestEnded(c *gin.Context) bool {
	var status int
	var reason string
	switch c.Request.Context().Err() {
	case context.Canceled:
		status, reason = 499, "request_canceled"
	case context.DeadlineExceeded:
		status, reason = http.StatusRequestTimeout, "request_timeout"
	default:
		return false
	}
	// Keep the local status for access logs. Do not manufacture an OpenAI
	// error response for an abandoned request.
	c.AbortWithStatus(status)
	logger.LogErrorMetadata(c.Request.Context(), "distributor."+reason, reason, status)
	return true
}

// Keep the public error generic. Log only the fixed selection stage and code.
func abortDistributorUnavailable(c *gin.Context, reason, message string, code types.ErrorCode) {
	if abortIfRequestEnded(c) {
		return
	}
	writeOpenAIAbort(c, http.StatusServiceUnavailable, message, string(code))
	logger.LogErrorMetadata(c.Request.Context(), "distributor."+reason, string(code), http.StatusServiceUnavailable)
}

func writeOpenAIAbort(c *gin.Context, statusCode int, message, codeStr string) {
	c.JSON(statusCode, gin.H{
		"error": gin.H{
			"message": common.MessageWithRequestId(message, c.GetString(common.RequestIdKey)),
			"type":    types.ErrorTypeMyAPIError,
			"code":    codeStr,
		},
	})
	c.Abort()
}
