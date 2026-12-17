package model

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/internal/codexmigration"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestCodexMigrationGateConfiguredDatabases(t *testing.T) {
	for _, cfg := range []struct{ name, dsn string }{
		{"sqlite", ""}, {"mysql", "MYAPI_B2_MYSQL_DSN"}, {"postgres", "MYAPI_B2_POSTGRES_DSN"},
	} {
		t.Run(cfg.name, func(t *testing.T) {
			var dialect gorm.Dialector
			if cfg.dsn == "" {
				dialect = sqlite.Open(filepath.Join(t.TempDir(), "migration.db"))
			} else {
				if os.Getenv("MYAPI_B2_DATABASE_TESTS") != "1" {
					t.Skip("requires explicitly configured disposable B2 database")
				}
				var err error
				dialect, err = b2SubmissionDatabaseDialector(cfg.name, strings.TrimSpace(os.Getenv(cfg.dsn)))
				require.NoError(t, err)
			}
			id, err := uuid.NewRandom()
			require.NoError(t, err)
			prefix := "cm_" + id.String()[:8] + "_"
			dbConfig := &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: prefix}}
			db, err := gorm.Open(dialect, dbConfig)
			require.NoError(t, err)
			openedDB, err := db.DB()
			require.NoError(t, err)
			if cfg.dsn == "" {
				openedDB.SetMaxOpenConns(1)
			}
			t.Cleanup(func() {
				require.NoError(t, db.Migrator().DropTable(&CodexMigrationOperation{}, &CodexMigrationAccount{}, &CodexMigrationReceiptChannel{}, &CodexMigrationBatch{}))
				require.NoError(t, openedDB.Close())
			})
			require.NoError(t, db.AutoMigrate(&CodexMigrationBatch{}, &CodexMigrationAccount{}, &CodexMigrationOperation{}, &CodexMigrationReceiptChannel{}))
			ctx := context.Background()
			one, two, three := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
			members := []CodexMigrationMember{{ChannelID: 2, Identity: two}, {ChannelID: 1, Identity: one}}
			pkg := "fd908069-72f1-46bc-95d5-29fa26ee64b3"
			conflictingPkg := "d139f16b-9a40-489f-a2ed-02b742732186"

			// Existing requests keep their slots while the pause prevents more.
			relay, err := StartCodexMigrationOperation(ctx, db, one, CodexMigrationRelay)
			require.NoError(t, err)
			refresh, err := StartCodexMigrationOperation(ctx, db, two, CodexMigrationRefresh)
			require.NoError(t, err)
			_, err = StartCodexMigrationOperation(ctx, db, two, CodexMigrationRefresh)
			require.ErrorIs(t, err, ErrCodexMigrationRefreshBusy)
			require.NoError(t, PauseCodexMigrationAccounts(ctx, db, pkg, members))
			require.NoError(t, PauseCodexMigrationAccounts(ctx, db, pkg, []CodexMigrationMember{members[1], members[0]}))
			require.ErrorIs(t, PauseCodexMigrationAccounts(ctx, db, pkg, members[:1]), ErrCodexMigrationConflict)
			// The independent account sorts before the colliding account.
			require.ErrorIs(t, PauseCodexMigrationAccounts(ctx, db, conflictingPkg, []CodexMigrationMember{
				{ChannelID: 3, Identity: strings.Repeat("1", 64)}, {ChannelID: 1, Identity: one},
			}), ErrCodexMigrationConflict)
			independent, err := StartCodexMigrationOperation(ctx, db, strings.Repeat("1", 64), CodexMigrationRelay)
			require.NoError(t, err)
			require.NoError(t, FinishCodexMigrationOperation(ctx, db, strings.Repeat("1", 64), independent, true))
			_, err = ReadCodexMigrationStatus(ctx, db, conflictingPkg)
			require.ErrorIs(t, err, gorm.ErrRecordNotFound)

			_, err = StartCodexMigrationOperation(ctx, db, one, CodexMigrationRelay)
			require.ErrorIs(t, err, ErrCodexMigrationPaused)
			_, err = StartCodexMigrationOperation(ctx, db, two, CodexMigrationRefresh)
			require.ErrorIs(t, err, ErrCodexMigrationPaused)

			status, err := ReadCodexMigrationStatus(ctx, db, pkg)
			require.NoError(t, err)
			assert.Equal(t, []CodexMigrationAccountStatus{{ChannelID: 1, ActiveRelays: 1}, {ChannelID: 2, ActiveRefresh: 1}}, status)
			require.NoError(t, FinishCodexMigrationOperation(ctx, db, two, relay, true))
			require.NoError(t, FinishCodexMigrationOperation(ctx, db, two, refresh, false))
			require.NoError(t, FinishCodexMigrationOperation(ctx, db, two, refresh, true))
			if cfg.dsn == "" {
				require.NoError(t, openedDB.Close())
				reopenedDB, err := gorm.Open(dialect, dbConfig)
				require.NoError(t, err)
				openedDB, err = reopenedDB.DB()
				require.NoError(t, err)
				openedDB.SetMaxOpenConns(1)
				db = reopenedDB
			}
			status, err = ReadCodexMigrationStatus(ctx, db, pkg)
			require.NoError(t, err)
			assert.Equal(t, []CodexMigrationAccountStatus{{ChannelID: 1, ActiveRelays: 1}, {ChannelID: 2, UnknownEffects: 1}}, status)
			_, err = StartCodexMigrationOperation(ctx, db, two, CodexMigrationRelay)
			require.ErrorIs(t, err, ErrCodexMigrationPaused)
			require.NoError(t, FinishCodexMigrationOperation(ctx, db, one, relay, true))
			require.NoError(t, FinishCodexMigrationOperation(ctx, db, one, relay, true))
			status, err = ReadCodexMigrationStatus(ctx, db, pkg)
			require.NoError(t, err)
			assert.Equal(t, []CodexMigrationAccountStatus{{ChannelID: 1}, {ChannelID: 2, UnknownEffects: 1}}, status)
			unrelated, err := StartCodexMigrationOperation(ctx, db, three, CodexMigrationRefresh)
			require.NoError(t, err)
			require.NoError(t, FinishCodexMigrationOperation(ctx, db, three, unrelated, true))

			start := make(chan struct{})
			pauseResult := make(chan error, 1)
			type admissionResult struct {
				id  string
				err error
			}
			t.Run("concurrent refresh for one account", func(t *testing.T) {
				ready := make(chan struct{})
				results := make(chan admissionResult, 2)
				for i := 0; i < 2; i++ {
					go func() {
						<-ready
						id, err := StartCodexMigrationOperation(ctx, db, three, CodexMigrationRefresh)
						results <- admissionResult{id: id, err: err}
					}()
				}
				close(ready)
				winner, blocked := <-results, <-results
				if winner.err != nil {
					winner, blocked = blocked, winner
				}
				require.NoError(t, winner.err)
				require.NotEmpty(t, winner.id)
				require.ErrorIs(t, blocked.err, ErrCodexMigrationRefreshBusy)
				assert.Empty(t, blocked.id)
				require.NoError(t, FinishCodexMigrationOperation(ctx, db, three, winner.id, true))

				next, err := StartCodexMigrationOperation(ctx, db, three, CodexMigrationRefresh)
				require.NoError(t, err)
				require.NotEqual(t, winner.id, next)
				require.NoError(t, FinishCodexMigrationOperation(ctx, db, three, next, true))
			})

			admission := make(chan admissionResult, 1)
			racePackage := "8fb999d0-316c-4ee2-a74a-bb0cce8f24f6"
			go func() {
				<-start
				pauseResult <- PauseCodexMigrationAccounts(ctx, db, racePackage, []CodexMigrationMember{{ChannelID: 3, Identity: three}})
			}()
			go func() {
				<-start
				id, err := StartCodexMigrationOperation(ctx, db, three, CodexMigrationRelay)
				admission <- admissionResult{id: id, err: err}
			}()
			close(start)
			require.NoError(t, <-pauseResult)
			started := <-admission
			status, err = ReadCodexMigrationStatus(ctx, db, racePackage)
			require.NoError(t, err)
			if started.err == nil {
				assert.Equal(t, []CodexMigrationAccountStatus{{ChannelID: 3, ActiveRelays: 1}}, status)
				require.NoError(t, FinishCodexMigrationOperation(ctx, db, three, started.id, true))
			} else {
				require.ErrorIs(t, started.err, ErrCodexMigrationPaused)
				assert.Equal(t, []CodexMigrationAccountStatus{{ChannelID: 3}}, status)
			}

			testCodexMigrationRetention(t, ctx, db)
			testSyncedCodexRelay(t, ctx, db)
		})
	}
}

func testSyncedCodexRelay(t *testing.T, ctx context.Context, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&Channel{}))
	t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(&Channel{})) })
	channel := Channel{Id: 71, Type: constant.ChannelTypeCodex, Key: "synthetic", Status: common.ChannelStatusEnabled}
	require.NoError(t, db.Create(&channel).Error)
	identity, pkg := strings.Repeat("e", 64), uuid.NewString()
	require.NoError(t, db.Create(&CodexMigrationAccount{ChannelID: channel.Id, Identity: identity, PackageID: pkg}).Error)
	receipt := CodexMigrationReceiptChannel{ChannelID: channel.Id, PackageID: pkg, Identity: identity, TargetAccountID: 19, State: codexmigration.ReceiptTakenOver}
	require.NoError(t, db.Create(&receipt).Error)
	operation, err := StartSyncedCodexRelay(ctx, db, receipt, channel.Key)
	require.NoError(t, err)
	require.NoError(t, FinishCodexMigrationOperation(ctx, db, identity, operation, true))
	for _, kind := range []CodexMigrationOperationKind{CodexMigrationRelay, CodexMigrationRefresh} {
		_, err = StartCodexMigrationOperation(ctx, db, identity, kind)
		require.ErrorIs(t, err, ErrCodexMigrationPaused)
	}
	wrong := receipt
	wrong.TargetAccountID++
	_, err = StartSyncedCodexRelay(ctx, db, wrong, channel.Key)
	require.ErrorIs(t, err, ErrCodexMigrationPaused)
	_, err = StartSyncedCodexRelay(ctx, db, receipt, "different")
	require.ErrorIs(t, err, ErrCodexMigrationPaused)
	_, err = StartIndependentCodexOperation(ctx, db, identity, CodexMigrationRefresh, channel.Id, channel.Key)
	require.ErrorIs(t, err, ErrCodexMigrationPaused)
	require.NoError(t, db.Model(&CodexMigrationAccount{}).Where("identity = ?", identity).Update("independent_digest", independentDigest(channel.Key)).Error)
	for _, kind := range []CodexMigrationOperationKind{CodexMigrationRelay, CodexMigrationRefresh} {
		_, err = StartIndependentCodexOperation(ctx, db, identity, kind, channel.Id+1, channel.Key)
		require.ErrorIs(t, err, ErrCodexMigrationPaused)
		_, err = StartIndependentCodexOperation(ctx, db, identity, kind, channel.Id, "old")
		require.ErrorIs(t, err, ErrCodexMigrationPaused)
		operation, err = StartIndependentCodexOperation(ctx, db, identity, kind, channel.Id, channel.Key)
		require.NoError(t, err)
		if kind == CodexMigrationRefresh {
			_, err = StartIndependentCodexOperation(ctx, db, identity, kind, channel.Id, channel.Key)
			require.ErrorIs(t, err, ErrCodexMigrationRefreshBusy)
		}
		require.NoError(t, FinishCodexMigrationOperation(ctx, db, identity, operation, true))
	}
	require.NoError(t, db.Model(&channel).Update("status", common.ChannelStatusManuallyDisabled).Error)
	_, err = StartIndependentCodexOperation(ctx, db, identity, CodexMigrationRefresh, channel.Id, channel.Key)
	require.ErrorIs(t, err, ErrCodexMigrationPaused)
	_, err = StartSyncedCodexRelay(ctx, db, receipt, channel.Key)
	require.ErrorIs(t, err, ErrCodexMigrationPaused)
}

func testCodexMigrationRetention(t *testing.T, ctx context.Context, db *gorm.DB) {
	t.Helper()
	now := time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	expires := now.Add(10 * time.Minute)
	private, err := age.GenerateX25519Identity()
	require.NoError(t, err)
	recipient := private.Recipient().String()
	fingerprint := fmt.Sprintf("%x", sha256.Sum256([]byte(recipient)))
	requestID := "7a2a5753-18a5-4e3e-9c52-9ef45217616f"
	file, err := common.Marshal(map[string]any{
		"version": 1, "request_id": requestID, "recipient": recipient,
		"recipient_sha256": fingerprint, "expires_at": expires.Format(time.RFC3339),
	})
	require.NoError(t, err)
	request, err := codexmigration.ParseReceiver(file, fingerprint, now)
	require.NoError(t, err)
	key, signer, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	input := CodexMigrationExportBinding{
		ReceiverRequestID: requestID, SourceInstanceID: "synthetic-source", OwnerID: 10,
		RecipientFingerprint: fingerprint, ReceiverFile: file, IssuedAt: now.Unix(), ExpiresAt: expires.Unix(),
		ReceiptTargetID: "synthetic-target", ReceiptPublicKey: base64.RawURLEncoding.EncodeToString(key),
	}
	identity := strings.Repeat("d", 64)
	members := []CodexMigrationMember{{ChannelID: 1, Identity: identity}}
	inFlight, err := StartCodexMigrationOperation(ctx, db, identity, CodexMigrationRelay)
	require.NoError(t, err)
	batch, err := ReserveCodexMigrationBatch(ctx, db, input, members)
	require.NoError(t, err)
	assert.False(t, batch.HasCiphertext())
	retry, err := ReserveCodexMigrationBatch(ctx, db, input, members)
	require.NoError(t, err)
	assert.Equal(t, batch.PackageID, retry.PackageID)
	input.OwnerID = 11
	_, err = ReserveCodexMigrationBatch(ctx, db, input, members)
	require.ErrorIs(t, err, ErrCodexMigrationConflict)

	snapshot := codexmigration.AccountSnapshot{
		ChannelID: 1, ChannelName: "synthetic channel",
		Credentials: codexmigration.Credentials{
			AccessToken: "synthetic-access", RefreshToken: "synthetic-refresh",
			ChatGPTAccountID: "synthetic-account", ClientID: "synthetic-client",
			ExpiresAt: now.Add(time.Hour).Format(time.RFC3339), ModelMapping: map[string]string{"codex": "codex"},
		},
	}
	first, err := codexmigration.EncryptBundle(request, input.SourceInstanceID, batch.PackageID, now, expires, []codexmigration.AccountSnapshot{snapshot})
	require.NoError(t, err)
	accountBinding := codexmigration.AccountReceiptBinding(batch.PackageID, snapshot.ChannelID, snapshot.Credentials.ChatGPTAccountID)
	bindings := map[int]string{snapshot.ChannelID: accountBinding}
	_, err = SaveCodexMigrationCiphertext(ctx, db, 10, batch.PackageID, first.Ciphertext, bindings, now.Unix())
	require.ErrorIs(t, err, ErrCodexMigrationPaused)
	require.NoError(t, FinishCodexMigrationOperation(ctx, db, identity, inFlight, true))
	second, err := codexmigration.EncryptBundle(request, input.SourceInstanceID, batch.PackageID, now, expires, []codexmigration.AccountSnapshot{snapshot})
	require.NoError(t, err)
	saved, err := SaveCodexMigrationCiphertext(ctx, db, 10, batch.PackageID, second.Ciphertext, bindings, now.Unix())
	require.NoError(t, err)
	assert.True(t, saved.HasCiphertext())
	assert.Equal(t, second.SHA256, saved.CiphertextDigest)
	reopened, err := SaveCodexMigrationCiphertext(ctx, db, 10, batch.PackageID, first.Ciphertext, bindings, now.Unix())
	require.NoError(t, err)
	assert.Equal(t, second.Ciphertext, reopened.Ciphertext)
	assert.Equal(t, second.SHA256, reopened.CiphertextDigest)
	_, err = SaveCodexMigrationCiphertext(ctx, db, 11, batch.PackageID, first.Ciphertext, bindings, now.Unix())
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = SaveCodexMigrationCiphertext(ctx, db, 10, batch.PackageID, first.Ciphertext, bindings, expires.Unix())
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = StartCodexMigrationOperation(ctx, db, identity, CodexMigrationRefresh)
	require.ErrorIs(t, err, ErrCodexMigrationPaused)

	payload, err := common.Marshal(map[string]any{
		"source_instance_id": input.SourceInstanceID, "target_instance_id": input.ReceiptTargetID,
		"request_id": requestID, "package_id": batch.PackageID, "recipient_sha256": fingerprint,
		"ciphertext_sha256": second.SHA256,
		"channels": []map[string]any{{
			"channel_id": snapshot.ChannelID, "state": "not_taken_over", "account_binding_sha256": accountBinding,
			"committed_at": expires.Add(time.Minute).Format(time.RFC3339),
		}},
	})
	require.NoError(t, err)
	signature := ed25519.Sign(signer, append([]byte("myapi-codex-migration-receipt-v1\x00"), payload...))
	receipt, err := common.Marshal(map[string]any{
		"version": 1, "payload": base64.RawURLEncoding.EncodeToString(payload),
		"signature": base64.RawURLEncoding.EncodeToString(signature),
	})
	require.NoError(t, err)
	require.ErrorIs(t, ApplyCodexMigrationReceipt(ctx, db, 11, batch.PackageID, receipt), gorm.ErrRecordNotFound)
	require.NoError(t, ApplyCodexMigrationReceipt(ctx, db, 10, batch.PackageID, receipt))
	input.OwnerID = 10
	retry, err = ReserveCodexMigrationBatch(ctx, db, input, members)
	require.NoError(t, err)
	assert.Equal(t, batch.PackageID, retry.PackageID)
	operation, err := StartCodexMigrationOperation(ctx, db, identity, CodexMigrationRefresh)
	require.NoError(t, err)
	require.NoError(t, FinishCodexMigrationOperation(ctx, db, identity, operation, true))
	next := uuid.NewString()
	require.NoError(t, PauseCodexMigrationAccounts(ctx, db, next, members))
	require.NoError(t, ApplyCodexMigrationReceipt(ctx, db, 10, batch.PackageID, receipt))
	_, err = StartCodexMigrationOperation(ctx, db, identity, CodexMigrationRefresh)
	require.ErrorIs(t, err, ErrCodexMigrationPaused)
}
