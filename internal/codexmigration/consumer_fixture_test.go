package codexmigration_test

import (
	"context"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/internal/codexmigration"
	"github.com/ForceMind/MyAPI/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestCodexMigrationConsumerFixture lets a companion CI job exercise the real
// exporter with a public receiver file produced by the target. It has no
// production credentials, database configuration, or network access.
func TestCodexMigrationConsumerFixture(t *testing.T) {
	requestPath := os.Getenv("CODEX_MIGRATION_REQUEST_FILE")
	if requestPath == "" {
		t.Skip("requires a companion CI receiver fixture")
	}
	fingerprintPath := os.Getenv("CODEX_MIGRATION_RECIPIENT_SHA256_FILE")
	packagePath := os.Getenv("CODEX_MIGRATION_PACKAGE_FILE")
	digestPath := os.Getenv("CODEX_MIGRATION_SHA256_FILE")
	require.NotEmpty(t, fingerprintPath)
	require.NotEmpty(t, packagePath)
	require.NotEmpty(t, digestPath)
	file, err := os.Open(requestPath)
	require.NoError(t, err)
	defer file.Close()
	receiverFile, err := io.ReadAll(io.LimitReader(file, codexmigration.MaxReceiverFileBytes+1))
	require.NoError(t, err)
	fingerprintFile, err := os.Open(fingerprintPath)
	require.NoError(t, err)
	defer fingerprintFile.Close()
	fingerprint, err := io.ReadAll(io.LimitReader(fingerprintFile, 128))
	require.NoError(t, err)
	now := time.Now().UTC().Truncate(time.Second)
	receiver, err := codexmigration.ParseReceiver(receiverFile, strings.TrimSpace(string(fingerprint)), now)
	require.NoError(t, err)
	expiresAt := now.Add(10 * time.Minute)
	if receiver.ExpiresAt().Before(expiresAt) {
		expiresAt = receiver.ExpiresAt()
	}
	const sourceID = "myapi-codex-migration-ci"
	const clientID = "app_EMoamEEZ73f0CkXaXp7hrann"
	tokenExpiry := now.Add(time.Hour).Format(time.RFC3339)
	snapshots := []codexmigration.AccountSnapshot{
		{ChannelID: 1, ChannelName: "Synthetic connection 1", Credentials: codexmigration.Credentials{
			ChatGPTAccountID: "fixture-codex-1",
			AccessToken:      syntheticAccessToken(t, "fixture-codex-1"),
			RefreshToken:     "fixture-refresh-1",
			ExpiresAt: tokenExpiry, ClientID: clientID, ModelMapping: map[string]string{"codex": "codex"},
		}},
		{ChannelID: 2, ChannelName: "Synthetic connection 2", Credentials: codexmigration.Credentials{
			ChatGPTAccountID: "fixture-codex-2",
			AccessToken:      syntheticAccessToken(t, "fixture-codex-2"),
			RefreshToken:     "fixture-refresh-2",
			ExpiresAt: tokenExpiry, ClientID: clientID, ModelMapping: map[string]string{"codex": "codex"},
		}},
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "source.db")), &gorm.Config{
		Logger: logger.Discard,
	})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	defer conn.Close()
	require.NoError(t, db.AutoMigrate(&model.CodexMigrationBatch{}, &model.CodexMigrationAccount{}, &model.CodexMigrationOperation{}))
	ctx := context.Background()
	members := make([]model.CodexMigrationMember, 0, len(snapshots))
	for _, account := range snapshots {
		members = append(members, model.CodexMigrationMember{
			ChannelID: account.ChannelID,
			Identity:  model.ChannelQuotaAccountRef("codex", account.Credentials.ChatGPTAccountID),
		})
	}
	inFlight, err := model.StartCodexMigrationOperation(ctx, db, members[0].Identity, model.CodexMigrationRelay)
	require.NoError(t, err)
	batch, err := model.ReserveCodexMigrationBatch(ctx, db, model.CodexMigrationExportBinding{
		ReceiverRequestID: receiver.RequestID(),
		SourceInstanceID: sourceID, RecipientFingerprint: strings.TrimSpace(string(fingerprint)),
		ReceiverFile: receiverFile, OwnerID: 1, IssuedAt: now.Unix(), ExpiresAt: expiresAt.Unix(),
	}, members)
	require.NoError(t, err)
	result, err := codexmigration.EncryptBundle(receiver, sourceID, batch.PackageID, now, expiresAt, snapshots)
	require.NoError(t, err)
	_, err = model.SaveCodexMigrationCiphertext(ctx, db, 1, batch.PackageID, result.Ciphertext, nil, now.Unix())
	require.ErrorIs(t, err, model.ErrCodexMigrationPaused)
	require.NoError(t, model.FinishCodexMigrationOperation(ctx, db, members[0].Identity, inFlight, true))
	stored, err := model.SaveCodexMigrationCiphertext(ctx, db, 1, batch.PackageID, result.Ciphertext, nil, now.Unix())
	require.NoError(t, err)
	for _, output := range []struct {
		path string
		data []byte
	}{{packagePath, stored.Ciphertext}, {digestPath, []byte(stored.CiphertextDigest + "\n")}} {
		file, err := os.OpenFile(output.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		require.NoError(t, err)
		_, err = file.Write(output.data)
		closeErr := file.Close()
		require.NoError(t, err)
		require.NoError(t, closeErr)
	}
}

func syntheticAccessToken(t *testing.T, accountID string) string {
	t.Helper()
	payload, err := common.Marshal(map[string]map[string]string{
		"https://api.openai.com/auth": {"chatgpt_account_id": accountID},
	})
	require.NoError(t, err)
	return "eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9." +
		base64.RawURLEncoding.EncodeToString(payload) + ".c3ludGhldGljLXNpZ25hdHVyZQ"
}
