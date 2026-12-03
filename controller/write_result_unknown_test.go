package controller

import (
	"errors"
	"net/http"
	"testing"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/i18n"
	"github.com/ForceMind/MyAPI/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func assertUnconfirmedStorageWrite(t *testing.T, db *gorm.DB, table string, path string, payload map[string]any, handler gin.HandlerFunc) {
	t.Helper()
	require.NoError(t, i18n.Init())
	attempts := 0
	const storageMessage = "synthetic private storage failure"
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register("test:unconfirmed_storage_write", func(tx *gorm.DB) {
		if tx.Statement.Table == table {
			attempts++
			_ = tx.AddError(errors.New(storageMessage))
		}
	}))
	c, out := newAuthenticatedContext(t, http.MethodPut, path, payload, 1)
	c.Set("role", common.RoleRootUser)
	handler(c)
	require.Equal(t, http.StatusOK, out.Code)
	var response struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(out.Body.Bytes(), &response))
	assert.False(t, response.Success)
	assert.Equal(t, "write_result_unknown", response.Code)
	assert.NotEmpty(t, response.Message)
	assert.NotContains(t, out.Body.String(), storageMessage)
	assert.Equal(t, 1, attempts)
}

func TestUpdateChannelUnconfirmedRoutingWriteKeepsLegacyEnvelope(t *testing.T) {
	db := setupChannelRoutingPreviewTest(t)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	weight := uint(3)
	channel := model.Channel{Type: constant.ChannelTypeOpenAI, Key: "synthetic-channel-key", Name: "synthetic channel",
		Models: "synthetic-model", Group: "default", Status: common.ChannelStatusEnabled, Weight: &weight}
	require.NoError(t, db.Create(&channel).Error)
	assertUnconfirmedStorageWrite(t, db, "channels", "/api/channel/", map[string]any{"id": channel.Id, "weight": 9}, UpdateChannel)

	var saved model.Channel
	require.NoError(t, db.First(&saved, channel.Id).Error)
	require.NotNil(t, saved.Weight)
	assert.Equal(t, uint(3), *saved.Weight)
}

func TestUpdateTokenUnconfirmedMetadataWriteKeepsLegacyEnvelope(t *testing.T) {
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedis := common.RedisEnabled
	previousMode := gin.Mode()
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		common.RedisEnabled = previousRedis
		gin.SetMode(previousMode)
	})
	db := setupTokenControllerTestDB(t)
	token := seedToken(t, db, 1, "original", "synthetic-token-key")
	assertUnconfirmedStorageWrite(t, db, "tokens", "/api/token/", map[string]any{
		"id": token.Id, "name": "edited", "expired_time": -1, "unlimited_quota": true, "group": "default",
	}, UpdateToken)

	var saved model.Token
	require.NoError(t, db.First(&saved, token.Id).Error)
	assert.Equal(t, token.Name, saved.Name)
	assert.Equal(t, token.RemainQuota, saved.RemainQuota)
}
