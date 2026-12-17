package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/internal/codexmigration"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrCodexMigrationInvalid     = errors.New("invalid Codex migration admission")
	ErrCodexMigrationPaused      = errors.New("Codex account paused for migration")
	ErrCodexMigrationConflict    = errors.New("Codex migration scope conflict")
	ErrCodexMigrationRefreshBusy = errors.New("Codex refresh result pending")
)

type CodexMigrationOperationKind string

const (
	CodexMigrationRelay   CodexMigrationOperationKind = "relay"
	CodexMigrationRefresh CodexMigrationOperationKind = "refresh"
)

type CodexMigrationAccount struct {
	// Only a new OAuth grant may establish this binding. Never store tokens here.
	IndependentDigest string `json:"-" gorm:"type:char(64)"`
	// The opaque, verified account identity must be stable across credential
	// rotations and aliases. Raw account IDs and credentials are excluded.
	Identity  string `json:"-" gorm:"type:char(64);primaryKey"`
	ChannelID int    `json:"channel_id" gorm:"not null"`
	PackageID string `json:"package_id" gorm:"type:varchar(36);not null;index"`
}

type CodexMigrationBatch struct {
	PackageID            string  `json:"package_id" gorm:"type:char(36);primaryKey"`
	ReceiverRequestID    *string `json:"-" gorm:"type:char(36);uniqueIndex"`
	SourceInstanceID     string  `json:"-" gorm:"type:varchar(200);not null"`
	RecipientFingerprint string  `json:"-" gorm:"type:char(64);not null"`
	ReceiverFile         []byte  `json:"-"`
	OwnerID              int     `json:"-" gorm:"not null"`
	IssuedAt             int64   `json:"-" gorm:"not null"`
	ExpiresAt            int64   `json:"-" gorm:"not null"`
	Ciphertext           []byte  `json:"-"`
	CiphertextDigest     string  `json:"-" gorm:"type:char(64);not null"`
	ReceiptTargetID      string  `json:"-" gorm:"type:varchar(200)"`
	ReceiptPublicKey     string  `json:"-" gorm:"type:varchar(43)"`
}

type CodexMigrationExportBinding struct {
	ReceiverRequestID    string
	SourceInstanceID     string
	RecipientFingerprint string
	ReceiverFile         []byte
	OwnerID              int
	IssuedAt             int64
	ExpiresAt            int64
	ReceiptTargetID      string
	ReceiptPublicKey     string
}

// HasCiphertext distinguishes the empty placeholder from a persisted digest.
// PostgreSQL can read an empty CHAR(64) as a fixed-width string of spaces.
func (batch CodexMigrationBatch) HasCiphertext() bool {
	return strings.TrimRight(batch.CiphertextDigest, " ") != ""
}

type CodexMigrationOperation struct {
	ID       string                      `json:"-" gorm:"type:char(36);primaryKey"`
	Identity string                      `json:"-" gorm:"type:char(64);not null;index"`
	Kind     CodexMigrationOperationKind `json:"-" gorm:"type:varchar(16);not null"`
	Uncertain bool                        `json:"-" gorm:"not null"`
}

type CodexMigrationAccountStatus struct {
	ChannelID       int    `json:"channel_id"`
	ActiveRelays    int    `json:"active_relays"`
	ActiveRefresh   int    `json:"active_refresh"`
	UnknownEffects  int    `json:"unknown_effects"`
	ReceiptState    string `json:"receipt_state,omitempty"`
	TargetAccountID int64 `json:"target_account_id,omitempty"`
}

type CodexMigrationMember struct {
	ChannelID int
	Identity  string
}

// CodexMigrationSubjectDigest maps the project's verified provider-account
// reference to the fixed-width key shared by relay, refresh, and export.
func CodexMigrationSubjectDigest(subjectRef string) (string, error) {
	if !canonicalChannelQuotaIdentitySubject(subjectRef) {
		return "", ErrCodexMigrationInvalid
	}
	sum := sha256.Sum256([]byte("myapi/codex-migration-subject/v1\x00" + subjectRef))
	return hex.EncodeToString(sum[:]), nil
}

// StartCodexMigrationOperation registers outgoing work before any side effect.
// Admission and pause acquire the same write lock using the primary database.
func StartCodexMigrationOperation(ctx context.Context, db *gorm.DB, identity string, kind CodexMigrationOperationKind) (string, error) {
	return startCodexMigrationOperation(ctx, db, identity, kind, nil, "", 0)
}

// StartSyncedCodexRelay still registers a normal billing-tracked operation.
// A receipt can never admit a refresh or authorize another channel.
func StartSyncedCodexRelay(ctx context.Context, db *gorm.DB, receipt CodexMigrationReceiptChannel, credential string) (string, error) {
	return startCodexMigrationOperation(ctx, db, receipt.Identity, CodexMigrationRelay, &receipt, credential, 0)
}

func independentDigest(raw string) string {
	sum := sha256.Sum256([]byte("myapi/codex-independent/v1\x00" + raw))
	return hex.EncodeToString(sum[:])
}

// HasIndependentCredential treats only the empty marker and PostgreSQL's
// blank-padded CHAR(64) equivalent as unbound. Corrupt markers fail closed.
func (a CodexMigrationAccount) HasIndependentCredential() bool {
	return a.IndependentDigest != "" && a.IndependentDigest != strings.Repeat(" ", 64)
}

func (a CodexMigrationAccount) MatchesIndependentCredential(channelID int, raw string) bool {
	return a.ChannelID == channelID && a.PackageID != "" && raw != "" && a.IndependentDigest == independentDigest(raw)
}

func (a CodexMigrationAccount) IndependentUsageAllowed(db *gorm.DB, channelID int, raw string) bool {
	if !a.MatchesIndependentCredential(channelID, raw) || a.checkIndependentReceipt(db) != nil {
		return false
	}
	var channel Channel
	return db.Where("id = ?", channelID).Take(&channel).Error == nil && channel.Key == raw &&
		channel.Status == common.ChannelStatusEnabled && channel.Type == constant.ChannelTypeCodex && !channel.ChannelInfo.IsMultiKey
}

func (a CodexMigrationAccount) checkIndependentReceipt(tx *gorm.DB) error {
	var receipt CodexMigrationReceiptChannel
	if err := tx.Where("package_id = ? AND channel_id = ? AND identity = ?", a.PackageID, a.ChannelID, a.Identity).Take(&receipt).Error; err != nil {
		return err
	}
	if receipt.State != codexmigration.ReceiptTakenOver || receipt.TargetAccountID <= 0 {
		return ErrCodexMigrationPaused
	}
	return nil
}

// Independent admission keeps the account hold in force for other credentials and aliases.
func StartIndependentCodexOperation(ctx context.Context, db *gorm.DB, identity string, kind CodexMigrationOperationKind, channelID int, raw string) (string, error) {
	if channelID <= 0 {
		return "", ErrCodexMigrationInvalid
	}
	return startCodexMigrationOperation(ctx, db, identity, kind, nil, raw, channelID)
}

func startCodexMigrationOperation(ctx context.Context, db *gorm.DB, identity string, kind CodexMigrationOperationKind, synced *CodexMigrationReceiptChannel, credential string, independentID int) (string, error) {
	if !validCodexMigrationIdentity(identity) || (kind != CodexMigrationRelay && kind != CodexMigrationRefresh) {
		return "", ErrCodexMigrationInvalid
	}
	if db == nil {
		return "", gorm.ErrInvalidDB
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return "", err
	}
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		account, err := lockCodexMigrationAccount(tx, identity)
		if err != nil {
			return err
		}
		if independentID > 0 {
			if !account.MatchesIndependentCredential(independentID, credential) {
				return ErrCodexMigrationPaused
			}
			if err := account.checkIndependentReceipt(tx); err != nil {
				return err
			}
		} else if synced != nil {
			if kind != CodexMigrationRelay || account.PackageID == "" || account.PackageID != synced.PackageID ||
				account.ChannelID != synced.ChannelID || synced.TargetAccountID <= 0 {
				return ErrCodexMigrationPaused
			}
			var receipt CodexMigrationReceiptChannel
			if err := lockForUpdate(tx).Where("package_id = ? AND channel_id = ?", account.PackageID, account.ChannelID).Take(&receipt).Error; err != nil {
				return err
			}
			if receipt.Identity != identity || receipt.State != codexmigration.ReceiptTakenOver || receipt.TargetAccountID != synced.TargetAccountID {
				return ErrCodexMigrationPaused
			}
		} else if account.PackageID != "" {
			return ErrCodexMigrationPaused
		}
		if synced != nil || independentID > 0 {
			var channel Channel
			if err := lockForUpdate(tx).Where("id = ?", account.ChannelID).Take(&channel).Error; err != nil {
				return err
			}
			if channel.Type != constant.ChannelTypeCodex || channel.Status != common.ChannelStatusEnabled ||
				channel.ChannelInfo.IsMultiKey || channel.Key != credential {
				return ErrCodexMigrationPaused
			}
		}
		if kind == CodexMigrationRefresh {
			var existing CodexMigrationOperation
			err := lockForUpdate(tx).Select("id").Where("identity = ? AND kind = ?", identity, kind).Take(&existing).Error
			if err == nil {
				return ErrCodexMigrationRefreshBusy
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		return tx.Create(&CodexMigrationOperation{ID: id.String(), Identity: identity, Kind: kind}).Error
	})
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

// FinishCodexMigrationOperation clears an active slot once its upstream
// effects and local persistence are settled. An uncertain operation cannot
// be cleared by a late callback, process restart, or time limit.
func FinishCodexMigrationOperation(ctx context.Context, db *gorm.DB, identity, operationID string, settled bool) error {
	if !validCodexMigrationIdentity(identity) || !validCodexMigrationUUID(operationID) {
		return ErrCodexMigrationInvalid
	}
	if db == nil {
		return gorm.ErrInvalidDB
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockCodexMigrationAccount(tx, identity); err != nil {
			return err
		}
		query := tx.Where("id = ? AND identity = ? AND uncertain = ?", operationID, identity, false)
		if settled {
			return query.Delete(&CodexMigrationOperation{}).Error
		}
		return query.Model(&CodexMigrationOperation{}).Update("uncertain", true).Error
	})
}

// PauseCodexMigrationAccounts freezes a fixed batch atomically and does not
// close existing operation slots. Retrying that batch requires the same scope.
func PauseCodexMigrationAccounts(ctx context.Context, db *gorm.DB, packageID string, members []CodexMigrationMember) error {
	if db == nil {
		return gorm.ErrInvalidDB
	}
	if !validCodexMigrationUUID(packageID) || len(members) == 0 || len(members) > 3 {
		return ErrCodexMigrationInvalid
	}
	ordered := slices.Clone(members)
	slices.SortFunc(ordered, func(a, b CodexMigrationMember) int { return strings.Compare(a.Identity, b.Identity) })
	channels := make(map[int]bool, len(ordered))
	for i, member := range ordered {
		if member.ChannelID <= 0 || !validCodexMigrationIdentity(member.Identity) || channels[member.ChannelID] ||
			(i > 0 && ordered[i-1].Identity == member.Identity) {
			return ErrCodexMigrationInvalid
		}
		channels[member.ChannelID] = true
	}

	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize requests for the same package even when their account
		// sets do not overlap. The batch lock is never used for dispatch.
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&CodexMigrationBatch{PackageID: packageID}).Error; err != nil {
			return err
		}
		var existing []CodexMigrationAccount
		if err := tx.Where("package_id = ?", packageID).Order("identity").Find(&existing).Error; err != nil {
			return err
		}
		if len(existing) != 0 {
			if len(existing) != len(ordered) {
				return ErrCodexMigrationConflict
			}
			for i, account := range existing {
				if account.ChannelID != ordered[i].ChannelID || account.Identity != ordered[i].Identity {
					return ErrCodexMigrationConflict
				}
			}
			return nil
		}
		for _, member := range ordered {
			account, err := lockCodexMigrationAccount(tx, member.Identity)
			if err != nil {
				return err
			}
			if account.PackageID != "" {
				return ErrCodexMigrationConflict
			}
			if err := tx.Model(&account).Updates(map[string]any{
				"package_id": packageID,
				"channel_id": member.ChannelID,
			}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// ReadCodexMigrationStatus reports each held account's unsettled work. Once
// all counts reach zero, an admitted writer cannot appear behind the pause.
func ReadCodexMigrationStatus(ctx context.Context, db *gorm.DB, packageID string) ([]CodexMigrationAccountStatus, error) {
	if db == nil {
		return nil, gorm.ErrInvalidDB
	}
	if !validCodexMigrationUUID(packageID) {
		return nil, ErrCodexMigrationInvalid
	}
	var accounts []CodexMigrationAccount
	if err := db.WithContext(ctx).Where("package_id = ?", packageID).Order("channel_id").Find(&accounts).Error; err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	type operationCount struct {
		Kind    CodexMigrationOperationKind
		Uncertain bool
		Total   int
	}
	status := make([]CodexMigrationAccountStatus, 0, len(accounts))
	for _, account := range accounts {
		var counts []operationCount
		if err := db.WithContext(ctx).Model(&CodexMigrationOperation{}).
			Select("kind, uncertain, COUNT(*) AS total").Where("identity = ?", account.Identity).
			Group("kind, uncertain").Scan(&counts).Error; err != nil {
			return nil, err
		}
		entry := CodexMigrationAccountStatus{ChannelID: account.ChannelID}
		for _, count := range counts {
			switch {
			case count.Uncertain:
				entry.UnknownEffects += count.Total
			case count.Kind == CodexMigrationRelay:
				entry.ActiveRelays = count.Total
			case count.Kind == CodexMigrationRefresh:
				entry.ActiveRefresh = count.Total
			default:
				return nil, ErrCodexMigrationInvalid
			}
		}
		status = append(status, entry)
	}
	return status, nil
}

func lockCodexMigrationAccount(tx *gorm.DB, identity string) (CodexMigrationAccount, error) {
	// Start with a write so SQLite never upgrades a stale read snapshot.
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&CodexMigrationAccount{Identity: identity}).Error; err != nil {
		return CodexMigrationAccount{}, err
	}
	var account CodexMigrationAccount
	err := lockForUpdate(tx).Where("identity = ?", identity).Take(&account).Error
	return account, err
}

func validCodexMigrationIdentity(identity string) bool {
	if len(identity) != 64 || strings.ToLower(identity) != identity {
		return false
	}
	_, err := hex.DecodeString(identity)
	return err == nil
}

func validCodexMigrationUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id.Version() == 4 && id.Variant() == uuid.RFC4122 && id.String() == value
}
