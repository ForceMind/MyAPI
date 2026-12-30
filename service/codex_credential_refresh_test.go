package service

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ForceMind/MyAPI/common"
	"github.com/ForceMind/MyAPI/constant"
	"github.com/ForceMind/MyAPI/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type codexCredentialRefreshRoundTripper func(*http.Request) (*http.Response, error)

func (transport codexCredentialRefreshRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestRefreshCodexChannelCredentialSerializesConcurrentRotationAndBlocksUnprovenStaleCaller(t *testing.T) {
	previousDB := model.DB
	previousMemoryCacheEnabled := common.MemoryCacheEnabled
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.SystemTaskLock{}))
	model.DB = db
	common.MemoryCacheEnabled = false
	t.Cleanup(func() {
		model.DB = previousDB
		common.MemoryCacheEnabled = previousMemoryCacheEnabled
	})

	channel := &model.Channel{
		Type: constant.ChannelTypeCodex,
		Name: "concurrent-refresh-fixture",
		Key:  `{"access_token":"old-access","refresh_token":"old-refresh","account_id":"account-123456"}`,
	}
	require.NoError(t, db.Create(channel).Error)
	expectedKey := channel.Key
	establishCodexCredentialSubjectEvidence(t, db, channel.Id, channel.Key, "account-123456")

	client, err := GetHttpClientWithProxy("")
	require.NoError(t, err)
	previousTransport := client.Transport
	t.Cleanup(func() { client.Transport = previousTransport })
	firstRequestStarted := make(chan struct{})
	releaseFirstRequest := make(chan struct{})
	var requestCount atomic.Int32
	var leaseVisible atomic.Bool
	var leaseUntil atomic.Int64
	client.Transport = codexCredentialRefreshRoundTripper(func(request *http.Request) (*http.Response, error) {
		var lock model.SystemTaskLock
		if err := db.Where("type = ?", "codex_credential_refresh:"+strconv.Itoa(channel.Id)).First(&lock).Error; err == nil {
			leaseVisible.Store(true)
			leaseUntil.Store(lock.LockedUntil)
		}
		if requestCount.Add(1) == 1 {
			close(firstRequestStarted)
			<-releaseFirstRequest
		}
		accessToken := codexCredentialTestJWT(t, "account-123456")
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"access_token":"` + accessToken + `","refresh_token":"winner-refresh","expires_in":3600}`)),
			Request:    request,
		}, nil
	})

	type refreshResult struct {
		key *CodexOAuthKey
		err error
	}
	results := make(chan refreshResult, 2)
	refresh := func() {
		key, _, err := RefreshCodexChannelCredential(context.Background(), channel.Id, CodexCredentialRefreshOptions{ExpectedKey: &expectedKey})
		results <- refreshResult{key: key, err: err}
	}
	go refresh()
	<-firstRequestStarted
	go refresh()
	close(releaseFirstRequest)

	successes := 0
	unknowns := 0
	for range 2 {
		result := <-results
		if result.err != nil {
			assert.ErrorIs(t, result.err, ErrCodexCredentialSubjectUnknown)
			assert.Nil(t, result.key)
			unknowns++
			continue
		}
		require.NotNil(t, result.key)
		assert.Equal(t, "account-123456", result.key.AccountID)
		assert.Equal(t, "winner-refresh", result.key.RefreshToken)
		successes++
	}
	assert.Equal(t, 1, successes)
	assert.Equal(t, 1, unknowns)
	assert.Equal(t, int32(1), requestCount.Load(), "only the gate winner may rotate the upstream refresh token")
	assert.True(t, leaseVisible.Load(), "the distributed lease must exist before the upstream refresh starts")
	assert.GreaterOrEqual(t, leaseUntil.Load(), time.Now().Add(15*time.Second).Unix())
	var stored model.Channel
	require.NoError(t, db.First(&stored, channel.Id).Error)
	storedCredential, err := parseCodexOAuthKey(stored.Key)
	require.NoError(t, err)
	assert.Equal(t, "winner-refresh", storedCredential.RefreshToken)
	var lockCount int64
	require.NoError(t, db.Model(&model.SystemTaskLock{}).Count(&lockCount).Error)
	assert.Zero(t, lockCount)
}

func TestCodexRefreshHistoryDistinguishesConcurrentReuse(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.SystemTaskLock{}, &model.Log{}))
	previousDB, previousLogs, cache := model.DB, model.LOG_DB, common.MemoryCacheEnabled
	model.DB, model.LOG_DB, common.MemoryCacheEnabled = db, db, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.MemoryCacheEnabled = previousDB, previousLogs, cache
		_ = sqlDB.Close()
	})
	// Both views have a trusted reference to the same account. There is
	// deliberately no refresh token available for a second exchange.
	old := `{"access_token":"previous"}`
	channel := &model.Channel{Type: constant.ChannelTypeCodex, Key: `{"access_token":"current","expired":"2030-01-01T00:00:00Z"}`}
	require.NoError(t, db.Create(channel).Error)
	establishCodexCredentialSubjectEvidence(t, db, channel.Id, old, "account-a")
	establishCodexCredentialSubjectEvidence(t, db, channel.Id, channel.Key, "account-a")
	key, _, err := RefreshCodexChannelCredential(t.Context(), channel.Id, CodexCredentialRefreshOptions{ExpectedKey: &old, Source: "scheduled"})
	require.NoError(t, err)
	require.NotNil(t, key)
	assert.Equal(t, "current", key.AccessToken)
	history, _, err := model.ListCodexRefreshHistory(t.Context(), db, channel.Id)
	require.NoError(t, err)
	require.Len(t, history, 1)
	assert.Equal(t, "scheduled", history[0].Source)
	assert.Equal(t, "reused", history[0].Result)
}

func TestValidateTrustedCodexCredentialContinuityRequiresSameSubject(t *testing.T) {
	previousDB := model.DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}))
	model.DB = db
	t.Cleanup(func() { model.DB = previousDB })

	channel := &model.Channel{Type: constant.ChannelTypeCodex, Key: "current"}
	require.NoError(t, db.Create(channel).Error)
	establishCodexCredentialSubjectEvidence(t, db, channel.Id, "expected", "account-a")
	establishCodexCredentialSubjectEvidence(t, db, channel.Id, "current", "account-b")

	err = validateTrustedCodexCredentialContinuity(t.Context(), channel.Id, "expected", "current")
	assert.ErrorIs(t, err, ErrCodexCredentialSubjectMismatch)
}

func TestRefreshCodexChannelCredentialPersistsRotatedTokenAfterRequestCancellation(t *testing.T) {
	previousLogs := model.LOG_DB
	t.Cleanup(func() { model.LOG_DB = previousLogs })
	previousDB := model.DB
	previousMemoryCacheEnabled := common.MemoryCacheEnabled
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.SystemTaskLock{}))
	model.DB = db
	common.MemoryCacheEnabled = false
	t.Cleanup(func() {
		model.DB = previousDB
		common.MemoryCacheEnabled = previousMemoryCacheEnabled
	})

	require.NoError(t, db.AutoMigrate(&model.Log{}))
	model.LOG_DB = db
	channel := &model.Channel{
		Type: constant.ChannelTypeCodex,
		Name: "refresh-cancellation-fixture",
		Key:  `{"access_token":"old-access","refresh_token":"old-refresh","account_id":"account-123456"}`,
	}
	require.NoError(t, db.Create(channel).Error)
	establishCodexCredentialSubjectEvidence(t, db, channel.Id, channel.Key, "account-123456")

	ctx, cancel := context.WithCancel(context.Background())
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register("test:inspect_codex_persistence_context", func(tx *gorm.DB) {
		assert.ErrorIs(t, ctx.Err(), context.Canceled)
		assert.NoError(t, tx.Statement.Context.Err())
		deadline, present := tx.Statement.Context.Deadline()
		assert.True(t, present)
		assert.LessOrEqual(t, time.Until(deadline), codexCredentialPersistenceTimeout)
	}))

	client, err := GetHttpClientWithProxy("")
	require.NoError(t, err)
	previousTransport := client.Transport
	t.Cleanup(func() { client.Transport = previousTransport })
	client.Transport = codexCredentialRefreshRoundTripper(func(request *http.Request) (*http.Response, error) {
		cancel()
		accessToken := codexCredentialTestJWT(t, "account-123456")
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"access_token":"` + accessToken + `","refresh_token":"new-refresh","expires_in":3600}`)),
			Request:    request,
		}, nil
	})

	refreshed, _, err := RefreshCodexChannelCredential(ctx, channel.Id, CodexCredentialRefreshOptions{Source: "scheduled", ResetCaches: true})

	require.NoError(t, err)
	require.NotNil(t, refreshed)
	history, more, err := model.ListCodexRefreshHistory(t.Context(), db, channel.Id)
	require.NoError(t, err)
	require.Len(t, history, 1)
	assert.False(t, more)
	assert.Equal(t, "scheduled", history[0].Source)
	assert.Equal(t, "success", history[0].Result)
	assert.Positive(t, history[0].Expires)
	var saved model.Log
	require.NoError(t, db.First(&saved).Error)
	assert.NotContains(t, saved.Other, "new-refresh")
	assert.NotContains(t, saved.Other, "account-123456")
	assert.Equal(t, "new-refresh", refreshed.RefreshToken)
	var stored model.Channel
	require.NoError(t, db.First(&stored, channel.Id).Error)
	storedCredential, err := parseCodexOAuthKey(stored.Key)
	require.NoError(t, err)
	assert.Equal(t, "account-123456", storedCredential.AccountID)
	assert.Equal(t, "new-refresh", storedCredential.RefreshToken)
	var lockCount int64
	require.NoError(t, db.Model(&model.SystemTaskLock{}).Count(&lockCount).Error)
	assert.Zero(t, lockCount, "release must use an independent context after request cancellation")
}
