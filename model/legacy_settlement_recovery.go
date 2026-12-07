package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/ForceMind/MyAPI/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const legacySettlementRecoveryVersion = 1

// SaveLegacyDeferredConsumeLog freezes the request's reported usage for the
// recovery worker. The caller only uses this on the deferred, non-logging path.
func SaveLegacyDeferredConsumeLog(ctx context.Context, db *gorm.DB, log Log) error {
	if db == nil || log.RequestId == "" || log.UserId <= 0 || log.TokenId <= 0 ||
		log.Type != LogTypeConsume || log.BillingEventID != "" ||
		validateAccountQuotaValue(int64(log.Quota)) != nil ||
		validateAccountQuotaValue(int64(log.PromptTokens)) != nil ||
		validateAccountQuotaValue(int64(log.CompletionTokens)) != nil {
		return ErrAccountQuotaMutationInvalidInput
	}
	data, err := common.Marshal(log)
	if err != nil {
		return err
	}
	if len(data) > 32*1024 {
		return ErrAccountQuotaMutationInvalidInput
	}
	return db.WithContext(ctx).Model(&LegacyUsageReservation{}).
		Where("request_id = ? AND user_id = ? AND token_id = ? AND settlement_recovery_version = ? AND state IN ? AND deferred_consume_log IS NULL",
			log.RequestId, log.UserId, log.TokenId, legacySettlementRecoveryVersion, []string{LegacyUsagePrepared, LegacyUsageSettled}).
		Updates(map[string]any{"deferred_consume_log": string(data), "deferred_consume_pending": true}).Error
}

// Finalizing a journal is a projection of an applied fact. It must never
// invoke settlement, and must leave historical and manual-review rows alone.
func finalizeLegacySettlementJournal(ctx context.Context, db *gorm.DB, requestID string) (*Log, error) {
	var log *Log
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row LegacyUsageReservation
		if err := lockForUpdate(tx).Where("request_id = ?", requestID).First(&row).Error; err != nil {
			return err
		}
		if row.RequestID != requestID || row.SettlementRecoveryVersion != legacySettlementRecoveryVersion ||
			(row.State != LegacyUsagePrepared && row.State != LegacyUsageSettled) {
			return nil
		}
		eventKey := "billing-settlement:" + requestID + ":v1"
		fact, err := FindAccountQuotaSettlementFactByEventKey(tx, eventKey)
		if err != nil || fact == nil || fact.State != AccountQuotaSettlementApplied {
			return err
		}
		input := AccountQuotaSettlementFactInput{
			EventKey: fact.EventKey, RequestID: fact.RequestID, Kind: fact.Kind, UserID: fact.UserID,
			TokenID: fact.TokenID, SubscriptionID: fact.SubscriptionID, ReserveReceiptID: fact.ReserveReceiptID,
			WriterEpoch: fact.WriterEpoch, ActualQuota: fact.ActualQuota, Delta: fact.Delta, ApplyToken: fact.ApplyToken,
		}
		_, fingerprint, err := normalizeAccountQuotaSettlementInput(input)
		if err != nil || validateAccountQuotaSettlementIdentity(fact, input, fingerprint) != nil ||
			!fact.FundingApplied || !fact.TokenApplied || fact.EventKey != eventKey || fact.RequestID != row.RequestID ||
			fact.UserID != row.UserID || fact.TokenID != row.TokenID || fact.SubscriptionID != row.SubscriptionID {
			return ErrAccountQuotaMutationConflict
		}
		switch {
		case fact.Kind == AccountQuotaSettlementKindLegacyWallet && row.FundingSource == BillingSourceWallet:
		case fact.Kind == AccountQuotaSettlementKindLegacySubscription && row.FundingSource == BillingSourceSubscription:
		case fact.Kind == AccountQuotaSettlementKindLegacySelfUse && row.FundingSource == BillingSourceSelfUse && row.UsagePolicyRevision > 0:
		default:
			return ErrAccountQuotaMutationConflict
		}
		if validateAccountQuotaValue(row.ReservedQuota) != nil {
			return ErrAccountQuotaMutationConflict
		}
		actual := row.ReservedQuota + fact.Delta
		if validateAccountQuotaValue(actual) != nil ||
			(row.State == LegacyUsagePrepared && row.ActualQuota != nil) ||
			(row.State == LegacyUsageSettled && (row.ActualQuota == nil || *row.ActualQuota != actual)) {
			return ErrAccountQuotaMutationConflict
		}
		if row.DeferredConsumePending && row.DeferredConsumeLog != nil {
			var record Log
			if err := common.UnmarshalJsonStr(*row.DeferredConsumeLog, &record); err != nil {
				return err
			}
			if record.RequestId != requestID || record.UserId != row.UserID || record.TokenId != row.TokenID ||
				int64(record.Quota) != actual || record.Type != LogTypeConsume {
				return ErrAccountQuotaMutationConflict
			}
			digest := sha256.Sum256([]byte("legacy-deferred-consume:" + fact.EventKey))
			record.BillingEventID = hex.EncodeToString(digest[:])
			log = &record
		}
		if row.State == LegacyUsageSettled {
			return nil
		}
		now, err := taskRecoveryDBTimestamp(tx)
		if err != nil {
			return err
		}
		result := tx.Model(&LegacyUsageReservation{}).
			Where("id = ? AND state = ? AND lock_version = ?", row.ID, LegacyUsagePrepared, row.LockVersion).
			Updates(map[string]any{"state": LegacyUsageSettled, "actual_quota": actual, "updated_at": now, "lock_version": row.LockVersion + 1})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrAccountQuotaMutationCASLost
		}
		return nil
	})
	return log, err
}

func projectLegacyDeferredConsumeLog(ctx context.Context, logDB *gorm.DB, log *Log) error {
	if err := PrepareLogProjectionIdentity(log); err != nil {
		return err
	}
	return logDB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		identity := BillingLogProjectionIdentity{
			BillingEventID: log.BillingEventID, Digest: log.BillingProjectionDigest, CanonicalVersion: 1,
			Status: BillingLogProjectionIdentityStatusCanonical, UpdatedAt: log.CreatedAt,
		}
		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&identity)
		if result.Error != nil {
			return result.Error
		}
		var stored BillingLogProjectionIdentity
		if err := lockForUpdate(tx).Where("billing_event_id = ?", log.BillingEventID).First(&stored).Error; err != nil {
			return err
		}
		if stored.Digest != identity.Digest || stored.Status != identity.Status {
			return ErrBillingProjectionConflict
		}
		var existing []*Log
		if err := tx.Where("billing_event_id = ?", log.BillingEventID).Find(&existing).Error; err != nil {
			return err
		}
		if len(existing) > 0 {
			return ValidateBillingProjectionCompatibility(log, existing)
		}
		return CreateLog(tx, log)
	})
}

func RunLegacySettlementJournalRecovery(ctx context.Context, db, logDB *gorm.DB, limit int) (int, error) {
	if db == nil || logDB == nil {
		return 0, gorm.ErrInvalidDB
	}
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	cursor, err := loadQuotaWorkCursor(ctx, db, "legacy_settlement_journal_v1")
	if err != nil {
		return 0, err
	}
	if err := beginQuotaWorkCycle(ctx, db, cursor, &LegacyUsageReservation{}); err != nil {
		return 0, err
	}
	var rows []LegacyUsageReservation
	err = db.WithContext(ctx).Table("legacy_usage_reservations AS reservations").Select("reservations.id, reservations.request_id").
		Where("reservations.id > ? AND reservations.id <= ? AND reservations.settlement_recovery_version = ? AND (reservations.state = ? OR (reservations.state = ? AND reservations.deferred_consume_pending = ?))",
			cursor.LastID, cursor.HighWatermark, legacySettlementRecoveryVersion, LegacyUsagePrepared, LegacyUsageSettled, true).
		Where("EXISTS (SELECT 1 FROM account_quota_settlement_facts AS facts WHERE facts.request_id = reservations.request_id AND facts.state = ?)", AccountQuotaSettlementApplied).
		Order("reservations.id").Limit(limit).Find(&rows).Error
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, finishQuotaWorkCycle(ctx, db, cursor)
	}
	processed := 0
	var failures []error
	for _, row := range rows {
		cursor.LastID = row.ID
		log, err := finalizeLegacySettlementJournal(ctx, db, row.RequestID)
		if err == nil && log != nil {
			// A transactional log store can atomically publish the identity and row.
			// Leave delivery pending when the log store cannot provide that contract.
			if !common.LogConsumeEnabled || logDB.Dialector.Name() == string(common.DatabaseTypeClickHouse) {
				continue
			}
			err = projectLegacyDeferredConsumeLog(ctx, logDB, log)
			if err == nil {
				err = db.WithContext(ctx).Model(&LegacyUsageReservation{}).
					Where("id = ? AND state = ? AND deferred_consume_pending = ?", row.ID, LegacyUsageSettled, true).
					Updates(map[string]any{"deferred_consume_pending": false, "deferred_consume_log": ""}).Error
			}
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		processed++
	}
	return processed, errors.Join(append(failures, saveQuotaWorkCursor(ctx, db, cursor))...)
}
