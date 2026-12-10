package model

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// ReserveCodexMigrationBatch binds a receiving request to one package and
// pauses the selected accounts in the same commit. Recover by request ID
// instead of starting another batch after a lost HTTP response.
func ReserveCodexMigrationBatch(ctx context.Context, db *gorm.DB, input CodexMigrationExportBinding, members []CodexMigrationMember) (CodexMigrationBatch, error) {
	if db == nil {
		return CodexMigrationBatch{}, gorm.ErrInvalidDB
	}
	if input.OwnerID <= 0 || !validCodexMigrationUUID(input.ReceiverRequestID) ||
		!validCodexMigrationIdentity(input.RecipientFingerprint) ||
		len(input.SourceInstanceID) == 0 || len(input.SourceInstanceID) > 200 ||
		input.IssuedAt <= 0 || input.ExpiresAt <= input.IssuedAt ||
		len(input.ReceiverFile) == 0 || len(input.ReceiverFile) > 4<<10 {
		return CodexMigrationBatch{}, ErrCodexMigrationInvalid
	}

	id, err := uuid.NewRandom()
	if err != nil {
		return CodexMigrationBatch{}, err
	}
	batch := CodexMigrationBatch{
		PackageID: id.String(), ReceiverRequestID: &input.ReceiverRequestID, SourceInstanceID: input.SourceInstanceID,
		RecipientFingerprint: input.RecipientFingerprint, ReceiverFile: input.ReceiverFile, OwnerID: input.OwnerID,
		IssuedAt: input.IssuedAt, ExpiresAt: input.ExpiresAt,
	}
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&batch)
		if result.Error != nil {
			return result.Error
		}
		var existing CodexMigrationBatch
		if err := lockForUpdate(tx).Omit("ciphertext").
			Where("receiver_request_id = ?", input.ReceiverRequestID).Take(&existing).Error; err != nil {
			return err
		}
		if existing.OwnerID != input.OwnerID || existing.SourceInstanceID != input.SourceInstanceID ||
			existing.RecipientFingerprint != input.RecipientFingerprint || !bytes.Equal(existing.ReceiverFile, input.ReceiverFile) {
			return ErrCodexMigrationConflict
		}
		if err := PauseCodexMigrationAccounts(ctx, tx, existing.PackageID, members); err != nil {
			return err
		}
		batch = existing
		return nil
	})
	if err != nil {
		return CodexMigrationBatch{}, err
	}
	return batch, nil
}

// SaveCodexMigrationCiphertext stores exactly one file for a paused batch.
// Retried or racing generation will return the first committed ciphertext.
func SaveCodexMigrationCiphertext(ctx context.Context, db *gorm.DB, ownerID int, packageID string, ciphertext []byte, now int64) (CodexMigrationBatch, error) {
	if db == nil {
		return CodexMigrationBatch{}, gorm.ErrInvalidDB
	}
	if ownerID <= 0 || !validCodexMigrationUUID(packageID) ||
		len(ciphertext) > 2<<20 || !bytes.HasPrefix(ciphertext, []byte("age-encryption.org/v1\n")) {
		return CodexMigrationBatch{}, ErrCodexMigrationInvalid
	}

	sum := sha256.Sum256(ciphertext)
	var batch CodexMigrationBatch
	err := db.WithContext(ctx).Session(&gorm.Session{Logger: logger.Discard}).Transaction(func(tx *gorm.DB) error {
		// Update takes the package lock before subsequent reads in SQLite.
		// Any early exit rolls this update back in the same transaction.
		if err := tx.Model(&CodexMigrationBatch{}).
			Where("package_id = ? AND owner_id = ? AND expires_at > ? AND ciphertext_digest = ?", packageID, ownerID, now, "").
			Updates(map[string]any{"ciphertext": ciphertext, "ciphertext_digest": hex.EncodeToString(sum[:])}).Error; err != nil {
			return err
		}
		if err := tx.Where("package_id = ? AND owner_id = ? AND expires_at > ?", packageID, ownerID, now).Take(&batch).Error; err != nil {
			return err
		}
		status, err := ReadCodexMigrationStatus(ctx, tx, packageID)
		if err != nil {
			return err
		}
		for _, member := range status {
			if member.ActiveRelays != 0 || member.ActiveRefresh != 0 || member.UnknownEffects != 0 {
				return ErrCodexMigrationPaused
			}
		}
		stored := sha256.Sum256(batch.Ciphertext)
		if len(batch.Ciphertext) == 0 || batch.CiphertextDigest != hex.EncodeToString(stored[:]) {
			return ErrCodexMigrationInvalid
		}
		return nil
	})
	if err != nil {
		return CodexMigrationBatch{}, err
	}
	return batch, nil
}
