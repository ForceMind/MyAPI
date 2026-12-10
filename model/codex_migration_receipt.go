package model

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"time"

	"github.com/ForceMind/MyAPI/internal/codexmigration"
	"gorm.io/gorm"
)

// CodexMigrationReceiptChannel keeps the exported identity and final result
// after the live account hold is cleared or another batch holds the account.
type CodexMigrationReceiptChannel struct {
	PackageID       string                       `json:"-" gorm:"type:char(36);primaryKey"`
	ChannelID       int                          `json:"channel_id" gorm:"primaryKey;autoIncrement:false"`
	Identity        string                       `json:"-" gorm:"type:char(64);not null"`
	AccountBinding  string                       `json:"-" gorm:"type:char(64);not null"`
	State           codexmigration.ReceiptStatus `json:"receipt_state" gorm:"type:varchar(16);not null"`
	TargetAccountID int64                        `json:"target_account_id,omitempty"`
	CommittedAt     string                       `json:"-" gorm:"type:varchar(32)"`
}

// ApplyCodexMigrationReceipt verifies the target's signature against the
// issued package and atomically records each terminal result and its effect.
// A result kept from an earlier receipt cannot be overwritten.
func ApplyCodexMigrationReceipt(ctx context.Context, db *gorm.DB, ownerID int, packageID string, data []byte) error {
	if db == nil {
		return gorm.ErrInvalidDB
	}
	if ownerID <= 0 || !validCodexMigrationUUID(packageID) {
		return ErrCodexMigrationInvalid
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var batch CodexMigrationBatch
		if err := lockForUpdate(tx).Omit("ciphertext", "receiver_file").
			Where("package_id = ? AND owner_id = ?", packageID, ownerID).Take(&batch).Error; err != nil {
			return err
		}
		if batch.ReceiverRequestID == nil || batch.CiphertextDigest == "" || batch.ReceiptPublicKey == "" {
			return codexmigration.ErrInvalidReceipt
		}
		key, err := base64.RawURLEncoding.Strict().DecodeString(batch.ReceiptPublicKey)
		if err != nil || len(key) != ed25519.PublicKeySize {
			return codexmigration.ErrInvalidReceipt
		}
		var members []CodexMigrationReceiptChannel
		if err := tx.Where("package_id = ?", packageID).Find(&members).Error; err != nil {
			return err
		}
		expected := codexmigration.ReceiptBinding{
			SourceInstanceID: batch.SourceInstanceID, TargetInstanceID: batch.ReceiptTargetID,
			RequestID: *batch.ReceiverRequestID, PackageID: packageID,
			Fingerprint: batch.RecipientFingerprint, CiphertextSHA: batch.CiphertextDigest,
			IssuedAt: time.Unix(batch.IssuedAt, 0), Accounts: make(map[int]string, len(members)),
		}
		byChannel := make(map[int]CodexMigrationReceiptChannel, len(members))
		for _, member := range members {
			expected.Accounts[member.ChannelID] = member.AccountBinding
			byChannel[member.ChannelID] = member
		}
		rows, err := codexmigration.VerifyReceipt(data, ed25519.PublicKey(key), expected)
		if err != nil {
			return err
		}
		for _, row := range rows {
			member := byChannel[row.ChannelID]
			if row.Status == codexmigration.ReceiptUnknown {
				continue
			}
			if member.State != "" {
				if member.State != row.Status || member.TargetAccountID != row.TargetID || member.CommittedAt != row.CommittedAt {
					return ErrCodexMigrationConflict
				}
				continue
			}
			update := tx.Model(&CodexMigrationReceiptChannel{}).
				Where("package_id = ? AND channel_id = ? AND state = ?", packageID, row.ChannelID, "").
				Updates(map[string]any{
					"state": row.Status, "target_account_id": row.TargetID, "committed_at": row.CommittedAt,
				})
			if update.Error != nil {
				return update.Error
			}
			if update.RowsAffected != 1 {
				return ErrCodexMigrationConflict
			}
			if row.Status != codexmigration.ReceiptNotTakenOver {
				continue
			}
			hold := tx.Model(&CodexMigrationAccount{}).
				Where("identity = ? AND package_id = ? AND channel_id = ?", member.Identity, packageID, row.ChannelID).
				Updates(map[string]any{"package_id": "", "channel_id": 0})
			if hold.Error != nil {
				return hold.Error
			}
			if hold.RowsAffected != 1 {
				return ErrCodexMigrationConflict
			}
		}
		return nil
	})
}
