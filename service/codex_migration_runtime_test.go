package service

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/model"
	relaycommon "github.com/ForceMind/MyAPI/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestCodexMigrationRelayKeepsUnconfirmedBillingBlocked(t *testing.T) {
	ctx := t.Context()
	previousDB, previousBatch := model.DB, common.BatchUpdateEnabled
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "billing-gate.db")), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	connection, err := db.DB()
	require.NoError(t, err)
	connection.SetMaxOpenConns(1)
	model.DB, common.BatchUpdateEnabled = db, false
	t.Cleanup(func() {
		model.DB, common.BatchUpdateEnabled = previousDB, previousBatch
		require.NoError(t, connection.Close())
	})
	require.NoError(t, db.AutoMigrate(&model.CodexMigrationBatch{}, &model.CodexMigrationAccount{}, &model.CodexMigrationOperation{}))
	identity, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	request := func(subject string) *gin.Context {
		id, err := model.StartCodexMigrationOperation(ctx, db, subject, model.CodexMigrationRelay)
		require.NoError(t, err)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		c.Set(codexMigrationRelayKey, []codexMigrationOperation{{identity: subject, id: id}})
		return c
	}
	complete := request(identity)
	unknown := request(other)
	pkg := "a8a7a74f-558f-4bb1-8aa4-d4bc43831fe0"
	require.NoError(t, model.PauseCodexMigrationAccounts(ctx, db, pkg, []model.CodexMigrationMember{
		{ChannelID: 1, Identity: identity}, {ChannelID: 2, Identity: other},
	}))
	FinishCodexMigrationRelays(complete, &relaycommon.RelayInfo{
		Billing: &BillingSession{settled: true, writerMode: model.QuotaWriterModeAuthoritative},
	})
	FinishCodexMigrationRelays(unknown, &relaycommon.RelayInfo{
		Billing: &BillingSession{fundingSettled: true, settlementPending: true, writerMode: model.QuotaWriterModeAuthoritative},
	})
	status, err := model.ReadCodexMigrationStatus(ctx, db, pkg)
	require.NoError(t, err)
	assert.Equal(t, []model.CodexMigrationAccountStatus{{ChannelID: 1}, {ChannelID: 2, UnknownEffects: 1}}, status)
}
