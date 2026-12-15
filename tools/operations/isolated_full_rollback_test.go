//go:build isolated_cutover

package operations_test

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/model"
	relaycommon "github.com/ForceMind/MyAPI/relay/common"
	"github.com/ForceMind/MyAPI/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Only the isolated Actions harness supplies this database. The binary runs
// with networking disabled, between clean shutdowns of the two images.
func TestCutoverAccountHolds(t *testing.T) {
	require.Equal(t, "true", os.Getenv("GITHUB_ACTIONS"))
	root := os.Getenv("RUNNER_TEMP")
	require.True(t, filepath.IsAbs(root))
	path := filepath.Join(root, "full-rollback", "accounts", "my-api.db")
	_, err := os.Stat(path)
	require.NoError(t, err)
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	previous := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = previous
		require.NoError(t, conn.Close())
	})
	ctx := t.Context()
	const batch = "3bbbc731-c8ce-4ad7-9b4f-8342aecf627a"
	if os.Getenv("CUTOVER_SEED") == "1" {
		keyring, err := common.LoadChannelQuotaIdentityKeyring()
		require.NoError(t, err)
		require.NoError(t, model.EnsureChannelQuotaIdentityKeyring(ctx, db, keyring))
		var members []model.CodexMigrationMember
		for id := 1; id <= 3; id++ {
			accountID := "cutover-fixture-" + strconv.Itoa(id)
			claims, err := common.Marshal(map[string]any{
				"https://api.openai.com/auth": map[string]string{"chatgpt_account_id": accountID},
			})
			require.NoError(t, err)
			raw, err := common.Marshal(service.CodexOAuthKey{
				AccountID: accountID, RefreshToken: "synthetic-" + accountID,
				AccessToken: "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(claims) + ".Zml4dHVyZQ",
				Expired: time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
			})
			require.NoError(t, err)
			require.NoError(t, db.Create(&model.Channel{
				Id: id, Type: constant.ChannelTypeCodex, Key: string(raw), Name: accountID,
				Status: common.ChannelStatusEnabled, Models: "codex",
			}).Error)
			provider := "channel_type_" + strconv.Itoa(constant.ChannelTypeCodex)
			credential, err := model.ResolveChannelQuotaIdentity(ctx, db, keyring, provider, common.ChannelQuotaIdentityKindCredential, raw)
			require.NoError(t, err)
			account, err := model.ResolveChannelQuotaIdentity(ctx, db, keyring, provider, common.ChannelQuotaIdentityKindProviderAccount, []byte(accountID))
			require.NoError(t, err)
			require.NoError(t, db.Create(&model.ChannelQuotaSamplingTarget{
				ChannelID: id, SubjectRef: credential.SubjectRef, IdentityQuality: credential.Quality,
				ConfirmedSubjectRef: account.SubjectRef, Active: true, LastResult: "sampled",
			}).Error)
			now := time.Now().Unix()
			require.NoError(t, db.Create(&model.ChannelQuotaSnapshot{
				ChannelId: id, SubjectRef: account.SubjectRef, IdentityQuality: account.Quality,
				CodexObservationQualified: true, ObservedAt: now, MetricType: "codex_rate_limit", WindowType: "five_hour",
				WindowSeconds: 18000, ResetAt: now + 18000, Source: "codex_wham_usage_primary", Status: "success", Unit: "percent",
				Available: 80,
			}).Error)
			identity, err := model.CodexMigrationSubjectDigest(account.SubjectRef)
			require.NoError(t, err)
			members = append(members, model.CodexMigrationMember{ChannelID: id, Identity: identity})
			require.NoError(t, db.Create(&model.CodexMigrationReceiptChannel{
				ChannelID: id, PackageID: batch, Identity: identity, AccountBinding: identity,
				State: "taken_over", TargetAccountID: int64(100 + id), CommittedAt: "2026-12-10T12:00:00Z",
			}).Error)
		}
		require.NoError(t, model.PauseCodexMigrationAccounts(ctx, db, batch, members))
	}
	restore, err := service.InitializeCodexMigration(ctx, true)
	require.NoError(t, err)
	t.Cleanup(restore)
	require.True(t, service.CodexMigrationRuntimeAvailable())
	var receipts []model.CodexMigrationReceiptChannel
	require.NoError(t, db.Order("channel_id").Find(&receipts).Error)
	require.Len(t, receipts, 3)
	for i, receipt := range receipts {
		id := i + 1
		require.Equal(t, id, receipt.ChannelID)
		require.Equal(t, batch, receipt.PackageID)
		require.Equal(t, "taken_over", string(receipt.State))
		require.Equal(t, int64(100+id), receipt.TargetAccountID)
		var hold model.CodexMigrationAccount
		require.NoError(t, db.Where("channel_id = ? AND package_id = ?", id, batch).Take(&hold).Error)
		require.Equal(t, receipt.Identity, hold.Identity)
		channel, err := model.GetChannelById(id, true)
		require.NoError(t, err)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: id, ChannelType: constant.ChannelTypeCodex, ApiKey: channel.Key,
		}}
		require.ErrorIs(t, service.BindCodexMigrationRelay(c, info), model.ErrCodexMigrationPaused)
		_, _, err = service.RefreshCodexChannelCredential(ctx, id, service.CodexCredentialRefreshOptions{})
		require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
	}
	var count int64
	require.NoError(t, db.Model(&model.CodexMigrationOperation{}).Count(&count).Error)
	require.Zero(t, count)
}
