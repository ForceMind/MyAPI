package model

import (
	"context"
	"testing"

	"github.com/ForceMind/MyAPI/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func verifyLegacySettlementJournalRecovery(t *testing.T, db *gorm.DB, namespace string) {
	t.Helper()
	ctx := context.Background()
	previousLogConsumeEnabled := common.LogConsumeEnabled
	common.LogConsumeEnabled = true
	t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsumeEnabled })
	user := User{Username: namespace, AffCode: namespace, Password: "fixture-password",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 940, AuthVersion: 1}
	require.NoError(t, db.Create(&user).Error)
	token := Token{UserId: user.Id, Key: namespace, Status: common.TokenStatusEnabled, RemainQuota: 940, UsedQuota: 60, ExpiredTime: -1}
	require.NoError(t, db.Create(&token).Error)

	for _, tc := range []struct {
		name       string
		version    int
		saveUsage  bool
		quota      int
		wantState  string
		wantError  bool
		wantLogs   int64
	}{
		{name: "reported", version: legacySettlementRecoveryVersion, saveUsage: true, quota: 60, wantState: LegacyUsageSettled, wantLogs: 1},
		{name: "unreported", version: legacySettlementRecoveryVersion, wantState: LegacyUsageSettled},
		{name: "history", wantState: LegacyUsagePrepared},
		{name: "conflict", version: legacySettlementRecoveryVersion, saveUsage: true, quota: 61, wantState: LegacyUsagePrepared, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requestID := namespace + "-" + tc.name
			row := LegacyUsageReservation{
				RequestID: requestID, UserID: user.Id, TokenID: token.Id, FundingSource: BillingSourceWallet,
				State: LegacyUsagePrepared, ReservedQuota: 100, TokenReservedQuota: 100,
				LockVersion: 1, SettlementRecoveryVersion: tc.version,
			}
			require.NoError(t, db.Create(&row).Error)
			input := AccountQuotaSettlementFactInput{
				EventKey: "billing-settlement:" + requestID + ":v1", RequestID: requestID,
				Kind: AccountQuotaSettlementKindLegacyWallet, UserID: user.Id, TokenID: token.Id, Delta: -40, ApplyToken: true,
			}
			_, fingerprint, err := normalizeAccountQuotaSettlementInput(input)
			require.NoError(t, err)
			fact := AccountQuotaSettlementFact{
				EventKey: input.EventKey, RequestID: requestID, Kind: input.Kind, UserID: user.Id, TokenID: token.Id,
				Delta: input.Delta, ApplyToken: true, RequestFingerprint: fingerprint,
				State: AccountQuotaSettlementApplied, FundingApplied: true, TokenApplied: true, LockVersion: 1,
			}
			require.NoError(t, db.Create(&fact).Error)
			if tc.saveUsage {
				require.NoError(t, SaveLegacyDeferredConsumeLog(ctx, db, Log{
					RequestId: requestID, UserId: user.Id, TokenId: token.Id, Type: LogTypeConsume,
					Quota: tc.quota, PromptTokens: 25, CompletionTokens: 5, CreatedAt: 1234,
				}))
			}
			if tc.wantLogs == 1 {
				// Simulate a crash after the log commit and before the delivery
				// acknowledgement. Duplicate workers must publish one physical row.
				record, err := finalizeLegacySettlementJournal(ctx, db, requestID)
				require.NoError(t, err)
				require.NotNil(t, record)
				results := make(chan error, 2)
				for range 2 {
					candidate := *record
					go func() { results <- projectLegacyDeferredConsumeLog(ctx, db, &candidate) }()
				}
				require.NoError(t, <-results)
				require.NoError(t, <-results)
			}
			_, err = RunLegacySettlementJournalRecovery(ctx, db, db, 100)
			if tc.wantError {
				require.ErrorIs(t, err, ErrAccountQuotaMutationConflict)
			} else {
				require.NoError(t, err)
			}
			require.NoError(t, db.First(&row, row.ID).Error)
			require.Equal(t, tc.wantState, row.State)
			if tc.wantState == LegacyUsageSettled {
				require.NotNil(t, row.ActualQuota)
				require.EqualValues(t, 60, *row.ActualQuota)
				require.False(t, row.DeferredConsumePending)
			} else {
				require.Nil(t, row.ActualQuota)
			}
			var logs []Log
			require.NoError(t, db.Where("request_id = ? AND type = ?", requestID, LogTypeConsume).Find(&logs).Error)
			require.Len(t, logs, int(tc.wantLogs))
			if tc.wantLogs == 1 {
				require.Equal(t, 25, logs[0].PromptTokens)
				require.Equal(t, 5, logs[0].CompletionTokens)
				require.Equal(t, 60, logs[0].Quota)
			}
			require.NoError(t, db.First(&user, user.Id).Error)
			require.NoError(t, db.First(&token, token.Id).Error)
			require.EqualValues(t, 940, user.Quota)
			require.EqualValues(t, 940, token.RemainQuota)
			require.EqualValues(t, 60, token.UsedQuota)
			// Advance the cursor through the empty end of this cycle before
			// the next case inserts its independent fixture.
			_, err = RunLegacySettlementJournalRecovery(ctx, db, db, 100)
			require.NoError(t, err)
		})
	}
}
