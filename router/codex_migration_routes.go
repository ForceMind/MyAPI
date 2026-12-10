package router

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/internal/codexmigration"
	"github.com/ForceMind/MyAPI/middleware"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type codexMigrationHTTPRequest struct {
	ReceiverFile string          `json:"receiver_file"`
	Fingerprint  string          `json:"recipient_sha256"`
	ChannelIDs   []int           `json:"channel_ids"`
	PlanSHA      string          `json:"plan_sha256,omitempty"`
}

func registerCodexMigrationRoutes(api *gin.RouterGroup) {
	routes := api.Group("/channel/codex-migration")
	routes.Use(middleware.DisableCache(), middleware.RootAuth(), middleware.TokenMaintenanceSessionAuth(), func(c *gin.Context) {
		if !service.CodexMigrationRuntimeAvailable() {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		c.Next()
	})
	routes.POST("/preview", middleware.DashboardSessionOriginGuard(), middleware.CriticalRateLimit(), func(c *gin.Context) {
		input, ok := decodeCodexMigrationRequest(c, false)
		if !ok {
			return
		}
		result, err := service.PreviewCodexMigration(c.Request.Context(), []byte(input.ReceiverFile), input.Fingerprint, input.ChannelIDs, time.Now())
		writeCodexMigrationResponse(c, result, err)
	})
	routes.POST("/exports", middleware.DashboardSessionOriginGuard(), middleware.CriticalRateLimit(), func(c *gin.Context) {
		input, ok := decodeCodexMigrationRequest(c, true)
		if !ok || !middleware.RequireSecurityProof(c, service.CodexMigrationApprovalScope(input.PlanSHA), []string{"2fa", "passkey"}) {
			return
		}
		result, err := service.BeginCodexMigrationExport(c.Request.Context(), c.GetInt("id"), service.CodexMigrationSourceID(), []byte(input.ReceiverFile),
			input.Fingerprint, input.PlanSHA, input.ChannelIDs, time.Now())
		writeCodexMigrationResponse(c, result, err)
	})
	routes.GET("/exports", func(c *gin.Context) {
		result, err := service.ReadCodexMigrationProgress(c.Request.Context(), c.GetInt("id"), "", c.Query("request_id"), time.Now())
		writeCodexMigrationResponse(c, result, err)
	})
	routes.GET("/exports/:package", func(c *gin.Context) {
		result, err := service.ReadCodexMigrationProgress(c.Request.Context(), c.GetInt("id"), c.Param("package"), "", time.Now())
		writeCodexMigrationResponse(c, result, err)
	})
	routes.POST("/exports/:package/generate", middleware.DashboardSessionOriginGuard(), middleware.CriticalRateLimit(), func(c *gin.Context) {
		result, err := service.GenerateCodexMigrationBundle(c.Request.Context(), c.GetInt("id"), c.Param("package"), time.Now())
		writeCodexMigrationResponse(c, result, err)
	})
	routes.POST("/exports/:package/receipt", middleware.DashboardSessionOriginGuard(), middleware.CriticalRateLimit(), func(c *gin.Context) {
		body := http.MaxBytesReader(c.Writer, c.Request.Body, codexmigration.MaxSignedReceiptBytes)
		receipt, err := io.ReadAll(body)
		if err != nil || len(receipt) == 0 {
			writeCodexMigrationResponse(c, nil, codexmigration.ErrInvalidReceipt)
			return
		}
		digest := sha256.Sum256(receipt)
		if !middleware.RequireSecurityProof(c, service.CodexMigrationApprovalScope(hex.EncodeToString(digest[:])), []string{"2fa", "passkey"}) {
			return
		}
		result, err := service.ApplyCodexMigrationReceipt(c.Request.Context(), c.GetInt("id"), c.Param("package"), receipt, time.Now())
		writeCodexMigrationResponse(c, result, err)
	})
	routes.GET("/exports/:package/download", func(c *gin.Context) {
		file, err := service.DownloadCodexMigrationBundle(c.Request.Context(), c.GetInt("id"), c.Param("package"), time.Now())
		if err != nil {
			writeCodexMigrationResponse(c, nil, err)
			return
		}
		c.Header("Content-Disposition", `attachment; filename="codex-migration.age"`)
		c.Header("X-Content-Type-Options", "nosniff")
		c.Data(http.StatusOK, "application/octet-stream", file)
	})
}

func decodeCodexMigrationRequest(c *gin.Context, start bool) (codexMigrationHTTPRequest, bool) {
	var input codexMigrationHTTPRequest
	data, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 12<<10))
	if err != nil || common.ValidateUniqueJSONKeys(data) != nil || common.DecodeJsonStrict(bytes.NewReader(data), &input) != nil ||
		(start && !service.IsCodexMigrationApprovalScope(service.CodexMigrationApprovalScope(input.PlanSHA))) ||
		(!start && input.PlanSHA != "") {
		writeCodexMigrationResponse(c, nil, model.ErrCodexMigrationInvalid)
		return input, false
	}
	return input, true
}

func writeCodexMigrationResponse(c *gin.Context, data any, err error) {
	if err == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": data})
		return
	}
	var status int
	var code string
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		status, code = http.StatusNotFound, "CODEX_MIGRATION_BATCH_NOT_FOUND"
	case errors.Is(err, codexmigration.ErrReceiverFile), errors.Is(err, model.ErrCodexMigrationInvalid), errors.Is(err, service.ErrCodexMigrationScope):
		status, code = http.StatusBadRequest, "CODEX_MIGRATION_INVALID"
	case errors.Is(err, codexmigration.ErrFingerprint):
		status, code = http.StatusBadRequest, "CODEX_MIGRATION_FINGERPRINT_MISMATCH"
	case errors.Is(err, codexmigration.ErrExpired):
		status, code = http.StatusGone, "CODEX_MIGRATION_RECEIVER_EXPIRED"
	case errors.Is(err, codexmigration.ErrInvalidReceipt):
		status, code = http.StatusBadRequest, "CODEX_MIGRATION_RECEIPT_INVALID"
	case errors.Is(err, service.ErrCodexMigrationNoEligibleChannel):
		status, code = http.StatusConflict, "CODEX_MIGRATION_INELIGIBLE"
	case errors.Is(err, service.ErrCodexMigrationPreviewChanged), errors.Is(err, model.ErrCodexMigrationConflict):
		status, code = http.StatusConflict, "CODEX_MIGRATION_SCOPE_CHANGED"
	case errors.Is(err, model.ErrCodexMigrationPaused):
		status, code = http.StatusConflict, "CODEX_MIGRATION_DRAINING"
	default:
		status, code = http.StatusServiceUnavailable, "CODEX_MIGRATION_UNAVAILABLE"
	}
	c.JSON(status, gin.H{"success": false, "code": code})
}
