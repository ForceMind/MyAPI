package router

import (
	"context"
	"encoding/base64"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/model"
	"github.com/ForceMind/MyAPI/setting/ratio_setting"
	"github.com/stretchr/testify/require"
)

func TestCodexChatSharedQuotaRoutingWithSQLiteReadPool(t *testing.T) {
	const modelName = "gpt-6.2-sol"
	t.Setenv("MYAPI_CODEX_CHAT_ACCOUNT_AFFINITY_ENABLED", "false")
	t.Setenv("MYAPI_CODEX_CHAT_DEFAULT_CACHE_IDENTITY_ENABLED", "false")
	fixture := newCodexSessionHeadersFixtureWithDB(t, setupCodexRoutingSQLitePools, modelName, false, false, "", func(f *codexSessionHeadersFixture) {
		f.observedBodies = make(chan []byte, 2)
		f.responseSSE = codexTwinSuccessStream(modelName, codexTwinCachedDetails)
	})
	common.LogConsumeEnabled = true
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"gpt-6.2-sol":0.01}`))

	db, readDB := model.DB, model.ReadDB()
	require.NotSame(t, db, readDB, "the actual secondary SQLite pool must be active")
	var queryOnly int
	require.NoError(t, readDB.Raw("PRAGMA query_only").Scan(&queryOnly).Error)
	require.Equal(t, 1, queryOnly)
	var token model.Token
	require.NoError(t, db.Where("key = ?", fixture.tokenKey).Take(&token).Error)
	ctx := context.Background()
	secret := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("s", 32)))
	t.Setenv(common.ChannelQuotaIdentityKeysEnv, "active:v1:"+secret)
	keyring, err := common.LoadChannelQuotaIdentityKeyring()
	require.NoError(t, err)
	require.NoError(t, model.EnsureChannelQuotaIdentityKeyring(ctx, db, keyring))
	account, err := model.ResolveChannelQuotaIdentity(ctx, db, keyring, "channel_type_57", common.ChannelQuotaIdentityKindProviderAccount, []byte(codexTwinAccountA))
	require.NoError(t, err)
	now, err := model.ReadDatabaseUnixTime(ctx, db)
	require.NoError(t, err)
	binding, err := model.HasSubscriptionShareBinding(ctx, db, token.Id)
	require.NoError(t, err)
	require.False(t, binding, "ordinary Key has no shared quota allocation")

	used, total := 10.0, 100.0
	snapshot := model.ChannelQuotaSnapshot{
		ChannelId: fixture.channelID, SubjectRef: account.SubjectRef, IdentityQuality: account.Quality,
		ObservedAt: now - 20, SampleID: "sqlite-share-route", Used: &used, Total: &total, Available: 90,
		MetricType: "codex_rate_limit", WindowType: "five_hour", WindowSeconds: 18000, PlanType: "plus",
		ResetAt: now + 3600, Source: "codex_wham_usage_primary", Status: "success", Unit: "percent",
		CodexObservationQualified: true, CodexThresholdQualified: true,
	}
	require.NoError(t, db.Create(&snapshot).Error)

	eligible, err := model.CheckSubscriptionShareEligibility(ctx, db, token.Id, account.SubjectRef, now)
	require.NoError(t, err)
	require.True(t, eligible)
	eligible, err = model.CheckSubscriptionShareEligibility(ctx, readDB, token.Id, account.SubjectRef, now)
	require.ErrorContains(t, err, "readonly database", "the previous call failed even when the account gate already existed")
	require.False(t, eligible)
	t.Log("Previous SQLite pool call reproduced a read-only write failure")

	for _, messages := range []string{codexTwinFirstMessages, codexTwinContinued} {
		sends, response, requestID := codexTwinRequest(t, fixture, codexTwinChatBody(modelName, messages), http.StatusOK, 1, false)
		require.Equal(t, "A", sends[0].Account)
		require.Equal(t, "0", codexTwinAssertSSE(t, response))
		codexTwinConsumeLog(t, requestID, token.Id, fixture.channelID, 5000)
	}

	admin := model.User{Username: "synthetic-share-admin", AffCode: "share-gate", Role: common.RoleRootUser, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&admin).Error)
	allocated := model.Token{UserId: token.UserId, Key: "syntheticshareallocated", Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 1000000}
	require.NoError(t, db.Create(&allocated).Error)
	require.NoError(t, model.ConfigureSubscriptionShare(ctx, db, admin.Id, allocated.Id, model.SubscriptionShareConfigInput{
		ID: strings.Repeat("a", 64), SnapshotID: snapshot.Id, ShareBPS: 2000, ConfirmedApproximate: true,
	}, now-10))
	snapshot.Id, snapshot.ObservedAt, snapshot.SampleID = 0, now-5, "sqlite-share-route-ready"
	require.NoError(t, db.Create(&snapshot).Error)
	require.NoError(t, model.RefreshSubscriptionShareProjection(ctx, db, account.SubjectRef, now))
	eligible, err = model.CheckSubscriptionShareEligibility(ctx, db, token.Id, account.SubjectRef, now)
	require.ErrorIs(t, err, model.ErrSubscriptionShareDenied)
	require.False(t, eligible)

	_, refused, _ := codexTwinRequest(t, fixture, codexTwinChatBody(modelName, codexTwinContinued), http.StatusServiceUnavailable, 0, false)
	require.Contains(t, refused.Body.String(), `"code":"model_not_found"`)
	var consumeLogs int64
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).Where("type = ?", model.LogTypeConsume).Count(&consumeLogs).Error)
	require.EqualValues(t, 2, consumeLogs, "the rejected request must not add another charge")
	var current model.Token
	require.NoError(t, db.First(&current, token.Id).Error)
	require.EqualValues(t, 10000, token.RemainQuota-current.RemainQuota)
	t.Log("Two Codex Chat requests reached the fake upstream once each; a real shared quota denial did not send or charge")
}

func setupCodexRoutingSQLitePools(t *testing.T) {
	t.Helper()
	t.Setenv("SQL_DSN", "")
	t.Setenv("LOG_SQL_DSN", "")
	t.Setenv("SQL_MAX_OPEN_CONNS", "1")
	t.Setenv("SQLITE_READ_MAX_OPEN_CONNS", "4")
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMainType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldPath, oldMaster, oldRedis := common.SQLitePath, common.IsMasterNode, common.RedisEnabled
	common.SQLitePath = filepath.Join(t.TempDir(), "codex-routing.db")
	common.IsMasterNode, common.RedisEnabled = true, false
	model.DB, model.LOG_DB = nil, nil
	t.Cleanup(func() {
		var closeErr error
		if model.DB != nil {
			model.LOG_DB = model.DB
			closeErr = model.CloseDB()
		}
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMainType, oldLogType)
		common.SQLitePath, common.IsMasterNode, common.RedisEnabled = oldPath, oldMaster, oldRedis
		require.NoError(t, closeErr)
	})
	require.NoError(t, model.InitDB())
	require.NoError(t, model.InitLogDB())
}
