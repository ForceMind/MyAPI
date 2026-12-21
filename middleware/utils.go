package middleware

import (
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

// Keep the public error generic. Log only the fixed selection stage and code.
func abortDistributorUnavailable(c *gin.Context, reason, message string, code types.ErrorCode) {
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
